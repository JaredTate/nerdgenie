package loop_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

// TestBrowserProbeLoopTriggersNudgeAndStallMeter proves that repeating
// browser_read and browser_open with slightly different ask scripts cannot
// mask a stall forever: once MaxBrowserProbesWithoutAction rounds pass with no
// file edit, screenshot, browser action, or marked step, the harness injects
// TheBrowserProbeStallLine, surfaces the count in Situation, and lets
// roundsSinceProgress climb.
func TestBrowserProbeLoopTriggersNudgeAndStallMeter(t *testing.T) {
	readOutputs := []string{}
	openOutputs := []string{}
	steps := []testkit.Step{}

	totalRounds := loop.MaxBrowserProbesWithoutAction + 3
	for round := 1; round <= totalRounds; round++ {
		if round%4 == 0 {
			openOutputs = append(openOutputs, fmt.Sprintf("Flight Simulator\nhttp://127.0.0.1:8092/\nready reload %d\n", round))
			steps = append(steps, callStep("Reload.", callFor(fmt.Sprintf("o%d", round), contract.ToolBrowserOpen, fmt.Sprintf(`{"url":"http://127.0.0.1:8092/","intent":"reload %d"}`, round))))
		} else {
			readOutputs = append(readOutputs, fmt.Sprintf("Flight Simulator\nhttp://127.0.0.1:8092/\nthe page answered: \"sample-%d-unique-%s\"\n", round, strings.Repeat("a", round)))
			steps = append(steps, callStep("Probe page.", callFor(fmt.Sprintf("b%d", round), contract.ToolBrowserRead, fmt.Sprintf(`{"intent":"probe %d","ask":"window.sim.state + %d"}`, round, round))))
		}
	}
	steps = append(steps, answerStep("Stopping browser probe loop."))

	built := newHarness(t, steps,
		scriptedTool(contract.ToolBrowserOpen, openOutputs...),
		scriptedTool(contract.ToolBrowserRead, readOutputs...),
	)
	built.ask(t, "fly the plane and photograph it")

	requests := built.model.Requests()
	lastWork := wholeRequestText(requests[len(requests)-2])
	if !strings.Contains(lastWork, loop.TheBrowserProbeStallLine) {
		t.Errorf("expected TheBrowserProbeStallLine after %d browser probes without action:\n%s", loop.MaxBrowserProbesWithoutAction, lastWork)
	}
	if !strings.Contains(lastWork, "browser probes without action:") {
		t.Errorf("expected Situation to surface browser probes without action:\n%s", lastWork)
	}
	if !strings.Contains(lastWork, "rounds since progress:") {
		t.Errorf("expected browser probes past cap to stop resetting roundsSinceProgress:\n%s", lastWork)
	}
}

// TestBrowserActionResetsBrowserProbeCounter proves that normal browser
// interaction (interleaving browser_act with browser_read) resets the probe
// counter and never false-triggers TheBrowserProbeStallLine.
func TestBrowserActionResetsBrowserProbeCounter(t *testing.T) {
	readOutputs := []string{}
	steps := []testkit.Step{}
	half := loop.MaxBrowserProbesWithoutAction - 1

	for i := 1; i <= half; i++ {
		readOutputs = append(readOutputs, fmt.Sprintf("App\nhttp://127.0.0.1:8092/\nthe page answered: %d\n", i))
		steps = append(steps, callStep("Read.", callFor(fmt.Sprintf("r%d", i), contract.ToolBrowserRead, fmt.Sprintf(`{"intent":"read %d","ask":"%d"}`, i, i))))
	}
	steps = append(steps, callStep("Act.", callFor("act1", contract.ToolBrowserAct, `{"intent":"click start","steps":[{"action":"click","ref":"e1"}]}`)))
	for i := half + 1; i <= half*2; i++ {
		readOutputs = append(readOutputs, fmt.Sprintf("App\nhttp://127.0.0.1:8092/\nthe page answered: %d\n", i))
		steps = append(steps, callStep("Read.", callFor(fmt.Sprintf("r%d", i), contract.ToolBrowserRead, fmt.Sprintf(`{"intent":"read %d","ask":"%d"}`, i, i))))
	}
	steps = append(steps, answerStep("Done checking."))

	built := newHarness(t, steps,
		scriptedTool(contract.ToolBrowserRead, readOutputs...),
		scriptedTool(contract.ToolBrowserAct, "what was expected happened\nApp\nhttp://127.0.0.1:8092/\n"),
	)
	built.ask(t, "test the page")

	for _, request := range built.model.Requests() {
		if strings.Contains(wholeRequestText(request), loop.TheBrowserProbeStallLine) {
			t.Fatalf("unexpected TheBrowserProbeStallLine when browser_act reset the probe counter")
		}
	}
}

