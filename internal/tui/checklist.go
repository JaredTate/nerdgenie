package tui

import (
	"strconv"
	"strings"

	"github.com/JaredTate/nerdgenie/internal/clock"
	"github.com/JaredTate/nerdgenie/internal/contract"
)

const (
	// maxPlanSteps is how many steps of a plan the panel draws before it says
	// how many more there are, so that a plan of fifty steps is not the whole
	// screen.
	maxPlanSteps = 8
	// maxJobTasks is how many tasks of a job the panel draws before it says
	// how many more there are, so that a job of two hundred tasks is not the
	// whole screen. Twelve is the job in section 4 of NERDGENIE.md drawn whole.
	maxJobTasks = 12
	// stepIndent is how far the running task's plan is drawn in under it, so
	// that the steps read as part of that task and of no other.
	stepIndent = 2
)

// checkMark is the state of one item on the checklist. One glyph carries it on
// its own, so that a terminal with no colour still reads the list.
type checkMark int

const (
	// markPlanned is an item still to come.
	markPlanned checkMark = iota
	// markRunning is the item the work is at.
	markRunning
	// markDone is an item that is finished.
	markDone
)

// span is the glyph of a mark and the blank after it, in the colour the mark
// is drawn in: green for a check, DigiByte blue for the pointer, dim for a
// ring.
func (mark checkMark) span() span {
	switch mark {
	case markDone:
		return span{style: styleDone, text: string(doneGlyph) + " "}
	case markRunning:
		return span{style: styleBrand, text: string(runningGlyph) + " "}
	default:
		return span{style: styleDim, text: string(plannedGlyph) + " "}
	}
}

// wordsStyle is how the words after a mark are drawn: white on the item the
// work is at, so the eye lands there, and dim on every other.
func (mark checkMark) wordsStyle() style {
	if mark == markRunning {
		return styleNormal
	}
	return styleDim
}

// checklistItems is the checklist with its click targets: a header naming
// what is being worked on, a rule, one row per item, a rule, and how far the
// work has got. A job's items are its tasks with the running task's plan
// under it; a plain task's items are its plan steps. A header with no items
// under it stands alone, without rules, and no header at all is drawn while
// nothing is running.
func (screen *Screen) checklistItems() []panelLine {
	items := screen.checklistHeader()
	if len(items) == 0 {
		return nil
	}
	rows, total, done := screen.checklistRows()
	if len(rows) == 0 {
		return items
	}
	width := screen.panelTextWidth()
	items = append(items, panelLine{drawn: panelRule(width)})
	items = append(items, rows...)
	items = append(items, panelLine{drawn: panelRule(width)})
	progress := appendPanelWords(nil, styleAccent, strconv.Itoa(done)+" of "+strconv.Itoa(total)+" done", width)
	return append(items, panelLine{drawn: progress[0]})
}

