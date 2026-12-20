package memory_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/log"
	realmemory "github.com/JaredTate/nerdgenie/internal/memory"
	"github.com/JaredTate/nerdgenie/internal/testkit"
	"github.com/JaredTate/nerdgenie/internal/tool/memory"
)

// realMemoryTool opens a real SQLite-backed memory and returns a wired tool.
func realMemoryTool(t *testing.T, now time.Time) *memory.Tool {
	t.Helper()
	ctx := context.Background()
	clock := testkit.NewFakeClock(now)
	home := contract.NewHome(filepath.Join(t.TempDir(), contract.HomeFolderName))
	if err := os.MkdirAll(home.Root, contract.HomeFolderMode); err != nil {
		t.Fatalf("cannot create home folder: %v", err)
	}
	eventLog, err := log.Open(ctx, home.DatabaseFile())
	if err != nil {
		t.Fatalf("cannot open log: %v", err)
	}
	t.Cleanup(func() { _ = eventLog.Close() })
	mem, err := realmemory.Open(ctx, home, eventLog, clock, contract.MemoryCaps{WorldFactsBytes: 8000, UserFactsBytes: 4000})
	if err != nil {
		t.Fatalf("cannot open memory: %v", err)
	}
	t.Cleanup(func() { _ = mem.Close() })
	if err := mem.UpsertEpisode(ctx, contract.Episode{
		ID: "j2", Kind: "job", Status: "done", Ask: "Build Flight Simulator V2",
		ProjectFolder: "/home/jared/Desktop/Flight Simulator",
		Ports:         []string{"http://localhost:8092"}, Substantive: true,
		EndedAt: now.Add(-20 * time.Hour),
	}); err != nil {
		t.Fatalf("upsert episode failed: %v", err)
	}
	return memory.New(memory.Settings{Memory: mem, Clock: clock})
}

func TestForgivingMemoryToolBrowseAndWhenFilter(t *testing.T) {
	now := time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC)
	tool := realMemoryTool(t, now)

	browse, err := run(t, tool, map[string]any{"op": "recent"})
	if err != nil || !strings.Contains(browse.Text, "ep:j2") {
		t.Fatalf("browse failed: text=%q err=%v", browse.Text, err)
	}
	yesterday, err := run(t, tool, map[string]any{"action": "find", "when": "yesterday"})
	if err != nil || !strings.Contains(yesterday.Text, "Flight Simulator") {
		t.Fatalf("when=yesterday failed: text=%q err=%v", yesterday.Text, err)
	}
	today, err := run(t, tool, map[string]any{"action": "search", "when": "today"})
	if err != nil || !strings.Contains(today.Text, "nothing") {
		t.Fatalf("when=today returned %q (err=%v), want nothing", today.Text, err)
	}
	epOut, err := run(t, tool, map[string]any{"action": "get", "id": "j2"})
	if err != nil || !strings.Contains(epOut.Text, "8092") {
		t.Fatalf("get episode j2 failed: text=%q err=%v", epOut.Text, err)
	}
}

func TestForgivingMemoryToolSaveUserKindAndSupersedes(t *testing.T) {
	now := time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC)
	tool := realMemoryTool(t, now)

	if _, err := run(t, tool, map[string]any{
		"action": "remember", "content": "Prefer concise ASD-STE100 replies.",
		"from": "the user", "kind": "user",
	}); err != nil {
		t.Fatalf("save user fact failed: %v", err)
	}
	found, err := run(t, tool, map[string]any{"action": "search", "q": "ASD-STE100"})
	if err != nil || !strings.Contains(found.Text, "u1:") {
		t.Fatalf("user fact did not land in u1: text=%q err=%v", found.Text, err)
	}
	if _, err := run(t, tool, map[string]any{
		"action": "save", "text": "Prefer short plain-English replies cut in half.",
		"source": "the user", "supersedes": "u1",
	}); err != nil {
		t.Fatalf("supersede u1 failed: %v", err)
	}
	oldFact, err := run(t, tool, map[string]any{"action": "show", "id": "u1"})
	if err != nil || !strings.Contains(oldFact.Text, "superseded by u2") {
		t.Fatalf("u1 not marked superseded: text=%q err=%v", oldFact.Text, err)
	}
}

func TestWhenFilterWorksOnSimpleFakeMemoryToo(t *testing.T) {
	now := time.Unix(1700000200, 0).UTC()
	held := testkit.NewFakeMemory(theFacts()...)
	tool := memory.New(memory.Settings{Memory: held, Clock: testkit.NewFakeClock(now)})

	for _, when := range []string{"today", "yesterday", "this week", "last week", "this month", "last month", "7d", "3 days", "2023-11-14", "2023-11", "all", "nonsense"} {
		if _, err := run(t, tool, map[string]any{"action": "search", "when": when}); err != nil {
			t.Errorf("search with when=%q errored: %v", when, err)
		}
	}
}

func FuzzReadMemoryToolInput(f *testing.F) {
	f.Add(`{"action":"search","query":"flight sim","when":"yesterday"}`)
	f.Add(`{"op":"recent","when":"7d"}`)
	f.Add(`{"action":"save","text":"hello","source":"user","kind":"user","supersedes":"u1"}`)
	f.Add(`{"action":"get","id":"ep:j2"}`)
	f.Add(`{}`)
	f.Add(`not json`)
	f.Add(`{"action":{"nested":["bad"]}}`)

	held := testkit.NewFakeMemory(theFacts()...)
	tool := memory.New(memory.Settings{Memory: held, Clock: testkit.NewFakeClock(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))})

	f.Fuzz(func(t *testing.T, raw string) {
		_, _ = tool.Run(context.Background(), json.RawMessage(raw))
	})
}
