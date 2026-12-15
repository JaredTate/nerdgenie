package testkit

import (
	"context"
	"fmt"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// Act runs a batch of steps and stops at the first one that fails.
func (worker *FakeBrowserWorker) Act(ctx context.Context, steps []contract.ActStep) ([]contract.Diff, error) {
	diffs := []contract.Diff{}
	for _, step := range steps {
		diff, err := worker.oneStep(ctx, step)
		if err != nil {
			return diffs, err
		}
		diffs = append(diffs, diff)
		if !diff.ExpectationMet {
			return diffs, nil
		}
	}
	return diffs, nil
}

// oneStep runs one step of a batch.
func (worker *FakeBrowserWorker) oneStep(ctx context.Context, step contract.ActStep) (contract.Diff, error) {
	switch step.Method {
	case "click":
		if step.Across != nil && step.Down != nil {
			return worker.ClickAt(ctx, *step.Across, *step.Down, step.Expectation)
		}
		return worker.Click(ctx, step.Ref, step.Expectation)
	case "type":
		return worker.Type(ctx, step.Ref, step.Text, step.Expectation)
	case "scroll":
		return worker.Scroll(ctx, step.Direction, step.Amount, step.Expectation)
	case "press", "hold", "wait", "hover", "select", "drag", "wheel", "reload":
		diff, err := worker.Press(ctx, step.Key, step.Expectation)
		if err == nil && step.Expectation == "" && diff.Wall == nil {
			diff.ExpectationMet = true
			diff.Seen = ""
		}
		return diff, err
	default:
		return contract.Diff{}, fmt.Errorf("the batch asked for the method %q, so use click, type, press, scroll, hold, wait, hover, select, drag, wheel, or reload", step.Method)
	}
}
