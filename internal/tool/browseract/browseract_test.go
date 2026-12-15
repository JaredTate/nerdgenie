package browseract_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/testkit"
	"github.com/JaredTate/nerdgenie/internal/tool/browseract"
)

// newTool builds the act tool over the fake browser worker, on the simple
// fixture page.
func newTool(t *testing.T) (*browseract.Tool, *testkit.FakeBrowserWorker) {
	t.Helper()
	worker := testkit.NewFakeBrowserWorker()
	if _, err := worker.Open(context.Background(), testkit.FixtureSimplePage); err != nil {
		t.Fatalf("cannot open the fixture page: %v", err)
	}
	return browseract.New(browseract.Settings{Browser: worker}), worker
}

// run calls the tool with the fields written as JSON.
func run(t *testing.T, tool *browseract.Tool, fields map[string]any) (contract.ToolOutput, error) {
	t.Helper()
	written, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("cannot write the tool's input as JSON: %v", err)
	}
	return tool.Run(context.Background(), written)
}

func TestTheDescriptionFitsInTheCapAndTakesTheFixedFieldNames(t *testing.T) {
	tool, _ := newTool(t)
	spec := tool.Spec()

	if spec.Name != contract.ToolBrowserAct {
		t.Errorf("the tool calls itself %q, want %q", spec.Name, contract.ToolBrowserAct)
	}
	if words := contract.DescriptionWordCount(spec.Description); words > contract.MaxToolDescriptionWords {
		t.Errorf("the description is %d words, and the cap is %d", words, contract.MaxToolDescriptionWords)
	}
	// Run 26 played nine games one click per call, 67 clicks at half a
	// minute each, and used this tool twice: the description says a
	// sequence of moves is one call.
	if !strings.Contains(spec.Description, "sequence of moves") {
		t.Errorf("the description does not say a sequence of moves is one call: %q", spec.Description)
	}
	names := []string{}
	for _, field := range spec.Fields {
		names = append(names, field.Name)
	}
	if strings.Join(names, ",") != "intent,steps" {
		t.Errorf("the tool takes the fields %v, and the permission function reduces a batch by intent", names)
	}
}

func TestABatchOfStepsRunsAndEachChangeComesBack(t *testing.T) {
	tool, worker := newTool(t)

	output, err := run(t, tool, map[string]any{
		"intent": "fill in the form and follow the link",
		"steps": []any{
			map[string]any{"method": "type", "element": testkit.FixtureUsernameRef, "text": "Jared", "expectation": "the box holds the name"},
			map[string]any{"method": "click", "element": testkit.FixtureChangeLinkRef, "expectation": "the page says it changed"},
		},
	})
	if err != nil {
		t.Fatalf("running a batch of steps failed: %v", err)
	}
	if typed := worker.TypedInto(testkit.FixtureUsernameRef); len(typed) != 1 {
		t.Errorf("the batch typed %v into the box", typed)
	}
	testkit.Golden(t, "a_batch.txt", []byte(output.Text))
}

func TestABatchStopsAtTheFirstStepThatDoesNotDoWhatWasExpected(t *testing.T) {
	tool, worker := newTool(t)
	worker.NextActionChangesNothing()

	output, err := run(t, tool, map[string]any{
		"intent": "follow the link twice",
		"steps": []any{
			map[string]any{"method": "click", "element": testkit.FixtureChangeLinkRef, "expectation": "a receipt appears"},
			map[string]any{"method": "click", "element": testkit.FixtureChangeLinkRef, "expectation": "a second receipt appears"},
		},
	})
	if err != nil {
		t.Fatalf("running a batch of steps failed: %v", err)
	}
	if strings.Contains(output.Text, "step 2 of 2") || !strings.Contains(output.Text, "step 2 did not run") {
		t.Errorf("the batch ran past the step that failed, or did not say the second step was left: %q", output.Text)
	}
}

