package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

func TestUpsertEpisodeRoundTripsAndPreservesNonEmptyFields(t *testing.T) {
	ctx := context.Background()
	remembering := aMemoryOn(t, aDatabase(t))
	base := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)

	if err := remembering.UpsertEpisode(ctx, contract.Episode{}); err == nil {
		t.Error("UpsertEpisode accepted an empty id")
	}
	if _, err := remembering.GetEpisode(ctx, ""); err == nil {
		t.Error("GetEpisode accepted an empty id")
	}
	first := sampleFlightSimEpisode(base)
	if err := remembering.UpsertEpisode(ctx, first); err != nil {
		t.Fatalf("first UpsertEpisode failed: %v", err)
	}
	if err := remembering.UpsertEpisode(ctx, contract.Episode{
		ID: "j2", Kind: "job", Status: "done", Ask: first.Ask, EndedAt: base.Add(3 * time.Hour),
	}); err != nil {
		t.Fatalf("second UpsertEpisode failed: %v", err)
	}
	got, err := remembering.GetEpisode(ctx, "ep:j2")
	if err != nil {
		t.Fatalf("GetEpisode(ep:j2) failed: %v", err)
	}
	if got.ProjectFolder != first.ProjectFolder || len(got.Files) != 1 || len(got.Ports) != 1 || got.Summary != first.Summary {
		t.Fatalf("sparse upsert clobbered fields: %+v", got)
	}
	for _, lookup := range []string{"ep:j2", "j2"} {
		fact, err := remembering.Get(ctx, lookup)
		if err != nil {
			t.Fatalf("Memory.Get(%q) failed: %v", lookup, err)
		}
		for _, want := range []string{"Flight Simulator", "8092", "aircraft.js"} {
			if !strings.Contains(fact.Text, want) {
				t.Errorf("Memory.Get(%q) missing %q: %s", lookup, want, fact.Text)
			}
		}
	}
}

func TestRecentEpisodesSkipsTrivialTasksWhenSubstantiveOnly(t *testing.T) {
	ctx := context.Background()
	remembering := aMemoryOn(t, aDatabase(t))
	base := time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC)

	if err := remembering.UpsertEpisode(ctx, sampleFlightSimEpisode(base)); err != nil {
		t.Fatalf("real UpsertEpisode failed: %v", err)
	}
	if err := remembering.UpsertEpisode(ctx, contract.Episode{
		ID: "18", Kind: "task", Status: "done", Ask: "open flight sim",
		Substantive: false, EndedAt: base.Add(4 * time.Hour),
	}); err != nil {
		t.Fatalf("trivial UpsertEpisode failed: %v", err)
	}
	realOnly, err := remembering.RecentEpisodes(ctx, 5, true)
	if err != nil || len(realOnly) != 1 || realOnly[0].ID != "j2" {
		t.Fatalf("RecentEpisodes(substantiveOnly) returned %+v (err=%v), want [j2]", realOnly, err)
	}
	all, err := remembering.RecentEpisodes(ctx, 5, false)
	if err != nil || len(all) != 2 || all[0].ID != "18" {
		t.Fatalf("RecentEpisodes(all) returned %+v (err=%v), want [18 j2]", all, err)
	}
}

func TestSearchFilteredAndUserKindRouting(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC)
	remembering := seedTwoDatedProjects(t, now)

	if err := remembering.Save(ctx, []contract.Fact{{
		Text: "Always keep harnesses lightweight and tested.", Source: "the user", Kind: "feedback",
	}}); err != nil {
		t.Fatalf("Save feedback fact failed: %v", err)
	}
	userHits, err := remembering.SearchFiltered(ctx, contract.SearchOptions{Query: "lightweight harnesses", Limit: 5})
	if err != nil || len(userHits) == 0 || !strings.HasPrefix(userHits[0].ID, "u") {
		t.Fatalf("feedback kind did not route to USER.md id: %+v (err=%v)", userHits, err)
	}
	fallback, err := remembering.SearchFiltered(ctx, contract.SearchOptions{Query: "solar nonexistentword", Limit: 5})
	if err != nil || len(fallback) == 0 || fallback[0].ID != "ep:j1" {
		t.Fatalf("AND-to-OR fallback failed: %+v (err=%v)", fallback, err)
	}
	yesterdayStart := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	yesterdayEnd := time.Date(2026, 12, 19, 23, 59, 59, 0, time.UTC)
	windowed, err := remembering.SearchFiltered(ctx, contract.SearchOptions{Since: yesterdayStart, Until: yesterdayEnd, Limit: 5})
	if err != nil || len(windowed) != 1 || windowed[0].ID != "ep:j2" {
		t.Fatalf("yesterday time window returned %+v (err=%v), want [ep:j2]", windowed, err)
	}
}

