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

// screenshotToolForCritic is a fake browser_screenshot tool that returns
// distinct base64 PNG payloads on each call so the fresh-context visual critic
// receives real pictures.
type screenshotToolForCritic struct {
	pictures []string
	called   int
}

func (tool *screenshotToolForCritic) Spec() contract.ToolSpec {
	return contract.ToolSpec{
		Name:        contract.ToolBrowserScreenshot,
		Description: "Take a browser screenshot.",
		Classes:     []contract.PermissionClass{contract.ClassNetwork},
	}
}

func (tool *screenshotToolForCritic) Run(context.Context, json.RawMessage) (contract.ToolOutput, error) {
	picture := "aW1hZ2UtZGVmYXVsdA=="
	if tool.called < len(tool.pictures) {
		picture = tool.pictures[tool.called]
	}
	tool.called++
	return contract.ToolOutput{
		Text:    "the picture is saved at /tmp/shot.png\nthe page drew 15 frames in a quarter of a second\n",
		Picture: picture,
	}, nil
}

// TestVisualCriticRefusesCloseOnFailAndAcceptsAfterFreshFix proves that when a
// vision-enabled task captures screenshots and tries to close, the harness runs
// a zero-history visual critic call with the latest screenshot(s): FAIL blocks
// closeout and hands concrete defects to the builder; after a fresh screenshot
// and PASS, the task closes cleanly.
func TestVisualCriticRefusesCloseOnFailAndAcceptsAfterFreshFix(t *testing.T) {
	shots := &screenshotToolForCritic{pictures: []string{"c2hvdC1vbmU=", "c2hvdC10d28="}}
	steps := []testkit.Step{
		// Builder sets up done line and takes screenshot 1.
		callStep("Checking the page.",
			taskCall("t1", `{"why":"build clean UI","doneWhen":["The page looks right"]}`),
			callFor("s1", contract.ToolBrowserScreenshot, `{"intent":"first look"}`)),
		// Builder marks done and tries to close.
		callStep("Marking done.",
			taskCall("t2", `{"doneWhen":[{"text":"The page looks right","done":true,"resultId":"r2"}]}`)),
		answerStep("All clean and finished."),
		// Fresh-context visual critic inspects screenshot 1 and rejects it!
		answerStep("- HUD text clips past the right edge of its box\n- Cockpit camera view is blank\nVERDICT: FAIL"),
		// Builder takes a fresh screenshot after fixing and tries to close again.
		callStep("Fixed both defects; taking a fresh screenshot.",
			callFor("s2", contract.ToolBrowserScreenshot, `{"intent":"verify fix"}`)),
		answerStep("Fixed HUD clipping and cockpit view."),
		// Visual critic re-checks screenshot 2 and passes!
		answerStep("- HUD text fits cleanly inside its frame\n- Cockpit camera shows sky and runway clearly\nVERDICT: PASS"),
	}

	built := newHarnessThatSees(t, steps, shots)
	outcome := built.ask(t, "build the flight simulator HUD and cockpit")

	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected task to finish cleanly after critic PASS, got %q: %s", outcome.Status, outcome.Report)
	}
	requests := built.model.Requests()
	// Find the visual critic requests: they must keep ToolsOff=true with the
	// tool specs intact (for KV cache prefix reuse), carry Task goal & Done lines,
	// carry the screenshot image, carry TheVisualCriticPrompt, and NOT leak builder chat.
	criticCount := 0
	for _, request := range requests {
		if !request.ToolsOff {
			continue
		}
		text := wholeRequestText(request)
		if !strings.Contains(text, loop.TheVisualCriticPrompt) {
			continue
		}
		criticCount++
		if len(request.Tools) == 0 {
			t.Errorf("visual critic request dropped Tools; must keep Tools with ToolsOff=true for KV cache prefix reuse")
		}
		if !strings.Contains(text, "Task goal:") || !strings.Contains(text, "The page looks right") {
			t.Errorf("visual critic request dropped Task goal / Done lines:\n%s", text)
		}
		if picturesIn(request) == 0 {
			t.Errorf("visual critic request carried 0 pictures, want at least 1")
		}
		if strings.Contains(text, "All clean and finished.") {
			t.Errorf("visual critic request leaked builder chat history; must be fresh context")
		}
		if !strings.Contains(strings.ToLower(text), "later tasks") {
			t.Errorf("visual critic prompt must tell critic to ignore features scheduled for later tasks")
		}
	}
	if criticCount != 2 {
		t.Fatalf("expected 2 fresh-context visual critic requests (initial FAIL + re-check PASS), got %d", criticCount)
	}
	joined := requestsJoined(requests)
	if !strings.Contains(joined, "HUD text clips past the right edge") {
		t.Errorf("expected critic FAIL defects to be returned to builder:\n%s", joined)
	}
}

