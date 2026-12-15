package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

// theQualitySkill is the one skill a fresh home carries, as the store lists it.
var theQualitySkill = contract.SkillSummary{Name: "qa", Description: "Walks an app step by step and reports what it sees."}

// aSkillWrittenLater is a skill a person adds while the agent is running.
var aSkillWrittenLater = contract.SkillSummary{Name: "tidy-notes", Description: "Keeps the notes folder tidy."}

// TestThePerTaskBuilderTellsTheModelWhatSkillsThereAre is what the first human
// trial found: the store could list its skills and nothing asked it to, so the
// model could reach a skill only by already knowing its name. The builder the
// loop calls is handed the store's own list.
func TestThePerTaskBuilderTellsTheModelWhatSkillsThereAre(t *testing.T) {
	store := testkit.NewFakeSkill()
	store.Add(theQualitySkill, "the body")
	perTask := newPerTaskContext(testkit.NewTempHome(t), contract.DefaultConfig(), store, func(string) {})

	request := buildOneCall(t, perTask)

	if !strings.Contains(systemTextOf(request), "qa: Walks an app step by step and reports what it sees.") {
		t.Errorf("the prompt does not name the skill the store lists:\n%s", systemTextOf(request))
	}
}

// TestASkillAddedMidTaskShowsOnTheNextTask holds the two halves of the rule: the
// list is read once per task, because it sits above cache boundary A where
// nothing may move mid-task, and a task that starts later reads it again.
func TestASkillAddedMidTaskShowsOnTheNextTask(t *testing.T) {
	store := testkit.NewFakeSkill()
	store.Add(theQualitySkill, "the body")
	perTask := newPerTaskContext(testkit.NewTempHome(t), contract.DefaultConfig(), store, func(string) {})
	buildOneCall(t, perTask)

	store.Add(aSkillWrittenLater, "the body")
	sameTask := buildOneCall(t, perTask)
	if strings.Contains(systemTextOf(sameTask), "tidy-notes") {
		t.Error("a skill added mid-task moved the top of the prompt, which costs the provider everything under it")
	}

	perTask.startingATask()
	nextTask := buildOneCall(t, perTask)
	if !strings.Contains(systemTextOf(nextTask), "tidy-notes: Keeps the notes folder tidy.") {
		t.Errorf("the next task does not see the skill added before it started:\n%s", systemTextOf(nextTask))
	}
}

// TestPerTaskContextImplementsKnownSnapshotter proves the production builder
// wrapper wired in cmd/nerdgenie exposes SnapshotKnown so loop.newRun freezes
// USER.md and MEMORY.md per task and mid-task writes do not bust the KV cache.
func TestPerTaskContextImplementsKnownSnapshotter(t *testing.T) {
	home := testkit.NewTempHome(t)
	if err := os.WriteFile(home.WorldFactsFile(), []byte("Initial world fact.\n"), 0o600); err != nil {
		t.Fatalf("cannot write initial MEMORY.md: %v", err)
	}
	var cb loop.ContextBuilder = newPerTaskContext(home, contract.DefaultConfig(), testkit.NewFakeSkill(), func(string) {})
	snap, ok := cb.(interface{ SnapshotKnown() (string, error) })
	if !ok {
		t.Fatal("perTaskContext does not implement SnapshotKnown, so loop.newRun falls back to re-reading MEMORY.md on every round and busts the KV cache")
	}

	first, err := snap.SnapshotKnown()
	if err != nil {
		t.Fatalf("SnapshotKnown failed: %v", err)
	}
	if !strings.Contains(first, "Initial world fact.") {
		t.Fatalf("SnapshotKnown missed initial fact: %q", first)
	}

	// Simulate a mid-task memory write to MEMORY.md: building with the task's
	// snapshot must not pick up the mid-task write.
	if err := os.WriteFile(home.WorldFactsFile(), []byte("Initial world fact.\nMid-task fact.\n"), 0o600); err != nil {
		t.Fatalf("cannot update MEMORY.md: %v", err)
	}
	req, err := cb.Build(context.Background(), loop.BuildInput{
		ContextLength: 24000,
		Known:         &first,
		Messages:      []contract.Message{{Role: contract.RoleUser, Text: "hi"}},
	})
	if err != nil {
		t.Fatalf("Build with snapshot failed: %v", err)
	}
	for _, msg := range req.Messages {
		if strings.Contains(msg.Text, "Mid-task fact.") {
			t.Errorf("mid-task write leaked into same task prompt:\n%s", msg.Text)
		}
	}

	// The next task calls SnapshotKnown again and sees the new fact.
	second, err := snap.SnapshotKnown()
	if err != nil {
		t.Fatalf("second SnapshotKnown failed: %v", err)
	}
	if !strings.Contains(second, "Mid-task fact.") {
		t.Errorf("next task snapshot missed the new fact: %q", second)
	}
}

