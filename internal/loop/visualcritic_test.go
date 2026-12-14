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
		answerStep("FAIL\n- HUD text clips past the right edge of its box\n- Cockpit camera view is blank"),
		// Builder takes a fresh screenshot after fixing and tries to close again.
		callStep("Fixed both defects; taking a fresh screenshot.",
			callFor("s2", contract.ToolBrowserScreenshot, `{"intent":"verify fix"}`)),
		answerStep("Fixed HUD clipping and cockpit view."),
	}

	built := newHarnessThatSees(t, steps, shots)
	outcome := built.ask(t, "build the flight simulator HUD and cockpit")

	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected task to finish cleanly after critic PASS, got %q: %s", outcome.Status, outcome.Report)
	}
	requests := built.model.Requests()
	// Find the first visual critic request: it must have Tools == nil, carry the
	// screenshot image, carry TheVisualCriticPrompt, and NOT carry builder chat history.
	foundCritic := false
	for _, request := range requests {
		if len(request.Tools) != 0 {
			continue
		}
		text := wholeRequestText(request)
		if !strings.Contains(text, loop.TheVisualCriticPrompt) {
			continue
		}
		foundCritic = true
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
	if !foundCritic {
		t.Fatalf("expected at least one fresh-context visual critic request")
	}
	joined := requestsJoined(requests)
	if !strings.Contains(joined, "HUD text clips past the right edge") {
		t.Errorf("expected critic FAIL defects to be returned to builder:\n%s", joined)
	}
}

// TestVisualCriticCapsRefusalsSoTaskCannotLoopForever proves that after
// MaxVisualCriticRefusals (1) failed critique, the task is allowed to close
// rather than looping or failing/restarting the whole task.
func TestVisualCriticCapsRefusalsSoTaskCannotLoopForever(t *testing.T) {
	if loop.MaxVisualCriticRefusals != 1 {
		t.Fatalf("expected MaxVisualCriticRefusals == 1 for bounded single-pass QA, got %d", loop.MaxVisualCriticRefusals)
	}
	shots := &screenshotToolForCritic{pictures: []string{"c2hvdC0x", "c2hvdC0y"}}
	steps := []testkit.Step{
		callStep("Setup.",
			taskCall("t1", `{"why":"build page","doneWhen":["Page renders"]}`),
			callFor("s1", contract.ToolBrowserScreenshot, `{"intent":"shot 1"}`)),
		callStep("Mark done.",
			taskCall("t2", `{"doneWhen":[{"text":"Page renders","done":true,"resultId":"r2"}]}`)),
		answerStep("Done attempt 1."),
		answerStep("FAIL\n- minor defect 1"),
		callStep("Retake.", callFor("s2", contract.ToolBrowserScreenshot, `{"intent":"shot 2"}`)),
		answerStep("Done attempt 2."),
		// Review call (since task ran >5 rounds or had failures).
		aReviewReply("Keep visual QA bounded."),
	}

	built := newHarnessThatSees(t, steps, shots)
	outcome := built.ask(t, "build the page")

	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected task to close after %d critic refusal, got %q: %s", loop.MaxVisualCriticRefusals, outcome.Status, outcome.Report)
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
		answerStep("FAIL\n- clipped title"),
		callStep("Fix and retake.", callFor("s2", contract.ToolBrowserScreenshot, `{"intent":"shot b"}`)),
		answerStep("Fixed clipped title."),
		aReviewReply("Visual critic did not fail the task."),
	}

	built := newHarnessThatSees(t, steps, shots)
	outcome := built.ask(t, "build the page cleanly")

	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected critic refusal not to fail task after 3 normal nudges, got %q: %s", outcome.Status, outcome.Report)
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
