package job_test

import (
	"context"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

func TestClearPutDownRemovesPausedJobMark(t *testing.T) {
	ctx := context.Background()
	jobs := newJobs(t).jobs

	jobID, err := jobs.Create(ctx, contract.NewJob{
		Ask:  "Build Flight Simulator",
		Name: "flight-sim",
	})
	if err != nil {
		t.Fatalf("Create job failed: %v", err)
	}
	taskID, err := jobs.AddTask(ctx, contract.NewTask{JobID: jobID, Text: "Build wings"})
	if err != nil {
		t.Fatalf("AddTask failed: %v", err)
	}
	if err := jobs.PutDown(ctx, contract.PutDownMark{
		Task: contract.TaskToRun{JobID: jobID, TaskID: taskID, Text: "Build wings"},
		Run:  "17",
	}); err != nil {
		t.Fatalf("PutDown failed: %v", err)
	}
	if _, there, err := jobs.PutDownTask(ctx); err != nil || !there {
		t.Fatalf("expected put-down task before clear, there=%v err=%v", there, err)
	}
	if err := jobs.ClearPutDown(ctx); err != nil {
		t.Fatalf("ClearPutDown failed: %v", err)
	}
	if _, there, err := jobs.PutDownTask(ctx); err != nil || there {
		t.Fatalf("put-down task survived ClearPutDown: there=%v err=%v", there, err)
	}
}
