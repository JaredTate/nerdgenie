package loop_test

import (
	"context"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

// TestResumingAnInterruptedJobTaskAfterRestartReattachesItsJob proves that when
// a job task is cut off by a daemon restart (leaving no put-down mark and an
// empty in-memory jobTasks map in the new process), resuming that task by its
// ResumeID reattaches it to its job from the event log so finishing it marks
// the job's task done and allows the job to advance to the next task.
func TestResumingAnInterruptedJobTaskAfterRestartReattachesItsJob(t *testing.T) {
	ctx := context.Background()
	readTool := scriptedTool("read", "scaffold content")

	// Loop 1 starts a job task and is cut off mid-run before finishing.
	cancelCtx, cancel := context.WithCancel(ctx)
	built1 := newHarness(t, []testkit.Step{
		callStep("Reading scaffold.", callFor("c1", "read", `{"path":"README.md"}`)),
		answerStep("Should not reach because context cancels."),
	}, readTool)

	jobID, err := built1.jobs.Create(ctx, contract.NewJob{
		Ask:  "build the flight sim",
		Name: "Flight Simulator",
		Why:  "test job restart recovery",
	})
	if err != nil {
		t.Fatalf("cannot create job: %v", err)
	}
	for _, text := range []string{"Scaffold the project", "Build the flight model"} {
		if _, err := built1.jobs.AddTask(ctx, contract.NewTask{JobID: jobID, Text: text}); err != nil {
			t.Fatalf("cannot add task %q: %v", text, err)
		}
	}
	// Cancel right after round 1's reply ends so task 1 has a record and
	// EventMessage ("1.t1") in the store, then cuts off like SIGTERM.
	built1.onReplyEnded = func() { cancel() }
	_, _ = built1.loop.RunNextJobTask(cancelCtx, built1.channel)

	// Put the job back in running state with no put-down mark, matching a
	// daemon that exited mid-task on SIGTERM before putTheTaskDown could run.
	_ = built1.jobs.RunNow(ctx, jobID)
	if mark, there, _ := built1.jobs.PutDownTask(ctx); there {
		t.Fatalf("expected no put-down mark after simulated abrupt shutdown, got %+v", mark)
	}
	heldBefore, err := built1.jobs.Load(ctx, jobID)
	if err != nil {
		t.Fatalf("cannot load job after cut-off: %v", err)
	}
	if heldBefore.Work.Tasks[0].Done {
		t.Fatal("task t1 was already done before restart, so this test is not testing recovery")
	}

	// Simulate a daemon restart: a brand-new Loop sharing only store + jobs
	// (empty in-memory jobTasks map), resuming task "1" by ResumeID.
	built2 := newHarness(t, []testkit.Step{
		answerStep("Scaffold verified and complete."),
	}, readTool)
	built2.store = built1.store
	built2.jobs = built1.jobs
	restarted, err := loop.New(built2.options())
	if err != nil {
		t.Fatalf("cannot build restarted loop: %v", err)
	}

	outcome, err := restarted.Run(ctx, loop.Task{
		Message:  contract.Inbound{Text: "continue", Channel: contract.TerminalChannelName, Sender: contract.TerminalChannelName},
		Channel:  built2.channel,
		ResumeID: "1",
	})
	if err != nil {
		t.Fatalf("resuming interrupted job task failed: %v", err)
	}
	if outcome.Status != contract.StatusDone {
		t.Fatalf("resumed task ended %q, want done: %s", outcome.Status, outcome.Report)
	}

	heldAfter, err := built1.jobs.Load(ctx, jobID)
	if err != nil {
		t.Fatalf("cannot load job after resume: %v", err)
	}
	if !heldAfter.Work.Tasks[0].Done || heldAfter.Work.Tasks[0].ReportID == "" {
		t.Errorf("resuming and finishing task 1 did not mark job %s task t1 done: %+v", jobID, heldAfter.Work.Tasks[0])
	}
	if heldAfter.Work.Tasks[1].Done {
		t.Errorf("task t2 should still be open: %+v", heldAfter.Work.Tasks[1])
	}
}