func TestBadInputIsRefusedWithALineTheModelCanActOn(t *testing.T) {
	tool, _ := newTool(t)

	if _, err := tool.Run(context.Background(), json.RawMessage("not json")); err == nil {
		t.Errorf("input that is not JSON was treated as a call")
	}
	tooMany := []any{}
	for range browseract.MaxSteps + 1 {
		tooMany = append(tooMany, map[string]any{"method": "click", "element": "e1", "expectation": "something"})
	}
	for _, broken := range []map[string]any{
		{"steps": []any{map[string]any{"method": "click", "element": "e1", "expectation": "x"}}},
		{"intent": "do things"},
		{"intent": "do things", "steps": []any{}},
		{"intent": "do things", "steps": tooMany},
		{"intent": "do things", "steps": []any{map[string]any{"method": "dance", "element": "e1", "expectation": "x"}}},
		{"intent": "do things", "steps": []any{map[string]any{"method": "click", "expectation": "x"}}},
		{"intent": "do things", "steps": []any{map[string]any{"method": "click", "element": "e1"}}},
		{"intent": "do things", "steps": []any{map[string]any{"method": "press", "expectation": "x"}}},
	} {
		if _, err := run(t, tool, broken); err == nil {
			t.Errorf("the call %v was treated as something the tool could do", broken)
		}
	}
}

func TestAToolWithNoBrowserWiredInSaysSo(t *testing.T) {
	tool := browseract.New(browseract.Settings{})

	_, err := run(t, tool, map[string]any{
		"intent": "do things",
		"steps":  []any{map[string]any{"method": "click", "element": "e1", "expectation": "x"}},
	})
	if err == nil {
		t.Fatalf("a batch ran with no browser behind the tool")
	}
	if !strings.Contains(err.Error(), "browser") {
		t.Errorf("the refusal reads %q and does not say what is missing", err)
	}
}

// TestAScrollStepRidesInABatch covers the one method the worker and the fake
// already run that the model could not ask for: a scroll, with its direction
// and how far, runs inside a batch; a direction the browser does not know, or
// an amount past the cap, is refused with the rule named.
func TestAScrollStepRidesInABatch(t *testing.T) {
	tool, _ := newTool(t)

	output, err := run(t, tool, map[string]any{
		"intent": "read further down the page",
		"steps": []any{
			map[string]any{"method": "scroll", "direction": "down", "amount": 3, "expectation": "more of the page shows"},
			map[string]any{"method": "scroll", "direction": "up", "expectation": "the top of the page shows"},
		},
	})
	if err != nil {
		t.Fatalf("a batch with a scroll in it failed: %v", err)
	}
	if strings.Count(output.Text, "what was expected happened") != 2 {
		t.Errorf("the two scrolls did not both run and settle: %q", output.Text)
	}

	for _, broken := range []map[string]any{
		{"method": "scroll", "direction": "sideways", "expectation": "the page moves"},
		{"method": "scroll", "direction": "down", "amount": browseract.MaxScrollAmount + 1, "expectation": "the page moves"},
	} {
		_, err := run(t, tool, map[string]any{"intent": "read further", "steps": []any{broken}})
		if err == nil || !strings.Contains(err.Error(), "scroll") {
			t.Errorf("the scroll step %v was not refused with the rule named: %v", broken, err)
		}
	}
}

// TestAPressStepTakesItsKeyUnderTextToo is the fifth game build's play-test:
// the model wrote a press step as {"method":"press","on":"body","text":
// "ArrowLeft"} three times running and read "step 1 names no key to press"
// each time, because the key was looked for under key alone. A key written as
// text, or as press, is the key.
func TestAPressStepTakesItsKeyUnderTextToo(t *testing.T) {
	tool, _ := newTool(t)

	for _, step := range []map[string]any{
		{"method": "press", "on": "body", "text": "ArrowLeft", "expectation": "the piece moves left"},
		{"method": "press", "press": "ArrowRight", "expectation": "the piece moves right"},
	} {
		if _, err := run(t, tool, map[string]any{"intent": "move the piece", "steps": []any{step}}); err != nil {
			t.Errorf("the press step %v was refused: %v", step, err)
		}
	}
}

// TestABatchThatStopsSaysHowManyStepsWereAskedAndWhichDidNotRun: run 29's
// model sent five clicks as one batch, the first was judged not what was
// expected, and the result read "step 1 of 1", as if one step had been
// asked. The count is the steps asked for, and the steps that did not run
// are named, so the model knows what is still to do.
func TestABatchThatStopsSaysHowManyStepsWereAskedAndWhichDidNotRun(t *testing.T) {
	tool, worker := newTool(t)
	worker.NextActionChangesNothing()
	steps := []map[string]any{}
	for _, ref := range []string{testkit.FixtureChangeLinkRef, testkit.FixtureUsernameRef, testkit.FixturePasswordRef, testkit.FixtureChangeLinkRef, testkit.FixtureUsernameRef} {
		steps = append(steps, map[string]any{"method": "click", "element": ref, "expectation": "a receipt appears"})
	}

	output, err := run(t, tool, map[string]any{"intent": "play the game through", "steps": steps})

	if err != nil {
		t.Fatalf("the batch failed: %v", err)
	}
	if !strings.Contains(output.Text, "step 1 of 5\n") {
		t.Errorf("the result does not count the steps asked for:\n%s", output.Text)
	}
	if !strings.Contains(output.Text, "steps 2 to 5 did not run") {
		t.Errorf("the result does not say which steps did not run:\n%s", output.Text)
	}
}