func TestTemporalHintsAndFullBodyAliasScoring(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 11, 0, 0, 0, time.UTC)
	remembering := seedTwoDatedProjects(t, now)

	yesterdayHints, err := remembering.Hint(ctx, "what did we work on yesterday?")
	if err != nil || len(yesterdayHints) == 0 || !strings.Contains(yesterdayHints[0], "Flight Simulator") {
		t.Fatalf("temporal yesterday hint returned %v (err=%v), want Flight Simulator", yesterdayHints, err)
	}
	oldHints, err := remembering.Hint(ctx, "check the photovoltaic inverter dashboard")
	if err != nil || len(oldHints) == 0 || !strings.Contains(oldHints[0], "[2026-10-20]") {
		t.Fatalf("old project hint returned %v (err=%v), want [2026-10-20] tagged line", oldHints, err)
	}
}

func TestLiveIndexEventAndCatchUpNeverSkipBacklogOrDoubleIndexLedgerReplies(t *testing.T) {
	ctx := context.Background()
	remembering := aMemoryWithMessages(t, 6)
	store := remembering.eventLog.(*testkit.FakeStore)
	finalReply, _ := json.Marshal(map[string]string{"text": "Final answer about runway lighting"})
	ledgerReply, _ := json.Marshal(map[string]string{"text": "Final answer about runway lighting", "state": "delivered"})
	seqFinal, _ := store.Append(ctx, contract.Event{TaskID: "20", Kind: contract.EventReply, Body: finalReply})
	seqLedger, _ := store.Append(ctx, contract.Event{TaskID: "20", Kind: contract.EventReply, Body: ledgerReply})

	if err := remembering.rebuildInside(ctx, &runBudget{left: 2}); err != nil {
		t.Fatalf("partial rebuild failed: %v", err)
	}
	if remembering.catchupDone.Load() {
		t.Fatal("catchupDone should stay false when budget ran out")
	}
	if err := remembering.IndexEvent(ctx, contract.Event{Sequence: seqFinal, TaskID: "20", Kind: contract.EventReply, Body: finalReply}); err != nil {
		t.Fatalf("live IndexEvent failed: %v", err)
	}
	if err := remembering.IndexEvent(ctx, contract.Event{Sequence: seqLedger, TaskID: "20", Kind: contract.EventReply, Body: ledgerReply}); err != nil {
		t.Fatalf("ledger IndexEvent failed: %v", err)
	}
	if err := remembering.CatchUp(ctx); err != nil {
		t.Fatalf("CatchUp failed: %v", err)
	}
	if held := messagesIndexed(t, remembering); held != 7 {
		t.Errorf("indexed %d messages+replies, want 7 (6 messages + 1 final reply)", held)
	}
	found, err := remembering.Search(ctx, "runway lighting", 5)
	if err != nil || len(found) != 1 || !strings.Contains(found[0].Source, "reply in task 20") {
		t.Fatalf("final reply search returned %+v (err=%v)", found, err)
	}
}

func TestConcurrentUpsertsIndexingAndSearchesStress(t *testing.T) {
	ctx := context.Background()
	remembering := aMemoryOn(t, aDatabase(t))
	remembering.catchupDone.Store(true)

	var group sync.WaitGroup
	errorsCh := make(chan error, 64)
	for worker := 0; worker < 4; worker++ {
		group.Add(1)
		go func(id int) {
			defer group.Done()
			stressWriter(ctx, remembering, id, errorsCh)
		}(worker)
		group.Add(1)
		go func() {
			defer group.Done()
			stressReader(ctx, remembering, errorsCh)
		}()
	}
	group.Wait()
	close(errorsCh)
	for err := range errorsCh {
		t.Fatalf("concurrent stress error: %v", err)
	}
	recent, err := remembering.RecentEpisodes(ctx, 50, true)
	if err != nil || len(recent) != 50 {
		t.Fatalf("after 100 episode writes, RecentEpisodes(50) returned %d (err=%v)", len(recent), err)
	}
}

