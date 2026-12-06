package server

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Autumn-27/norma/harness"
	"github.com/hexsen929/openai/agent"
)

func TestWorkerLoopTerminationIsNotModelRetried(t *testing.T) {
	if retryableWorkerModelError(harness.ReasonModelError, fmt.Errorf("worker: %w", agent.ErrWorkerToolLoop)) {
		t.Fatal("loop termination replays the same pathological transcript")
	}
	if !retryableWorkerModelError(harness.ReasonModelError, errors.New("temporary transport failure")) {
		t.Fatal("normal transport failures lost their retry")
	}
}
