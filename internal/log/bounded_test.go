package log

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

func TestLatestByTaskKindReturnsNewestInOrderAndIgnoresOtherTasks(t *testing.T) {
	ctx := context.Background()
	eventLog, err := Open(ctx, filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatalf("cannot open event log: %v", err)
	}
	defer func() { _ = eventLog.Close() }()

	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	for step := 1; step <= 6; step++ {
		taskID := "17"
		if step%2 == 0 {
			taskID = "18"
		}
		_, err := eventLog.Append(ctx, contract.Event{
			Occurred: now.Add(time.Duration(step) * time.Second),
			TaskID:   taskID,
			Kind:     contract.EventFileChange,
			Body:     json.RawMessage(`{"path":"/tmp/f"}`),
		})
		if err != nil {
			t.Fatalf("append failed: %v", err)
		}
	}
	_, _ = eventLog.Append(ctx, contract.Event{
		Occurred: now.Add(time.Minute),
		TaskID:   "17",
		Kind:     contract.EventReply,
		Body:     json.RawMessage(`{"text":"done"}`),
	})

	found, err := eventLog.LatestByTaskKind(ctx, "17", contract.EventFileChange, 2)
	if err != nil {
		t.Fatalf("LatestByTaskKind failed: %v", err)
	}
	if len(found) != 2 || found[0].Sequence != 3 || found[1].Sequence != 5 {
		t.Fatalf("LatestByTaskKind returned sequences %v, want [3 5]", sequencesOf(found))
	}
	if _, err := eventLog.LatestByTaskKind(ctx, "", contract.EventFileChange, 2); err == nil {
		t.Error("LatestByTaskKind accepted an empty task id")
	}
	if _, err := eventLog.LatestByTaskKind(ctx, "17", contract.EventKind("bogus"), 2); err == nil {
		t.Error("LatestByTaskKind accepted an unknown kind")
	}
}

func TestExistingSchemaVersionOneDatabaseGetsAdditiveIndexesOnOpen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")

	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("cannot create legacy db: %v", err)
	}
	for _, statement := range []string{
		`CREATE TABLE schema_version (version INTEGER NOT NULL PRIMARY KEY)`,
		`INSERT INTO schema_version (version) VALUES (1)`,
		`CREATE TABLE events (sequence INTEGER PRIMARY KEY AUTOINCREMENT, occurred TEXT NOT NULL, task_id TEXT NOT NULL, kind TEXT NOT NULL, body BLOB NOT NULL)`,
	} {
		if _, err := raw.ExecContext(ctx, statement); err != nil {
			t.Fatalf("legacy schema setup failed: %v", err)
		}
	}
	_ = raw.Close()

	eventLog, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("cannot open legacy db: %v", err)
	}
	defer func() { _ = eventLog.Close() }()

	for _, name := range []string{"events_by_task_kind", "events_by_kind_task"} {
		found := ""
		err := eventLog.reader.QueryRowContext(ctx,
			"SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?", name).Scan(&found)
		if err != nil || found != name {
			t.Errorf("additive index %q missing on existing schema v1 database: %v", name, err)
		}
	}
}
