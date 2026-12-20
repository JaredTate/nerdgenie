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

// recentFinishedWork gathers the tasks and jobs most recently finished or set
// aside out of the event log: recorded tasks, finished jobs, and plain-reply
// exchanges. When jobID is non-empty, only finished tasks belonging to that
// same job are included so a brand-new job never inherits unrelated work.
func recentFinishedWork(ctx context.Context, store contract.Store, memories contract.Memory, exclude string, jobID string) ([]workingcontext.RecentTask, error) {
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

	recent := buildRecentEntries(ctx, store, finished, plainExchanges)
	if jobID == "" {
		recent = appendFinishedJobs(recent, saved)
		recent = mergeRecentEpisodes(ctx, memories, recent)
	}
	if len(recent) > workingcontext.MaxRecentTasks {
		recent = recent[:workingcontext.MaxRecentTasks]
	}
	return recent, nil
}

// buildRecentEntries turns finished task numbers into RecentTask entries,
// enriching both the newest entry and the newest substantive build so a short
// zero-edit reply never evicts the real project's folder, files, and ports.
func buildRecentEntries(ctx context.Context, store contract.Store, finished []int, plainExchanges map[int]workingcontext.RecentTask) []workingcontext.RecentTask {
	recent := make([]workingcontext.RecentTask, 0, len(finished))
	enrichedReal := false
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
			Number:      number,
			Status:      string(held.Header.Status),
			Ask:         held.Goal.Ask,
			Standing:    standingOf(held),
			Substantive: true,
		}
		if index == 0 || !enrichedReal {
			enrichRecentTask(ctx, store, strconv.Itoa(number), held, &entry)
			if entry.Folder != "" || len(entry.Files) > 0 || len(entry.Ports) > 0 {
				enrichedReal = true
			}
		} else {
			entry.Folder = inferProjectFolder(projectFolderIn(held), held.Work.Situation, nil)
			entry.Ports = extractLocalPorts(append([]string{entry.Standing}, held.Work.Situation...)...)
		}
		recent = append(recent, entry)
	}
	return recent
}

// appendFinishedJobs adds recently finished jobs to the recent-work list when
// space remains so standalone follow-ups see completed multi-task jobs
// alongside plain tasks.
func appendFinishedJobs(recent []workingcontext.RecentTask, saved []contract.Event) []workingcontext.RecentTask {
	newestJob := map[string]contract.Record{}
	newestNumber := map[string]int{}
	newestSeq := map[string]int64{}
	for _, event := range saved {
		if _, isTask := taskNumberOf(event.TaskID); isTask || event.TaskID == "" {
			continue
		}
		one := record.Checkpoint{}
		if err := json.Unmarshal(event.Body, &one); err != nil {
			continue
		}
		held, err := record.Parse([]byte(one.Text))
		if err != nil || held.Header.Kind != contract.RecordJob || held.Header.ID == "" {
			continue
		}
		jobID := held.Header.ID
		if prev, known := newestNumber[jobID]; !known || one.Number >= prev {
			newestNumber[jobID] = one.Number
			newestJob[jobID] = held
			newestSeq[jobID] = event.Sequence
		}
	}
	if len(newestJob) == 0 {
		return recent
	}
	jobIDs := make([]string, 0, len(newestJob))
	for jobID := range newestJob {
		jobIDs = append(jobIDs, jobID)
	}
	sort.Slice(jobIDs, func(first, second int) bool {
		return newestSeq[jobIDs[first]] > newestSeq[jobIDs[second]]
	})
	for _, jobID := range jobIDs {
		if len(recent) >= workingcontext.MaxRecentTasks {
			break
		}
		held := newestJob[jobID]
		if !endedOrSetAside(held.Header.Status) {
			continue
		}
		portSources := append([]string{held.Goal.Ask}, held.Work.Situation...)
		for _, result := range held.Work.Results {
			portSources = append(portSources, result.Summary)
		}
		recent = append(recent, workingcontext.RecentTask{
			Label:       "job " + jobID,
			Status:      string(held.Header.Status),
			Ask:         held.Goal.Ask,
			Standing:    standingOf(held),
			Folder:      inferProjectFolder(projectFolderIn(held), held.Work.Situation, nil),
			Ports:       extractLocalPorts(portSources...),
			Substantive: true,
		})
	}
	return recent
}

