// Whole-program continuity and long-term memory test: drives the real compiled
// nerdgenie binary over its Unix socket through a real build task, a trivial
// zero-edit chat, a follow-up fix task, and live memory search/browse/save.
package functional

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

func memoryContinuityScript(work string) testkit.Script {
	aircraftPath := filepath.Join(work, "Flight Simulator", "src", "aircraft.js")
	writeAircraft := contract.ToolCall{
		ID:   "call-write-aircraft",
		Name: contract.ToolWrite,
		Input: json.RawMessage(`{"path":` + quotedForJSON(aircraftPath) +
			`,"content":"export const model = 'Cessna 172';\n"}`),
	}
	searchMemory := contract.ToolCall{
		ID:    "call-mem-search",
		Name:  contract.ToolMemory,
		Input: json.RawMessage(`{"action":"search","query":"Cessna"}`),
	}
	getEpisode := contract.ToolCall{
		ID:    "call-mem-get",
		Name:  contract.ToolMemory,
		Input: json.RawMessage(`{"action":"get","name":"ep:1"}`),
	}
	savePref := contract.ToolCall{
		ID:    "call-mem-save",
		Name:  contract.ToolMemory,
		Input: json.RawMessage(`{"action":"save","text":"Always keep the Cessna high-wing dihedral accurate.","source":"the user","kind":"user"}`),
	}

	return testkit.Script{
		Name:          "local",
		ContextLength: 32768,
		Steps: []testkit.Step{
			// Task 1: write aircraft.js and report local port 18499.
			{
				Text:      "Creating the Cessna 172 aircraft file.",
				Finish:    contract.FinishToolCalls,
				ToolCalls: []contract.ToolCall{writeAircraft},
				Usage:     contract.Usage{InputTokens: 400, OutputTokens: 30},
			},
			{
				Text:   "Flight Simulator is built in " + filepath.Join(work, "Flight Simulator") + " and live at http://localhost:18499/.",
				Finish: contract.FinishEnd,
				Usage:  contract.Usage{InputTokens: 500, OutputTokens: 30},
			},
			// Task 2: trivial zero-edit plain reply that must NOT evict Task 1's folder/port.
			{
				Text:   "Opened it for you.",
				Finish: contract.FinishEnd,
				Usage:  contract.Usage{InputTokens: 500, OutputTokens: 10},
			},
			// Task 3: follow-up uses memory search, get ep:1, and save user pref.
			{
				Text:      "Checking saved memory for the flight simulator receipt.",
				Finish:    contract.FinishToolCalls,
				ToolCalls: []contract.ToolCall{searchMemory, getEpisode, savePref},
				Usage:     contract.Usage{InputTokens: 600, OutputTokens: 40},
			},
			{
				Text:   "Confirmed Flight Simulator folder and port 18499 from both recent work and live memory.",
				Finish: contract.FinishEnd,
				Usage:  contract.Usage{InputTokens: 700, OutputTokens: 30},
			},
		},
	}
}

func TestMemoryContinuityAcrossTrivialChatAndLiveMemoryTool(t *testing.T) {
	agent := startTheAgentWorkingIn(t, memoryContinuityScript)
	screen := agent.attach(t)

	// Task 1: build Flight Simulator.
	screen.send(t, contract.SocketEnvelope{Type: contract.SocketMessage, Text: "Build Flight Simulator V2 with a Cessna 172"})
	reply1 := screen.waitFor(t, contract.SocketReply, 90*time.Second)
	if !strings.Contains(reply1.Text, "18499") {
		t.Fatalf("task 1 reply unexpected: %q", reply1.Text)
	}

	// Task 2: trivial no-edit follow-up.
	screen.send(t, contract.SocketEnvelope{Type: contract.SocketMessage, Text: "open the flight sim"})
	_ = screen.waitFor(t, contract.SocketReply, 90*time.Second)

	// Task 3: real fix follow-up.
	screen.send(t, contract.SocketEnvelope{Type: contract.SocketMessage, Text: "the cessna looks wrong, check memory and fix it"})
	reply3 := screen.waitFor(t, contract.SocketReply, 90*time.Second)
	if !strings.Contains(reply3.Text, "18499") {
		t.Fatalf("task 3 reply unexpected: %q", reply3.Text)
	}

	requests := agent.model.Requests()
	task3Requests := []string{}
	for _, asked := range requests {
		body := string(asked.Body)
		if strings.Contains(body, "the cessna looks wrong, check memory and fix it") {
			task3Requests = append(task3Requests, body)
		}
	}
	if len(task3Requests) < 2 {
		t.Fatalf("expected at least 2 model requests for Task 3 (total=%d), got %d", len(requests), len(task3Requests))
	}
	task3FirstPrompt := task3Requests[0]
	for _, want := range []string{"Flight Simulator", "aircraft.js", "18499"} {
		if !strings.Contains(task3FirstPrompt, want) {
			t.Errorf("Task 3 Turn 1 prompt lost %q after trivial Task 2:\n%s", want, task3FirstPrompt)
		}
	}
	task3SecondPrompt := task3Requests[1]
	for _, want := range []string{"ep:1", "written down, from the user"} {
		if !strings.Contains(task3SecondPrompt, want) {
			t.Errorf("Task 3 Turn 2 prompt missing live memory tool output %q:\n%s", want, task3SecondPrompt)
		}
	}
}
