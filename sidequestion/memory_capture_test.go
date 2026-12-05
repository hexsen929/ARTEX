package sidequestion

import (
	"github.com/Autumn-27/norma/llm"
	"github.com/hexsen929/openai/memcontext"
	"strings"
	"testing"
)

func TestMemoryTransientContextExcludedFromSideSnapshotCopy(t *testing.T) {
	block := memcontext.FormatBlock("synthetic private recall", []memcontext.Reference{{ID: 7, Version: 1}})
	system := []string{"baseline", block, "ordinary later segment"}
	request := llm.CompletionRequest{System: system, Messages: []llm.Message{llm.UserText("ordinary question")}}
	ordinary, err := CloneRequest(request)
	if err != nil || len(ordinary.System) != 3 {
		t.Fatal("ordinary clone changed", err)
	}
	var snapshot Snapshot
	capture := &Capture{publish: func(value Snapshot) { snapshot = value }}
	capture.save(request, Model{}, true)
	cloned := snapshot.Request
	if len(cloned.System) != 2 || strings.Contains(strings.Join(cloned.System, "\n"), "private recall") || len(request.System) != 3 || request.System[1] != block {
		t.Fatal("checkpoint copied transient memory or changed the live request")
	}
}