// checklistItemsWithin builds the same checklist bounded to at most budget rows
// so lower panel groups (STATE, FAILURES, ROUND) are not pushed off the bottom
// of the terminal when a long job and plan are running at the same time.
func (screen *Screen) checklistItemsWithin(budget int) []panelLine {
	items := screen.checklistHeader()
	if len(items) == 0 {
		return nil
	}
	width := screen.panelTextWidth()
	rowBudget := budget - len(items) - 3
	if rowBudget < 1 {
		return screen.checklistItems()
	}

	if screen.job == "" {
		steps := planSteps(screen.plan)
		if len(steps) == 0 {
			return items
		}
		rows := compactPlanStepLines(steps, 0, width, rowBudget)
		items = append(items, panelLine{drawn: panelRule(width)})
		items = append(items, withoutTargets(rows)...)
		items = append(items, panelLine{drawn: panelRule(width)})
		progress := appendPanelWords(nil, styleAccent, strconv.Itoa(stepsDone(steps))+" of "+strconv.Itoa(len(steps))+" done", width)
		return append(items, panelLine{drawn: progress[0]})
	}

	tasks := contract.ParseJobTaskLines(screen.jobTasks)
	if len(tasks) == 0 {
		return items
	}
	done := 0
	runningAt := -1
	firstOpen := -1
	for at, task := range tasks {
		if task.Done {
			done++
		} else if firstOpen < 0 {
			firstOpen = at
		}
		if task.TaskID != "" && task.TaskID == screen.jobTask {
			runningAt = at
		}
	}
	focus := runningAt
	if focus < 0 {
		focus = max(firstOpen, 0)
	}

	steps := planSteps(screen.plan)
	planLines := []row{}
	if runningAt >= 0 && len(steps) > 0 {
		markers := 0
		if focus > 0 {
			markers++
		}
		if focus+1 < len(tasks) {
			markers++
		}
		// Leave room for the running task row plus any earlier/more summary lines.
		maxSteps := min(len(steps), max(rowBudget-1-markers, 0))
		if rowBudget >= 6 && maxSteps > rowBudget-4 {
			maxSteps = max(rowBudget-4, 1)
		}
		if maxSteps > 0 {
			planLines = compactPlanStepLines(steps, stepIndent, width, maxSteps)
		}
	}

	// Pick a contiguous slice [start, end) of tasks containing focus so the
	// running task, its plan steps, and adjacent tasks all fit within rowBudget.
	start, end := focus, focus+1
	used := func(s, e int) int {
		n := (e - s) + len(planLines)
		if s > 0 {
			n++
		}
		if e < len(tasks) {
			n++
		}
		return n
	}
	for {
		grew := false
		// Prefer showing upcoming tasks first, then a couple of recent finished ones.
		if end < len(tasks) && used(start, end+1) <= rowBudget {
			end++
			grew = true
		}
		if start > 0 && used(start-1, end) <= rowBudget {
			start--
			grew = true
		}
		if !grew {
			break
		}
	}

	rows := []panelLine{}
	if start > 0 {
		allDone := true
		for at := 0; at < start; at++ {
			if !tasks[at].Done {
				allDone = false
				break
			}
		}
		summary := row{}
		if allDone {
			summary.addSpan(markDone.span())
			summary.add(styleDim, cutWithEllipsis(strconv.Itoa(start)+" earlier tasks done", width-summary.width))
		} else {
			summary.add(styleDim, cutWithEllipsis("… "+strconv.Itoa(start)+" earlier tasks", width))
		}
		rows = append(rows, panelLine{drawn: summary})
	}
	for at := start; at < end; at++ {
		task := tasks[at]
		running := at == runningAt
		rows = append(rows, panelLine{drawn: jobTaskLine(task, running, screen.taskTook(task, running), width), target: taskTarget(task.TaskID)})
		if running && len(planLines) > 0 {
			rows = append(rows, withoutTargets(planLines)...)
		}
	}
	if end < len(tasks) {
		more := appendPanelWords(nil, styleDim, "and "+strconv.Itoa(len(tasks)-end)+" more tasks", width)
		rows = append(rows, panelLine{drawn: more[0]})
	}

	items = append(items, panelLine{drawn: panelRule(width)})
	items = append(items, rows...)
	items = append(items, panelLine{drawn: panelRule(width)})
	progress := appendPanelWords(nil, styleAccent, strconv.Itoa(done)+" of "+strconv.Itoa(len(tasks))+" done", width)
	return append(items, panelLine{drawn: progress[0]})
}

// compactPlanStepLines draws plan steps within maxRows lines, keeping the
// active (first undone) step visible with an indicator if steps were trimmed.
func compactPlanStepLines(steps []planStep, indent int, width int, maxRows int) []row {
	if maxRows <= 0 || len(steps) == 0 {
		return nil
	}
	if len(steps) <= maxRows {
		return planStepLines(steps, indent, width)
	}
	active := len(steps) - 1
	for at, step := range steps {
		if !step.done {
			active = at
			break
		}
	}
	// Show steps starting just before active so the person sees what just finished
	// and what is running now.
	start := max(active-1, 0)
	room := maxRows - 1 // reserve one line for "and N more steps"
	if room < 1 {
		room = 1
	}
	end := min(start+room, len(steps))
	if end-start < room && start > 0 {
		start = max(end-room, 0)
	}
	lines := []row{}
	pointed := false
	for at := 0; at < start; at++ {
		if !steps[at].done {
			pointed = true
			break
		}
	}
	for at := start; at < end; at++ {
		step := steps[at]
		mark := markPlanned
		switch {
		case step.done:
			mark = markDone
		case !pointed:
			mark, pointed = markRunning, true
		}
		line := row{}
		line.blanks(indent)
		line.addSpan(mark.span())
		line.add(mark.wordsStyle(), cutWithEllipsis(step.text, width-line.width))
		lines = append(lines, line)
	}
	if hidden := len(steps) - (end - start); hidden > 0 {
		line := row{}
		line.blanks(indent)
		line.add(styleDim, cutWithEllipsis("and "+strconv.Itoa(hidden)+" more steps", width-indent))
		lines = append(lines, line)
	}
	return lines
}

