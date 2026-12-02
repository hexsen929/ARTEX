package agent

import "context"

// TaskProxyResolver supplies this task's target-tool route. An empty result is
// an intentional direct route, not an instruction to reuse a stale proxy. An
// error blocks the run before its first tool instead of changing the route.
type TaskProxyResolver func(context.Context, int64) (addr, caCert string, err error)

func resolveTaskProxy(ctx context.Context, taskID int64, resolver TaskProxyResolver, fallback, fallbackCA string) (string, string, error) {
	if resolver == nil {
		return fallback, fallbackCA, nil
	}
	return resolver(ctx, taskID)
}
