package loop_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/record"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

// TestAFollowUpAfterATrivialTaskStillSeesTheFlightSimFolderAndPort replays the
// amnesia bug from 20 December 2026: a real build in one folder, followed by a
// short no-edit task ("open the flight sim"), followed by a fix ask ("fix the
// cessna"). On the fix ask's very first model call, recent work must still name
// the real build's folder and live port instead of letting the trivial reply
// evict them.
func TestAFollowUpAfterATrivialTaskStillSeesTheFlightSimFolderAndPort(t *testing.T) {
	built := newHarness(t, []testkit.Step{answerStep("Fixing the Cessna in that folder.")})

	projectFolder := filepath.Join(t.TempDir(), "Flight Simulator")
	aircraftFile := filepath.Join(projectFolder, "src", "aircraft.js")

	// Task 1: a substantive build that edited files in Flight Simulator and
	// answered with its local address (without repeating paths in Situation).
	seedTaskWithSituation(t, built.store, 1, contract.StatusDone,
		"Build Flight Simulator V2 with Cessna 172.",
		"built Cessna 172 flight sim",
		nil)
	fileChangeBody, err := json.Marshal(contract.FileChangeBody{Path: aircraftFile})
	if err != nil {
		t.Fatalf("cannot marshal file change: %v", err)
	}
	if _, err := built.store.Append(t.Context(), contract.Event{
		TaskID: "1",
		Kind:   contract.EventFileChange,
		Body:   fileChangeBody,
	}); err != nil {
		t.Fatalf("cannot append file change: %v", err)
	}
	replyBody, err := json.Marshal(struct {
		Text string `json:"text"`
	}{Text: "Flight Simulator is live at http://localhost:18477/ in " + projectFolder})
	if err != nil {
		t.Fatalf("cannot marshal reply: %v", err)
	}
	if _, err := built.store.Append(t.Context(), contract.Event{
		TaskID: "1",
		Kind:   contract.EventReply,
		Body:   replyBody,
	}); err != nil {
		t.Fatalf("cannot append reply: %v", err)
	}

	// Task 2: a trivial plain-reply task with zero file edits that used to
	// knock Task 1 out of RecentWork's single enriched slot.
	msgBody, _ := json.Marshal(struct {
		Text string `json:"text"`
	}{Text: "open the flight sim you just worked on"})
	_, _ = built.store.Append(t.Context(), contract.Event{TaskID: "2", Kind: contract.EventMessage, Body: msgBody})
	trivialReply, _ := json.Marshal(struct {
		Text string `json:"text"`
	}{Text: "Opened it for you."})
	_, _ = built.store.Append(t.Context(), contract.Event{TaskID: "2", Kind: contract.EventReply, Body: trivialReply})

	// Task 3: the follow-up fix ask.
	built.ask(t, "the plane does not look like a cessna 172, fix it")

	whole := firstRequestText(t, built)
	for _, want := range []string{projectFolder, "aircraft.js", "18477"} {
		if !strings.Contains(whole, want) {
			t.Errorf("follow-up request after a trivial task lost %q from recent work:\n%s", want, whole)
		}
	}
}

// TestAFollowUpSeesAFinishedJobsFolderAndPort proves that a finished multi-task
// job (like j2) appears in recent work with its project folder so the next
// standalone chat message does not wake up blind.
func TestAFollowUpSeesAFinishedJobsFolderAndPort(t *testing.T) {
	built := newHarness(t, []testkit.Step{answerStep("Updating the Cessna mesh in that folder.")})

	projectFolder := filepath.Join(t.TempDir(), "Flight Simulator")
	jobRecord := contract.Record{
		Header: contract.Header{
			Kind:          contract.RecordJob,
			ID:            "2",
			Status:        contract.StatusDone,
			Origin:        "terminal",
			NoRoundBudget: true,
			NoTimeBudget:  true,
			TasksDone:     1,
			TasksTotal:    1,
		},
		Goal: contract.Goal{Ask: "Build Flight Simulator V2 in " + projectFolder},
		Work: contract.Work{
			Situation: []string{"project folder: " + projectFolder, "browser: http://localhost:18477/"},
			Results:   []contract.ResultLine{{ID: "j2.1", Summary: "all tasks done at http://localhost:18477/"}},
		},
	}
	printed := record.Print(jobRecord)
	if _, err := record.Parse(printed); err != nil {
		t.Fatalf("seed job record did not parse cleanly: %v", err)
	}
	body, err := json.Marshal(record.Checkpoint{Number: 15, Text: string(printed)})
	if err != nil {
		t.Fatalf("cannot marshal job checkpoint: %v", err)
	}
	if _, err := built.store.Append(t.Context(), contract.Event{
		TaskID: contract.RecordLogKey(contract.RecordJob, "2"),
		Kind:   contract.EventCheckpoint,
		Body:   body,
	}); err != nil {
		t.Fatalf("cannot append job checkpoint: %v", err)
	}

	built.ask(t, "fix the cessna wings")

	whole := firstRequestText(t, built)
	for _, want := range []string{"job 2", projectFolder, "18477"} {
		if !strings.Contains(whole, want) {
			t.Errorf("follow-up request after finished job j2 is missing %q:\n%s", want, whole)
		}
	}
}
