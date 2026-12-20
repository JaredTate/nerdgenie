package main

import (
	"context"
	"sync"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// timedStore is the event log with two rules added: an event written with no
// time on it is given the time it was written, and an optional append hook lets
// live memory index messages and replies as they are written. It also forwards
// bounded newest-first reads so mature logs never lose index speed.
type timedStore struct {
	// under is the real log.
	under contract.Store
	// clock is where the time an event was written is read.
	clock contract.Clock
	// guard protects onAppend.
	guard sync.RWMutex
	// onAppend is notified after each successful Append when set.
	onAppend func(context.Context, contract.Event)
}

var (
	_ contract.Store        = (*timedStore)(nil)
	_ contract.BoundedStore = (*timedStore)(nil)
)

// timedEvents wraps one store so that every event it takes carries a time.
func timedEvents(under contract.Store, clock contract.Clock) *timedStore {
	return &timedStore{under: under, clock: clock}
}

// SetOnAppend registers one callback invoked after every successful Append.
func (timed *timedStore) SetOnAppend(hook func(context.Context, contract.Event)) {
	timed.guard.Lock()
	timed.onAppend = hook
	timed.guard.Unlock()
}

// Append writes one event, giving it the time it was written when it came with
// none of its own, and notifies the live hook when one is registered.
func (timed *timedStore) Append(ctx context.Context, event contract.Event) (int64, error) {
	if event.Occurred.IsZero() {
		event.Occurred = timed.clock.Now()
	}
	sequence, err := timed.under.Append(ctx, event)
	if err != nil {
		return 0, err
	}
	timed.guard.RLock()
	hook := timed.onAppend
	timed.guard.RUnlock()
	if hook != nil {
		event.Sequence = sequence
		hook(ctx, event)
	}
	return sequence, nil
}

// ByTask returns every event of one task or job, in order.
func (timed *timedStore) ByTask(ctx context.Context, taskID string) ([]contract.Event, error) {
	return timed.under.ByTask(ctx, taskID)
}

// ByKind returns every event of one kind, in order.
func (timed *timedStore) ByKind(ctx context.Context, kind contract.EventKind) ([]contract.Event, error) {
	return timed.under.ByKind(ctx, kind)
}

// LatestByKind returns up to limit of the newest events of one kind in order,
// forwarding to the underlying bounded store when available.
func (timed *timedStore) LatestByKind(ctx context.Context, kind contract.EventKind, limit int) ([]contract.Event, error) {
	if bounded, ok := timed.under.(contract.BoundedStore); ok {
		return bounded.LatestByKind(ctx, kind, limit)
	}
	events, err := timed.under.ByKind(ctx, kind)
	if err != nil || limit <= 0 || len(events) <= limit {
		return events, err
	}
	return events[len(events)-limit:], nil
}

// LatestByTaskKind returns up to limit of the newest events of one task and
// kind in order, forwarding to the underlying bounded store when available.
func (timed *timedStore) LatestByTaskKind(ctx context.Context, taskID string, kind contract.EventKind, limit int) ([]contract.Event, error) {
	if bounded, ok := timed.under.(contract.BoundedStore); ok {
		return bounded.LatestByTaskKind(ctx, taskID, kind, limit)
	}
	events, err := timed.under.ByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	matching := make([]contract.Event, 0, len(events))
	for _, event := range events {
		if event.Kind == kind {
			matching = append(matching, event)
		}
	}
	if limit > 0 && len(matching) > limit {
		matching = matching[len(matching)-limit:]
	}
	return matching, nil
}

// ByID returns one event by its sequence number.
func (timed *timedStore) ByID(ctx context.Context, sequence int64) (contract.Event, error) {
	return timed.under.ByID(ctx, sequence)
}

// ByRange returns every event in a span of sequence numbers.
func (timed *timedStore) ByRange(ctx context.Context, span contract.EventRange) ([]contract.Event, error) {
	return timed.under.ByRange(ctx, span)
}

// Replay hands every event to a function in order.
func (timed *timedStore) Replay(ctx context.Context, hand func(event contract.Event) error) error {
	return timed.under.Replay(ctx, hand)
}