// checklistHeader names what is being worked on: "JOB 4 · Tater Tots Tetris"
// while a job's task is running, with the job's ask on a dim line under it when
// the job has no name, so an older job still says what it is; "TASK 17 · Post
// a tweet a…" while a plain task runs, its ask cut with an ellipsis, or "TASK
// 17" alone until the ask has reached the screen; and nothing at all when
// nothing is running. The header is the click target for the job or the task
// it names.
func (screen *Screen) checklistHeader() []panelLine {
	width := screen.panelTextWidth()
	switch {
	case screen.job != "":
		items := []panelLine{{drawn: checklistTitle("JOB", screen.job, screen.jobName, screen.jobElapsedWords(), width), target: "job:" + screen.job}}
		for _, line := range appendPanelWords(nil, styleDim, screen.jobAskWhenUnnamed(), width) {
			items = append(items, panelLine{drawn: line})
		}
		return items
	case screen.taskID != "":
		number := taskNumber(screen.taskID)
		return []panelLine{{drawn: checklistTitle("TASK", number, screen.taskAsk, "", width), target: "task:" + number}}
	default:
		return nil
	}
}

// jobAskWhenUnnamed is the job's ask, drawn under its header only when the
// job has no name, and nothing otherwise.
func (screen *Screen) jobAskWhenUnnamed() string {
	if screen.jobName != "" {
		return ""
	}
	return screen.jobAsk
}

// checklistTitle draws the header: the word in bold white, the number in the
// accent, the name, when there is one, in bold white after a dim dot, and the
// running time, when it is known, dim after another dot. The time is never
// cut: the name is what the ellipsis shortens.
func checklistTitle(word string, number string, name string, took string, width int) row {
	line := row{}
	line.add(styleBold, word)
	line.add(styleAccent, " "+number)
	if name != "" {
		line.add(styleDim, " · ")
		line.add(styleBold, cutWithEllipsis(name, width-line.width-displayWidth(timePart(took))))
	}
	line.add(styleDim, timePart(took))
	line.keepWithin(width)
	return line
}

// timePart is the dim tail a row ends with when its time is known, " · 3m
// 12s", and nothing when it is not.
func timePart(took string) string {
	if took == "" {
		return ""
	}
	return " · " + took
}

// jobElapsedWords is how long the running job has run, such as "17m", live
// from the moment it was made to the screen's clock, or nothing when the
// program has not said when it began.
func (screen *Screen) jobElapsedWords() string {
	if screen.jobStarted.IsZero() {
		return ""
	}
	return elapsedWords(screen.now.Sub(screen.jobStarted))
}

// taskTook is what a job's task row ends with: what a finished task took, to
// the second; how long the running task has run, live; and nothing for a task
// the program has sent no moments for.
func (screen *Screen) taskTook(task contract.JobTask, running bool) string {
	if task.TaskID == "" {
		return ""
	}
	for _, one := range screen.jobTaskTimes {
		if one.TaskID != task.TaskID {
			continue
		}
		switch {
		case !one.Finished.IsZero():
			return clock.Words(one.Finished.Sub(one.Started))
		case running:
			return elapsedWords(screen.now.Sub(one.Started))
		}
		return ""
	}
	return ""
}

// taskNumber is a task's number without the word in front of it, because the
// program sends "17" from one place and "task 17" from another, and the header
// writes the word itself.
func taskNumber(id string) string {
	return strings.TrimSpace(strings.TrimPrefix(id, "task"))
}

