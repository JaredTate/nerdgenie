package loop_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/record"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

func TestNoRecordTaskReplyStaysVisibleInRecentWorkOnFollowUp(t *testing.T) {
	built := newHarness(t, []testkit.Step{
		answerStep("Pick option two because it uses half the memory."),
		answerStep("Because option two avoids loading the extra table."),
	})

	built.ask(t, "Should I pick option one or option two?")
	built.ask(t, "Why did you suggest option two?")

	requests := built.model.Requests()
	if len(requests) < 2 {
		t.Fatalf("expected two model requests, got %d", len(requests))
	}
	second := testkit.WholeRequestText(requests[1])
	for _, want := range []string{
		"Recent work",
		"Should I pick option one or option two?",
		"Pick option two because it uses half the memory.",
	} {
		if !strings.Contains(second, want) {
			t.Errorf("follow-up request after a no-record reply is missing %q:\n%s", want, second)
		}
	}
}

// seedCompletedButtonTask writes one finished task with a file change and final
// reply into the fake log so follow-up handoff tests can read it back.
func seedCompletedButtonTask(t *testing.T, built *harness) {
	t.Helper()
	held := contract.Record{
		Header: contract.Header{
			Kind: contract.RecordTask, ID: "1", Status: contract.StatusDone,
			Origin: "terminal", NoRoundBudget: true, NoTimeBudget: true,
		},
		Goal: contract.Goal{Ask: "Build the checkout submit button."},
		Work: contract.Work{
			Situation: []string{"files changed in this task: Button.tsx", "tests: 4 passing"},
			Results:   []contract.ResultLine{{ID: "r1", Summary: "wrote Button.tsx"}},
		},
		Lessons: contract.Lessons{
			Decisions: []contract.Decision{{
				ID:     "D1",
				Text:   "Use CSS variable --btn-bg for theme support",
				Reason: "dark and light themes share one token",
			}},
		},
	}
	appendJSONEvent(t, built, "1", contract.EventCheckpoint, record.Checkpoint{Number: 1, Text: string(record.Print(held))})
	appendJSONEvent(t, built, "1", contract.EventFileChange, struct {
		Path string `json:"path"`
	}{Path: "web/src/components/Button.tsx"})
	appendJSONEvent(t, built, "1", contract.EventReply, struct {
		Text string `json:"text"`
	}{Text: "Created the blue submit button and verified all four tests pass."})
}

func appendJSONEvent(t *testing.T, built *harness, taskID string, kind contract.EventKind, payload any) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshaling %s event failed: %v", kind, err)
	}
	if _, err := built.store.Append(t.Context(), contract.Event{TaskID: taskID, Kind: kind, Body: body}); err != nil {
		t.Fatalf("appending %s event failed: %v", kind, err)
	}
}

func TestRecordedTaskHandoffCarriesFullPathsDecisionsAndLastReply(t *testing.T) {
	built := newHarness(t, []testkit.Step{answerStep("Changing the button color now.")})
	seedCompletedButtonTask(t, built)

	built.ask(t, "Now change the button color to green.")
	whole := firstRequestText(t, built)
	for _, want := range []string{
		"web/src/components/Button.tsx",
		"Use CSS variable --btn-bg for theme support",
		"Created the blue submit button",
	} {
		if !strings.Contains(whole, want) {
			t.Errorf("follow-up handoff is missing %q:\n%s", want, whole)
		}
	}
}
