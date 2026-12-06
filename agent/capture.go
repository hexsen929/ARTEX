package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/guard"
	"github.com/hexsen929/openai/intercept"
	"github.com/hexsen929/openai/sidequestion"
)

// captureRun drives one agent turn-to-completion over Session.Prompt and emits a
// coalesced ActivityRecord per execution step (tool_use / tool_result / text /
// thinking / result). It is shared by every LLM agent in the system (worker,
// planner, …) so their execution is visible instead of a black box — the old
// agentcore.Run discarded every event. The emitted records carry only
// Kind/Tool/ToolUseID/IsError/Summary/Detail; the caller's emit fills in
// IntentID/Worker. Returns the final assistant text + terminal error.
//
// KindText/KindThinking arrive as streaming deltas (one event per fragment); a
// contiguous run is coalesced into a single record so the trace shows whole
// messages, not dozens of fragments.
func captureRun(ctx context.Context, opts agentcore.Options, input string, emit func(db.Activity)) (string, harness.TerminalReason, error) {
	s := agentcore.NewSession(opts)
	defer s.Close() // release the session's background-task manager (temp dir + processes)
	return captureRunSession(ctx, s, input, emit)
}

// captureRunSession is captureRun over an existing session, so a caller can run
// multiple prompts on the SAME conversation (e.g. a settlement round that reuses
// the worker's accumulated context after the main run hit max_turns).
func captureRunSession(ctx context.Context, s *agentcore.Session, input string, emit func(db.Activity)) (string, harness.TerminalReason, error) {
	ctx, cancelPoll := context.WithCancelCause(ctx)
	defer cancelPoll(nil)
	pollDet := newPollLoopDetector()
	gateHooks, _ := gateConstantHooksFromContext(ctx)
	gateDet := newGateConstantDetector(gateHooks)
	history := approvalHistory(s.Messages())
	for i := range history {
		if history[i].Kind == "tool_use" {
			history[i].Text = string(safeCapturedToolInput(ctx, history[i].Tool, []byte(history[i].Text)))
		} else {
			history[i].Text = guard.SafeText(ctx, history[i].Text)
		}
	}
	ctx, auditTrace := intercept.WithTrace(ctx, guard.SafeText(ctx, input), history)
	defer auditTrace.Finish()
	// Observe each model call's stop reason, so a provider refusal is reported as
	// one (terminalText) and is not answered with an idle-turn rerun (steerHooks).
	ctx = WithStopTracker(ctx)
	var reason harness.TerminalReason
	rec := func(r db.Activity) {
		// This stream can arrive before PreToolUse. Protect every persisted view,
		// including errors/results that echo arguments, without changing execution.
		r.Summary = guard.SafeText(ctx, r.Summary)
		r.Detail = guard.SafeText(ctx, r.Detail)
		if r.Kind == "text" || r.Kind == "tool_result" {
			auditTrace.Append(db.InterceptContextEntry{Kind: r.Kind, Tool: r.Tool, ToolUseID: r.ToolUseID, Text: r.Detail, IsError: r.IsError})
		}
		if emit != nil {
			emit(r)
		}
	}
	toolNames := map[string]string{} // tool_use id -> name, to label results

	var tbuf strings.Builder
	var tkind string
	flush := func() {
		if tbuf.Len() == 0 {
			return
		}
		s := strings.TrimSpace(tbuf.String())
		k := tkind
		tbuf.Reset()
		tkind = ""
		if s != "" {
			rec(db.Activity{Kind: k, Summary: firstLine(s, 200), Detail: s})
		}
	}
	addDelta := func(kind, text string) {
		if text == "" {
			return
		}
		if tkind != "" && tkind != kind {
			flush()
		}
		tkind = kind
		tbuf.WriteString(text)
	}
	lastTool := &runTrace{startedAt: time.Now()}
	var lastUsage *llm.Usage

	var finalText string
	var rerr error
	var visibleText bool
	loopGuard, _ := ctx.Value(workerLoopKey{}).(*workerLoopGuard)
	stopLoop := func(err error) (string, harness.TerminalReason, error) {
		cancelPoll(err)
		flush()
		rec(activityWithUsage(db.Activity{Kind: "result", IsError: true,
			Summary: "Worker tool loop stopped", Detail: err.Error()}, lastUsage))
		return finalText, harness.ReasonHookStopped, err
	}
	for ev, err := range s.Prompt(ctx, input) {
		if err != nil {
			flush()
			if ctx.Err() != nil { // engine/user cancellation, not a provider failure
				sum, detail := terminalText(ctx, &harness.Terminal{Reason: reason, Err: ctx.Err()}, lastTool)
				rec(activityWithUsage(db.Activity{Kind: "result", IsError: false, Summary: firstLine(sum, 400), Detail: detail}, lastUsage))
				return finalText, reason, ctx.Err()
			}
			rec(activityWithUsage(db.Activity{Kind: "result", IsError: true, Summary: "execution error: " + err.Error(), Detail: err.Error()}, lastUsage))
			return finalText, reason, guard.SafeError(ctx, err)
		}
		switch ev.Kind {
		case harness.KindToolUse:
			if ev.ToolUse == nil {
				continue
			}
			intercept.TouchStatefulHeartbeat(ctx)
			flush()
			toolNames[ev.ToolUse.ID] = ev.ToolUse.Name
			safeInput := safeCapturedToolInput(ctx, ev.ToolUse.Name, ev.ToolUse.Input)
			in := string(safeInput)
			lastTool.start(ev.ToolUse.ID, ev.ToolUse.Name, in)
			auditTrace.StartSnapshot(ev.ToolUse.ID, ev.ToolUse.Name, ev.ToolUse.Input, safeInput)
			pollDet.onToolUse(ev.ToolUse.ID, ev.ToolUse.Name, in)
			gateDet.onToolUse(ev.ToolUse.ID, ev.ToolUse.Name, in)
			rec(db.Activity{Kind: "tool_use", Tool: ev.ToolUse.Name, ToolUseID: ev.ToolUse.ID,
				Summary: ev.ToolUse.Name + " " + firstLine(in, 200), Detail: in})
			if loopGuard != nil {
				if err := loopGuard.beforeTool(ev.ToolUse.ID, ev.ToolUse.Name, ev.ToolUse.Input); err != nil {
					lastTool.done(ev.ToolUse.ID)
					rec(db.Activity{Kind: "tool_result", Tool: ev.ToolUse.Name, ToolUseID: ev.ToolUse.ID,
						IsError: true, Summary: "Blocked repeated tool calls", Detail: err.Error()})
					return stopLoop(err)
				}
			}
		case harness.KindToolResult:
			if ev.ToolResult == nil {
				continue
			}
			intercept.TouchStatefulHeartbeat(ctx)
			flush()
			out := guard.SafeText(ctx, blocksText(ev.ToolResult.Content))
			lastTool.done(ev.ToolResult.ToolUseID)
			auditTrace.Complete(ev.ToolResult.ToolUseID, guard.SafeText(ctx, out), ev.ToolResult.IsError)
			rec(db.Activity{Kind: "tool_result", Tool: toolNames[ev.ToolResult.ToolUseID], ToolUseID: ev.ToolResult.ToolUseID,
				IsError: ev.ToolResult.IsError, Summary: firstLine(out, 200), Detail: out})
			if loopGuard != nil {
				if err := loopGuard.afterTool(ev.ToolResult.ToolUseID, toolNames[ev.ToolResult.ToolUseID], out, ev.ToolResult.IsError); err != nil {
					return stopLoop(err)
				}
			}
			if gRecs, sweepDetected := gateDet.onToolResultMulti(ev.ToolResult.ToolUseID, out, ev.ToolResult.IsError); len(gRecs) > 0 || sweepDetected {
				if gateHooks.RecordGateConstant != nil {
					for _, gRec := range gRecs {
						if fid, rerr := gateHooks.RecordGateConstant(gRec); rerr == nil && fid > 0 {
							rec(db.Activity{
								Kind:    "text",
								Summary: fmt.Sprintf("Recorded gate_constant fact #%d on %s%s (HTTP %d across %d probes)", fid, gRec.Host, gRec.Path, gRec.Status, gRec.SampleCount),
							})
						}
					}
				}
				if sweepDetected {
					cancelPoll(ErrSweepLoopDetected)
					return finalText, reason, ErrSweepLoopDetected
				}
			}
			if pollDet.onToolResult(ev.ToolResult.ToolUseID, out, ev.ToolResult.IsError) {
				cancelPoll(ErrPollLoopDetected)
				return finalText, reason, ErrPollLoopDetected
			}
		case harness.KindText:
			visibleText = visibleText || strings.TrimSpace(ev.Text) != ""
			addDelta("text", ev.Text)
		case harness.KindThinking:
			addDelta("thinking", ev.Text)
		case harness.KindUsage:
			// live cumulative token usage (per model turn). Emitted as a non-rendered
			// "usage" activity carrying only the token fields; the UI uses the latest
			// one for a running session's live token count. Don't flush() here — the
			// buffered final-answer text must stay for the KindResult de-dup.
			if ev.Usage != nil {
				u := *ev.Usage
				lastUsage = &u
				rec(db.Activity{Kind: "usage",
					InputTokens: &u.InputTokens, OutputTokens: &u.OutputTokens,
					CacheReadTokens: &u.CacheReadTokens, CacheWriteTokens: &u.CacheWriteTokens})
			}
		case harness.KindResult:
			if ev.Terminal != nil {
				terminal := checkedRunTerminal(ctx, *ev.Terminal, visibleText, lastTool.name != "")
				ev.Terminal = &terminal
				if ev.Terminal.Reason != harness.ReasonAbortedStreaming {
					sidequestion.Finish(ctx, ev.Terminal.Messages)
				}
				finalText = ev.Terminal.Text
				reason = ev.Terminal.Reason
				// the buffered tail text usually equals Terminal.Text (final answer);
				// drop it to avoid a duplicate record, the result row carries it.
				if tkind == "text" && strings.TrimSpace(tbuf.String()) == strings.TrimSpace(ev.Terminal.Text) {
					tbuf.Reset()
					tkind = ""
				}
				flush() // flush any trailing thinking / non-final text
				sum, detail := ev.Terminal.Text, ev.Terminal.Text
				if strings.TrimSpace(sum) == "" || ev.Terminal.Reason == harness.ReasonAbortedTools || ev.Terminal.Reason == harness.ReasonAbortedStreaming {
					sum, detail = terminalText(ctx, ev.Terminal, lastTool)
				}
				u := ev.Terminal.Usage // cumulative token usage for this session
				code, _, _, hasAbort := AbortReason(ctx)
				isErr := ev.Terminal.Err != nil && !(hasAbort && code == "operator_handoff")
				rec(db.Activity{Kind: "result", IsError: isErr,
					Summary: firstLine(sum, 400), Detail: detail,
					InputTokens: &u.InputTokens, OutputTokens: &u.OutputTokens,
					CacheReadTokens: &u.CacheReadTokens, CacheWriteTokens: &u.CacheWriteTokens})
				if ev.Terminal.Err != nil {
					rerr = ev.Terminal.Err
				}
			}
		}
	}
	flush() // safety: any unflushed text if the stream ended without KindResult
	return finalText, reason, guard.SafeError(ctx, rerr)
}

