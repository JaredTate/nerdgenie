package repair_test

import (
	"encoding/json"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/repair"
)

func TestStripThinkingRemovesBlocksAndOrphanClose(t *testing.T) {
	if got := repair.StripThinking("<think>VERDICT: PASS</think>\n- bad fog\nVERDICT: FAIL"); got != "- bad fog\nVERDICT: FAIL" {
		t.Fatalf("StripThinking got %q", got)
	}
	if got := repair.StripThinking("internal thought\n</think>\nActual answer."); got != "Actual answer." {
		t.Fatalf("StripThinking orphan close got %q", got)
	}
}

func TestBareXMLFunctionBlockAndTypedParametersParse(t *testing.T) {
	specs := []contract.ToolSpec{
		{
			Name: "browser_act",
			Fields: []contract.ToolField{
				{Name: "intent", Type: "string"},
				{Name: "steps", Type: "array"},
			},
		},
		{
			Name: "browser_click",
			Fields: []contract.ToolField{
				{Name: "x", Type: "integer"},
				{Name: "y", Type: "integer"},
			},
		},
	}
	// Bare <function=...> without <tool_call> wrapper, plus typed int and array params.
	reply := contract.Reply{
		Text: `<function=browser_click><parameter=x>512</parameter><parameter=y>384</parameter></function>`,
	}
	found := repair.Find(reply, specs, 0)
	if len(found.Calls) != 1 || found.Calls[0].Name != "browser_click" {
		t.Fatalf("expected bare <function=...> to parse 1 call, got %+v", found)
	}
	var args map[string]any
	if err := json.Unmarshal(found.Calls[0].Input, &args); err != nil {
		t.Fatalf("unmarshal args: %v", err)
	}
	if _, ok := args["x"].(float64); !ok {
		t.Fatalf("expected integer parameter x to decode as number, got %T (%v)", args["x"], args["x"])
	}
}
