package server

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
)

func pathID(r *http.Request, key string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(key), 10, 64)
	if err != nil || id < 1 {
		return 0, fmt.Errorf("invalid %s", key)
	}
	return id, nil
}
func (s *Server) initControlChannels() {
	if s.m.pg == nil {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.c2Ops = &c2OperatorState{ctx: ctx, cancel: cancel, running: map[int64]*c2Running{}, approvals: map[int64]context.CancelFunc{}}
	s.c2Ops.wg.Add(1)
	go func() { defer s.c2Ops.wg.Done(); s.restoreOperatorC2(); s.runOperatorC2Sweep(ctx) }()
	go func() { <-ctx.Done(); s.closeControlChannels() }()
}
func (s *Server) closeControlChannels() {
	if s.c2Ops == nil {
		return
	}
	s.c2Ops.mu.Lock()
	s.c2Ops.closed = true
	ids := []int64{}
	for id := range s.c2Ops.running {
		ids = append(ids, id)
	}
	for _, cancel := range s.c2Ops.approvals {
		cancel()
	}
	s.c2Ops.mu.Unlock()
	for _, id := range ids {
		_ = s.stopOperatorC2Runtime(id, false)
	}
}