// TestSameScreenshotDoesNotResetBrowserProbeCounter proves that taking a fresh
// screenshot resets the probe counter, while repeating an unchanged screenshot
// ("the picture is the same as the last one:") does not mask a probe loop.
func TestSameScreenshotDoesNotResetBrowserProbeCounter(t *testing.T) {
	readOutputs := []string{}
	steps := []testkit.Step{}
	half := loop.MaxBrowserProbesWithoutAction - 1

	for i := 1; i <= half; i++ {
		readOutputs = append(readOutputs, fmt.Sprintf("App\nhttp://127.0.0.1:8092/\nthe page answered: %d\n", i))
		steps = append(steps, callStep("Read.", callFor(fmt.Sprintf("r%d", i), contract.ToolBrowserRead, fmt.Sprintf(`{"intent":"read %d","ask":"%d"}`, i, i))))
	}
	steps = append(steps, callStep("Same shot.", callFor("s1", contract.ToolBrowserScreenshot, `{"intent":"unchanged shot"}`)))
	for i := half + 1; i <= half+3; i++ {
		readOutputs = append(readOutputs, fmt.Sprintf("App\nhttp://127.0.0.1:8092/\nthe page answered: %d\n", i))
		steps = append(steps, callStep("Read.", callFor(fmt.Sprintf("r%d", i), contract.ToolBrowserRead, fmt.Sprintf(`{"intent":"read %d","ask":"%d"}`, i, i))))
	}
	steps = append(steps, answerStep("Stopping."))

	built := newHarness(t, steps,
		scriptedTool(contract.ToolBrowserRead, readOutputs...),
		scriptedTool(contract.ToolBrowserScreenshot, "the picture is the same as the last one: the page drew 15 frames in a quarter of a second\n"),
	)
	built.ask(t, "check page")

	requests := built.model.Requests()
	lastWork := wholeRequestText(requests[len(requests)-2])
	if !strings.Contains(lastWork, loop.TheBrowserProbeStallLine) {
		t.Errorf("expected unchanged screenshot NOT to reset probe counter:\n%s", lastWork)
	}
}

// FuzzBrowserProbeSequence exercises arbitrary mixes of browser_read,
// browser_open, browser_act, and browser_screenshot to prove the browser probe
// counter never panics on any sequence or output shape.
func FuzzBrowserProbeSequence(f *testing.F) {
	f.Add([]byte{0, 1, 0, 1, 0, 1, 0, 1, 0, 1}, "ok")
	f.Add([]byte{0, 0, 2, 0, 0, 3, 0}, "the picture is the same as the last one: unchanged")
	f.Fuzz(func(t *testing.T, operations []byte, payload string) {
		if len(operations) == 0 || len(operations) > 16 {
			return
		}
		var steps []testkit.Step
		var reads, opens, acts, shots []string
		for index, operation := range operations {
			switch operation % 4 {
			case 0:
				reads = append(reads, fmt.Sprintf("App\nhttp://127.0.0.1:8092/\nthe page answered: %q\n", payload))
				steps = append(steps, callStep("R.", callFor(fmt.Sprintf("r%d", index), contract.ToolBrowserRead, fmt.Sprintf(`{"intent":"r%d","ask":"%d"}`, index, index))))
			case 1:
				opens = append(opens, fmt.Sprintf("App\nhttp://127.0.0.1:8092/\n%s\n", payload))
				steps = append(steps, callStep("O.", callFor(fmt.Sprintf("o%d", index), contract.ToolBrowserOpen, fmt.Sprintf(`{"url":"http://127.0.0.1:8092/","intent":"o%d"}`, index))))
			case 2:
				acts = append(acts, "what was expected happened\nApp\nhttp://127.0.0.1:8092/\n")
				steps = append(steps, callStep("A.", callFor(fmt.Sprintf("a%d", index), contract.ToolBrowserAct, `{"intent":"act","steps":[{"action":"wait","duration_ms":50}]}`)))
			case 3:
				shots = append(shots, payload+"\n")
				steps = append(steps, callStep("S.", callFor(fmt.Sprintf("s%d", index), contract.ToolBrowserScreenshot, `{"intent":"shot"}`)))
			}
		}
		steps = append(steps, answerStep("Done."))
		built := newHarness(t, steps,
			scriptedTool(contract.ToolBrowserRead, reads...),
			scriptedTool(contract.ToolBrowserOpen, opens...),
			scriptedTool(contract.ToolBrowserAct, acts...),
			scriptedTool(contract.ToolBrowserScreenshot, shots...),
		)
		built.ask(t, "fuzz browser loop")
	})
}