// TestASkillListThatCannotBeReadCostsTheTaskItsListAndNothingMore proves a
// skills folder that cannot be read leaves the model working without the list
// rather than unable to be called at all, and that the reason is written where
// the person can read it.
func TestASkillListThatCannotBeReadCostsTheTaskItsListAndNothingMore(t *testing.T) {
	noted := []string{}
	perTask := newPerTaskContext(testkit.NewTempHome(t), contract.DefaultConfig(), unlistableSkills{},
		func(line string) { noted = append(noted, line) })

	request := buildOneCall(t, perTask)

	if len(request.SystemBlocks) == 0 {
		t.Fatal("the call was built with no system prompt at all")
	}
	if strings.Contains(systemTextOf(request), "Your skills") {
		t.Errorf("a list that could not be read still wrote a heading:\n%s", systemTextOf(request))
	}
	if len(noted) == 0 || !strings.Contains(noted[0], "the disk is unplugged") {
		t.Errorf("the reason the skills could not be listed was not noted: %q", noted)
	}
}

// buildOneCall asks the per-task builder for one call's prompt with the least
// input a call can have.
func buildOneCall(t *testing.T, perTask *perTaskContext) contract.Request {
	t.Helper()
	request, err := perTask.Build(context.Background(), loop.BuildInput{
		ContextLength: 24000,
		Messages:      []contract.Message{{Role: contract.RoleUser, Text: "what can you do?"}},
	})
	if err != nil {
		t.Fatalf("cannot build one call's working context: %v", err)
	}
	return request
}

// systemTextOf is everything above the cache line, joined, for a check.
func systemTextOf(request contract.Request) string {
	parts := []string{}
	for _, block := range request.SystemBlocks {
		parts = append(parts, block.Text)
	}
	return strings.Join(parts, "\n\n")
}

// unlistableSkills is a skill store whose folder cannot be read. Nothing but
// List is ever called on it here.
type unlistableSkills struct{ contract.Skill }

// List fails the way the real store does when the folder cannot be read.
func (unlistableSkills) List(context.Context) ([]contract.SkillSummary, error) {
	return nil, errors.New("cannot read the skills folder, because the disk is unplugged")
}

// memoryAppenderTool appends a line to MEMORY.md to simulate the memory tool
// writing mid-task inside the real perTaskContext + loop wiring.
type memoryAppenderTool struct {
	path string
	line string
}

func (tool memoryAppenderTool) Spec() contract.ToolSpec {
	return contract.ToolSpec{
		Name:        "memory",
		Description: "Append a fact to MEMORY.md.",
		Classes:     []contract.PermissionClass{contract.ClassWrite},
	}
}

func (tool memoryAppenderTool) Run(_ context.Context, _ json.RawMessage) (contract.ToolOutput, error) {
	existing, _ := os.ReadFile(tool.path)
	if err := os.WriteFile(tool.path, append(existing, []byte(tool.line)...), 0o600); err != nil {
		return contract.ToolOutput{}, err
	}
	return contract.ToolOutput{Text: "written down"}, nil
}

