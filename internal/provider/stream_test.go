package provider

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/clock"
	"github.com/JaredTate/nerdgenie/internal/contract"
)

// The two tests here are the ones the fake provider server cannot ask, because
// they are about bytes rather than about events: a stream with rubbish in it,
// and a line longer than the cap. Everything else that once needed a stream
// written by hand is now asked of the fake in wire_test.go.

func TestTheOpenAIReaderSkipsLinesThatAreNotJSON(t *testing.T) {
	stream := ": keep alive\n\ndata: not json at all\n\nevent: ping\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"fine\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	written := strings.Builder{}

	reply, err := parseOpenAIStream(strings.NewReader(stream), "local", Options{}, func(delta string) {
		written.WriteString(delta)
	})

	if err != nil {
		t.Fatalf("a stream with rubbish in it failed: %v", err)
	}
	if reply.Text != "fine" || written.String() != "fine" {
		t.Errorf("the reply is %q and the deltas are %q, want the one good chunk's text", reply.Text, written.String())
	}
}

func TestTheAnthropicReaderRefusesALineLongerThanTheLimit(t *testing.T) {
	stream := "data: {\"type\":\"message_start\",\"message\":{\"note\":\"" + strings.Repeat("x", maxEventLineBytes) + "\"}}\n\n"

	_, err := parseAnthropicStream(strings.NewReader(stream), "opus", Options{}, nil)

	if err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("a line past the cap came back as %v, want an error naming the limit", err)
	}
}

// TestDefaultClientReusesKeepAliveConnectionsAcrossStreamedCalls proves that
// sharing defaultHTTPClient and draining trailing SSE bytes lets consecutive
// calls reuse one HTTP/1.1 keep-alive connection instead of dialing anew.
func TestDefaultClientReusesKeepAliveConnectionsAcrossStreamedCalls(t *testing.T) {
	if got := (Options{}).client(); got != defaultHTTPClient {
		t.Fatalf("Options{}.client() returned a fresh client instead of defaultHTTPClient")
	}
	var newConns atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, incoming *http.Request) {
		if incoming.URL.Path == "/props" {
			writer.WriteHeader(http.StatusNotFound)
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := writer.(http.Flusher)
		fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		fmt.Fprint(writer, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		fmt.Fprint(writer, ": trailing keepalive padding\n\n")
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			newConns.Add(1)
		}
	}
	server.Start()
	defer server.Close()

	model, err := New(contract.ModelAlias{
		Name: contract.LocalModelAlias, Provider: contract.ProviderOpenAI,
		BaseAddress: server.URL + "/v1", ModelName: "local-coder", ContextLength: 32768,
	}, Options{Clock: clock.System()})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	newConns.Store(0)
	request := contract.Request{
		SystemBlocks:    []contract.SystemBlock{{Name: "instructions", Text: "be brief"}},
		Messages:        []contract.Message{{Role: contract.RoleUser, Text: "ping"}},
		MaxOutputTokens: 32,
	}
	for round := range 3 {
		reply, err := model.Send(context.Background(), request, nil)
		if err != nil {
			t.Fatalf("round %d Send failed: %v", round+1, err)
		}
		if reply.Text != "ok" {
			t.Fatalf("round %d got %q, want ok", round+1, reply.Text)
		}
	}
	if got := newConns.Load(); got > 1 {
		t.Errorf("3 consecutive streamed calls opened %d new TCP connections, want <= 1 reused keep-alive connection", got)
	}
}
