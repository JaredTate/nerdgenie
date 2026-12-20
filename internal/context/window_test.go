package context

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// TestABigModelKeepsEveryResultOnTheTable proves the window is never smaller
// than the task needs: a model with room for the whole conversation gets it.
func TestABigModelKeepsEveryResultOnTheTable(t *testing.T) {
	builder := newTestBuilder(t, Options{})
	input := sampleInput()
	input.ContextLength = 200000
	input.Messages = roundsOfConversation(20, 1200)

	request, err := builder.Build(t.Context(), input)
	if err != nil {
		t.Fatalf("cannot build the working context: %v", err)
	}
	if kept := resultsIn(request); kept != 20 {
		t.Errorf("a 200k model kept %d of the 20 results, and it has room for them all", kept)
	}
}

// TestASmallModelPutsTheOldestResultsBackOnTheShelf proves the other half of the
// one rule: the window is never bigger than the model can hold. The oldest
// results leave in full, and the newest are still there in full, because nothing
// is ever summarized.
func TestASmallModelPutsTheOldestResultsBackOnTheShelf(t *testing.T) {
	builder := newTestBuilder(t, Options{MaxOutputTokens: 1000})
	input := sampleInput()
	input.ContextLength = 6000
	input.Messages = roundsOfConversation(20, 1200)

	request, err := builder.Build(t.Context(), input)
	if err != nil {
		t.Fatalf("cannot build the working context: %v", err)
	}
	kept := resultsIn(request)
	if kept == 0 || kept >= 20 {
		t.Fatalf("a 6k model kept %d of the 20 results, want some but not all", kept)
	}
	whole := allMessageText(request)
	if !strings.Contains(whole, "the result of round 20") {
		t.Error("the newest result left the window, and the window fills newest first")
	}
	if strings.Contains(whole, "the result of round 1,") {
		t.Error("the oldest result is still in the window, and it should have gone back on the shelf")
	}
	if EstimateRequestTokens(request)+1000 > input.ContextLength {
		t.Errorf("the built prompt is %d tokens and the model holds %d less the output cap",
			EstimateRequestTokens(request), input.ContextLength)
	}
}

// TestAResultNeverOutlivesTheCallItAnswers proves a tool result whose call left
// the window leaves with it, because a result with no call behind it is refused
// on the wire.
func TestAResultNeverOutlivesTheCallItAnswers(t *testing.T) {
	builder := newTestBuilder(t, Options{MaxOutputTokens: 1000})
	input := sampleInput()
	input.ContextLength = 6000
	input.Messages = roundsOfConversation(20, 1200)

	request, err := builder.Build(t.Context(), input)
	if err != nil {
		t.Fatalf("cannot build the working context: %v", err)
	}
	called := map[string]bool{}
	for _, message := range request.Messages {
		for _, result := range message.ToolResults {
			if !called[result.CallID] {
				t.Errorf("the result of %s is in the window and the call it answers is not", result.CallID)
			}
		}
		for _, call := range message.ToolCalls {
			called[call.ID] = true
		}
	}
}

// TestPinnedEvidenceNeverLeavesTheWindow proves a pin outlives every result
// around it, however small the window is.
func TestPinnedEvidenceNeverLeavesTheWindow(t *testing.T) {
	builder := newTestBuilder(t, Options{MaxOutputTokens: 1000})
	input := sampleInput()
	input.ContextLength = 6000
	input.Messages = roundsOfConversation(20, 1200)
	input.Pinned = []Pin{{ID: "r1", Text: "the anniversary is the seventeenth of January"}}

	request, err := builder.Build(t.Context(), input)
	if err != nil {
		t.Fatalf("cannot build the working context: %v", err)
	}
	if !strings.Contains(allMessageText(request), "the anniversary is the seventeenth of January") {
		t.Error("the pinned evidence left the window, and a pin never leaves")
	}
}

