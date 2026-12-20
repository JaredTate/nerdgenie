package context

import (
	"slices"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// TestAProvenDoneLineChangesNothingAboveTheCacheLine is the cost the live game
// build paid three times over on its earlier run: the done list rode in the
// system prompt with the goal and the rules, so writing it, and then pointing
// each line at its proof, rewrote the front of the prompt and cost the whole
// conversation under it, a hundred and thirty-five seconds on the local model
// at sixty thousand tokens. The ask, the why and the rules are written once
// and hold still; the done list is written and marked as the work goes, so it
// rides in the tail with the plan, where a change costs only the tail.
func TestAProvenDoneLineChangesNothingAboveTheCacheLine(t *testing.T) {
	run := newFixtureRun(t)
	run.playTo(t, 20)
	builder := newGoldenBuilder(t)
	before := run.input(200000)
	if len(before.Record.Goal.DoneWhen) == 0 {
		t.Fatal("the fixture's record has no done list at round twenty, and the test needs one to mark")
	}
	after := before
	after.Record.Goal.DoneWhen = slices.Clone(before.Record.Goal.DoneWhen)
	last := before.Record.Work.Results[len(before.Record.Work.Results)-1]
	for at := range after.Record.Goal.DoneWhen {
		after.Record.Goal.DoneWhen[at].Done, after.Record.Goal.DoneWhen[at].ResultID = true, last.ID
	}

	earlier, err := builder.Build(t.Context(), before)
	if err != nil {
		t.Fatalf("cannot build the prompt before the proof: %v", err)
	}
	later, err := builder.Build(t.Context(), after)
	if err != nil {
		t.Fatalf("cannot build the prompt after the proof: %v", err)
	}

	if aboveTheCacheLine(earlier) != aboveTheCacheLine(later) {
		t.Error("marking every done line done changed the bytes above the cache line, and the done list has to ride in the tail")
	}
	goal := theMessageHeaded(later, recordFirstHalfHeading)
	if !strings.Contains(goal, "Ask: ") || strings.Contains(goal, "Done when:") {
		t.Error("the record's goal, the first message below the tools, must still carry the ask and must no longer carry the done list")
	}
	if goal != theMessageHeaded(earlier, recordFirstHalfHeading) {
		t.Error("marking every done line done changed the record's goal, which has to hold still through a task")
	}
	body := theMessageHeaded(later, recordSecondHalfHeading)
	if !strings.Contains(body, "Done when:") || !strings.Contains(body, "-> "+last.ID) {
		t.Errorf("the record's body in the tail reads:\n%s\nwant the done list with its proof at the top of it", body)
	}
}

// TestWritingWhyAndStopWhenDoesNotMovePerTaskFront proves that writing the
// task's why or stop list mid-task (which the model does on early rounds via
// the task tool) rides in the tail body rather than rewriting perTaskFront
// above the conversation and busting the KV cache.
func TestWritingWhyAndStopWhenDoesNotMovePerTaskFront(t *testing.T) {
	builder := newTestBuilder(t, Options{})
	before := sampleInput()
	before.ContextLength = 200000
	before.Record.Goal.Why = ""
	before.Record.Rules.StopWhen = nil
	before.Messages = roundsOfConversation(8, 800)

	earlier, err := builder.Build(t.Context(), before)
	if err != nil {
		t.Fatalf("cannot build the prompt before why/stop_when: %v", err)
	}

	after := before
	after.Record.Goal.Why = "mark the anniversary publicly today"
	after.Record.Rules.StopWhen = []string{"the account shows a login page or a captcha"}
	after.Messages = append(slices.Clone(before.Messages), contract.Message{Role: contract.RoleAssistant, Text: "Recorded the why and stop list."})

	later, err := builder.Build(t.Context(), after)
	if err != nil {
		t.Fatalf("cannot build the prompt after why/stop_when: %v", err)
	}

	if got, want := theMessageHeaded(later, recordFirstHalfHeading), theMessageHeaded(earlier, recordFirstHalfHeading); got != want {
		t.Errorf("writing why/stop_when changed the stable goal block above the conversation:\n--- before ---\n%s\n--- after ---\n%s", want, got)
	}
	if exceptTheTail := renderPrompt(withoutTheTail(earlier)); !strings.HasPrefix(renderPrompt(later), exceptTheTail) {
		t.Errorf("writing why/stop_when broke prefix reuse above the tail")
	}
	body := theMessageHeaded(later, recordSecondHalfHeading)
	for _, wanted := range []string{"Why: mark the anniversary publicly today", "Stop and tell the user if:", "the account shows a login page or a captcha"} {
		if !strings.Contains(body, wanted) {
			t.Errorf("the tail body is missing %q:\n%s", wanted, body)
		}
	}
}

// theMessageHeaded returns the text of the section headed by heading, whether
// it stands in its own message or is coalesced inside the single mutable tail
// message, or empty when no such section exists.
func theMessageHeaded(request contract.Request, heading string) string {
	for _, message := range request.Messages {
		at := strings.Index(message.Text, heading)
		if at < 0 {
			continue
		}
		if at > 0 && message.Text[at-1] != '\n' {
			continue
		}
		rest := message.Text[at:]
		if next := strings.Index(rest[len(heading):], "\n\n**"); next >= 0 {
			return rest[:len(heading)+next]
		}
		return rest
	}
	return ""
}
