package agent

import (
	"context"
	"errors"
	"strings"

	"github.com/Autumn-27/norma/harness"
)

var ErrEmptyAgentResult = errors.New("the model ended without a visible reply or any tool call; the run was not completed")
var ErrProviderRefusal = errors.New("the provider declined this request; the run was not completed")

// Only inspect this run's observed output. A resumed transcript may contain
// earlier work, while a valid current run may use tools without a final summary.
func checkedRunTerminal(ctx context.Context, terminal harness.Terminal, visibleText, toolCalled bool) harness.Terminal {
	if terminal.Reason != harness.ReasonCompleted || terminal.Err != nil ||
		visibleText || toolCalled || strings.TrimSpace(terminal.Text) != "" {
		return terminal
	}
	if IsRefusalStop(LastStopReason(ctx)) {
		terminal.Err = ErrProviderRefusal
	} else {
		terminal.Reason = harness.ReasonModelError
		terminal.Err = ErrEmptyAgentResult
	}
	return terminal
}