// TestPerTaskContextSnapshotsMemoryAcrossMidTaskWrites proves that the real
// perTaskContext wired in cmd/nerdgenie satisfies the loop's snapshotter seam
// so writing to MEMORY.md mid-task does not rewrite the prompt above the
// conversation and bust the KV cache, while the next task sees the new fact.
func TestPerTaskContextSnapshotsMemoryAcrossMidTaskWrites(t *testing.T) {
	home := testkit.NewTempHome(t)
	if err := os.WriteFile(home.WorldFactsFile(), []byte("Initial fact.\n"), 0o600); err != nil {
		t.Fatalf("cannot seed MEMORY.md: %v", err)
	}
	perTask := newPerTaskContext(home, contract.DefaultConfig(), testkit.NewFakeSkill(), func(string) {})

	model := testkit.NewFakeModel(testkit.Script{
		Name: "test", ContextLength: 24000,
		Steps: []testkit.Step{
			{
				Text:   "Writing memory.",
				Finish: contract.FinishToolCalls,
				ToolCalls: []contract.ToolCall{{
					ID: "c1", Name: "memory", Input: json.RawMessage(`{"text":"Mid-task fact."}`),
				}},
			},
			{Text: "Task one done.", Finish: contract.FinishEnd},
			{Text: "Task two done.", Finish: contract.FinishEnd},
		},
	})
	channel := testkit.NewFakeChannel("terminal")
	made, err := loop.New(loop.Options{
		Model:      model,
		Tools:      testkit.NewFakeToolRegistry(memoryAppenderTool{path: home.WorldFactsFile(), line: "Mid-task fact.\n"}),
		Permission: testkit.NewFakePermission(contract.RulingAllow),
		Store:      testkit.NewFakeStore(),
		Clock:      testkit.NewFakeClock(time.Date(2026, time.December, 15, 1, 0, 0, 0, time.UTC)),
		Context:    perTask,
		Memory:     testkit.NewFakeMemory(),
		Skills:     testkit.NewFakeSkill(),
		Sandbox:    testkit.NewFakeSandbox(),
	})
	if err != nil {
		t.Fatalf("cannot build loop over perTaskContext: %v", err)
	}

	if _, err := made.Run(context.Background(), loop.Task{
		Message: contract.Inbound{ID: "m1", Sender: "terminal", Text: "Task one", Channel: "terminal"},
		Channel: channel,
	}); err != nil {
		t.Fatalf("task one failed: %v", err)
	}
	requests := model.Requests()
	if len(requests) < 2 {
		t.Fatalf("expected at least 2 calls in task one, got %d", len(requests))
	}
	for i, msg := range requests[0].Messages {
		if strings.HasPrefix(msg.Text, "**The task record, part two:") {
			break
		}
		if i >= len(requests[1].Messages) || requests[1].Messages[i].Text != msg.Text {
			got := "<missing>"
			if i < len(requests[1].Messages) {
				got = requests[1].Messages[i].Text
			}
			t.Fatalf("perTaskContext let mid-task MEMORY.md write mutate message %d above the conversation:\n--- round 1 ---\n%s\n--- round 2 ---\n%s",
				i, msg.Text, got)
		}
	}

	perTask.startingATask()
	beforeTask2 := len(model.Requests())
	if _, err := made.Run(context.Background(), loop.Task{
		Message: contract.Inbound{ID: "m2", Sender: "terminal", Text: "Task two", Channel: "terminal"},
		Channel: channel,
	}); err != nil {
		t.Fatalf("task two failed: %v", err)
	}
	task2Text := ""
	for _, msg := range model.Requests()[beforeTask2].Messages {
		task2Text += msg.Text + "\n"
	}
	if !strings.Contains(task2Text, "Mid-task fact.") {
		t.Errorf("task two did not see the new MEMORY.md fact:\n%s", task2Text)
	}
}