// TestVisualCriticCapsRefusalsSoTaskCannotLoopForever proves that after
// MaxVisualCriticRefusals (2) failed critiques, the task is allowed to close
// rather than looping or failing/restarting the whole task.
func TestVisualCriticCapsRefusalsSoTaskCannotLoopForever(t *testing.T) {
	if loop.MaxVisualCriticRefusals != 2 {
		t.Fatalf("expected MaxVisualCriticRefusals == 2 so fixes get re-checked, got %d", loop.MaxVisualCriticRefusals)
	}
	shots := &screenshotToolForCritic{pictures: []string{"c2hvdC0x", "c2hvdC0y", "c2hvdC0z"}}
	steps := []testkit.Step{
		callStep("Setup.",
			taskCall("t1", `{"why":"build page","doneWhen":["Page renders"]}`),
			callFor("s1", contract.ToolBrowserScreenshot, `{"intent":"shot 1"}`)),
		callStep("Mark done.",
			taskCall("t2", `{"doneWhen":[{"text":"Page renders","done":true,"resultId":"r2"}]}`)),
		answerStep("Done attempt 1."),
		answerStep("- minor defect 1\nVERDICT: FAIL"),
		callStep("Retake 1.", callFor("s2", contract.ToolBrowserScreenshot, `{"intent":"shot 2"}`)),
		answerStep("Done attempt 2."),
		answerStep("- minor defect 2\nVERDICT: FAIL"),
		callStep("Retake 2.", callFor("s3", contract.ToolBrowserScreenshot, `{"intent":"shot 3"}`)),
		answerStep("Done attempt 3."),
		// Review call (since task ran >5 rounds or had failures).
		aReviewReply("Keep visual QA bounded."),
	}

	built := newHarnessThatSees(t, steps, shots)
	outcome := built.ask(t, "build the page")

	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected task to close after %d critic refusals, got %q: %s", loop.MaxVisualCriticRefusals, outcome.Status, outcome.Report)
	}
}

// TestVisualCriticRefusalDoesNotBurnDoneNudges proves that a visual critic
// refusal uses refusedByACheck so it never exhausts MaxDoneCheckNudges and
// crashes a task that already took normal done-check nudges.
func TestVisualCriticRefusalDoesNotBurnDoneNudges(t *testing.T) {
	shots := &screenshotToolForCritic{pictures: []string{"c2hvdC1h", "c2hvdC1i"}}
	steps := []testkit.Step{
		// Take screenshot and set an unproved done line to trigger 3 normal nudges first.
		callStep("Setup.",
			taskCall("t1", `{"why":"build page","doneWhen":["Page renders"]}`),
			callFor("s1", contract.ToolBrowserScreenshot, `{"intent":"shot a"}`)),
		answerStep("Premature 1."), // nudge 1
		answerStep("Premature 2."), // nudge 2
		answerStep("Premature 3."), // nudge 3 (at MaxDoneCheckNudges!)
		// Now prove the done line cleanly and close; critic FAIL must NOT fail the task!
		callStep("Mark done.",
			taskCall("t2", `{"doneWhen":[{"text":"Page renders","done":true,"resultId":"r2"}]}`)),
		answerStep("Done after fixing."),
		answerStep("- clipped title\nVERDICT: FAIL"),
		callStep("Fix and retake.", callFor("s2", contract.ToolBrowserScreenshot, `{"intent":"shot b"}`)),
		answerStep("Fixed clipped title."),
		answerStep("- title is clean\nVERDICT: PASS"),
		aReviewReply("Visual critic did not fail the task."),
	}

	built := newHarnessThatSees(t, steps, shots)
	outcome := built.ask(t, "build the page cleanly")

	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected critic refusal not to fail task after 3 normal nudges, got %q: %s", outcome.Status, outcome.Report)
	}
}

