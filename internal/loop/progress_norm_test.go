package loop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

type timestampShellTool struct {
	counter int
}

func (tool *timestampShellTool) Spec() contract.ToolSpec {
	return contract.ToolSpec{
		Name:        contract.ToolShell,
		Description: "Run a shell command.",
	}
}

func (tool *timestampShellTool) Run(_ context.Context, _ json.RawMessage) (contract.ToolOutput, error) {
	tool.counter++
	return contract.ToolOutput{
		Text: fmt.Sprintf("finished with exit code 0 at 12:00:%02d\nstill waiting\n", tool.counter),
	}, nil
}

func TestNormalizedTimestampsDoNotResetProgressMeter(t *testing.T) {
	steps := make([]testkit.Step, 0, 12)
	for round := 0; round < 11; round++ {
		call := contract.ToolCall{
			ID:    fmt.Sprintf("call_%d", round+1),
			Name:  contract.ToolShell,
			Input: json.RawMessage(fmt.Sprintf(`{"action":"run","command":"status --try %d"}`, round+1)),
		}
		steps = append(steps, callStep("Checking build status.", call))
	}
	steps = append(steps, answerStep("Stopped after noticing the repeated status."))

	built := newHarness(t, steps, &timestampShellTool{})
	built.ask(t, "Check when the build finishes.")

	requests := built.model.Requests()
	if len(requests) < 11 {
		t.Fatalf("expected at least 11 rounds, got %d", len(requests))
	}
	nudged := false
	for _, request := range requests {
		whole := testkit.WholeRequestText(request)
		if strings.Contains(whole, "rounds since progress: 10") ||
			strings.Contains(whole, "rounds without progress") ||
			strings.Contains(whole, "going round") {
			nudged = true
			break
		}
	}
	if !nudged {
		t.Errorf("timestamps masked a repeating stall and prevented the progress meter from climbing")
	}
}