// TestPinsTooBigForTheWindowNameThePinToDrop proves the build refuses rather
// than quietly dropping something the user pinned, and that the refusal says
// which pin to let go of.
func TestPinsTooBigForTheWindowNameThePinToDrop(t *testing.T) {
	builder := newTestBuilder(t, Options{MaxOutputTokens: 1000})
	input := sampleInput()
	input.ContextLength = 6000
	input.Pinned = []Pin{
		{ID: "r1", Text: "a short pin"},
		{ID: "r2", Text: strings.Repeat("a very long page of evidence. ", 2000)},
	}

	_, err := builder.Build(t.Context(), input)
	if !errors.Is(err, ErrPinnedEvidenceTooLarge) {
		t.Fatalf("pins that do not fit gave back %v, want the pinned-evidence error", err)
	}
	if !strings.Contains(err.Error(), "r2") {
		t.Errorf("the refusal does not name the pin to drop: %v", err)
	}
}

// TestAWindowWithNoRoomLeftIsRefused proves a model too small to hold the rules,
// the persona, the tools and the record is told so, rather than being sent a
// prompt it will refuse.
func TestAWindowWithNoRoomLeftIsRefused(t *testing.T) {
	builder := newTestBuilder(t, Options{MaxOutputTokens: 1000})
	input := sampleInput()
	input.ContextLength = 1200

	_, err := builder.Build(t.Context(), input)
	if !errors.Is(err, ErrNoRoomForTheRecord) {
		t.Fatalf("a model with no room gave back %v, want the no-room error", err)
	}
}

// TestAMemoryHintTooBigForTheWindowIsRefused proves the build says so when what
// must be in every prompt no longer fits, rather than sending the model a prompt
// it will refuse. Nothing is pinned here, so the refusal is about the room and
// not about a pin.
func TestAMemoryHintTooBigForTheWindowIsRefused(t *testing.T) {
	builder := newTestBuilder(t, Options{MaxOutputTokens: 100})
	input := sampleInput()
	input.ContextLength = 1600
	input.Messages = nil
	input.MemoryHint = []string{strings.Repeat("a remembered line. ", 200)}

	_, err := builder.Build(t.Context(), input)
	if !errors.Is(err, ErrNoRoomForTheRecord) {
		t.Fatalf("a memory hint too big for the window gave back %v, want the no-room error", err)
	}
}

// TestTheMemoryHintIsCappedAtThreeLines proves the hint stays the three lines
// the design promises, whatever the caller passes.
func TestTheMemoryHintIsCappedAtThreeLines(t *testing.T) {
	builder := newTestBuilder(t, Options{})
	input := sampleInput()
	input.MemoryHint = []string{"one", "two", "three", "four", "five"}

	request, err := builder.Build(t.Context(), input)
	if err != nil {
		t.Fatalf("cannot build the working context: %v", err)
	}
	whole := allMessageText(request)
	if !strings.Contains(whole, "three") {
		t.Errorf("the third line of the memory hint is missing:\n%s", whole)
	}
	if strings.Contains(whole, "four") {
		t.Errorf("the memory hint runs past %d lines:\n%s", contract.MemoryHintLines, whole)
	}
}

// roundsOfConversation makes a conversation of the given number of rounds, each
// one an assistant message asking for a tool and a user message carrying the
// result, with a result of about the given number of characters.
func roundsOfConversation(rounds int, resultSize int) []contract.Message {
	messages := []contract.Message{}
	for number := 1; number <= rounds; number++ {
		callID := fmt.Sprintf("call_%d", number)
		text := fmt.Sprintf("the result of round %d, ", number) + strings.Repeat("page text. ", resultSize/11)
		messages = append(messages,
			contract.Message{
				Role:      contract.RoleAssistant,
				Text:      fmt.Sprintf("Round %d.", number),
				ToolCalls: []contract.ToolCall{{ID: callID, Name: "read", Input: json.RawMessage(`{"path":"a"}`)}},
			},
			contract.Message{
				Role:        contract.RoleUser,
				ToolResults: []contract.ToolResult{{CallID: callID, Text: text}},
			},
		)
	}
	return messages
}

// resultsIn counts the tool results the working context holds.
func resultsIn(request contract.Request) int {
	counted := 0
	for _, message := range request.Messages {
		counted += len(message.ToolResults)
	}
	return counted
}

