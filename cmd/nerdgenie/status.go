package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/JaredTate/nerdgenie/internal/channel"
	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
)

// statusForAScreen is what a screen is told the moment it attaches and on every
// heartbeat: which model is in use, which task is running, that the agent is
// answering for itself, and the command list the palette is filled from.
func (running *agent) statusForAScreen() map[string]string {
	// Every piece is looked at before it is read. The event stream sends its
	// first status five seconds after it is built, and it is built while the
	// rest of the agent is still being put together; a panic in that goroutine
	// cannot be recovered, so it would take the whole program with it.
	fields := map[string]string{
		contract.StatusFieldState:   contract.StateIdle,
		contract.StatusFieldHealthy: "true",
	}
	if running.model != nil {
		fields[contract.StatusFieldModel] = running.model.Name()
		fields[contract.StatusFieldThink] = string(running.reportedThinkLevel(running.model.Name()))
		fields[contract.StatusFieldBudget] = running.budgetLine()
	}
	if running.watched != nil {
		running.watched.fillStatus(fields)
	}
	if running.loop != nil {
		number := running.loop.Running()
		fields[contract.StatusFieldTask] = number
		running.fillTheJob(fields)
		running.fillTheTask(fields, number)
	}
	running.fillTheWaitingJobs(fields)
	if running.loopIsBusy() {
		fields[contract.StatusFieldState] = contract.StateThinking
	}
	if running.guard != nil && !running.guard.Healthy() {
		fields[contract.StatusFieldHealthy] = "false"
	}
	if running.registry != nil {
		fields[contract.StatusFieldCommands] = running.commandList()
	}
	if line := running.lastRecordLine(); line != "" {
		fields[contract.StatusFieldRecordLine] = line
	}
	if line := running.lastToolLine(); line != "" {
		fields[contract.StatusFieldToolLine] = line
	}
	return fields
}

// fillTheJob writes the job the running task belongs to, which is what the side
// panel draws: the job's number, its ask, which of its tasks is running, and
// its task list. All four are sent empty when the running task is a person's
// or nothing is running, so that a screen goes back to its count of jobs rather
// than keeping the job it drew last. A job whose record cannot be read is
// still named by its number and its task, because a person watching a job
// that has just gone wrong wants to know which one it was.
func (running *agent) fillTheJob(fields map[string]string) {
	for _, field := range []string{
		contract.StatusFieldJob, contract.StatusFieldJobAsk, contract.StatusFieldJobName,
		contract.StatusFieldJobTask, contract.StatusFieldJobTasks,
		contract.StatusFieldJobStarted, contract.StatusFieldJobTaskTimes,
	} {
		fields[field] = ""
	}
	fromJob, there := running.loop.RunningJobTask()
	if !there || running.jobs == nil {
		return
	}
	held, err := running.jobs.Load(context.Background(), fromJob.JobID)
	if err != nil {
		fields[contract.StatusFieldJob] = fromJob.JobID
		fields[contract.StatusFieldJobTask] = fromJob.TaskID
		return
	}
	fillTheJobFields(fields, fromJob, held)
	if timing, err := running.jobs.Timing(context.Background(), fromJob.JobID); err == nil {
		fillTheJobTiming(fields, held, timing)
	}
}

// fillTheJobTiming writes when the job was made and when each of its tasks
// began and ended, in the order of the job's list, which is what the panel
// draws the running times and the totals from. A job with no moments sends
// both fields empty.
func fillTheJobTiming(fields map[string]string, held contract.Record, timing contract.JobTiming) {
	fields[contract.StatusFieldJobStarted] = ""
	if !timing.Started.IsZero() {
		fields[contract.StatusFieldJobStarted] = timing.Started.UTC().Format(time.RFC3339Nano)
	}
	times := make([]contract.JobTaskTime, 0, len(held.Work.Tasks))
	for _, task := range held.Work.Tasks {
		if when, started := timing.Tasks[task.TaskID]; started {
			times = append(times, contract.JobTaskTime{TaskID: task.TaskID, Started: when.Started, Finished: when.Finished})
		}
	}
	fields[contract.StatusFieldJobTaskTimes] = contract.JobTaskTimeLines(times)
}

