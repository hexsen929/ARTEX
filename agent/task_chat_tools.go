package agent

import (
	"context"
	"github.com/hexsen929/openai/db"

	actool "github.com/Autumn-27/norma/tool"
)

type taskChatToolsKey struct{}
type taskChatConstraintsKey struct{}
type taskChatProxyKey struct{}
type chatCapabilityNoticeKey struct{}

type taskChatProxy struct{ address, certificate string }

// WithChatCapabilityNotice supplies host-owned runtime guidance without
// rewriting a saved role prompt or creating a new prompt version.
func WithChatCapabilityNotice(ctx context.Context, notice string) context.Context {
	return context.WithValue(ctx, chatCapabilityNoticeKey{}, notice)
}

func chatCapabilityNoticeFrom(ctx context.Context) string {
	notice, _ := ctx.Value(chatCapabilityNoticeKey{}).(string)
	return notice
}

// WithTaskChatConstraints uses the same canonical constraint framing as task
// workers. The host reads the rows first and fails the turn if that read fails.
func WithTaskChatConstraints(ctx context.Context, rows []db.Constraint) context.Context {
	return context.WithValue(ctx, taskChatConstraintsKey{}, renderConstraintBlock(rows))
}

func taskChatConstraintsFrom(ctx context.Context) string {
	text, _ := ctx.Value(taskChatConstraintsKey{}).(string)
	return text
}

func WithTaskChatProxy(ctx context.Context, address, certificate string) context.Context {
	return context.WithValue(ctx, taskChatProxyKey{}, taskChatProxy{address, certificate})
}

func taskChatProxyFrom(ctx context.Context, address, certificate string) (string, string) {
	if route, ok := ctx.Value(taskChatProxyKey{}).(taskChatProxy); ok {
		return route.address, route.certificate
	}
	return address, certificate
}

// WithTaskChatTools supplies the real task-bound domain tools built by the host
// after resolving a conversation's task link. It grants no extra visibility:
// AugmentTools still applies the DB role bindings and enabled flags to them.
func WithTaskChatTools(ctx context.Context, tools []actool.CoreTool) context.Context {
	return context.WithValue(ctx, taskChatToolsKey{}, append([]actool.CoreTool(nil), tools...))
}

func taskChatToolsFrom(ctx context.Context) []actool.CoreTool {
	tools, _ := ctx.Value(taskChatToolsKey{}).([]actool.CoreTool)
	return append([]actool.CoreTool(nil), tools...)
}
