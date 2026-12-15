package loop_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	workingcontext "github.com/JaredTate/nerdgenie/internal/context"
	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

// TestRoundOneAndRoundTwoSharePromptPrefixUpToConversation proves that creating
// the task record on the first tool call does not insert a new block above the
// conversation on round two and bust the KV cache of round one.
func TestRoundOneAndRoundTwoSharePromptPrefixUpToConversation(t *testing.T) {
	readTool := scriptedTool("read", "hello world")
	built := newHarness(t, []testkit.Step{
		callStep("Reading the file.", callFor("c1", "read", `{"path":"README.md"}`)),
		answerStep("All done."),
	}, readTool)

	built.ask(t, "Read README.md and summarize it.")

	requests := built.model.Requests()
	if len(requests) < 2 {
		t.Fatalf("expected at least 2 model calls, got %d", len(requests))
	}
	round1, round2 := requests[0], requests[1]
	if len(round2.Messages) < len(round1.Messages) {
		t.Fatalf("round 2 has fewer messages (%d) than round 1 (%d)", len(round2.Messages), len(round1.Messages))
	}
	for i := range round1.Messages {
		if round1.Messages[i].Role != round2.Messages[i].Role || round1.Messages[i].Text != round2.Messages[i].Text {
			t.Fatalf("round 2 diverged from round 1 at message %d, busting the KV cache:\n--- round 1 ---\n%s\n--- round 2 ---\n%s",
				i, round1.Messages[i].Text, round2.Messages[i].Text)
		}
	}
}

// memoryWriterTool appends a line to a file on disk, simulating a mid-task
// `memory` tool write to MEMORY.md.
type memoryWriterTool struct {
	path string
	line string
}

func (tool memoryWriterTool) Spec() contract.ToolSpec {
	return contract.ToolSpec{
		Name:        "memory",
		Description: "Write a fact to MEMORY.md.",
		Classes:     []contract.PermissionClass{contract.ClassWrite},
	}
}

func (tool memoryWriterTool) Run(_ context.Context, _ json.RawMessage) (contract.ToolOutput, error) {
	existing, _ := os.ReadFile(tool.path)
	if err := os.WriteFile(tool.path, append(existing, []byte(tool.line)...), 0o600); err != nil {
		return contract.ToolOutput{}, err
	}
	return contract.ToolOutput{Text: "saved fact to MEMORY.md"}, nil
}

// TestMidTaskMemoryWriteDoesNotBustPromptCache proves that writing to MEMORY.md
// during a task does not rewrite the whatIsKnown block above the conversation
// (which would bust the entire KV cache), while the next task picks up the new
// fact on its fresh snapshot.
func TestMidTaskMemoryWriteDoesNotBustPromptCache(t *testing.T) {
	for _, tc := range []struct {
		name    string
		initial string
	}{
		{name: "existing_memory_file", initial: "Initial world fact.\n"},
		{name: "empty_at_start", initial: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := testkit.NewTempHome(t)
			if tc.initial != "" {
				if err := os.WriteFile(home.WorldFactsFile(), []byte(tc.initial), 0o600); err != nil {
					t.Fatalf("cannot seed MEMORY.md: %v", err)
				}
			}
			ctxBuilder, err := workingcontext.New(workingcontext.Options{
				Home:            home,
				MemoryCaps:      contract.DefaultConfig().MemoryCaps,
				MaxOutputTokens: contract.DefaultConfig().Caps.OutputTokensPerCall,
				Boundary:        theBoundaryTheTestsUse,
			})
			if err != nil {
				t.Fatalf("cannot build context builder: %v", err)
			}

			memTool := memoryWriterTool{path: home.WorldFactsFile(), line: "Saved mid-task fact.\n"}
			readTool := scriptedTool("read", "file content")
			built := newHarness(t, []testkit.Step{
				callStep("Reading first.", callFor("c1", "read", `{"path":"a.txt"}`)),
				callStep("Saving to memory.", callFor("c2", "memory", `{"text":"Saved mid-task fact."}`)),
				answerStep("First task done."),
				answerStep("Second task done."),
			}, readTool, memTool)
			built.builder = loop.TheWorkingContext(ctxBuilder)
			made, err := loop.New(built.options())
			if err != nil {
				t.Fatalf("cannot rebuild loop with custom home: %v", err)
			}
			built.loop = made

			built.ask(t, "Do task one and save a memory fact.")
			requests := built.model.Requests()
			if len(requests) < 3 {
				t.Fatalf("expected 3 calls in task one, got %d", len(requests))
			}
			round2, round3 := requests[1], requests[2]

			// Every message before the record tail in round 2 must match round 3
			// byte for byte — the mid-task MEMORY.md write must not alter or
			// insert a block above the conversation.
			for i, msg := range round2.Messages {
				if strings.HasPrefix(msg.Text, "**The task record, part two:") {
					break
				}
				if i >= len(round3.Messages) || round3.Messages[i].Role != msg.Role || round3.Messages[i].Text != msg.Text {
					got := "<missing>"
					if i < len(round3.Messages) {
						got = round3.Messages[i].Text
					}
					t.Fatalf("mid-task memory write changed message %d above the conversation:\n--- round 2 ---\n%s\n--- round 3 ---\n%s",
						i, msg.Text, got)
				}
			}

			// The next task starts with a fresh snapshot and sees the new fact.
			beforeTask2 := len(built.model.Requests())
			built.ask(t, "Do task two.")
			afterRequests := built.model.Requests()
			if len(afterRequests) <= beforeTask2 {
				t.Fatalf("task two did not call the model")
			}
			task2Prompt := wholeRequestText(afterRequests[beforeTask2])
			if !strings.Contains(task2Prompt, "Saved mid-task fact.") {
				t.Errorf("task two did not pick up the fact saved in task one:\n%s", task2Prompt)
			}
		})
	}
}