// stressWriter writes twenty-five episodes and live messages for one worker.
func stressWriter(ctx context.Context, remembering *Memory, id int, errorsCh chan<- error) {
	for step := 0; step < 25; step++ {
		epID := fmt.Sprintf("w%d-%d", id, step)
		if err := remembering.UpsertEpisode(ctx, contract.Episode{
			ID: epID, Kind: "task", Status: "done",
			Ask:           fmt.Sprintf("Worker %d step %d flight simulator telemetry", id, step),
			ProjectFolder: fmt.Sprintf("/tmp/proj-%d", id),
			Ports:         []string{fmt.Sprintf("http://localhost:%d", 18000+id)},
			Substantive:   true,
		}); err != nil {
			errorsCh <- err
			return
		}
		body, _ := json.Marshal(map[string]string{"text": fmt.Sprintf("stress message %d %d", id, step)})
		if err := remembering.IndexEvent(ctx, contract.Event{
			Sequence: int64(id*100 + step + 1), TaskID: epID, Kind: contract.EventMessage, Body: body,
		}); err != nil {
			errorsCh <- err
			return
		}
	}
}

// stressReader runs twenty-five search, recent, and hint reads concurrently.
func stressReader(ctx context.Context, remembering *Memory, errorsCh chan<- error) {
	for step := 0; step < 25; step++ {
		if _, err := remembering.SearchFiltered(ctx, contract.SearchOptions{Query: "flight telemetry", Limit: 10}); err != nil {
			errorsCh <- err
			return
		}
		if _, err := remembering.RecentEpisodes(ctx, 5, true); err != nil {
			errorsCh <- err
			return
		}
		if _, err := remembering.Hint(ctx, "flight simulator telemetry"); err != nil {
			errorsCh <- err
			return
		}
	}
}

// sampleFlightSimEpisode builds a representative substantive job episode.
func sampleFlightSimEpisode(base time.Time) contract.Episode {
	return contract.Episode{
		ID: "j2", Kind: "job", JobID: "j2", Status: "done",
		Ask:           "Build Flight Simulator V2 with Cessna 172",
		Summary:       "Built three-dimensional flight sim",
		Aliases:       "cessna 172, flight sim, aircraft",
		ProjectFolder: "/home/jared/Desktop/Flight Simulator",
		Files:         []string{"/home/jared/Desktop/Flight Simulator/src/aircraft.js", "/home/jared/Desktop/Flight Simulator/src/aircraft.js"},
		Ports:         []string{"http://localhost:8092", "http://localhost:8092"},
		ReplyExcerpt:  "Running live on http://localhost:8092/",
		Substantive:   true, StartedAt: base, EndedAt: base.Add(2 * time.Hour),
	}
}

// seedTwoDatedProjects seeds one two-month-old project and one yesterday project.
func seedTwoDatedProjects(t *testing.T, now time.Time) *Memory {
	t.Helper()
	ctx := context.Background()
	remembering := aMemoryWithClock(t, now)
	for _, ep := range []contract.Episode{
		{
			ID: "j1", Kind: "job", Status: "done", Ask: "Build Solar Telemetry Dashboard",
			Summary: "Created live solar dashboard", Aliases: "photovoltaic, inverter, solar",
			ProjectFolder: "/home/jared/Projects/SolarDash", Ports: []string{"http://localhost:8085"},
			Substantive: true, EndedAt: now.AddDate(0, -2, 0),
		},
		{
			ID: "j2", Kind: "job", Status: "done", Ask: "Build Flight Simulator V2",
			Summary: "Cessna 172 flight sim on local port", Aliases: "cessna, runway, cockpit",
			ProjectFolder: "/home/jared/Desktop/Flight Simulator", Ports: []string{"http://localhost:8092"},
			Substantive: true, EndedAt: now.Add(-20 * time.Hour),
		},
	} {
		if err := remembering.UpsertEpisode(ctx, ep); err != nil {
			t.Fatalf("seed episode %s failed: %v", ep.ID, err)
		}
	}
	return remembering
}

// aMemoryWithClock opens a test memory backed by a fixed clock at moment.
func aMemoryWithClock(t *testing.T, moment time.Time) *Memory {
	t.Helper()
	remembering := aMemoryOn(t, aDatabase(t))
	remembering.clock = testkit.NewFakeClock(moment)
	return remembering
}
