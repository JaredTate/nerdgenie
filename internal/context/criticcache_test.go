package context

import (
	"context"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// TestPictureOnlyUserMessageDoesNotDropTextAsOrphan proves that a user message
// carrying text alongside picture-only ToolResults (CallID == "") keeps its
// text in the built request instead of being silently dropped by
// withoutOrphanResults.
func TestPictureOnlyUserMessageDoesNotDropTextAsOrphan(t *testing.T) {
	builder := newGoldenBuilder(t)
	request, err := builder.Build(context.Background(), BuildInput{
		ContextLength: 32000,
		Messages: []contract.Message{
			{
				Role: contract.RoleUser,
				Text: "Task goal:\nbuild the flight simulator HUD\nDone lines:\n- HUD renders cleanly",
				ToolResults: []contract.ToolResult{
					{Label: "r2", Picture: "c2hvdC1vbmU="},
				},
			},
			{Role: contract.RoleUser, Text: "Inspect the screenshot."},
		},
	})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	foundGoal := false
	foundPicture := false
	for _, msg := range request.Messages {
		if strings.Contains(msg.Text, "Task goal:") && strings.Contains(msg.Text, "HUD renders cleanly") {
			foundGoal = true
		}
		for _, res := range msg.ToolResults {
			if res.Picture == "c2hvdC1vbmU=" {
				foundPicture = true
			}
		}
	}
	if !foundGoal {
		t.Fatalf("Build silently dropped Messages[0] containing Task goal; got messages: %#v", request.Messages)
	}
	if !foundPicture {
		t.Fatalf("Build did not carry the screenshot in the closing pictures message")
	}
}

// TestEmptyTaskIDDoesNotResetEvictionWatermark proves that an auxiliary call
// with no task ID (such as visual critic, review, or rethink) does not wipe
// the active task's chunk-eviction watermark.
func TestEmptyTaskIDDoesNotResetEvictionWatermark(t *testing.T) {
	builder := newGoldenBuilder(t)
	big := strings.Repeat("word ", 600)
	history := []contract.Message{
		{Role: contract.RoleUser, Text: "first " + big},
		{Role: contract.RoleAssistant, Text: "second " + big},
		{Role: contract.RoleUser, Text: "third " + big},
		{Role: contract.RoleAssistant, Text: "fourth " + big},
		{Role: contract.RoleUser, Text: "fifth " + big},
	}
	taskRec := contract.Record{
		Header: contract.Header{Kind: contract.RecordTask, ID: "42"},
		Goal:   contract.Goal{Ask: "long task"},
	}

	// First build overflows and establishes an eviction watermark for task 42.
	first, err := builder.Build(context.Background(), BuildInput{
		ContextLength: 7500,
		Record:        taskRec,
		Messages:      history,
	})
	if err != nil {
		t.Fatalf("first Build failed: %v", err)
	}
	// Find the first history message kept after overflow eviction.
	firstKept := ""
	for _, m := range first.Messages {
		if strings.Contains(m.Text, "word word") {
			firstKept = m.Text
			break
		}
	}
	if firstKept == "" || strings.HasPrefix(firstKept, "first ") {
		t.Fatalf("expected overflow eviction to drop oldest history message, kept %q", firstKept[:min(len(firstKept), 40)])
	}

	// Auxiliary call with empty Record.Header.ID must NOT reset task 42's watermark.
	if _, err := builder.Build(context.Background(), BuildInput{
		ContextLength: 32000,
		Messages:      []contract.Message{{Role: contract.RoleUser, Text: "visual critic check"}},
	}); err != nil {
		t.Fatalf("auxiliary Build failed: %v", err)
	}

	// Next turn of task 42 with one tiny extra message must keep the exact same
	// first kept message (same eviction watermark), not shift back to an older message.
	nextHistory := append(append([]contract.Message(nil), history...), contract.Message{Role: contract.RoleAssistant, Text: "tiny follow-up"})
	second, err := builder.Build(context.Background(), BuildInput{
		ContextLength: 7500,
		Record:        taskRec,
		Messages:      nextHistory,
	})
	if err != nil {
		t.Fatalf("second Build failed: %v", err)
	}
	secondKept := ""
	for _, m := range second.Messages {
		if strings.Contains(m.Text, "word word") {
			secondKept = m.Text
			break
		}
	}
	if secondKept != firstKept {
		t.Fatalf("auxiliary empty-taskID Build reset eviction watermark: first kept %q, second kept %q",
			firstKept[:min(len(firstKept), 30)], secondKept[:min(len(secondKept), 30)])
	}
}

// TestSettingNameMidTaskDoesNotBustStablePrefix proves that setting Goal.Name
// mid-task moves Name: into Body rather than mutating Stable above the
// conversation.
func TestSettingNameMidTaskDoesNotBustStablePrefix(t *testing.T) {
	before := contract.Record{
		Header: contract.Header{Kind: contract.RecordTask, ID: "10"},
		Goal:   contract.Goal{Ask: "build a simulator"},
	}
	after := before
	after.Goal.Name = "Flight Simulator"
	p1 := splitRecord(before)
	p2 := splitRecord(after)
	if p1.Stable != p2.Stable {
		t.Fatalf("setting Goal.Name changed Stable:\nbefore: %q\nafter:  %q", p1.Stable, p2.Stable)
	}
	if !strings.Contains(p2.Body, "Name: Flight Simulator") {
		t.Fatalf("expected Name: Flight Simulator in Body, got:\n%s", p2.Body)
	}
}

// TestWhatIsKnownSitsBeforePerTask proves that whatIsKnown sits before perTask
// so auxiliary tools-off calls and sibling tasks in a job share its KV cache.
func TestWhatIsKnownSitsBeforePerTask(t *testing.T) {
	builder := newGoldenBuilder(t)
	request, err := builder.Build(context.Background(), BuildInput{
		ContextLength: 32000,
		JobSummary:    "# job 1",
		Record: contract.Record{
			Header: contract.Header{Kind: contract.RecordTask, ID: "10"},
			Goal:   contract.Goal{Ask: "build sim"},
		},
		Messages: []contract.Message{{Role: contract.RoleUser, Text: "build sim"}},
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	knownIdx, jobIdx := -1, -1
	for i, m := range request.Messages {
		switch {
		case strings.HasPrefix(m.Text, whatIsKnownHeading):
			knownIdx = i
		case strings.HasPrefix(m.Text, jobHeading):
			jobIdx = i
		}
	}
	if knownIdx < 0 || jobIdx < 0 {
		t.Fatalf("missing expected messages: known=%d job=%d", knownIdx, jobIdx)
	}
	if knownIdx > jobIdx {
		t.Errorf("whatIsKnown (%d) must sit before perTask/job (%d) for cross-task KV cache reuse", knownIdx, jobIdx)
	}
}

// TestAuxiliaryPreservesRulesStablePrefixAndSkipsEvictionAndTail proves that an
// Auxiliary call carrying a Record with Rules keeps parts.Stable byte-identical
// to the working call, uses MaxToolsOffPicturesShown, and omits the record tail.
func TestAuxiliaryPreservesRulesStablePrefixAndSkipsEvictionAndTail(t *testing.T) {
	builder := newGoldenBuilder(t)
	taskRec := contract.Record{
		Header: contract.Header{Kind: contract.RecordTask, ID: "99", Status: contract.StatusRunning},
		Goal:   contract.Goal{Ask: "build a clean dashboard"},
		Rules:  contract.Rules{Corrections: []contract.Correction{{ID: "c1", Text: "use metric units everywhere"}}},
		Work:   contract.Work{Plan: []contract.PlanStep{{Number: 1, Text: "render HUD"}}},
	}
	working, err := builder.Build(context.Background(), BuildInput{
		ContextLength: 32000,
		Record:        taskRec,
		Messages:      []contract.Message{{Role: contract.RoleUser, Text: "build a clean dashboard"}},
	})
	if err != nil {
		t.Fatalf("working Build failed: %v", err)
	}
	aux, err := builder.Build(context.Background(), BuildInput{
		ContextLength: 32000,
		Auxiliary:     true,
		Record:        taskRec,
		Messages: []contract.Message{{
			Role: contract.RoleUser,
			Text: "critic check",
			ToolResults: []contract.ToolResult{
				{Label: "r1", Picture: "pic1"},
				{Label: "r2", Picture: "pic2"},
				{Label: "r3", Picture: "pic3"},
			},
		}},
	})
	if err != nil {
		t.Fatalf("auxiliary Build failed: %v", err)
	}
	workingStable := theMessageHeaded(working, recordFirstHalfHeading)
	auxStable := theMessageHeaded(aux, recordFirstHalfHeading)
	if workingStable == "" || workingStable != auxStable {
		t.Fatalf("auxiliary stable prefix diverged from working:\n--- working ---\n%s\n--- aux ---\n%s", workingStable, auxStable)
	}
	if !strings.Contains(auxStable, "use metric units everywhere") {
		t.Errorf("auxiliary stable prefix dropped Record.Rules correction:\n%s", auxStable)
	}
	if body := theMessageHeaded(aux, recordSecondHalfHeading); body != "" {
		t.Errorf("auxiliary call unexpectedly emitted a record body tail:\n%s", body)
	}
	if header := theMessageHeaded(aux, recordHeaderHeading); header != "" {
		t.Errorf("auxiliary call unexpectedly emitted a record header tail:\n%s", header)
	}
	pictures := 0
	for _, message := range aux.Messages {
		for _, result := range message.ToolResults {
			if result.Picture != "" {
				pictures++
			}
		}
	}
	if pictures != MaxToolsOffPicturesShown {
		t.Errorf("auxiliary call kept %d pictures, want MaxToolsOffPicturesShown (%d)", pictures, MaxToolsOffPicturesShown)
	}
}
