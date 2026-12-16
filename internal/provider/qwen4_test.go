package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/provider"
)

func TestOpenAIStreamReadsSplitToolNamesReasoningAliasAndStandaloneTimings(t *testing.T) {
	streamBody := "" +
		`data: {"choices":[{"delta":{"reasoning":"pondering"}}],"timings":null}` + "\n\n" +
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_9","function":{"name":"brow","arguments":""}}]}}]}` + "\n\n" +
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"name":"ser_open","arguments":"{\"url\":\"http://127.0.0.1\"}"}}]}}]}` + "\n\n" +
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n" +
		`data: {"choices":[],"timings":{"cache_n":4096,"prompt_n":512,"prompt_per_second":2500.5,"predicted_per_second":118.4}}` + "\n\n" +
		"data: [DONE]\n\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, streamBody)
	}))
	defer srv.Close()

	unseenCount := 0
	options, _ := testOptions(t, newTestClock())
	options.Unseen = func(characters int) { unseenCount += characters }

	model, err := provider.New(contract.ModelAlias{
		Name:          contract.LocalModelAlias,
		Provider:      contract.ProviderOpenAI,
		BaseAddress:   srv.URL + "/v1",
		ModelName:     "qwen4-35b-a3b",
		ContextLength: 131072,
	}, options)
	if err != nil {
		t.Fatalf("creating provider failed: %v", err)
	}

	reply, err := model.Send(context.Background(), requestWithEverything(), nil)
	if err != nil {
		t.Fatalf("sending request failed: %v", err)
	}
	if len(reply.ToolCalls) != 1 || reply.ToolCalls[0].Name != "browser_open" {
		t.Fatalf("got tool calls %+v, want one call named browser_open", reply.ToolCalls)
	}
	if reply.Usage.CachedInputTokens != 4096 {
		t.Errorf("got cached tokens %d, want 4096 from standalone timings chunk", reply.Usage.CachedInputTokens)
	}
	if reply.Usage.OutputTokensPerSecond < 100 {
		t.Errorf("got output speed %.1f, want 118.4 from standalone timings chunk", reply.Usage.OutputTokensPerSecond)
	}
	if unseenCount < len("pondering") {
		t.Errorf("got unseen count %d, want reasoning alias counted", unseenCount)
	}
}

func slowPrefillServer(t *testing.T) (*httptest.Server, <-chan struct{}, chan<- struct{}) {
	t.Helper()
	release := make(chan struct{})
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/props" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		close(entered)
		select {
		case <-release:
		case <-request.Context().Done():
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"ready\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	return server, entered, release
}

func TestOpenAIPrefillLongerThanOneMinuteDoesNotStall(t *testing.T) {
	server, entered, release := slowPrefillServer(t)
	defer server.Close()

	clock := newTestClock()
	options, _ := testOptions(t, clock)
	model, err := provider.New(contract.ModelAlias{
		Name:          contract.LocalModelAlias,
		Provider:      contract.ProviderOpenAI,
		BaseAddress:   server.URL + "/v1",
		ModelName:     "qwen4-35b-a3b",
		ContextLength: 131072,
	}, options)
	if err != nil {
		t.Fatalf("creating provider failed: %v", err)
	}

	request := requestWithEverything()
	request.Messages = append(request.Messages, contract.Message{
		Role: contract.RoleUser,
		Text: strings.Repeat("context line for a long prompt prefill\n", 600),
	})

	done := sendInBackground(model, request)
	<-entered
	waitForSleeper(t, clock, 1)
	clock.Advance(90 * time.Second)
	close(release)

	got := waitForResult(t, done)
	if errors.Is(got.err, contract.ErrStalledStream) {
		t.Fatalf("90s prefill before first byte was killed as a stalled stream: %v", got.err)
	}
	if got.err != nil {
		t.Fatalf("request failed after slow prefill: %v", got.err)
	}
	if got.reply.Text != "ready" {
		t.Errorf("got reply %q, want ready", got.reply.Text)
	}
}

// TestLocalOpenAISendsReasoningBudgetForThinkLevels proves local llama-server
// calls bound their thinking tokens per think level and never spend more than
// half of max_completion_tokens on thinking, while leaving cloud APIs untouched.
func TestLocalOpenAISendsReasoningBudgetForThinkLevels(t *testing.T) {
	cases := []struct {
		name        string
		level       contract.Think
		outputCap   int
		wantBudget  int
		wantPresent bool
	}{
		{"low", contract.ThinkLow, 16384, 2048, true},
		{"medium", contract.ThinkMedium, 16384, 4096, true},
		{"high at 16k reserves half", contract.ThinkHigh, 16384, 8192, true},
		{"high at 32k gets full 16k", contract.ThinkHigh, 32768, 16384, true},
		{"xhigh at 48k gets full 32k", contract.ThinkXHigh, 49152, 32768, true},
		{"xhigh at 32k reserves 8k output tail", contract.ThinkXHigh, 32768, 24576, true},
		{"clamped to half output cap", contract.ThinkHigh, 4096, 2048, true},
		{"max unrestricted", contract.ThinkMax, 16384, 0, false},
		{"off disabled", contract.ThinkOff, 16384, 0, false},
	}
	for _, check := range cases {
		t.Run(check.name, func(t *testing.T) {
			var captured map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
				_ = json.NewDecoder(incoming.Body).Decode(&captured)
				writer.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()

			options, _ := testOptions(t, newTestClock())
			model, err := provider.New(contract.ModelAlias{
				Name: contract.LocalModelAlias, Provider: contract.ProviderOpenAI,
				BaseAddress: server.URL + "/v1", ModelName: "qwen4-35b-a3b", ContextLength: 131072, Think: check.level,
			}, options)
			if err != nil {
				t.Fatalf("creating provider failed: %v", err)
			}
			request := requestWithEverything()
			request.MaxOutputTokens = check.outputCap
			if _, err := model.Send(t.Context(), request, nil); err != nil {
				t.Fatalf("Send failed: %v", err)
			}
			raw, present := captured["reasoning_budget_tokens"]
			if present != check.wantPresent {
				t.Fatalf("reasoning_budget_tokens present=%v (%v), want %v", present, raw, check.wantPresent)
			}
			if check.wantPresent && int(raw.(float64)) != check.wantBudget {
				t.Errorf("reasoning_budget_tokens = %v, want %d", raw, check.wantBudget)
			}
		})
	}
}

// TestOpenAIRetriesWithoutUnsupportedReasoningEffort proves that when a server
// chat template rejects a reasoning_effort level (such as Qwen4 rejecting
// "medium" because its template only supports low/high/xhigh), the provider
// falls back cleanly instead of failing the turn with HTTP 400.
func TestOpenAIRetriesWithoutUnsupportedReasoningEffort(t *testing.T) {
	var seen []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
		if incoming.URL.Path == "/props" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(incoming.Body).Decode(&body)
		seen = append(seen, body)
		if body["reasoning_effort"] == "medium" {
			writer.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(writer, `{"error":{"code":400,"message":"reasoning_effort \"medium\" is not supported by the chat template, supported levels: low, high, xhigh","type":"invalid_request_error"}}`)
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"checked\",\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	options, _ := testOptions(t, newTestClock())
	model, err := provider.New(contract.ModelAlias{
		Name: contract.LocalModelAlias, Provider: contract.ProviderOpenAI,
		BaseAddress: server.URL + "/v1", ModelName: "qwen4-35b-a3b", ContextLength: 131072, Think: contract.ThinkMedium,
	}, options)
	if err != nil {
		t.Fatalf("creating provider failed: %v", err)
	}
	reply, err := model.Send(t.Context(), requestWithEverything(), nil)
	if err != nil {
		t.Fatalf("Send failed after unsupported reasoning_effort: %v", err)
	}
	if reply.Text != "done" {
		t.Errorf("got reply %q, want done", reply.Text)
	}
	if len(seen) != 2 {
		t.Fatalf("expected 2 HTTP attempts (400 then fallback), got %d", len(seen))
	}
	if got := seen[1]["reasoning_effort"]; got != "low" {
		t.Errorf("fallback reasoning_effort = %v, want low", got)
	}
	if got := seen[1]["reasoning_budget_tokens"]; got == nil {
		t.Errorf("fallback request dropped reasoning_budget_tokens")
	}
}

// runFallbackCase exercises one 400-then-fallback sequence against a stub server.
func runFallbackCase(t *testing.T, level contract.Think, errorBody string) ([]map[string]any, error) {
	t.Helper()
	var seen []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
		if incoming.URL.Path == "/props" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(incoming.Body).Decode(&body)
		seen = append(seen, body)
		if len(seen) == 1 {
			writer.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(writer, errorBody)
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	options, _ := testOptions(t, newTestClock())
	model, err := provider.New(contract.ModelAlias{
		Name: contract.LocalModelAlias, Provider: contract.ProviderOpenAI,
		BaseAddress: server.URL + "/v1", ModelName: "qwen4-35b-a3b", ContextLength: 131072, Think: level,
	}, options)
	if err != nil {
		t.Fatalf("creating provider failed: %v", err)
	}
	_, err = model.Send(t.Context(), requestWithEverything(), nil)
	return seen, err
}

// TestOpenAIStripsReasoningEffortWhenServerListsNoSupportedLevels proves that
// even when an OpenAI-compatible server rejects reasoning_effort without naming
// supported levels, the fallback omits reasoning_effort and succeeds cleanly,
// while unrelated 400 errors are not retried.
func TestOpenAIStripsReasoningEffortWhenServerListsNoSupportedLevels(t *testing.T) {
	cases := []struct {
		name         string
		level        contract.Think
		errorBody    string
		wantAttempts int
		wantFallback any
		wantErr      bool
	}{
		{"max falls back to xhigh when listed", contract.ThinkMax, `{"error":{"message":"reasoning_effort invalid; supported levels: low, high, xhigh"}}`, 2, "xhigh", false},
		{"no supported list strips reasoning_effort", contract.ThinkHigh, `{"error":{"message":"unknown field reasoning_effort"}}`, 2, nil, false},
		{"unrelated 400 is not retried", contract.ThinkHigh, `{"error":{"message":"messages cannot be empty"}}`, 1, nil, true},
	}
	for _, check := range cases {
		t.Run(check.name, func(t *testing.T) {
			seen, err := runFallbackCase(t, check.level, check.errorBody)
			if (err != nil) != check.wantErr {
				t.Fatalf("Send err = %v, wantErr=%v", err, check.wantErr)
			}
			if len(seen) != check.wantAttempts {
				t.Fatalf("attempts = %d, want %d", len(seen), check.wantAttempts)
			}
			if check.wantAttempts == 2 && seen[1]["reasoning_effort"] != check.wantFallback {
				t.Errorf("fallback reasoning_effort = %v, want %v", seen[1]["reasoning_effort"], check.wantFallback)
			}
		})
	}
}

// TestOpenAIStreamAbortsVerbatimRepetitionLoopAndRetries proves that if a
// model falls into a verbatim text-repetition loop (as local models can at
// long contexts), the stream reader cuts it short with a retryable error so
// WithRetries retries cleanly instead of burning 16k tokens.
func TestOpenAIStreamAbortsVerbatimRepetitionLoopAndRetries(t *testing.T) {
	paragraph := "The two pictures are the diagnosis, and they read clearly: a chrome nose-gear strut dead ahead and a black wall across the middle. "
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
		if incoming.URL.Path == "/props" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		attempts++
		writer.Header().Set("Content-Type", "text/event-stream")
		if attempts == 1 {
			for range 12 {
				payload, _ := json.Marshal(paragraph)
				fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", payload)
			}
			fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"recovered cleanly\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()

	clock := newTestClock()
	options, _ := testOptions(t, clock)
	base, err := provider.New(contract.ModelAlias{
		Name: contract.LocalModelAlias, Provider: contract.ProviderOpenAI,
		BaseAddress: server.URL + "/v1", ModelName: "qwen4-35b-a3b", ContextLength: 131072,
	}, options)
	if err != nil {
		t.Fatalf("creating provider failed: %v", err)
	}
	model := provider.WithRetries(base, options)
	done := sendInBackground(model, requestWithEverything())
	waitForSleeper(t, clock, 1)
	clock.Advance(5 * time.Second)
	got := waitForResult(t, done)
	if got.err != nil {
		t.Fatalf("Send failed after repetition retry: %v", got.err)
	}
	if got.reply.Text != "recovered cleanly" || attempts != 2 {
		t.Errorf("got reply=%q attempts=%d, want recovered cleanly in 2 attempts", got.reply.Text, attempts)
	}
}

// TestOpenAIStreamAllowsNormalProseAndRepeatedDividers proves the repetition
// guard does not false-trigger on horizontal rules or normal long output.
func TestOpenAIStreamAllowsNormalProseAndRepeatedDividers(t *testing.T) {
	divider := strings.Repeat("-", 90) + "\n"
	content := strings.Repeat(divider, 8) + "Final summary line with unique content."
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
		if incoming.URL.Path == "/props" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		payload, _ := json.Marshal(content)
		fmt.Fprintf(writer, "data: {\"choices\":[{\"delta\":{\"content\":%s},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", payload)
	}))
	defer server.Close()

	options, _ := testOptions(t, newTestClock())
	model, err := provider.New(contract.ModelAlias{
		Name: contract.LocalModelAlias, Provider: contract.ProviderOpenAI,
		BaseAddress: server.URL + "/v1", ModelName: "qwen4-35b-a3b", ContextLength: 131072,
	}, options)
	if err != nil {
		t.Fatalf("creating provider failed: %v", err)
	}
	reply, err := model.Send(t.Context(), requestWithEverything(), nil)
	if err != nil {
		t.Fatalf("divider prose was wrongly rejected as a repetition loop: %v", err)
	}
	if !strings.Contains(reply.Text, "Final summary line") {
		t.Errorf("unexpected reply text: %q", reply.Text)
	}
}

// TestLocalOpenAIThinkCapPreservesEffortAndCapsBudget proves that on a local
// llama-server, tools-off auxiliary calls (ThinkCap=low) keep reasoning_effort
// identical to the session's high/xhigh effort so Qwen4's token #5 never shifts
// and busts the KV cache, while capping reasoning_budget_tokens at the low cap.
func TestLocalOpenAIThinkCapPreservesEffortAndCapsBudget(t *testing.T) {
	for _, session := range []contract.Think{contract.ThinkHigh, contract.ThinkXHigh} {
		t.Run(string(session), func(t *testing.T) {
			var captured map[string]any
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
				if incoming.URL.Path == "/props" {
					writer.WriteHeader(http.StatusNotFound)
					return
				}
				_ = json.NewDecoder(incoming.Body).Decode(&captured)
				writer.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"VERDICT: PASS\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			}))
			defer server.Close()

			options, _ := testOptions(t, newTestClock())
			model, err := provider.New(contract.ModelAlias{
				Name: contract.LocalModelAlias, Provider: contract.ProviderOpenAI,
				BaseAddress: server.URL + "/v1", ModelName: "qwen4-35b-a3b", ContextLength: 131072, Think: session,
			}, options)
			if err != nil {
				t.Fatalf("creating provider failed: %v", err)
			}
			req := requestWithEverything()
			req.MaxOutputTokens = 49152
			req.ToolsOff = true
			req.Think = session
			req.ThinkCap = contract.ThinkLow
			if _, err := model.Send(t.Context(), req, nil); err != nil {
				t.Fatalf("Send failed: %v", err)
			}
			if got := captured["reasoning_effort"]; got != string(session) {
				t.Errorf("reasoning_effort = %v, want %q so KV cache prefix stays intact", got, session)
			}
			if got, ok := captured["reasoning_budget_tokens"].(float64); !ok || int(got) != 2048 {
				t.Errorf("reasoning_budget_tokens = %v, want 2048 (ThinkLow budget cap)", captured["reasoning_budget_tokens"])
			}
		})
	}
}

// TestLocalOpenAIEchoesAssistantReasoningContent proves the stream reader
// captures reasoning_content into Reply.Reasoning and local requests echo
// assistant Message.Reasoning back on the wire for interleaved thinking.
func TestLocalOpenAIEchoesAssistantReasoningContent(t *testing.T) {
	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
		if incoming.URL.Path == "/props" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewDecoder(incoming.Body).Decode(&captured)
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer,
			"data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"checking terrain slope\"}}]}\n\n"+
				"data: {\"choices\":[{\"delta\":{\"content\":\"fixed\"},\"finish_reason\":\"stop\"}]}\n\n"+
				"data: [DONE]\n\n")
	}))
	defer server.Close()

	options, _ := testOptions(t, newTestClock())
	model, err := provider.New(contract.ModelAlias{
		Name: contract.LocalModelAlias, Provider: contract.ProviderOpenAI,
		BaseAddress: server.URL + "/v1", ModelName: "qwen4-35b-a3b", ContextLength: 131072, Think: contract.ThinkXHigh,
	}, options)
	if err != nil {
		t.Fatalf("creating provider failed: %v", err)
	}
	req := requestWithEverything()
	req.Messages = append(req.Messages,
		contract.Message{Role: contract.RoleAssistant, Text: "step one", Reasoning: "prior chain of thought"},
		contract.Message{Role: contract.RoleUser, Text: "continue"},
	)
	reply, err := model.Send(t.Context(), req, nil)
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	if reply.Reasoning != "checking terrain slope" {
		t.Errorf("reply.Reasoning = %q, want %q", reply.Reasoning, "checking terrain slope")
	}
	msgs, _ := captured["messages"].([]any)
	foundEcho := false
	for _, raw := range msgs {
		m, _ := raw.(map[string]any)
		if m["role"] == "assistant" && m["reasoning_content"] == "prior chain of thought" {
			foundEcho = true
		}
	}
	if !foundEcho {
		t.Errorf("assistant reasoning_content was not echoed on local OpenAI request: %+v", msgs)
	}
}
