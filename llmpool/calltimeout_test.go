package llmpool

import (
	"context"
	"fmt"
	"testing"
	"time"
)

type callTimeoutFixture struct{ marked bool }

func (e callTimeoutFixture) Error() string     { return "fixture provider-call timeout" }
func (e callTimeoutFixture) Unwrap() error     { return context.DeadlineExceeded }
func (e callTimeoutFixture) CallTimeout() bool { return e.marked }

func TestProviderCallTimeoutFailoverNeverMasksParentCancellation(t *testing.T) {
	marked := fmt.Errorf("recorded provider failure: %w", callTimeoutFixture{marked: true})
	if !shouldFailover(t.Context(), marked) {
		t.Fatal("live task did not fail over after a marked provider-call timeout")
	}
	for _, err := range []error{context.DeadlineExceeded, context.Canceled, callTimeoutFixture{marked: false}} {
		if shouldFailover(t.Context(), err) {
			t.Fatal("ordinary stop or unmarked deadline failed over", err)
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if shouldFailover(cancelled, marked) {
		t.Fatal("operator cancellation was hidden by the provider timeout marker")
	}
	expired, cancelDeadline := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	if shouldFailover(expired, marked) {
		t.Fatal("real task deadline was hidden by the provider timeout marker")
	}
}