// mergeRecentEpisodes enriches missing folder/port/file context from stored
// substantive episode receipts and appends unseen recent episodes when room
// remains, without overriding log entries already gathered.
func mergeRecentEpisodes(ctx context.Context, memories contract.Memory, recent []workingcontext.RecentTask) []workingcontext.RecentTask {
	store, ok := memories.(contract.EpisodeStore)
	if !ok {
		return recent
	}
	episodes, err := store.RecentEpisodes(ctx, workingcontext.MaxRecentTasks, true)
	if err != nil || len(episodes) == 0 {
		return recent
	}
	seen := map[string]bool{}
	for at := range recent {
		key := strconv.Itoa(recent[at].Number)
		if recent[at].Label != "" {
			key = strings.TrimPrefix(recent[at].Label, "job ")
		}
		seen[key] = true
	}
	for _, episode := range episodes {
		if len(recent) >= workingcontext.MaxRecentTasks || seen[episode.ID] {
			continue
		}
		label := "task " + episode.ID
		if episode.Kind == "job" {
			label = "job " + episode.ID
		}
		standing := episode.Summary
		if standing == "" {
			standing = episode.Status
		}
		recent = append(recent, workingcontext.RecentTask{
			Label:       label,
			Status:      episode.Status,
			Ask:         episode.Ask,
			Standing:    standing,
			Folder:      episode.ProjectFolder,
			Ports:       episode.Ports,
			Files:       episode.Files,
			Reply:       episode.ReplyExcerpt,
			Substantive: episode.Substantive,
		})
		seen[episode.ID] = true
	}
	return recent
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
			Text  string `json:"text"`
			State string `json:"state"`
		}
		if json.Unmarshal(event.Body, &body) == nil && body.State == "" && strings.TrimSpace(body.Text) != "" {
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

// enrichRecentTask fills full file paths, folder, live ports, recorded
// decisions, and the final reply so a follow-up has direct continuity.
func enrichRecentTask(ctx context.Context, store contract.Store, taskID string, held contract.Record, entry *workingcontext.RecentTask) {
	for _, decision := range held.Lessons.Decisions {
		line := decision.ID + " " + decision.Text
		if decision.Reason != "" {
			line += " (" + decision.Reason + ")"
		}
		entry.Decisions = append(entry.Decisions, line)
	}
	fileEvents, replyEvents := recentTaskEvents(ctx, store, taskID)
	seenFiles := map[string]bool{}
	for _, event := range fileEvents {
		var body struct {
			Path string `json:"path"`
		}
		if json.Unmarshal(event.Body, &body) == nil && body.Path != "" && !seenFiles[body.Path] {
			seenFiles[body.Path] = true
			entry.Files = append(entry.Files, body.Path)
		}
	}
	for _, event := range replyEvents {
		var body struct {
			Text  string `json:"text"`
			State string `json:"state"`
		}
		if json.Unmarshal(event.Body, &body) == nil && body.State == "" && strings.TrimSpace(body.Text) != "" {
			entry.Reply = body.Text
		}
	}
	entry.Folder = inferProjectFolder(projectFolderIn(held), held.Work.Situation, entry.Files)
	portSources := append([]string{entry.Reply, entry.Standing}, held.Work.Situation...)
	entry.Ports = extractLocalPorts(portSources...)
}

// recentTaskEvents reads a task's file-change and reply events using bounded
// indexed queries when available, falling back to ByTask on simple test stores.
func recentTaskEvents(ctx context.Context, store contract.Store, taskID string) ([]contract.Event, []contract.Event) {
	if bounded, ok := store.(contract.BoundedStore); ok {
		files, _ := bounded.LatestByTaskKind(ctx, taskID, contract.EventFileChange, workingcontext.MaxRecentFiles*4)
		replies, _ := bounded.LatestByTaskKind(ctx, taskID, contract.EventReply, 10)
		return files, replies
	}
	events, err := store.ByTask(ctx, taskID)
	if err != nil {
		return nil, nil
	}
	files := []contract.Event{}
	replies := []contract.Event{}
	for _, event := range events {
		switch event.Kind {
		case contract.EventFileChange:
			files = append(files, event)
		case contract.EventReply:
			replies = append(replies, event)
		}
	}
	return files, replies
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
