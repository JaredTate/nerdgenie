package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	workingcontext "github.com/JaredTate/nerdgenie/internal/context"
	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/record"
)

// The way the newest checkpoint of each task is read out of the log, then only
// the finished ones kept, borrows the read in cmd/nerdgenie/resuming.go's
// tasksToPickUp, which does the same to find the tasks a restart may carry on.
// The read is written fresh here rather than shared, because the loop must not
// depend on cmd.

// recentFinishedWork gathers the tasks most recently finished or set aside out
// of the event log: both recorded tasks whose newest checkpoint stands at done,
// stopped or failed, and plain-reply exchanges that used no tools. When jobID
// is non-empty, only finished tasks belonging to that same job are included so
// a brand-new job never inherits unrelated work from earlier jobs.
func recentFinishedWork(ctx context.Context, store contract.Store, exclude string, jobID string) ([]workingcontext.RecentTask, error) {
	saved, err := latestEventsOfKind(ctx, store, contract.EventCheckpoint)
	if err != nil {
		return nil, fmt.Errorf("cannot read the checkpoints out of the log to gather the recent work: %w", err)
	}
	newestText := newestCheckpointTextOfEachTask(saved)

	var sameJob map[int]bool
	if jobID != "" {
		sameJob = taskNumbersOfJob(ctx, store, jobID)
	}

	recorded := map[int]bool{}
	finished := []int{}
	for number, text := range newestText {
		recorded[number] = true
		if strconv.Itoa(number) == exclude {
			continue
		}
		if sameJob != nil && !sameJob[number] {
			continue
		}
		held, err := record.Parse([]byte(text))
		if err != nil || !endedOrSetAside(held.Header.Status) {
			continue
		}
		finished = append(finished, number)
	}

	var plainExchanges map[int]workingcontext.RecentTask
	if jobID == "" {
		plainExchanges = recentPlainExchanges(ctx, store, exclude, recorded)
		for number := range plainExchanges {
			finished = append(finished, number)
		}
	}

	sort.Sort(sort.Reverse(sort.IntSlice(finished)))
	if len(finished) > workingcontext.MaxRecentTasks {
		finished = finished[:workingcontext.MaxRecentTasks]
	}

	recent := make([]workingcontext.RecentTask, 0, len(finished))
	for index, number := range finished {
		if plain, isPlain := plainExchanges[number]; isPlain {
			recent = append(recent, plain)
			continue
		}
		keeper, err := record.Load(ctx, store, contract.RecordTask, strconv.Itoa(number))
		if err != nil {
			continue
		}
		held := keeper.Record()
		entry := workingcontext.RecentTask{
			Number:   number,
			Status:   string(held.Header.Status),
			Ask:      held.Goal.Ask,
			Standing: standingOf(held),
		}
		if index == 0 {
			enrichRecentTask(ctx, store, strconv.Itoa(number), held, &entry)
		}
		recent = append(recent, entry)
	}
	return recent, nil
}

// taskNumbersOfJob returns the set of task numbers whose logged inbound message
// belongs to jobID (message ID prefixed with "<jobID>.").
func taskNumbersOfJob(ctx context.Context, store contract.Store, jobID string) map[int]bool {
	found := map[int]bool{}
	messages, err := latestEventsOfKind(ctx, store, contract.EventMessage)
	if err != nil {
		return found
	}
	prefix := jobID + "."
	for _, event := range messages {
		number, isTask := taskNumberOf(event.TaskID)
		if !isTask {
			continue
		}
		var body struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(event.Body, &body) == nil && strings.HasPrefix(body.ID, prefix) {
			found[number] = true
		}
	}
	return found
}

