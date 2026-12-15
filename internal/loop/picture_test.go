package loop_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

// aTinyPicture is a one-pixel PNG, as base64.
const aTinyPicture = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

// picturingTool is a tool that hands back a picture with its words.
type picturingTool struct{ name string }

func (tool *picturingTool) Spec() contract.ToolSpec {
	return contract.ToolSpec{Name: tool.name, Description: "Takes a picture.", Fields: []contract.ToolField{{Name: "intent", Type: "string", Required: true}}}
}

func (tool *picturingTool) Run(_ context.Context, input json.RawMessage) (contract.ToolOutput, error) {
	return contract.ToolOutput{Text: "the page as a picture, 1024 by 768: " + string(input), Picture: aTinyPicture}, nil
}

// aLookingScript takes the picture this many times and then answers.
func aLookingScript(times int) []testkit.Step {
	steps := []testkit.Step{}
	for at := 1; at <= times; at++ {
		steps = append(steps, callStep("I will look at the page.", callFor(fmt.Sprintf("p%d", at), "snap", fmt.Sprintf(`{"intent":"look %d"}`, at))))
	}
	return append(steps, answerStep("The page looks right. What changed: nothing. What I checked: the page. What is left: nothing."))
}

// TestAPictureRidesWithItsResultWhenTheModelCanSee is the eyes turned on: a
// tool that hands back a picture has it sent to a model that can see.
func TestAPictureRidesWithItsResultWhenTheModelCanSee(t *testing.T) {
	built := newHarnessThatSees(t, aLookingScript(1), &picturingTool{name: "snap"})

	built.ask(t, "look at the page")

	requests := built.model.Requests()
	last := requests[len(requests)-1]
	if picturesIn(last) != 1 {
		t.Errorf("the model was sent %d pictures, want the one the tool took", picturesIn(last))
	}
	if strings.Contains(wholeRequestText(last), loop.ThePictureIsNotShown) {
		t.Error("the model that can see was told the picture is not shown to it")
	}
}

// TestAPictureIsSaidToBeUnseenWhenTheModelCannot keeps the old truth for a
// model with no eyes: the picture is dropped and the result says so, which is
// what the fifth game build's play-test needed to stop asking for screenshots.
func TestAPictureIsSaidToBeUnseenWhenTheModelCannot(t *testing.T) {
	built := newHarness(t, aLookingScript(1), &picturingTool{name: "snap"})

	built.ask(t, "look at the page")

	requests := built.model.Requests()
	last := requests[len(requests)-1]
	if picturesIn(last) != 0 {
		t.Errorf("the model that cannot see was sent %d pictures", picturesIn(last))
	}
	if !strings.Contains(wholeRequestText(last), loop.ThePictureIsNotShown) {
		t.Error("the model that cannot see was not told the picture is not shown to it")
	}
}

// TestOnlyTheNewestPicturesStayInTheWindow bounds what pictures cost: a
// screenshot is about eight hundred tokens, so only the newest few ride, and
// an older result says its picture is no longer shown and how to see it again.
func TestOnlyTheNewestPicturesStayInTheWindow(t *testing.T) {
	built := newHarnessThatSees(t, aLookingScript(loop.MaxPicturesShown+2), &picturingTool{name: "snap"})

	built.ask(t, "look at the page")

	requests := built.model.Requests()
	last := requests[len(requests)-1]
	if picturesIn(last) != loop.MaxPicturesShown {
		t.Errorf("the model was sent %d pictures on the last call, want the newest %d only", picturesIn(last), loop.MaxPicturesShown)
	}
	if !strings.Contains(wholeRequestText(last), loop.ThePictureIsNoLongerShown) {
		t.Error("the older results do not say their picture is no longer shown")
	}
}

// picturesIn counts the tool results in a request that still carry a picture.
func picturesIn(request contract.Request) int {
	count := 0
	for _, message := range request.Messages {
		for _, result := range message.ToolResults {
			if result.Picture != "" {
				count++
			}
		}
	}
	return count
}