// Capture owns activity and approval-context snapshots, not the SDK's raw
// transcript. Mask discovered credential fields here without mutating the
// arguments actually dispatched to the tool or adding them to the egress guard
// (which would prevent the encrypted inventory write itself).
func safeCapturedToolInput(ctx context.Context, name string, raw json.RawMessage) json.RawMessage {
	safe := guard.SafeToolInput(ctx, raw)
	if name != "add_credential" && name != "ExecuteExtraTool" {
		return safe
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(safe, &fields); err != nil || fields == nil {
		if name == "add_credential" {
			return json.RawMessage(`{"credential_input_redacted":true}`)
		}
		return safe
	}
	if name == "ExecuteExtraTool" {
		credentialCall := false
		for key, value := range fields {
			if strings.EqualFold(key, "tool_name") {
				var toolName string
				_ = json.Unmarshal(value, &toolName)
				credentialCall = credentialCall || toolName == "add_credential"
			}
		}
		if !credentialCall {
			return safe
		}
		// Decode all case variants: Go's tool input decoder accepts them, and
		// preserving another spelling in the audit snapshot would leak it.
		for key, value := range fields {
			if strings.EqualFold(key, "params") {
				fields[key] = safeCapturedToolInput(ctx, "add_credential", value)
			}
		}
	} else {
		for key := range fields {
			if strings.EqualFold(key, "secret") || strings.EqualFold(key, "username") || strings.EqualFold(key, "note") {
				fields[key] = json.RawMessage(`"[redacted]"`)
			}
		}
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return json.RawMessage(`{"credential_input_redacted":true}`)
	}
	return encoded
}

func activityWithUsage(activity db.Activity, usage *llm.Usage) db.Activity {
	if usage == nil {
		return activity
	}
	u := *usage
	activity.InputTokens = &u.InputTokens
	activity.OutputTokens = &u.OutputTokens
	activity.CacheReadTokens = &u.CacheReadTokens
	activity.CacheWriteTokens = &u.CacheWriteTokens
	return activity
}

// blocksText concatenates the text of a tool-result's content blocks.
func blocksText(blocks []llm.ContentBlock) string {
	var b strings.Builder
	for _, bl := range blocks {
		if bl.Type == llm.BlockText && bl.Text != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(bl.Text)
		}
	}
	return b.String()
}

// firstLine returns a single-line, rune-capped preview for the summary column.
func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if before, _, found := strings.Cut(s, "\n"); found {
		s = before
	}
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max]) + "…"
	}
	return s
}

// Preserve the recorded session's visible messages, excluding thinking blocks.
// This is audit context; the judge receives only bounded, paired execution
// evidence selected from it, never assistant prose or thinking blocks.
func approvalHistory(messages []llm.Message) []db.InterceptContextEntry {
	var entries []db.InterceptContextEntry
	for _, message := range messages {
		for _, block := range message.Content {
			entry := db.InterceptContextEntry{Kind: string(message.Role)}
			switch block.Type {
			case llm.BlockText:
				entry.Text = block.Text
			case llm.BlockToolUse:
				entry.Kind, entry.Tool, entry.ToolUseID, entry.Text = "tool_use", block.Name, block.ID, string(block.Input)
			case llm.BlockToolResult:
				entry.Kind, entry.ToolUseID, entry.Text, entry.IsError = "tool_result", block.ToolUseID, blocksText(block.Content), block.IsError
			default:
				continue
			}
			entries = append(entries, entry)
		}
	}
	return entries
}
