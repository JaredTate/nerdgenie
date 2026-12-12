package provider_test

import (
	"context"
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
