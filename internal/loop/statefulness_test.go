package loop_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

// TestRecentWorkForJobTaskExcludesOtherJobs proves that a task belonging to a
// new job never inherits finished tasks from an unrelated previous job in
// RecentWork, preventing cross-job folder/archive hunting on t1.
func TestRecentWorkForJobTaskExcludesOtherJobs(t *testing.T) {
	steps := []testkit.Step{
		// First job's task finishes and writes a checkpoint.
		callStep("Doing job 1 work.",
			taskCall("t1", `{"why":"old flight sim","doneWhen":["Old sim done"]}`),
			callFor("w1", contract.ToolWrite, `{"path":"/old/sim.js","content":"old"}`)),
		callStep("Mark done.",
			taskCall("t2", `{"doneWhen":[{"text":"Old sim done","done":true,"resultId":"r2"}]}`)),
		answerStep("Old job 1 task finished."),
		answerStep("none"), // arch section for job 1 task
		// Second job's task starts fresh.
		callStep("Doing job 2 work.",
			taskCall("t3", `{"why":"new flight sim","doneWhen":["New sim done"]}`),
			callFor("w2", contract.ToolWrite, `{"path":"/new/sim.js","content":"new"}`)),
		callStep("Mark done.",
			taskCall("t4", `{"doneWhen":[{"text":"New sim done","done":true,"resultId":"r2"}]}`)),
		answerStep("New job 2 task finished."),
		answerStep("none"), // arch section for job 2 task
	}

	clock := testkit.NewFakeClock(theStartOfTime)
	built := newHarness(t, steps, scriptedTool(contract.ToolWrite, "wrote /old/sim.js", "wrote /new/sim.js"))
	built.clock = clock
	built.jobs = &fakeJobThatResumes{FakeJob: testkit.NewFakeJob(clock)}
	built.loop = mustBuild(t, built)

	j1, err := built.jobs.Create(t.Context(), contract.NewJob{Ask: "build old sim", Name: "Old Sim", Why: "old", DoneWhen: []string{"old"}})
	if err != nil {
		t.Fatalf("create job 1: %v", err)
	}
	if _, err := built.jobs.AddTask(t.Context(), contract.NewTask{JobID: j1, Text: "Scaffold old sim"}); err != nil {
		t.Fatalf("add task to job 1: %v", err)
	}
	runTheNextTask(t, built)

	j2, err := built.jobs.Create(t.Context(), contract.NewJob{Ask: "build new sim", Name: "New Sim", Why: "new", DoneWhen: []string{"new"}})
	if err != nil {
		t.Fatalf("create job 2: %v", err)
	}
	if _, err := built.jobs.AddTask(t.Context(), contract.NewTask{JobID: j2, Text: "Scaffold new sim"}); err != nil {
		t.Fatalf("add task to job 2: %v", err)
	}
	reqCountBeforeJ2 := len(built.model.Requests())
	runTheNextTask(t, built)

	j2FirstReq := wholeRequestText(built.model.Requests()[reqCountBeforeJ2])
	if strings.Contains(j2FirstReq, "Old sim done") || strings.Contains(j2FirstReq, "old/sim.js") || strings.Contains(j2FirstReq, "Scaffold old sim") {
		t.Fatalf("Job 2 t1 leaked Job 1 work into RecentWork:\n%s", j2FirstReq)
	}
}

// TestNewWorkOrderIsLiftedEvenWhenAnOlderJobIsPutDown proves that pasting a
// fresh work order always lifts a new job instead of resuming a paused job.
func TestNewWorkOrderIsLiftedEvenWhenAnOlderJobIsPutDown(t *testing.T) {
	clock := testkit.NewFakeClock(theStartOfTime)
	built := newHarness(t, nil)
	built.clock = clock
	built.jobs = &fakeJobThatResumes{FakeJob: testkit.NewFakeJob(clock)}
	built.loop = mustBuild(t, built)

	oldJob, err := built.jobs.Create(t.Context(), contract.NewJob{Ask: "old", Name: "Old", Why: "old", DoneWhen: []string{"done"}})
	if err != nil {
		t.Fatalf("create old job: %v", err)
	}
	oldTask, err := built.jobs.AddTask(t.Context(), contract.NewTask{JobID: oldJob, Text: "old step"})
	if err != nil {
		t.Fatalf("add task: %v", err)
	}
	if err := built.jobs.PutDown(t.Context(), contract.PutDownMark{
		Task:      contract.TaskToRun{JobID: oldJob, TaskID: oldTask, Text: "old step"},
		Run:       "1",
		HasRecord: false,
	}); err != nil {
		t.Fatalf("put down old job: %v", err)
	}

	workOrderText := "# Fresh Flight Sim\n\n## Goal\nBuild a fresh flight simulator.\n\n## Done when\n- The plane flies\n\n## Tasks\n1. Scaffold the project\n"
	outcome, err := built.loop.Run(t.Context(), loop.Task{
		Message:  contract.Inbound{ID: "m1", Channel: "terminal", Sender: "terminal", Text: workOrderText},
		Channel:  built.channel,
		ResumeID: "1",
	})
	if err != nil {
		t.Fatalf("Run new work order failed: %v", err)
	}
	if !strings.Contains(outcome.Report, "Made job ") {
		t.Fatalf("expected new work order to lift a fresh job instead of resuming put-down job, got: %q", outcome.Report)
	}
}

