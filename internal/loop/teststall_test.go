package loop_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

// TestDiagnosticProbesDoNotHideATestRegressionStall proves that when failing
// tests never beat their best count across TestStallNudgeRounds rounds, unique
// diagnostic shell probes cannot mask the stall forever: the harness injects
// TheTestStallLine and reports the test stall in Situation.
func TestDiagnosticProbesDoNotHideATestRegressionStall(t *testing.T) {
	outputs := []string{theRedRun}
	steps := []testkit.Step{
		callStep("Run tests.", callFor("c0", contract.ToolShell, `{"command":"npm test"}`)),
	}
	for round := 1; round <= loop.TestStallNudgeRounds+2; round++ {
		outputs = append(outputs, fmt.Sprintf("finished with exit code 0\nprobe sample #%d: alt=%.1f spd=%.1f\n", round, float64(round)*12.3, float64(round)*4.7))
		steps = append(steps, callStep("Probe.", callFor(fmt.Sprintf("p%d", round), contract.ToolShell, fmt.Sprintf(`{"command":"node probe.js %d"}`, round))))
	}
	steps = append(steps, answerStep("Stopping to rethink."))

	built := newHarness(t, steps, scriptedTool(contract.ToolShell, outputs...))
	built.ask(t, "fix the failing physics tests")

	reqs := built.model.Requests()
	lastWork := wholeRequestText(reqs[len(reqs)-2])
	if !strings.Contains(lastWork, loop.TheTestStallLine) {
		t.Errorf("expected TheTestStallLine after %d rounds without test improvement:\n%s", loop.TestStallNudgeRounds, lastWork)
	}
	if !strings.Contains(lastWork, "tests stalled:") {
		t.Errorf("expected Situation to surface tests stalled line:\n%s", lastWork)
	}
	if !strings.Contains(lastWork, "rounds since progress:") {
		t.Errorf("expected shell probes after TestStallNudgeRounds to stop resetting roundsSinceProgress:\n%s", lastWork)
	}
}
