package provider

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"sync/atomic"
)

// openStream is one answer whose body is still arriving: the reader to walk, the
// watch that will cancel it if it goes quiet, and the one function that ends it.
type openStream struct {
	// reader is the answer's body, with the stall watch listening to it.
	reader io.Reader
	// watch says afterwards whether the call was cut short for going quiet.
	watch *stallWatch
	// aborted marks a stream cut short by a parse or protocol error so finish
	// closes immediately instead of draining a runaway response.
	aborted atomic.Bool
	// finish drains any small remainder, closes the body, and releases the call's context.
	finish func()
}

// abort marks the stream as ended early by an error so finish skips draining.
func (stream *openStream) abort() {
	stream.aborted.Store(true)
}

// openStreamedCall sends one request and returns its answer's body, already
// under the stall watch. A refusal is turned into the error the harness acts on
// before the body is handed back, so a caller only ever reads a good stream.
func openStreamedCall(ctx context.Context, options Options, modelName, address string,
	header http.Header, body []byte) (*openStream, error) {
	ctx, releaseDeadline := withCallDeadline(ctx)
	callCtx, giveUp := context.WithCancel(ctx)
	watch := &stallWatch{prefillWindows: prefillWindowsFor(body)}
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		watch.watchFor(callCtx, options.Clock, giveUp)
	}()

	// The watch is waited for rather than left to end on its own, so that when a
	// call returns nothing of it is still running: a test that moves the clock
	// afterwards must not find a wait belonging to a call that is over.
	stop := func() {
		giveUp()
		<-watching
		releaseDeadline()
	}

	request, err := http.NewRequestWithContext(callCtx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		stop()
		return nil, providerError{modelName: modelName, message: err.Error()}
	}
	for name, values := range header {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}

	answer, err := options.client().Do(request)
	if err != nil {
		stop()
		return nil, watch.explain(modelName, err)
	}
	if answer.StatusCode != http.StatusOK {
		refusal := readRefusal(answer)
		_, _ = io.Copy(io.Discard, io.LimitReader(answer.Body, maxDrainBytes))
		answer.Body.Close()
		stop()
		return nil, failureFromStatus(modelName, answer, refusal, options.Clock.Now())
	}
	watch.markOpened()
	stream := &openStream{
		reader: watchingReader{inner: answer.Body, watch: watch},
		watch:  watch,
	}
	stream.finish = func() {
		if callCtx.Err() == nil && !watch.stalled.Load() && !stream.aborted.Load() {
			_, _ = io.Copy(io.Discard, io.LimitReader(answer.Body, maxDrainBytes))
		}
		answer.Body.Close()
		stop()
	}
	return stream, nil
}

// withCallDeadline gives the call a deadline of its own when the caller brought
// none and the configuration's turn cap is on. With the cap off, which is the
// default, the call has no whole-call limit: the stall watch is what ends a
// call whose stream has gone quiet, and the turn's own context is what ends
// one the person stopped.
func withCallDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, has := ctx.Deadline(); has {
		return context.WithCancel(ctx)
	}
	if limit := callTimeout(); limit > 0 {
		return context.WithTimeout(ctx, limit)
	}
	return context.WithCancel(ctx)
}

// prefillWindowsFor chooses how many stall windows a call may wait for its
// first response headers. Large prompts and image requests need extra prefill
// time on a local card, while small requests still fail quickly when a server
// hangs.
func prefillWindowsFor(body []byte) int {
	if len(body) > largePrefillBytes || bytes.Contains(body, []byte("image_url")) || bytes.Contains(body, []byte(`"type":"image"`)) {
		return prefillStallWindows
	}
	return 1
}

// readRefusal reads as much of a refusal's body as is worth printing.
func readRefusal(answer *http.Response) []byte {
	body, err := io.ReadAll(io.LimitReader(answer.Body, maxErrorBodyBytes))
	if err != nil {
		return nil
	}
	return body
}