// fillTheJobFields writes the four job fields from the job's record and the
// task of it that is running.
func fillTheJobFields(fields map[string]string, fromJob contract.TaskToRun, held contract.Record) {
	fields[contract.StatusFieldJob] = fromJob.JobID
	fields[contract.StatusFieldJobAsk] = onOneLine(held.Goal.Ask)
	fields[contract.StatusFieldJobName] = onOneLine(held.Goal.Name)
	fields[contract.StatusFieldJobTask] = fromJob.TaskID
	fields[contract.StatusFieldJobTasks] = contract.JobTaskLines(held.Work.Tasks)
}

// fillTheTask writes the seven fields a screen draws for the running task, all
// read from its record: the ask folded onto one line beside the task's number,
// the way the job's ask travels; the plan one step per line under it, each
// marked done or not; the situation one fact per line; the failures one per
// line with their causes; the cached tokens of the last call; the round, which
// is the record's latest checkpoint; and when the task began, which is the
// time of its first event in the log. All seven are sent empty when no task is
// running or its record cannot be read, so that a screen which drew a task a
// moment ago clears it rather than keeping the last one. The number is the
// loop's running task, which is empty until the task's first tool call writes
// its record.
func (running *agent) fillTheTask(fields map[string]string, number string) {
	for _, field := range []string{
		contract.StatusFieldTaskAsk, contract.StatusFieldPlan, contract.StatusFieldSituation,
		contract.StatusFieldFailures, contract.StatusFieldCachedTokens, contract.StatusFieldRound,
		contract.StatusFieldTaskStarted,
	} {
		fields[field] = ""
	}
	if number == "" || running.events == nil {
		return
	}
	ctx := context.Background()
	keeper, ok := loadTaskKeeper(ctx, running.events, number)
	if !ok {
		return
	}
	held := keeper.Record()
	fields[contract.StatusFieldTaskAsk] = onOneLine(held.Goal.Ask)
	fields[contract.StatusFieldPlan] = planLines(held.Work.Plan)
	fields[contract.StatusFieldSituation] = strings.Join(held.Work.Situation, "\n")
	fields[contract.StatusFieldFailures] = failureLines(held.Lessons.Failures)
	fields[contract.StatusFieldCachedTokens] = strconv.Itoa(held.Header.Cost.CachedInputTokens)
	fields[contract.StatusFieldRound] = strconv.Itoa(keeper.LatestCheckpoint())
	fields[contract.StatusFieldTaskStarted] = running.cachedTaskStartedAt(ctx, number)
}

// failureLines writes a task's failures the way StatusFieldFailures carries
// them: one per line, its label, what went wrong, and the cause after the word
// Cause, each folded onto its one line.
func failureLines(failures []contract.Failure) string {
	lines := make([]string, 0, len(failures))
	for _, failure := range failures {
		lines = append(lines, onOneLine(failure.ID+" "+failure.Text+" Cause: "+failure.Cause))
	}
	return strings.Join(lines, "\n")
}

// cachedTaskStartedAt returns when the named task began, caching the value per
// task number on the agent so 500ms status refreshes do not rescan the event
// log every half second.
func (running *agent) cachedTaskStartedAt(ctx context.Context, number string) string {
	running.busyGuard.Lock()
	if running.taskStartedID == number && running.taskStartedTime != "" {
		cached := running.taskStartedTime
		running.busyGuard.Unlock()
		return cached
	}
	running.busyGuard.Unlock()

	started := taskStartedAt(ctx, running.events, number)
	if started != "" {
		running.busyGuard.Lock()
		running.taskStartedID = number
		running.taskStartedTime = started
		running.busyGuard.Unlock()
	}
	return started
}

// taskStartedAt is when a task began, which is the time of its first event in
// the log, written the RFC 3339 way. It is empty when the log cannot be read
// or holds nothing under the number.
func taskStartedAt(ctx context.Context, store contract.Store, number string) string {
	events, err := store.ByTask(ctx, number)
	if err != nil || len(events) == 0 {
		return ""
	}
	return events[0].Occurred.UTC().Format(time.RFC3339)
}

// planLines writes a task's plan the way StatusFieldPlan carries it: one step
// per line, each beginning with "[x] " when the step is done and "[ ] " when it
// is not, then the step's text folded onto the one line. The marks are the ones
// contract.JobTaskLines uses for a job's tasks, so the panel reads a plan and a
// task list back the same way.
func planLines(plan []contract.PlanStep) string {
	lines := make([]string, 0, len(plan))
	for _, step := range plan {
		mark := "[ ] "
		if step.Done {
			mark = "[x] "
		}
		lines = append(lines, mark+onOneLine(step.Text))
	}
	return strings.Join(lines, "\n")
}

