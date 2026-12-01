//go:build !linux && !darwin && !windows

package server

import "context"

func readHostResourceCounters(context.Context, string) hostResourceCounters {
	return hostResourceCounters{}
}
