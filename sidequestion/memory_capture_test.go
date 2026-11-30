package sidequestion

import (
	"github.com/Autumn-27/artex/memcontext"
	"github.com/Autumn-27/norma/llm"
	"strings"
	"testing"
)

func TestMemoryTransientContextExcludedFromSideSnapshotCopy(t *testing.T) {
	block := memcontext.FormatBlock("synthetic private recall", []memcontext.Reference{{ID: 7, Version: 1}})
	system := []string{"baseline", block, "ordinary later segment"}
	request := llm.CompletionRequest{System: system, Messages: []llm.Message{llm.UserText("ordinary question")}}
	cloned, err := CloneRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	if len(cloned.System) != 2 || strings.Contains(strings.Join(cloned.System, "\n"), "private recall") || len(request.System) != 3 || request.System[1] != block {
		t.Fatal("checkpoint copied transient memory or changed the live request")
	}
}
