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
	// Label overrides "task N" when set, such as "job j2".
	Label string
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
	// Folder is the project folder where the work happened, when known.
	Folder string
	// Ports lists localhost addresses or port numbers served by the work.
	Ports []string
	// Files lists the full paths changed during the task, when any were logged.
	Files []string
	// Decisions lists the key choices recorded during the task, with their
	// reasons.
	Decisions []string
	// Reply is the final answer sent to the user when the task ended.
	Reply string
	// Substantive marks real work (files, folder, or a job) as opposed to a
	// trivial zero-edit reply, so a trivial task never evicts the real build's
	// continuity details.
	Substantive bool
}

// The bounds on the recent-work block, so it can never grow the prompt without
// limit however many tasks the caller passes or however long an ask or a
// standing line runs. The block rides in the cached part of the prompt, above
// the record, and an unbounded block up there would cost the record its room.
const (
	// MaxRecentTasks is the most recent tasks the block ever names. The caller
	// passes them newest first, and only this many are kept.
	MaxRecentTasks = 5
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
// "task N: ask — standing", at most MaxRecentTasks newest first, each line
// bounded in length. When the newest item is a trivial zero-edit reply, the
// newest substantive task or job also carries its folder, files, ports, and
// reply details so real project continuity is never lost.
func recentWorkText(tasks []RecentTask) string {
	if len(tasks) > MaxRecentTasks {
		tasks = tasks[:MaxRecentTasks]
	}
	lines := make([]string, 0, len(tasks)*4)
	enrichedSubstantive := false
	for index, task := range tasks {
		status := ""
		if task.Status != "" && task.Status != "done" {
			status = " (" + task.Status + ")"
		}
		label := task.Label
		if label == "" {
			label = fmt.Sprintf("task %d", task.Number)
		}
		summaryLine := fmt.Sprintf("%s%s: %s — %s",
			label, status,
			cutToRunes(firstSentence(oneLine(task.Ask)), MaxRecentAskRunes),
			cutToRunes(oneLine(task.Standing), MaxRecentStandingRunes))
		lines = append(lines, summaryLine)
		hasDetails := task.Folder != "" || len(task.Ports) > 0 || len(task.Files) > 0 || len(task.Decisions) > 0 || strings.TrimSpace(task.Reply) != ""
		if index == 0 {
			lines = append(lines, recentHandoffDetails(task)...)
			if task.Substantive || task.Folder != "" || len(task.Files) > 0 {
				enrichedSubstantive = true
			}
		} else if !enrichedSubstantive && (task.Substantive || task.Folder != "" || len(task.Files) > 0) && hasDetails {
			lines = append(lines, recentHandoffDetails(task)...)
			enrichedSubstantive = true
		} else if task.Folder != "" || len(task.Ports) > 0 {
			lines = append(lines, recentLocationLines(task)...)
		}
	}
	return strings.Join(lines, "\n")
}

// recentLocationLines writes compact folder and port lines for older recent
// tasks so every recent project keeps its exact path and local address visible.
func recentLocationLines(task RecentTask) []string {
	details := []string{}
	if folder := strings.TrimSpace(task.Folder); folder != "" {
		details = append(details, "  folder: "+cutToRunes(oneLine(folder), MaxRecentReplyRunes))
	}
	if len(task.Ports) > 0 {
		details = append(details, "  ports: "+cutToRunes(oneLine(strings.Join(task.Ports, ", ")), MaxRecentReplyRunes))
	}
	return details
}

// recentHandoffDetails writes bounded detail lines for the most recent task or
// substantive build when full paths, folder, ports, decisions, or a final reply
// are available, so a follow-up starts with concrete context instead of blind.
func recentHandoffDetails(task RecentTask) []string {
	details := recentLocationLines(task)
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