// TestPacerDoesNotKillTaskWhenAllDoneLinesAreProved proves that once every
// done line is already marked proved, the pacer lets the task close instead of
// failing it as paced out.
func TestPacerDoesNotKillTaskWhenAllDoneLinesAreProved(t *testing.T) {
	steps := append(twoFinishedTasks(),
		callStep("Build and prove.",
			callFor("c1", "read", `{"path":"sky1.md"}`),
			taskCall("c1t", `{"why":"the sky must be drawn","doneWhen":["the sky is drawn"]}`)),
		callStep("Prove done line on slow round.",
			callFor("c2", "read", `{"path":"sky2.md"}`),
			taskCall("c2t", `{"doneWhen":[{"text":"the sky is drawn","done":true,"resultId":"r1"}]}`)),
		answerStep("All proved and ready to close."),
		answerStep("none"),
		aReviewReply("Keep going."),
	)
	built, tool, _ := aPacedHarness(t, steps)
	runTheNextTask(t, built)
	runTheNextTask(t, built)
	// Each read advances 20 minutes: after c2 we are at 40m (> 3x 10m median),
	// BUT all done lines are already proved, so pacer must let it close!
	tool.by = 20 * time.Minute

	runTheNextTask(t, built)

	joined := strings.Join(built.channel.Sent(), "\n")
	if strings.Contains(joined, "paced out") {
		t.Fatalf("pacer killed a task whose done lines were already all proved:\n%s", joined)
	}
}

// TestArrayInlineMarksAndIdempotentStepDone proves that file tools accept
// arrays for done/proves (e.g. done: [1, 2]) and re-marking an already-done
// step does not report a scary error.
func TestArrayInlineMarksAndIdempotentStepDone(t *testing.T) {
	steps := []testkit.Step{
		callStep("Plan and write.",
			taskCall("t1", `{"why":"test array marks","plan":["step one","step two"],"doneWhen":["line one","line two"]}`),
			callFor("w1", contract.ToolWrite, `{"path":"a.js","content":"1","done":[1,2],"proves":[1,2]}`)),
		// Re-mark step 1 via inline mark — should be idempotent, not "not marked".
		callStep("Edit and re-mark step 1.",
			callFor("w2", contract.ToolWrite, `{"path":"b.js","content":"2","done":1}`)),
		answerStep("Finished both steps and done lines."),
	}
	built := newHarness(t, steps, scriptedTool(contract.ToolWrite, "wrote a.js", "wrote b.js"))
	outcome := built.ask(t, "write two files")
	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected task to finish cleanly with array marks, got %q: %s", outcome.Status, outcome.Report)
	}
	joined := requestsJoined(built.model.Requests())
	if strings.Contains(joined, "step 1 not marked") {
		t.Errorf("re-marking an already-done step reported a failure instead of idempotent status:\n%s", joined)
	}
}

// countingMemory counts how many times Hint is queried across a multi-round task.
type countingMemory struct {
	*testkit.FakeMemory
	hints int
}

func (m *countingMemory) Hint(context.Context, string) ([]string, error) {
	m.hints++
	return []string{"snapshotted fact"}, nil
}

// TestMemoryHintIsSnapshottedOncePerTask proves that Memory.Hint is queried
// once at task start instead of every round so mid-task orient lines do not
// churn the prompt tail or inject unrelated memories.
func TestMemoryHintIsSnapshottedOncePerTask(t *testing.T) {
	mem := &countingMemory{FakeMemory: testkit.NewFakeMemory()}
	steps := []testkit.Step{
		callStep("Round 1.",
			taskCall("t1", `{"why":"test hint","doneWhen":["done"]}`),
			callFor("w1", contract.ToolWrite, `{"path":"a.txt","content":"a"}`)),
		callStep("Round 2.",
			callFor("w2", contract.ToolWrite, `{"path":"b.txt","content":"b","proves":1}`)),
		answerStep("Done."),
	}
	built := newHarness(t, steps, scriptedTool(contract.ToolWrite, "wrote a.txt", "wrote b.txt"))
	opts := built.options()
	opts.Memory = mem
	made, err := loop.New(opts)
	if err != nil {
		t.Fatalf("build loop: %v", err)
	}
	built.loop = made

	outcome := built.ask(t, "test memory hint snapshot")
	if outcome.Status != contract.StatusDone {
		t.Fatalf("expected done, got %q: %s", outcome.Status, outcome.Report)
	}
	if mem.hints != 1 {
		t.Fatalf("expected Memory.Hint to be called once at task start, got %d calls", mem.hints)
	}
}
