package loop_test

import (
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

// TestVisualCriticKeepsThreePicturesAndDirectsProbeFirst proves the visual
// critic holds up to 3 screenshots (so two cockpit frames cannot evict the
// exterior view) and directs the builder to probe with raycast/RGB measurements
// before making blind 3D edits.
func TestVisualCriticKeepsThreePicturesAndDirectsProbeFirst(t *testing.T) {
	if loop.MaxVisualCriticPictures != 3 {
		t.Fatalf("MaxVisualCriticPictures = %d, want 3", loop.MaxVisualCriticPictures)
	}
	shots := &screenshotToolForCritic{pictures: []string{"c2hvdC0x", "c2hvdC0y", "c2hvdC0z", "c2hvdC00"}}
	steps := []testkit.Step{
		callStep("Taking exterior shot.",
			taskCall("t1", `{"why":"build 3D aircraft","doneWhen":["Aircraft and cockpit render cleanly"]}`),
			callFor("s1", contract.ToolBrowserScreenshot, `{"intent":"exterior","name":"exterior.png"}`)),
		callStep("Taking cockpit shot 1.",
			callFor("s2", contract.ToolBrowserScreenshot, `{"intent":"cockpit1","name":"cockpit1.png"}`)),
		callStep("Taking cockpit shot 2 and marking done.",
			callFor("s3", contract.ToolBrowserScreenshot, `{"intent":"cockpit2","name":"cockpit2.png"}`),
			taskCall("t2", `{"doneWhen":[{"text":"Aircraft and cockpit render cleanly","done":true,"resultId":"r2"}]}`)),
		answerStep("Done."),
		answerStep("- Untapered box wings and flat terrain\nVERDICT: FAIL"),
		callStep("Taking fresh shot.",
			callFor("s4", contract.ToolBrowserScreenshot, `{"intent":"verify","name":"verify.png"}`)),
		answerStep("Fixed."),
		answerStep("- All views crisp\nVERDICT: PASS"),
	}
	built := newHarnessThatSees(t, steps, shots)
	outcome := built.ask(t, "build 3D aircraft")
	if outcome.Status != contract.StatusDone {
		t.Fatalf("outcome = %q, want done", outcome.Status)
	}
	requests := built.model.Requests()
	sawThreePics := false
	for _, req := range requests {
		if req.ToolsOff && strings.Contains(wholeRequestText(req), loop.TheVisualCriticPrompt) {
			if picturesIn(req) == 3 {
				sawThreePics = true
			}
		}
	}
	if !sawThreePics {
		t.Errorf("expected first visual critic request to receive all 3 screenshots")
	}
	if !strings.Contains(strings.ToLower(requestsJoined(requests)), "browser_read") {
		t.Errorf("expected visual critic refusal to direct builder to probe with browser_read before editing")
	}
}

// TestLoopCarriesAssistantReasoningToNextTurn proves that assistant reasoning
// returned by the model is preserved on the assistant message in history so
// local servers can round-trip interleaved reasoning across tool turns.
func TestLoopCarriesAssistantReasoningToNextTurn(t *testing.T) {
	steps := []testkit.Step{
		{
			Text:      "Checking state.",
			Thinking:  "Need to verify runway altitude before editing physics.",
			ToolCalls: []contract.ToolCall{taskCall("t1", `{"why":"check","doneWhen":["checked"]}`)},
		},
		answerStep("All checked."),
	}
	built := newHarness(t, steps)
	_ = built.ask(t, "check runway")
	reqs := built.model.Requests()
	if len(reqs) < 2 {
		t.Fatalf("expected at least 2 model calls, got %d", len(reqs))
	}
	found := false
	for _, msg := range reqs[1].Messages {
		if msg.Role == contract.RoleAssistant && msg.Reasoning == "Need to verify runway altitude before editing physics." {
			found = true
		}
	}
	if !found {
		t.Errorf("second request dropped assistant Reasoning from history: %+v", reqs[1].Messages)
	}
}

// TestToolsOffPreservesSessionThinkForLocalCacheReuse proves that when the
// session is at ThinkXHigh, tools-off calls keep Request.Think = ThinkXHigh and
// set Request.ThinkCap = ThinkLow so local llama-server keeps token #5 constant
// while capping the thinking token budget.
func TestToolsOffPreservesSessionThinkForLocalCacheReuse(t *testing.T) {
	shots := &screenshotToolForCritic{pictures: []string{"c2hvdC0x"}}
	steps := []testkit.Step{
		callStep("Snap.",
			taskCall("t1", `{"why":"check scene","doneWhen":["scene renders"]}`),
			callFor("s1", contract.ToolBrowserScreenshot, `{"intent":"view"}`)),
		callStep("Mark.",
			taskCall("t2", `{"doneWhen":[{"text":"scene renders","done":true,"resultId":"r2"}]}`)),
		answerStep("Done."),
		answerStep("- Looks crisp\nVERDICT: PASS"),
	}
	built := newHarnessThatSees(t, steps, shots)
	built.loop.UseThink(built.model.Name(), contract.ThinkXHigh)
	outcome := built.ask(t, "check scene")
	if outcome.Status != contract.StatusDone {
		t.Fatalf("outcome = %q, want done", outcome.Status)
	}
	sawCritic := false
	for _, req := range built.model.Requests() {
		if req.ToolsOff && strings.Contains(wholeRequestText(req), loop.TheVisualCriticPrompt) {
			sawCritic = true
			if req.Think != contract.ThinkXHigh {
				t.Errorf("critic req.Think = %q, want %q (must preserve session level for token #5 KV reuse)", req.Think, contract.ThinkXHigh)
			}
			if req.ThinkCap != contract.ThinkLow {
				t.Errorf("critic req.ThinkCap = %q, want %q", req.ThinkCap, contract.ThinkLow)
			}
		}
	}
	if !sawCritic {
		t.Fatalf("did not observe a visual critic request")
	}
}
