package agent

import (
	"context"
	"strconv"
	"strings"

	"github.com/Autumn-27/norma/agentcore"
	"github.com/hexsen929/openai/sidequestion"
)

func attachSideCapture(ctx context.Context, opts *agentcore.Options) context.Context {
	ri := RunInfoFrom(ctx)
	p := sidequestion.Parent{TaskID: ri.TaskID, ExplorationID: ri.ExplorationID, IntentID: ri.IntentID}
	if strings.HasPrefix(ri.SessionID, "conv-") {
		conversationID, _ := strconv.ParseInt(strings.TrimPrefix(ri.SessionID, "conv-"), 10, 64)
		// Task-linked chat keeps its task attribution for tools, but its side
		// questions belong only to the conversation, not to a task-run session.
		p = sidequestion.Parent{ConversationID: conversationID}
	}
	if p.ConversationID == 0 && (p.TaskID == 0 || p.ExplorationID == 0) {
		return ctx
	}
	ctx, opts.Deps = sidequestion.Attach(ctx, p, opts.Deps, opts.Provider)
	return ctx
}