// allMessageText is everything below the cache line, joined.
func allMessageText(request contract.Request) string {
	parts := []string{}
	for _, message := range request.Messages {
		parts = append(parts, message.Text)
		for _, result := range message.ToolResults {
			parts = append(parts, result.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// TestAPinnedResultOnTheTableIsNotDuplicatedBelowIt proves resultsThatLeftTheTable
// recognises a "[pinned] r1:" label on the table and does not add a duplicate
// summary line for r1 beneath it.
func TestAPinnedResultOnTheTableIsNotDuplicatedBelowIt(t *testing.T) {
	builder := newTestBuilder(t, Options{})
	input := sampleInput()
	input.ContextLength = 200000
	input.Record.Work.Results = []contract.ResultLine{{
		ID: "r1", Summary: "important config", Pinned: true,
	}}
	input.Messages = []contract.Message{
		{
			Role:      contract.RoleAssistant,
			Text:      "Reading config.",
			ToolCalls: []contract.ToolCall{{ID: "call_1", Name: "read", Input: json.RawMessage(`{"path":"a"}`)}},
		},
		{
			Role: contract.RoleUser,
			ToolResults: []contract.ToolResult{{
				CallID: "call_1",
				Label:  "r1",
				Text:   "full config body",
			}},
		},
	}

	request, err := builder.Build(t.Context(), input)
	if err != nil {
		t.Fatalf("cannot build the working context: %v", err)
	}
	whole := allMessageText(request)
	if strings.Contains(whole, "- [pinned] r1") {
		t.Errorf("pinned result r1 was duplicated in recordResults even though it is on the table:\n%s", whole)
	}
}

// TestOverflowEvictsInChunksToKeepThePrefixCached proves that once a task
// overflows the window, the builder drops a chunk of oldest messages so the
// next turn keeps the exact same first message and preserves the KV cache.
func TestOverflowEvictsInChunksToKeepThePrefixCached(t *testing.T) {
	builder := newTestBuilder(t, Options{MaxOutputTokens: 1000})
	firstInput := sampleInput()
	firstInput.ContextLength = 9000
	firstInput.Messages = roundsOfConversation(30, 800)

	firstRequest, err := builder.Build(t.Context(), firstInput)
	if err != nil {
		t.Fatalf("first build failed: %v", err)
	}
	secondInput := firstInput
	secondInput.Messages = roundsOfConversation(31, 800)
	secondRequest, err := builder.Build(t.Context(), secondInput)
	if err != nil {
		t.Fatalf("second build failed: %v", err)
	}

	firstHead := firstAssistantText(firstRequest)
	secondHead := firstAssistantText(secondRequest)
	if firstHead == "" || firstHead != secondHead {
		t.Errorf("prefix shifted on the very next turn after eviction (%q -> %q), busting the KV cache",
			firstHead, secondHead)
	}
}

func firstAssistantText(request contract.Request) string {
	for _, message := range request.Messages {
		if message.Role == contract.RoleAssistant {
			return message.Text
		}
	}
	return ""
}

// TestLongReasoningEvictsOldTurnsBeforeOverflow proves echoed reasoning counts
// against the window budget so high-thinking turns evict older history instead
// of sending an oversized prompt the model refuses.
func TestLongReasoningEvictsOldTurnsBeforeOverflow(t *testing.T) {
	builder := newTestBuilder(t, Options{MaxOutputTokens: 1000})
	input := sampleInput()
	input.ContextLength = 6000
	messages := roundsOfConversation(10, 60)
	for i := range messages {
		if messages[i].Role == contract.RoleAssistant {
			messages[i].Reasoning = strings.Repeat("plan ", 300)
		}
	}
	input.Messages = messages

	request, err := builder.Build(t.Context(), input)
	if err != nil {
		t.Fatalf("cannot build the working context: %v", err)
	}
	kept := resultsIn(request)
	if kept == 0 || kept >= 10 {
		t.Fatalf("kept %d of 10 high-reasoning rounds in a 6k window, want some evicted", kept)
	}
	if EstimateRequestTokens(request)+1000 > input.ContextLength {
		t.Errorf("the built prompt is %d tokens plus 1000 output cap, over the %d window",
			EstimateRequestTokens(request), input.ContextLength)
	}
}

// TestLargeOutputCapIsCappedAtQuarterContextForWindowSizing proves a generous
// output_tokens_per_call setting never starves conversation room on a smaller
// local context window: window sizing caps reserved output headroom at 25%.
func TestLargeOutputCapIsCappedAtQuarterContextForWindowSizing(t *testing.T) {
	builder := newTestBuilder(t, Options{MaxOutputTokens: 48000})
	input := sampleInput()
	input.ContextLength = 65536
	input.Messages = roundsOfConversation(20, 4000)

	request, err := builder.Build(t.Context(), input)
	if err != nil {
		t.Fatalf("large output cap starved a 65k window: %v", err)
	}
	if kept := resultsIn(request); kept < 15 {
		t.Fatalf("kept only %d of 20 rounds in a 65k window with 48k output cap; reserved output headroom must be capped at ContextLength/4", kept)
	}
	reserved := input.ContextLength / 4
	if EstimateRequestTokens(request)+reserved > input.ContextLength {
		t.Errorf("built prompt %d + reserved %d exceeds context %d",
			EstimateRequestTokens(request), reserved, input.ContextLength)
	}
}

// TestOversizedNewestTurnIsKeptTruncatedInsteadOfDropped proves fitNewestFirst
// never silently drops 100% of messages when the newest turn alone exceeds
// room, keeping the newest turn cleanly truncated with its closing data marker.
func TestOversizedNewestTurnIsKeptTruncatedInsteadOfDropped(t *testing.T) {
	builder := newTestBuilder(t, Options{MaxOutputTokens: 1000})
	input := sampleInput()
	input.ContextLength = 6000
	huge := "BEGIN_FILE\n" + strings.Repeat("line of source code here.\n", 1500) + "END_FILE"
	input.Messages = []contract.Message{
		{
			Role:      contract.RoleAssistant,
			Text:      "Reading big.go.",
			Reasoning: strings.Repeat("thinking about big.go ", 400),
			ToolCalls: []contract.ToolCall{{ID: "call_big", Name: "read", Input: json.RawMessage(`{"path":"big.go"}`)}},
		},
		{
			Role:        contract.RoleUser,
			ToolResults: []contract.ToolResult{{CallID: "call_big", Label: "r9", Text: huge}},
		},
	}

	request, err := builder.Build(t.Context(), input)
	if err != nil {
		t.Fatalf("cannot build context with oversized newest turn: %v", err)
	}
	if kept := resultsIn(request); kept != 1 {
		t.Fatalf("expected newest oversized tool result to be kept truncated, got %d results", kept)
	}
	whole := allMessageText(request)
	for _, wanted := range []string{"BEGIN_FILE", truncatedNote, "--- end tool result, boundary " + builder.Boundary() + " ---"} {
		if !strings.Contains(whole, wanted) {
			t.Errorf("truncated newest turn is missing %q", wanted)
		}
	}
	if input.Messages[1].ToolResults[0].Text != huge {
		t.Error("truncating the newest turn mutated the caller's message slice")
	}
	if EstimateRequestTokens(request)+1000 > input.ContextLength {
		t.Errorf("truncated prompt %d + 1000 exceeds window %d", EstimateRequestTokens(request), input.ContextLength)
	}
}

// TestCoalescedTailEmitsOneUserMessageAfterConversation proves the per-task
// memory hint rides above the conversation and all mutable text tail sections
// coalesce into one single user message after the conversation.
func TestCoalescedTailEmitsOneUserMessageAfterConversation(t *testing.T) {
	builder := newTestBuilder(t, Options{})
	input := sampleInput()
	input.MemoryHint = []string{"keep tests green"}

	request, err := builder.Build(t.Context(), input)
	if err != nil {
		t.Fatalf("cannot build context: %v", err)
	}
	convEnd := -1
	for at, message := range request.Messages {
		if len(message.ToolResults) > 0 && message.ToolResults[0].CallID == "call_1" {
			convEnd = at
		}
	}
	if convEnd < 0 {
		t.Fatal("conversation tool result missing from prompt")
	}
	tail := request.Messages[convEnd+1:]
	if len(tail) != 1 {
		t.Fatalf("expected exactly 1 coalesced tail message after conversation, got %d", len(tail))
	}
	for _, wanted := range []string{recordSecondHalfHeading, recordResultsHeading, recordHeaderHeading, NextStepLine(input.Record)} {
		if !strings.Contains(tail[0].Text, wanted) {
			t.Errorf("coalesced tail message missing %q", wanted)
		}
	}
}