// recentPlainExchanges finds finished tasks that answered directly without
// calling any tool (and therefore wrote no checkpoint), pairing each task's
// logged user message and final reply.
func recentPlainExchanges(ctx context.Context, store contract.Store, exclude string, recorded map[int]bool) map[int]workingcontext.RecentTask {
	replies, err := latestEventsOfKind(ctx, store, contract.EventReply)
	if err != nil || len(replies) == 0 {
		return nil
	}
	replyByTask := map[int]string{}
	for _, event := range replies {
		number, isTask := taskNumberOf(event.TaskID)
		if !isTask || recorded[number] || strconv.Itoa(number) == exclude {
			continue
		}
		var body struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(event.Body, &body) == nil && strings.TrimSpace(body.Text) != "" {
			replyByTask[number] = body.Text
		}
	}
	if len(replyByTask) == 0 {
		return nil
	}
	messages, err := latestEventsOfKind(ctx, store, contract.EventMessage)
	if err != nil {
		return nil
	}
	askByTask := map[int]string{}
	for _, event := range messages {
		number, isTask := taskNumberOf(event.TaskID)
		if !isTask || replyByTask[number] == "" || askByTask[number] != "" {
			continue
		}
		var body struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(event.Body, &body) == nil && strings.TrimSpace(body.Text) != "" {
			askByTask[number] = body.Text
		}
	}
	found := map[int]workingcontext.RecentTask{}
	for number, reply := range replyByTask {
		ask := askByTask[number]
		if ask == "" {
			continue
		}
		found[number] = workingcontext.RecentTask{
			Number:   number,
			Status:   string(contract.StatusDone),
			Ask:      ask,
			Standing: reply,
		}
	}
	return found
}

// enrichRecentTask fills full file paths, recorded decisions, and the final
// reply for the newest finished task so a follow-up has direct continuity.
func enrichRecentTask(ctx context.Context, store contract.Store, taskID string, held contract.Record, entry *workingcontext.RecentTask) {
	for _, decision := range held.Lessons.Decisions {
		line := decision.ID + " " + decision.Text
		if decision.Reason != "" {
			line += " (" + decision.Reason + ")"
		}
		entry.Decisions = append(entry.Decisions, line)
	}
	events, err := store.ByTask(ctx, taskID)
	if err != nil {
		return
	}
	seenFiles := map[string]bool{}
	for _, event := range events {
		switch event.Kind {
		case contract.EventFileChange:
			var body struct {
				Path string `json:"path"`
			}
			if json.Unmarshal(event.Body, &body) == nil && body.Path != "" && !seenFiles[body.Path] {
				seenFiles[body.Path] = true
				entry.Files = append(entry.Files, body.Path)
			}
		case contract.EventReply:
			var body struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(event.Body, &body) == nil && strings.TrimSpace(body.Text) != "" {
				entry.Reply = body.Text
			}
		}
	}
}

// newestCheckpointTextOfEachTask is the text of the newest checkpoint of each
// task, by its number. Only the text is kept, because that is all the status
// is read from; a job's key begins with a letter and so is passed over here.
func newestCheckpointTextOfEachTask(saved []contract.Event) map[int]string {
	newestText := map[int]string{}
	newestNumber := map[int]int{}
	for _, event := range saved {
		number, isTask := taskNumberOf(event.TaskID)
		if !isTask {
			continue
		}
		one := record.Checkpoint{}
		if err := json.Unmarshal(event.Body, &one); err != nil {
			continue
		}
		if held, known := newestNumber[number]; !known || one.Number >= held {
			newestNumber[number] = one.Number
			newestText[number] = one.Text
		}
	}
	return newestText
}

// endedOrSetAside says whether a task is one recent work names: finished, or
// set aside by the person, whose work is still there on the disk.
func endedOrSetAside(status contract.RecordStatus) bool {
	return status == contract.StatusDone || status == contract.StatusStopped || status == contract.StatusFailed
}

// theSituationLinesWorthKeeping are the facts of a task's situation that still
// matter once it has ended: what it changed, where the browser stood, and
// where the model said the work stood.
var theSituationLinesWorthKeeping = []string{"files changed in this task:", "tests:", "browser:", "where the work stands:"}

// standingOf is one line on where a task ended: the summary of its last result,
// which is what the task produced, then the facts of its situation worth
// keeping, and the word "done" when it closed on the user's own word with no
// result and no situation.
func standingOf(held contract.Record) string {
	parts := []string{}
	if results := held.Work.Results; len(results) > 0 {
		parts = append(parts, results[len(results)-1].Summary)
	}
	for _, fact := range held.Work.Situation {
		for _, keep := range theSituationLinesWorthKeeping {
			if strings.HasPrefix(fact, keep) {
				parts = append(parts, fact)
			}
		}
	}
	if len(parts) == 0 {
		return string(contract.StatusDone)
	}
	return strings.Join(parts, "; ")
}
