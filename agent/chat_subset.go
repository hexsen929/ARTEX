package agent

import (
	"context"
	"encoding/json"
	actool "github.com/Autumn-27/norma/tool"
)

type chatSubsetKey struct{}
type chatSubset struct{ tools []actool.CoreTool }

// WithChatToolSubset is a turn-local capability supplied by the server. It uses
// only the named host tools, then applies the native per-role catalog resolver.
// No SDK filesystem, shell, MCP, Skill, deferred unlock or network defaults are
// assembled for this turn. Other conversations keep their existing behavior.
func WithChatToolSubset(ctx context.Context, tools []actool.CoreTool) context.Context {
	return context.WithValue(ctx, chatSubsetKey{}, chatSubset{tools: append([]actool.CoreTool{}, tools...)})
}
func chatToolSubset(ctx context.Context) ([]actool.CoreTool, bool) {
	v, ok := ctx.Value(chatSubsetKey{}).(chatSubset)
	if !ok {
		return nil, false
	}
	return append([]actool.CoreTool{}, v.tools...), true
}

type subsetTool struct {
	actool.CoreTool
	validate func(context.Context) error
}

func (t subsetTool) Call(ctx context.Context, in json.RawMessage, tc *actool.ToolContext) (actool.Result, error) {
	if err := t.validate(ctx); err != nil {
		return actool.Errorf(err.Error()), nil
	}
	return t.CoreTool.Call(ctx, in, tc)
}
