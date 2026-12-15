package loop_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

func TestParseVisualCriticVerdictHandlesFinalVerdictAndDash(t *testing.T) {
	for _, reply := range []string{
		"- Washed out sky\nFinal Verdict: FAIL",
		"- Clipped gauge\n**Verdict** - FAIL",
		"- Broken mesh\nOverall Verdict: FAIL",
	} {
		failed, details := loop.ParseVisualCriticVerdict(reply)
		if !failed || strings.TrimSpace(details) == "" {
			t.Errorf("expected FAIL for %q, got failed=%v details=%q", reply, failed, details)
		}
	}
}

func TestStaleShotRefusalDoesNotConsumeVisualCriticBudget(t *testing.T) {
	shots := &screenshotToolForCritic{pictures: []string{"czE=", "czI=", "czM=", "czQ="}}
	steps := []testkit.Step{
		// Take shot 1, then write file without fresh shot -> triggers stale-shot refusal (should NOT eat critic budget!).
		callStep("Setup.",
			taskCall("t1", `{"why":"build HUD","doneWhen":["HUD renders"]}`),
			callFor("s1", contract.ToolBrowserScreenshot, `{"intent":"before edit"}`)),
		callStep("Edit after shot.",
			callFor("w1", contract.ToolWrite, `{"path":"hud.js","content":"v2"}`),
			taskCall("t2", `{"doneWhen":[{"text":"HUD renders","done":true,"resultId":"r2"}]}`)),
		answerStep("Close stale 1."),
		// Fresh shot 2 -> critic refusal #1!
		callStep("Shot 2.", callFor("s2", contract.ToolBrowserScreenshot, `{"intent":"after edit"}`)),
		answerStep("Close 2."),
		answerStep("- defect 1\nVERDICT: FAIL"),
		// Fix 1 + fresh shot 3 -> critic refusal #2 (proves stale refusal did NOT burn refusal #2)!
		callStep("Fix 1 and shot 3.",
			callFor("w2", contract.ToolWrite, `{"path":"hud.js","content":"v3"}`),
			callFor("s3", contract.ToolBrowserScreenshot, `{"intent":"fix 1"}`)),
		answerStep("Close 3."),
		answerStep("- defect 2\nVERDICT: FAIL"),
		// Fix 2 + fresh shot 4 -> past cap of 2 real refusals, now closes!
		callStep("Fix 2 and shot 4.",
			callFor("w3", contract.ToolWrite, `{"path":"hud.js","content":"v4"}`),
			callFor("s4", contract.ToolBrowserScreenshot, `{"intent":"fix 2"}`)),
		answerStep("Close 4."),
		aReviewReply("Keep visual QA thorough."),
	}
	built := newHarnessThatSees(t, steps, shots, scriptedTool(contract.ToolWrite, "wrote hud.js", "wrote hud.js", "wrote hud.js"))
	outcome := built.ask(t, "build HUD")
	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected done, got %q: %s", outcome.Status, outcome.Report)
	}
	criticCalls := 0
	for _, req := range built.model.Requests() {
		if req.ToolsOff && strings.Contains(wholeRequestText(req), loop.TheVisualCriticPrompt) {
			criticCalls++
		}
	}
	if criticCalls != 2 {
		t.Fatalf("expected 2 real visual critic calls despite earlier stale-shot refusal, got %d", criticCalls)
	}
}

type countingShellTool struct {
	testRuns int
}

func (c *countingShellTool) Spec() contract.ToolSpec {
	return contract.ToolSpec{Name: contract.ToolShell, Description: "shell", Classes: []contract.PermissionClass{contract.ClassExecute}}
}

func (c *countingShellTool) Run(_ context.Context, input json.RawMessage) (contract.ToolOutput, error) {
	if strings.Contains(string(input), "npm test") {
		c.testRuns++
		return contract.ToolOutput{Text: "finished with exit code 0\nall 5 tests passing"}, nil
	}
	return contract.ToolOutput{Text: "finished with exit code 0"}, nil
}

func TestAutoTestDefersWhenSameReplyRunsShellTestsAndSkipsMarkdown(t *testing.T) {
	shell := &countingShellTool{}
	steps := []testkit.Step{
		// Establish testCommand = "npm test"
		callStep("Run tests.",
			taskCall("t1", `{"why":"test defer","doneWhen":["tests pass"]}`),
			callFor("s1", contract.ToolShell, `{"command":"npm test"}`)),
		// Batch [write(code.js), shell("npm test")] -> should run npm test ONCE (deferred on write), not twice!
		callStep("Write code and run tests.",
			callFor("w1", contract.ToolWrite, `{"path":"src/code.js","content":"export const x=1;"}`),
			callFor("s2", contract.ToolShell, `{"command":"npm test","proves":1}`)),
		// Editing README.md should NOT trigger auto-test at all!
		callStep("Update docs.",
			callFor("w2", contract.ToolWrite, `{"path":"README.md","content":"# docs"}`)),
		answerStep("All done."),
	}
	built := newHarness(t, steps, shell, scriptedTool(contract.ToolWrite, "wrote src/code.js", "wrote README.md"))
	outcome := built.ask(t, "edit code and docs")
	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected done, got %q: %s", outcome.Status, outcome.Report)
	}
	if shell.testRuns != 2 {
		t.Fatalf("expected 2 total npm test runs (s1 + s2, zero redundant auto-tests), got %d", shell.testRuns)
	}
}