// fillTheWaitingJobs writes how many jobs are waiting, which is what the side
// panel draws when no job's task is running. A waiting job is one still working
// through its tasks, so the count is of the jobs the store holds at running
// that no clock makes the tasks of; it is sent empty when none are, so a screen
// draws nothing rather than a zero. A job store that cannot be listed costs
// the count and nothing more.
func (running *agent) fillTheWaitingJobs(fields map[string]string) {
	fields[contract.StatusFieldJobs] = ""
	if running.jobs == nil {
		return
	}
	listed, err := running.jobs.List(context.Background())
	if err != nil {
		return
	}
	waiting := 0
	for _, summary := range listed {
		// A job made by the clock is always running and always has a next
		// run, and it is the clock's work rather than work waiting for the
		// loop: the nightly self-check said "1 job waiting" through a whole
		// day.
		if summary.State == contract.JobRunning && summary.NextRun.IsZero() {
			waiting++
		}
	}
	if waiting > 0 {
		fields[contract.StatusFieldJobs] = strconv.Itoa(waiting)
	}
}

// commandList is the palette: one command per line, its name and its help with
// the separator the screen reads between them.
func (running *agent) commandList() string {
	listed := strings.Builder{}
	for _, one := range running.registry.All() {
		listed.WriteString(channel.CommandPrefix + one.Name + contract.StatusCommandSeparator + one.Help + "\n")
	}
	return strings.TrimRight(listed.String(), "\n")
}

// budgetLine says in plain words what one task may spend, which is the caps the
// configuration set: "no budget" unless the user set one, which is the shipped
// default, and otherwise the rounds, the time, or both, the way the record's
// own header says it.
func (running *agent) budgetLine() string {
	caps := running.settings.Caps
	parts := []string{}
	if caps.RoundsPerTask > 0 {
		parts = append(parts, fmt.Sprintf("%d rounds", caps.RoundsPerTask))
	}
	if caps.TimePerTask > 0 {
		parts = append(parts, plainDuration(caps.TimePerTask))
	}
	if len(parts) == 0 {
		return "no budget"
	}
	return strings.Join(parts, ", ") + " per task"
}

// plainDuration writes a length of time the way a person says it.
func plainDuration(long time.Duration) string {
	switch {
	case long >= time.Hour && long%time.Hour == 0:
		return fmt.Sprintf("%dh", int(long/time.Hour))
	case long >= time.Minute:
		return fmt.Sprintf("%dm", int(long/time.Minute))
	default:
		return long.String()
	}
}

// tellTheScreens sends the status to every attached screen at once, rather than
// leaving it until the next heartbeat, which is what makes a call that has just
// begun or just ended show up straight away.
func (running *agent) tellTheScreens() {
	if running.stream == nil || running.registry == nil {
		return
	}
	_ = running.stream.Publish(contract.SocketEnvelope{
		Type:   contract.SocketStatus,
		Fields: running.statusForAScreen(),
	})
}

// noteRecordLine remembers the newest line about a task or a job and tells the
// screens at once, so that a person sees work start and finish as it happens.
func (running *agent) noteRecordLine(line string) {
	// A task beginning is where the data boundary is rolled, so that no two
	// tasks ever mark their tool results the same way. This is the one place
	// that fires for a message and for a job's task alike.
	if running.builder != nil && strings.Contains(line, " started"+loop.RecordLineSeparator) {
		running.builder.startingATask()
	}
	running.busyGuard.Lock()
	running.recordLine = onOneLine(line)
	running.busyGuard.Unlock()
	running.tellTheScreens()
}

// lastRecordLine is the newest line about a task or a job.
func (running *agent) lastRecordLine() string {
	running.busyGuard.Lock()
	defer running.busyGuard.Unlock()
	return running.recordLine
}

// noteToolLine remembers the line for the tool call in flight and tells the
// screens at once, so that a person watching seven tool calls go by sees each
// one rather than a spinner.
func (running *agent) noteToolLine(line string) {
	running.busyGuard.Lock()
	running.toolLine = onOneLine(line)
	running.busyGuard.Unlock()
	running.tellTheScreens()
}

// lastToolLine is the newest line about a tool call.
func (running *agent) lastToolLine() string {
	running.busyGuard.Lock()
	defer running.busyGuard.Unlock()
	return running.toolLine
}

// onOneLine folds text onto one line. The strip draws these in one row beside
// everything else, and a line break in one of them would tear the frame in two;
// what a person asked for is their own text and may hold anything at all.
func onOneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
