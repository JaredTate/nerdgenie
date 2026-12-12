package repair_test

import (
	"encoding/json"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/repair"
)

func TestFindExtractsQwenXMLToolCalls(t *testing.T) {
	specs := []contract.ToolSpec{
		{Name: "read", Description: "Read a file."},
		{Name: "edit", Description: "Edit a file."},
	}
	reply := contract.Reply{
		Text: "Checking the code.\n<tool_call>\n<function=read>\n<parameter=path>\ninternal/loop/run.go\n</parameter>\n<parameter=limit>\n50\n</parameter>\n</function>\n</tool_call>",
	}

	result := repair.Find(reply, specs, 0)
	if result.Problem != "" {
		t.Fatalf("unexpected problem parsing Qwen XML tool call: %s", result.Problem)
	}
	if len(result.Calls) != 1 {
		t.Fatalf("got %d calls, want 1: %+v", len(result.Calls), result.Calls)
	}
	if result.Calls[0].Name != "read" {
		t.Errorf("got tool name %q, want read", result.Calls[0].Name)
	}
	var args map[string]any
	if err := json.Unmarshal(result.Calls[0].Input, &args); err != nil {
		t.Fatalf("arguments are not valid JSON: %v (%s)", err, result.Calls[0].Input)
	}
	if args["path"] != "internal/loop/run.go" {
		t.Errorf("got path %v, want internal/loop/run.go", args["path"])
	}
	if args["limit"] != "50" && args["limit"] != float64(50) {
		t.Errorf("got limit %v, want 50", args["limit"])
	}
	if result.Text != "Checking the code." {
		t.Errorf("got remaining text %q, want Checking the code.", result.Text)
	}
}

func TestFindAcceptsParametersFieldInJSONToolCalls(t *testing.T) {
	specs := []contract.ToolSpec{{Name: "read", Description: "Read a file."}}
	reply := contract.Reply{
		Text: `<tool_call>{"name": "read", "parameters": {"path": "README.md"}}</tool_call>`,
	}

	result := repair.Find(reply, specs, 0)
	if result.Problem != "" {
		t.Fatalf("unexpected problem: %s", result.Problem)
	}
	if len(result.Calls) != 1 {
		t.Fatalf("got %d calls, want 1", len(result.Calls))
	}
	var args map[string]string
	if err := json.Unmarshal(result.Calls[0].Input, &args); err != nil {
		t.Fatalf("invalid JSON arguments: %v", err)
	}
	if args["path"] != "README.md" {
		t.Errorf("got path %q, want README.md", args["path"])
	}
}

func TestFindStripsLeadingThoughtBeforeOrphanClosingThinkTag(t *testing.T) {
	specs := []contract.ToolSpec{{Name: "read", Description: "Read a file."}}
	reply := contract.Reply{
		Text: "Let me think: maybe call read(\"wrong.go\") first.\n</think>\nHere is the clean answer.",
	}

	result := repair.Find(reply, specs, 0)
	if result.Problem != "" {
		t.Fatalf("unexpected problem: %s", result.Problem)
	}
	if len(result.Calls) != 0 {
		t.Fatalf("got %d calls from hidden thinking text, want 0", len(result.Calls))
	}
	if result.Text != "Here is the clean answer." {
		t.Errorf("got text %q, want only text after orphan </think>", result.Text)
	}
}
