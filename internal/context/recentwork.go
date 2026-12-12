package context

import (
	"fmt"
	"strings"
)

// RecentTask is one just-finished or set-down task for the model to see when the
// current record is empty, so that "where are we" has an answer better than "no
// active work". It names the task by its number, carries the ask in the user's
// own words, and gives one line on where the task stood. The caller passes these
// newest first.
type RecentTask struct {
	// Number is the task's number, as in "task 4".
	Number int
	// Status is how the task ended: done, or stopped or failed when the person
	// set it aside. A done task's status is not printed, because done is what
	// recent work usually is.
	Status string
	// Ask is the ask in the user's own words.
	Ask string
	// Standing is one line on where the task stood when it was last worked:
	// what it last produced, the files it changed, and where the model said
	// the work stood.
	Standing string
	// Files lists the full paths changed during the task, when any were logged.
	Files []string
	// Decisions lists the key choices recorded during the task, with their
	// reasons.
	Decisions []string
	// Reply is the final answer sent to the user when the task ended.
	Reply string
}

// The bounds on the recent-work block, so it can never grow the prompt without
// limit however many tasks the caller passes or however long an ask or a
// standing line runs. The block rides in the cached part of the prompt, above
// the record, and an unbounded block up there would cost the record its room.
const (
	// MaxRecentTasks is the most recent tasks the block ever names. The caller
	// passes them newest first, and only this many are kept.
	MaxRecentTasks = 3
	// MaxRecentAskRunes bounds the ask on one line, after it is cut to its first
	// sentence.
	MaxRecentAskRunes = 100
	// MaxRecentStandingRunes bounds the standing on one line. It is long
	// enough for the files a task changed and where the work stood, because
	// on the live game build the line named the game and not its folder, and
	// the next task went looking for the game in the wrong place.
	MaxRecentStandingRunes = 300
	// MaxRecentFiles caps how many changed file paths a handoff lists.
	MaxRecentFiles = 10
	// MaxRecentDecisions caps how many recorded decisions a handoff lists.
	MaxRecentDecisions = 4
	// MaxRecentReplyRunes caps the final reply excerpt carried into the next
	// task so a follow-up has immediate continuity without bloating the prompt.
	MaxRecentReplyRunes = 500
)

// recentWorkHeading opens the recent-work block and says what its lines are. It
// rides in the caching part of the prompt because the list holds still through a
// sitting.
const recentWorkHeading = "**Recent work.** The tasks most recently finished or set down, newest first."

// recentWorkText writes the recent-work block: one line per task in the form
// "task N: ask — standing", at most the three most recent, each line bounded in
// length. It is called only when there is at least one task, so it never returns
// the empty string.
func recentWorkText(tasks []RecentTask) string {
	if len(tasks) > MaxRecentTasks {
		tasks = tasks[:MaxRecentTasks]
	}
	lines := make([]string, 0, len(tasks)*4)
	for index, task := range tasks {
		status := ""
		if task.Status != "" && task.Status != "done" {
			status = " (" + task.Status + ")"
		}
		lines = append(lines, fmt.Sprintf("task %d%s: %s — %s",
			task.Number, status,
			cutToRunes(firstSentence(oneLine(task.Ask)), MaxRecentAskRunes),
			cutToRunes(oneLine(task.Standing), MaxRecentStandingRunes)))
		if index == 0 {
			lines = append(lines, recentHandoffDetails(task)...)
		}
	}
	return strings.Join(lines, "\n")
}

// recentHandoffDetails writes bounded detail lines for the most recent task
// when full paths, decisions, or a final reply are available, so a follow-up
// starts with concrete context instead of starting blind.
func recentHandoffDetails(task RecentTask) []string {
	details := []string{}
	if len(task.Files) > 0 {
		shown := task.Files
		if len(shown) > MaxRecentFiles {
			shown = shown[:MaxRecentFiles]
		}
		details = append(details, "  files: "+cutToRunes(oneLine(strings.Join(shown, ", ")), MaxRecentReplyRunes))
	}
	if len(task.Decisions) > 0 {
		shown := task.Decisions
		if len(shown) > MaxRecentDecisions {
			shown = shown[:MaxRecentDecisions]
		}
		details = append(details, "  decisions: "+cutToRunes(oneLine(strings.Join(shown, "; ")), MaxRecentReplyRunes))
	}
	if reply := strings.TrimSpace(task.Reply); reply != "" {
		details = append(details, "  last reply: "+cutToRunes(oneLine(reply), MaxRecentReplyRunes))
	}
	return details
}

// firstSentence keeps an ask down to its first sentence, so one line of recent
// work carries a summary and not a whole paragraph. An ask with no sentence end
// is left whole for the rune cap to bound.
func firstSentence(text string) string {
	if at := strings.IndexAny(text, ".!?"); at >= 0 {
		return text[:at+1]
	}
	return text
}

// oneLine flattens any run of whitespace, newlines and all, into single spaces,
// so a multi-line ask or standing becomes one line and cannot draw a line or a
// heading of its own inside the block.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