// checklistRows are the rows between the two rules, with how many items there
// are in all and how many are done. For a job they are one row per task, at
// most maxJobTasks of them, each the click target for its task, with the
// running task's plan indented under it and under no other; for a plain task
// they are its plan steps.
func (screen *Screen) checklistRows() ([]panelLine, int, int) {
	width := screen.panelTextWidth()
	if screen.job == "" {
		steps := planSteps(screen.plan)
		return withoutTargets(planStepLines(steps, 0, width)), len(steps), stepsDone(steps)
	}
	tasks := contract.ParseJobTaskLines(screen.jobTasks)
	shown := tasks
	if len(shown) > maxJobTasks {
		shown = shown[:maxJobTasks]
	}
	rows := []panelLine{}
	for _, task := range shown {
		running := task.TaskID != "" && task.TaskID == screen.jobTask
		rows = append(rows, panelLine{drawn: jobTaskLine(task, running, screen.taskTook(task, running), width), target: taskTarget(task.TaskID)})
		if running {
			rows = append(rows, withoutTargets(planStepLines(planSteps(screen.plan), stepIndent, width))...)
		}
	}
	if len(tasks) > len(shown) {
		more := appendPanelWords(nil, styleDim, "and "+strconv.Itoa(len(tasks)-len(shown))+" more tasks", width)
		rows = append(rows, panelLine{drawn: more[0]})
	}
	done := 0
	for _, task := range tasks {
		if task.Done {
			done++
		}
	}
	return rows, len(tasks), done
}

// taskTarget is the click target of a job's task row, or nothing for a task
// the program gave no id.
func taskTarget(id string) string {
	if id == "" {
		return ""
	}
	return "task:" + id
}

// withoutTargets wraps rows that are nothing to click as panel lines.
func withoutTargets(lines []row) []panelLine {
	items := make([]panelLine, len(lines))
	for at, line := range lines {
		items[at] = panelLine{drawn: line}
	}
	return items
}

// jobTaskLine draws one task of the job on one row: the glyph of its state,
// its label dim, its words, white on the running task and dim on the rest,
// cut with an ellipsis to the panel, because a checklist is one row per item,
// and its time dim after a dot when it is known: what a finished task took,
// or how long the running one has run. The time is never cut; the words are.
func jobTaskLine(task contract.JobTask, running bool, took string, width int) row {
	mark := markPlanned
	switch {
	case task.Done:
		mark = markDone
	case running:
		mark = markRunning
	}
	line := row{}
	line.addSpan(mark.span())
	if task.TaskID != "" {
		line.add(styleDim, task.TaskID+" ")
	}
	line.add(mark.wordsStyle(), cutWithEllipsis(task.Text, width-line.width-displayWidth(timePart(took))))
	line.add(styleDim, timePart(took))
	line.keepWithin(width)
	return line
}

// planStep is one step of the running task's plan: its words, and whether it is
// done.
type planStep struct {
	// done is whether the step is finished.
	done bool
	// text is the step in the record's own words.
	text string
}

// planSteps reads the plan the program sent: one step per line, each beginning
// with "[x] " when the step is done and "[ ] " when it is not. A line in any
// other shape is read as a step that is not done, because a plan the screen
// cannot quite parse is still a plan worth showing.
func planSteps(plan string) []planStep {
	steps := []planStep{}
	for _, line := range strings.Split(plan, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if rest, marked := strings.CutPrefix(line, "[x] "); marked {
			steps = append(steps, planStep{done: true, text: rest})
			continue
		}
		steps = append(steps, planStep{text: strings.TrimPrefix(line, "[ ] ")})
	}
	return steps
}

// stepsDone counts the steps of a plan that are finished.
func stepsDone(steps []planStep) int {
	done := 0
	for _, step := range steps {
		if step.done {
			done++
		}
	}
	return done
}

// planStepLines draws the steps of a plan, each on one row indented by a number
// of columns: a check on every finished step, the pointer on the first that is
// not, because that is where the work stands, and a ring on the rest. At most
// maxPlanSteps are drawn, and a plan with more says how many more there are.
func planStepLines(steps []planStep, indent int, width int) []row {
	shown := steps
	if len(shown) > maxPlanSteps {
		shown = shown[:maxPlanSteps]
	}
	lines := []row{}
	pointed := false
	for _, step := range shown {
		mark := markPlanned
		switch {
		case step.done:
			mark = markDone
		case !pointed:
			mark, pointed = markRunning, true
		}
		line := row{}
		line.blanks(indent)
		line.addSpan(mark.span())
		line.add(mark.wordsStyle(), cutWithEllipsis(step.text, width-line.width))
		lines = append(lines, line)
	}
	if len(steps) > len(shown) {
		line := row{}
		line.blanks(indent)
		line.add(styleDim, cutWithEllipsis("and "+strconv.Itoa(len(steps)-len(shown))+" more steps", width-indent))
		lines = append(lines, line)
	}
	return lines
}