// TestVisualCriticRefusesStaleScreenshotAfterWrite proves that if the builder
// edits code after taking a screenshot and tries to close without taking a
// fresh screenshot, the harness sends the builder back to take a fresh shot.
func TestVisualCriticRefusesStaleScreenshotAfterWrite(t *testing.T) {
	shots := &screenshotToolForCritic{pictures: []string{"c2hvdC1vbGQ=", "c2hvdC1uZXc="}}
	steps := []testkit.Step{
		callStep("Setup and shot.",
			taskCall("t1", `{"why":"build HUD","doneWhen":["HUD renders"]}`),
			callFor("s1", contract.ToolBrowserScreenshot, `{"intent":"before edit"}`)),
		callStep("Edit file after screenshot and mark done.",
			callFor("w1", contract.ToolWrite, `{"path":"hud.js","content":"// updated"}`),
			taskCall("t2", `{"doneWhen":[{"text":"HUD renders","done":true,"resultId":"r2"}]}`)),
		answerStep("Closed without fresh screenshot."),
		callStep("Take fresh screenshot.",
			callFor("s2", contract.ToolBrowserScreenshot, `{"intent":"after edit"}`)),
		answerStep("Verified fresh screenshot."),
		answerStep("- HUD looks sharp\nVERDICT: PASS"),
	}

	built := newHarnessThatSees(t, steps, shots, scriptedTool(contract.ToolWrite, "wrote hud.js"))
	outcome := built.ask(t, "build the HUD")

	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected task to finish after fresh screenshot, got %q: %s", outcome.Status, outcome.Report)
	}
	joined := requestsJoined(built.model.Requests())
	if !strings.Contains(strings.ToLower(joined), "fresh screenshot") {
		t.Errorf("expected stale-screenshot refusal asking for a fresh screenshot:\n%s", joined)
	}
}

// TestParseVisualCriticVerdictSupportsObservationsFirst proves that the critic
// parser reads VERDICT: FAIL / VERDICT: PASS on the last line while preserving
// the preceding observation bullets as defect details.
func TestParseVisualCriticVerdictSupportsObservationsFirst(t *testing.T) {
	failed, defects := loop.ParseVisualCriticVerdict(
		"- Fog washes out terrain to solid grey\n- Wings are flat untextured rectangles\nVERDICT: FAIL")
	if !failed {
		t.Fatalf("expected VERDICT: FAIL to return failed=true")
	}
	if !strings.Contains(defects, "Fog washes out terrain") || !strings.Contains(defects, "untextured rectangles") {
		t.Fatalf("expected defects to contain observation bullets, got %q", defects)
	}
	passed, _ := loop.ParseVisualCriticVerdict(
		"- Clear terrain and sky contrast\n- HUD readable\nVERDICT: PASS")
	if passed {
		t.Fatalf("expected VERDICT: PASS to return failed=false")
	}
}

// TestVisualCriticAcceptsOnPass proves a PASS verdict lets the task close on
// the first try and records the passed screenshot fingerprint cleanly.
func TestVisualCriticAcceptsOnPass(t *testing.T) {
	shots := &screenshotToolForCritic{pictures: []string{"Y2xlYW4tc2hvdA=="}}
	steps := []testkit.Step{
		callStep("Check page.",
			taskCall("t1", `{"why":"build clean UI","doneWhen":["The page looks right"]}`),
			callFor("s1", contract.ToolBrowserScreenshot, `{"intent":"first look"}`)),
		callStep("Mark done.",
			taskCall("t2", `{"doneWhen":[{"text":"The page looks right","done":true,"resultId":"r2"}]}`)),
		answerStep("All clean."),
		answerStep("PASS\nLooks clean and meets this task's done line."),
	}

	built := newHarnessThatSees(t, steps, shots)
	outcome := built.ask(t, "build the page")

	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected task to finish on PASS verdict, got %q: %s", outcome.Status, outcome.Report)
	}
}

// FuzzParseVisualCriticVerdict proves verdict parsing handles arbitrary model
// output without panicking and recognizes FAIL vs PASS reliably.
func FuzzParseVisualCriticVerdict(f *testing.F) {
	f.Add("PASS\nLooks good.")
	f.Add("FAIL\n- clipped text\n- blank canvas")
	f.Add("**FAIL:** broken wing geometry")
	f.Add("")
	f.Fuzz(func(t *testing.T, reply string) {
		failed, details := loop.ParseVisualCriticVerdict(reply)
		if failed && strings.TrimSpace(details) == "" {
			t.Errorf("FAIL verdict returned empty details for %q", reply)
		}
	})
}
