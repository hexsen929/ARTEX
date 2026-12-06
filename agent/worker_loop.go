package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"strings"
	"sync"

	"github.com/Autumn-27/norma/llm"
	"mvdan.cc/sh/v3/syntax"
)

// ErrWorkerToolLoop is deterministic; replaying the same worker automatically
// would resume the pathological transcript and spend the budget again.
var ErrWorkerToolLoop = errors.New("worker stopped repeated tool calls without progress")

const (
	workerNoopLimit         = 12
	workerRepeatedErrLimit  = 8
	workerRepeatedReadLimit = 48
	workerModelToolLimit    = 128
)

type workerLoopKey struct{}

type workerLoopGuard struct {
	mu          sync.Mutex
	modelTools  int
	noops       int
	lastFailure string
	failures    int
	lastRead    string
	reads       int
	pending     map[string]string
}

func newWorkerLoopGuard() *workerLoopGuard {
	return &workerLoopGuard{pending: map[string]string{}}
}

func (g *workerLoopGuard) modelCallStarted() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.modelTools = 0
}

// Checked when the harness yields a completed tool call, before it queues or
// executes it. Cancelling there also interrupts a model that keeps streaming
// tool calls without reaching another turn boundary.
func (g *workerLoopGuard) beforeTool(id, name string, input []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.modelTools++
	if g.modelTools > workerModelToolLimit {
		return fmt.Errorf("%w: more than %d tool calls in one model response", ErrWorkerToolLoop, workerModelToolLimit)
	}
	if name == "Bash" && literalOutputOnly(input) {
		g.noops++
	} else {
		g.noops = 0
	}
	if g.noops > workerNoopLimit {
		return fmt.Errorf("%w: more than %d consecutive shell calls only printed literal text", ErrWorkerToolLoop, workerNoopLimit)
	}
	var compact strings.Builder
	var value any
	if json.Unmarshal(input, &value) == nil {
		if encoded, err := json.Marshal(value); err == nil {
			compact.Write(encoded)
		}
	}
	g.pending[id] = name + ":" + compact.String()
	return nil
}

func (g *workerLoopGuard) afterTool(id, name, output string, isError bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	input, known := g.pending[id]
	delete(g.pending, id)
	if !known {
		return nil
	}
	if !isError && chainProgressTool(name) {
		g.lastFailure, g.lastRead = "", ""
		g.failures, g.reads = 0, 0
		return nil
	}
	norm := normalizeStuckOutput(output)
	if isError {
		signature := name + ":" + norm
		// A protocol error cannot be fixed by repeating different guessed values.
		// Ordinary execution errors also compare the input, so separate probes
		// with the same exit status do not count as the same failing operation.
		if !strings.Contains(norm, "unknown tool") && !strings.Contains(norm, "invalid tool input") && !strings.Contains(norm, "cannot unmarshal") {
			signature += ":" + input
		}
		if signature == g.lastFailure {
			g.failures++
		} else {
			g.lastFailure, g.failures = signature, 1
		}
		g.lastRead, g.reads = "", 0
		if g.failures >= workerRepeatedErrLimit {
			return fmt.Errorf("%w: %s returned the same error %d times", ErrWorkerToolLoop, name, g.failures)
		}
		return nil
	}
	g.lastFailure, g.failures = "", 0
	signature := input + ":" + norm
	if signature == g.lastRead {
		g.reads++
	} else {
		g.lastRead, g.reads = signature, 1
	}
	if g.reads >= workerRepeatedReadLimit {
		return fmt.Errorf("%w: %s repeated the same input and output %d times", ErrWorkerToolLoop, name, g.reads)
	}
	return nil
}

// Only standalone calls with literal arguments qualify. Redirects, pipes,
// substitutions, assignments and commands that touch files are not classified
// as no-ops merely because they contain echo/printf.
func literalOutputOnly(input []byte) bool {
	var args struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(input, &args) != nil {
		return false
	}
	file, err := syntax.NewParser().Parse(strings.NewReader(args.Command), "")
	if err != nil || len(file.Stmts) == 0 {
		return false
	}
	for _, stmt := range file.Stmts {
		call, ok := stmt.Cmd.(*syntax.CallExpr)
		if !ok || len(stmt.Redirs) != 0 || stmt.Background || len(call.Assigns) != 0 || len(call.Args) == 0 {
			return false
		}
		name, ok := literalShellWord(call.Args[0])
		if !ok || (name != "echo" && name != "printf" && name != ":" && name != "true") {
			return false
		}
		for _, arg := range call.Args[1:] {
			text, ok := literalShellWord(arg)
			if !ok || (name == "printf" && strings.HasPrefix(text, "-v")) {
				return false
			}
		}
	}
	return true
}

func literalShellWord(word *syntax.Word) (string, bool) {
	var value strings.Builder
	for _, part := range word.Parts {
		switch part := part.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(part.Value, "*?[") || strings.HasPrefix(part.Value, "~") {
				return "", false
			}
			value.WriteString(part.Value)
		case *syntax.SglQuoted:
			value.WriteString(part.Value)
		case *syntax.DblQuoted:
			text, ok := literalShellWord(&syntax.Word{Parts: part.Parts})
			if !ok {
				return "", false
			}
			value.WriteString(text)
		default:
			return "", false
		}
	}
	return value.String(), true
}

type workerLoopProvider struct {
	llm.Provider
	guard *workerLoopGuard
}

func (p workerLoopProvider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		p.guard.modelCallStarted()
		for event, err := range p.Provider.Stream(ctx, req) {
			if !yield(event, err) {
				return
			}
		}
	}
}

func (p workerLoopProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	p.guard.modelCallStarted()
	return p.Provider.Complete(ctx, req)
}