// TestHoldAndWaitStepsRunWithOptionalExpectationAndBounds proves real-time
// key holds and timed waits ride in a batch with optional expectations, accept
// duration_ms/ms aliases, infer hold/wait when method is omitted, and refuse
// missing keys or out-of-bounds durations.
func TestHoldAndWaitStepsRunWithOptionalExpectationAndBounds(t *testing.T) {
	tool, _ := newTool(t)

	output, err := run(t, tool, map[string]any{
		"intent": "accelerate and climb on canvas",
		"steps": []any{
			map[string]any{"method": "hold", "key": "Shift", "duration_ms": 1200},
			map[string]any{"method": "wait", "ms": 500},
			map[string]any{"key": "ArrowDown", "duration_ms": 800},
			map[string]any{"duration_ms": 300},
			map[string]any{"method": "press", "key": "2"},
		},
	})
	if err != nil {
		t.Fatalf("hold/wait/press batch failed: %v", err)
	}
	if strings.Count(output.Text, "what was expected happened") != 5 {
		t.Errorf("expected all 5 hold/wait/press steps to pass:\n%s", output.Text)
	}

	for _, broken := range []map[string]any{
		{"method": "hold", "duration_ms": 300},
		{"method": "hold", "key": "w", "duration_ms": browseract.MinHoldMS - 1},
		{"method": "hold", "key": "w", "duration_ms": browseract.MaxHoldMS + 1},
		{"method": "wait", "duration_ms": browseract.MaxHoldMS + 1},
	} {
		if _, err := run(t, tool, map[string]any{"intent": "bad hold or wait", "steps": []any{broken}}); err == nil {
			t.Errorf("broken step %v was not refused", broken)
		}
	}
}

// TestHumanActionsHoverSelectDragAndWheel proves hover, select, drag, and wheel
// ride cleanly in a batch with optional expectations and reject missing fields.
func TestHumanActionsHoverSelectDragAndWheel(t *testing.T) {
	tool, _ := newTool(t)

	output, err := run(t, tool, map[string]any{
		"intent": "operate dropdowns, hover menus, orbit drag, and zoom wheel",
		"steps": []any{
			map[string]any{"method": "hover", "element": "e2"},
			map[string]any{"method": "hover", "x": 100, "y": 200},
			map[string]any{"method": "select", "element": "e5", "value": "blue"},
			map[string]any{"method": "drag", "x": 100, "y": 100, "to_x": 260, "to_y": 180},
			map[string]any{"method": "wheel", "x": 200, "y": 200, "delta_y": -120},
		},
	})
	if err != nil {
		t.Fatalf("human action batch failed: %v", err)
	}
	if strings.Count(output.Text, "what was expected happened") != 5 {
		t.Errorf("expected all 5 human action steps to pass:\n%s", output.Text)
	}

	for _, broken := range []map[string]any{
		{"method": "hover"},
		{"method": "select", "element": "e5"},
		{"method": "select", "value": "blue"},
		{"method": "drag", "x": 10, "y": 20},
		{"method": "wheel", "x": 10, "y": 20},
	} {
		if _, err := run(t, tool, map[string]any{"intent": "bad human step", "steps": []any{broken}}); err == nil {
			t.Errorf("broken human step %v was not refused", broken)
		}
	}
}

func TestReloadStepRunsWithoutKeyOrTarget(t *testing.T) {
	tool, _ := newTool(t)

	output, err := run(t, tool, map[string]any{
		"intent": "reload the page after code changes",
		"steps": []any{
			map[string]any{"method": "reload"},
		},
	})
	if err != nil {
		t.Fatalf("reload step failed: %v", err)
	}
	if !strings.Contains(output.Text, "step 1 of 1") {
		t.Errorf("expected reload step output, got %q", output.Text)
	}
}