// scriptedShotTool returns a sequence of ToolOutputs for browser_screenshot.
type scriptedShotTool struct {
	outputs []contract.ToolOutput
	calls   int
}

func (tool *scriptedShotTool) Spec() contract.ToolSpec {
	return contract.ToolSpec{
		Name:        contract.ToolBrowserScreenshot,
		Description: "Takes a picture.",
		Fields:      []contract.ToolField{{Name: "intent", Type: "string", Required: true}},
	}
}

func (tool *scriptedShotTool) Run(_ context.Context, _ json.RawMessage) (contract.ToolOutput, error) {
	out := tool.outputs[min(tool.calls, len(tool.outputs)-1)]
	tool.calls++
	return out, nil
}

// TestDuplicateScreenshotReattachesImageWhenPriorTurnHadNoPicture proves that
// when browsershot deduplicates an unchanged page after non-picture turns
// (such as coding edits or a visual critic refusal), the loop re-attaches the
// saved PNG so the model is not blinded, while still skipping re-attachment on
// immediate back-to-back duplicate shots.
func TestDuplicateScreenshotReattachesImageWhenPriorTurnHadNoPicture(t *testing.T) {
	pngBytes, err := base64.StdEncoding.DecodeString(aTinyPicture)
	if err != nil {
		t.Fatalf("cannot decode tiny PNG: %v", err)
	}
	shotPath := filepath.Join(t.TempDir(), "screenshot-1.png")
	if err := os.WriteFile(shotPath, pngBytes, 0o644); err != nil {
		t.Fatalf("cannot write temp screenshot: %v", err)
	}
	dupText := fmt.Sprintf("the picture is the same as the last one: the page drew 3 frames in a quarter of a second, so it is alive and nothing on it moved; act on the page or change what it shows to see something new (the picture is saved at %s)\n", shotPath)
	shot := &scriptedShotTool{
		outputs: []contract.ToolOutput{
			{Text: "the picture is saved at " + shotPath + "\nthe page drew 3 frames in a quarter of a second\n", Picture: aTinyPicture},
			{Text: dupText, Picture: ""},
			{Text: dupText, Picture: ""},
		},
	}
	readTool := scriptedTool("read", "main.js source")
	built := newHarnessThatSees(t, []testkit.Step{
		callStep("First shot.", callFor("c1", contract.ToolBrowserScreenshot, `{"intent":"first"}`)),
		callStep("Immediate duplicate shot.", callFor("c2", contract.ToolBrowserScreenshot, `{"intent":"immediate dup"}`)),
		callStep("Non-picture turn.", callFor("c3", "read", `{"path":"main.js"}`)),
		callStep("Re-inspect after non-picture turn.", callFor("c4", contract.ToolBrowserScreenshot, `{"intent":"re-inspect"}`)),
		answerStep("Saw the re-attached picture clearly."),
	}, shot, readTool)

	built.ask(t, "inspect the page")

	requests := built.model.Requests()
	if len(requests) < 5 {
		t.Fatalf("expected 5 model calls, got %d", len(requests))
	}
	// After Call 1 (fresh shot): model sees 1 picture.
	if got := picturesIn(requests[1]); got != 1 {
		t.Errorf("after fresh shot expected 1 picture, got %d", got)
	}
	// After Call 2 (immediate back-to-back duplicate): no re-attach needed.
	if got := picturesIn(requests[2]); got != 0 {
		t.Errorf("after immediate back-to-back duplicate expected 0 pictures, got %d", got)
	}
	// After Call 3 (non-picture read): 0 pictures (keeps KV cache warm).
	if got := picturesIn(requests[3]); got != 0 {
		t.Errorf("after non-picture turn expected 0 pictures, got %d", got)
	}
	// After Call 4 (duplicate shot AFTER a non-picture turn): saved PNG MUST
	// be re-attached so the model can see the page it asked to inspect!
	if got := picturesIn(requests[4]); got != 1 {
		t.Errorf("after duplicate shot following a non-picture turn expected 1 re-attached picture, got %d", got)
	}
}
