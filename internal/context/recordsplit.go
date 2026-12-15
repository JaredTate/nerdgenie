package context

import (
	"strings"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/record"
)

// The two headings the record is cut between. The printer always writes all four
// headings, always in this order, so cutting on them is exact.
const (
	goalHeading = "## Goal"
	workHeading = "## Work"
	// doneListLabel opens the done list inside the goal. The list is written
	// and marked as the work goes, so it is cut out of the goal and rides in
	// the tail with the plan.
	doneListLabel = "Done when:"
	// whyPrefix and stopWhenLabel mark the two other fields the model writes
	// mid-task with the task tool. Keeping them in Stable busted the KV cache
	// on whichever round the model first recorded them, so they ride in Body
	// alongside the done list.
	whyPrefix     = "Why: "
	namePrefix    = "Name: "
	stopWhenLabel = "Stop and tell the user if:"
)

// recordParts is one printed record cut into the pieces that change at different
// paces. A provider's prompt cache keeps whatever the last call and this one
// share from the first byte and stops at the first byte that differs, so what
// changes least goes first and what changes on every call goes last.
type recordParts struct {
	// Stable is the goal without its done list, and the rules. They change
	// only when the user corrects the work, so they go into the system prompt
	// above cache boundary C. The done list is not among them: it is written
	// and then marked line by line as the work is proved, and every one of
	// those writes used to rewrite the system prompt and cost the whole
	// conversation under it, a hundred and thirty-five seconds on the local
	// model at sixty thousand tokens.
	Stable string
	// Body is the done list, then the work and the lessons with the list of
	// results taken out. It changes only when the model edits its plan or its
	// lists or proves a done line, so it is the first message below the cache
	// line.
	Body string
	// Results is the list of results, label line and all. It grows by a line
	// every round, so it goes at the tail, where what grows costs only itself.
	Results string
	// Standing is the header: the status line with the budget left, and the cost
	// of the last call. Those two lines are written anew on every single call,
	// so they are the very last thing the model reads.
	Standing string
}

// splitRecord cuts a printed record into those four pieces.
//
// It prints through record.PrintForTheModel rather than record.Print, so an ask
// too long to ride in every prompt arrives as its first quarter and one line
// saying how to read the rest. The stored record keeps the user's words entire.
//
// A record that has not been made yet, which is what the first turn of a task
// holds, splits into nothing at all.
func splitRecord(held contract.Record) recordParts {
	if held.Header.Kind == "" {
		return recordParts{}
	}
	lines := strings.Split(strings.TrimRight(string(record.PrintForTheModel(held)), "\n"), "\n")
	goalAt, workAt := lineAt(lines, goalHeading), lineAt(lines, workHeading)
	if goalAt < 0 || workAt < goalAt {
		return recordParts{Body: strings.Join(lines, "\n")}
	}
	body, results := cutOutTheResults(lines[workAt:])
	stable, doneList := cutOutLabeledList(lines[goalAt:workAt], doneListLabel)
	stable, nameLine := cutOutPrefixedLine(stable, namePrefix)
	stable, whyLine := cutOutPrefixedLine(stable, whyPrefix)
	stable, stopList := cutOutLabeledList(stable, stopWhenLabel)
	bodyPrefix := make([]string, 0, 5)
	for _, piece := range []string{doneList, nameLine, whyLine, stopList, body} {
		if piece != "" {
			bodyPrefix = append(bodyPrefix, piece)
		}
	}
	body = strings.Join(bodyPrefix, "\n\n")
	return recordParts{
		Stable:   strings.TrimRight(strings.Join(stable, "\n"), "\n"),
		Body:     strings.TrimRight(body, "\n"),
		Results:  results,
		Standing: strings.TrimRight(strings.Join(lines[:goalAt], "\n"), "\n"),
	}
}

// cutOutLabeledList takes a label line and its following "- " items out of
// lines and hands them back on their own so model-written fields can ride in
// the tail without moving the stable prefix.
func cutOutLabeledList(lines []string, label string) (rest []string, section string) {
	at := lineAt(lines, label)
	if at < 0 {
		return lines, ""
	}
	end := at + 1
	for end < len(lines) && strings.HasPrefix(lines[end], resultItemMark) {
		end++
	}
	kept := make([]string, 0, len(lines))
	kept = append(kept, lines[:at]...)
	kept = append(kept, lines[end:]...)
	return kept, strings.Join(lines[at:end], "\n")
}

// cutOutPrefixedLine takes the first line beginning with prefix out of lines
// and hands it back on its own.
func cutOutPrefixedLine(lines []string, prefix string) (rest []string, matched string) {
	for at, line := range lines {
		if strings.HasPrefix(line, prefix) {
			kept := make([]string, 0, len(lines)-1)
			kept = append(kept, lines[:at]...)
			kept = append(kept, lines[at+1:]...)
			return kept, line
		}
	}
	return lines, ""
}

// cutOutTheResults takes the list of results out of the work and hands it back
// on its own, label line and all, so that the one part of the record which grows
// every round can go at the tail of the prompt instead of in the middle of it.
// Work with no list yet is handed back whole, with nothing beside it.
func cutOutTheResults(lines []string) (rest string, results string) {
	label := theResultLabel(lines)
	if label < 0 {
		return strings.Join(lines, "\n"), ""
	}
	end := label + 1
	for end < len(lines) && strings.HasPrefix(lines[end], resultItemMark) {
		end++
	}
	if end == label+1 {
		return strings.Join(lines, "\n"), ""
	}
	kept := make([]string, 0, len(lines))
	kept = append(kept, lines[:label]...)
	kept = append(kept, lines[end:]...)
	return strings.Join(kept, "\n"), strings.Join(lines[label:end], "\n")
}

// lineAt is where a heading sits among the lines, or minus one when the printer
// wrote no such line.
func lineAt(lines []string, heading string) int {
	for at, line := range lines {
		if line == heading {
			return at
		}
	}
	return -1
}
