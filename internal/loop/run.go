package loop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	workingcontext "github.com/JaredTate/nerdgenie/internal/context"
	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/record"
	"github.com/JaredTate/nerdgenie/internal/repair"
)

// The bounds one task runs inside, beyond the budget itself.
const (
	// extraRounds is how many turns of the loop are left past the budget: the
	// one in which the loop notices the budget is spent and asks for the final
	// report with the tools off, and one of slack behind it. The report is one
	// model call, and it is the only one that ending makes.
	extraRounds = 2
	// MaxMessagesKept is how many recent messages the loop carries from one
	// call to the next. The record is what a task remembers; this is only the
	// tail of the conversation around it. When it is reached the oldest half
	// leaves at once, not one message a call: the live game build dropped one
	// message every call from round a hundred on, so the front of the prompt
	// moved on every call, the daemon reused nothing past the system prompt,
	// and a round that had cost twenty seconds cost a hundred and seventy.
	MaxMessagesKept = 200
	// MaxDoneCheckNudges is how many times the model is sent back to work for a
	// done list with nothing behind it before the task is given up on.
	MaxDoneCheckNudges = 3
	// MaxJobsMadeNoted is how many of the jobs one task makes are written down
	// so that its stopped report can name the one now running. One is the rule
	// and a handful is plenty; past that the oldest is forgotten.
	MaxJobsMadeNoted = 8
)

// run is one task in flight, with everything that is true only while it runs.
type run struct {
	theLoop    *Loop
	task       Task
	channel    contract.Channel
	keeper     *record.Keeper
	jobSummary string
	// jobAsk is the job's whole ask when the job was made from a work order,
	// which is what `read ask` on one of its tasks brings back, and empty
	// otherwise.
	jobAsk     string
	recentWork []workingcontext.RecentTask
	// standingOrder is the folder's NERDGENIE.md, read once at the start.
	standingOrder string
	// known is USER.md and MEMORY.md snapshotted once at task start so mid-task
	// memory writes do not move the prompt above the conversation.
	known *string
	// memoryHintSnap is Memory.Hint snapshotted once at task start so mid-task
	// orient lines do not churn the tail or pull unrelated cross-job facts.
	memoryHintSnap []string
	// projectFolder is the folder the job's work order named, expanded, read
	// once at the start from the job record; empty for a task with none.
	projectFolder string
	reviewSummary string
	reviewAliases string
	messages      []contract.Message
	// keepThrough is how many messages stood at the end of the last round that
	// made progress, or at the window's opening: a rewind cuts everything after
	// it and keeps the rest byte for byte.
	keepThrough   int
	roundsAllowed int
	timeAllowed   time.Duration
	startedAt     time.Time
	roundsUsed    int
	failedParses  int
	// cutOffsInARow counts the replies cut off at the output cap since the
	// last one that was not, and bounds how many are sent back.
	cutOffsInARow int
	doneNudges    int
	// mechanicalRefusals is how many times the harness's own file and command
	// checks have sent the model back for a done line that names a result.
	mechanicalRefusals int
	// checkFailures counts, per done line by number, how many times the
	// harness's own check of that line has failed in this task.
	checkFailures map[int]int
	// refusedByACheck says the last done check was refused by a bracketed
	// check the person wrote, which never counts as a done-check nudge.
	refusedByACheck bool
	recentCalls     []pastCall
	// wall watches the result stream for one result that keeps coming back
	// whatever the calls between, which the guard and the meter both miss.
	wall        sameWall
	lastOrient  string
	browserFact string
	// pageErrorFact holds the first runtime browser console or script error
	// seen on the active page until a clean reload or read clears it.
	pageErrorFact string
	// pageAddress is where the browser is, as its last result said, and is what
	// a hung page's scripts are read from.
	pageAddress string
	// saidTheMarkHint says the one-time hint about marks on the first line
	// was said.
	saidTheMarkHint bool
	// roundsSinceAFailureWrite counts the rounds since the model last wrote a
	// failure, which is what the nudge at ten rounds reads; it starts high so
	// that a task with no failure reads the plain stall line.
	roundsSinceAFailureWrite int
	commandFact              string
	continuedFact            string
	filesChanged             []string
	// changedSinceTheLastRun names the files written or edited since the last
	// test run, which are the cause a red run is written down with.
	changedSinceTheLastRun []string
	// testsFact is the state of the last test run, in one line for the
	// situation, or empty until a test runner has been seen.
	testsFact string
	// lastTestsGreen says the newest test run the harness holds passed whole,
	// which is when a code change with no failing test behind it is told so.
	lastTestsGreen bool
	// lastFailingSet is what was failing on the last red run, so that the same
	// run seen again is not a second failure.
	lastFailingSet string
	// probesSinceEdit counts throwaway scripts since the last edit; probeLineDue says the count hit its cap this round.
	probesSinceEdit int
	probeLineDue    bool
	// rewindsUsed counts the times the conversation was cleared to break a run of the same call; rewindDue says this round earned one.
	rewindsUsed int
	rewindDue   bool
	stallText   string
	// stallMark is the fingerprint of the call the stall was about, which a
	// rethink closes; closedCalls holds every call a rethink has closed, by
	// its mark, with the round it reopens at.
	stallMark   string
	closedCalls map[string]closedCall
	// The progress meter: rounds since the harness saw the work move, whether this round moved it, and how many stalls the rewind has cleared.
	roundsSinceProgress int
	progressThisRound   bool
	stallsAfterARewind  int
	// sinceAMarkMade counts the rounds since a step or done line was last
	// marked, which the same-wall detector reads: a wall is only a wall when
	// the work is not otherwise moving, so a result that keeps coming back
	// beside real progress does not stop the task.
	sinceAMarkMade int
	sawATestRun    bool
	// sameFailingRuns counts the test runs in a row on which the same tests
	// have failed, which is what the stuck line is said on.
	sameFailingRuns int
	// roundsAllMarked counts the rounds of tool calls since every done line
	// and plan step was marked, which is what the all-marked line is said on.
	roundsAllMarked int
	// callsMade counts the task's tool calls, finishNudged says the finish
	// nudge was said at the cap, and costLineSaid that the cost line against
	// the job's median was said, so each is said once.
	callsMade       int
	finishNudged    bool
	costLineSaid    bool
	lastFailedCount int
	// fewestFailed is the fewest failing tests any run of this task has
	// shown, which a run must beat to count as progress.
	fewestFailed               int
	roundsSinceTestStall       int
	testImprovedThisRound      bool
	browserProbesWithoutAction int
	browserProbeNudged         bool
	recentPictures             []labeledPicture
	changedSinceLastShot       bool
	upcomingJobTasks           []string
	visualCriticRefusals       int
	staleShotRefusals          int
	consecutiveCheckRefusals   int
	visualCriticPassedHash     string
	thingsRead                 map[string]bool
	// thingsSaid is every answer a look or a command has given this task, so
	// that one that says something new counts as a look at something new.
	thingsSaid map[string]bool
	// testCommand is the last shell command whose output read as a test run, run again after every change.
	testCommand string
	// jobToHandTo is the job made this round with a first task, whose tasks carry the work from here.
	jobToHandTo     string
	hadCorrection   bool
	hadFailure      bool
	hadStop         bool
	lessonUnoffered bool
	// saidHowToExpect says the model was told once how to write an expectation the harness can check.
	saidHowToExpect bool
	// lessonUnkept is why the review's lesson could not be kept, or empty.
	lessonUnkept string
	// sectionWritten is the heading of the architecture section the review
	// wrote at the task's end, or empty, for the report's last line.
	sectionWritten   string
	stopLine         string
	stopNow          string
	pinned           []workingcontext.Pin
	provedByTheReply []string
	jobsMade         []string
	number           string
	perTask          contract.ToolRegistry
}

// tools is the registry this task's calls go to: the one built for this task
// when the caller builds one, and the one every task shares otherwise.
func (running *run) tools() contract.ToolRegistry {
	if running.perTask != nil {
		return running.perTask
	}
	return running.theLoop.options.Tools
}

// useTheTaskRegistry asks the caller for the registry of this task. It is built
// before the first call, because the model has to be told about the tools on
// the very first one, and the record it is given finds the keeper when there is
// one, because a record is only made on the first tool call.
func (running *run) useTheTaskRegistry() error {
	if running.theLoop.options.ToolsForTask == nil {
		return nil
	}
	made, err := running.theLoop.options.ToolsForTask(running.number, theRecordOfTheTask{running: running})
	if err != nil {
		return fmt.Errorf("cannot build the tools for task %s: %w", running.number, err)
	}
	running.perTask = made
	return nil
}

// TaskRecord is the record of the task running now, as the tools that read and
// write it see it. A *record.Keeper is one, and so is what the loop hands the
// tools before the first tool call has made a record.
type TaskRecord interface {
	// Record returns the record as it stands.
	Record() contract.Record
	// Apply writes the model's half of it, all or nothing.
	Apply(ctx context.Context, update record.Update) error
	// Read brings back the whole text of one result by its label.
	Read(ctx context.Context, id string) (string, error)
}

// newRun sets one task up: its budget, its record if it is being resumed, the
// summary of its job if it belongs to one, and the user's message.
func (theLoop *Loop) newRun(ctx context.Context, task Task) (*run, error) {
	if task.Channel == nil {
		return nil, errors.New("a task needs a channel to answer on, so pass the one the message came in through")
	}
	running := &run{
		theLoop:       theLoop,
		task:          task,
		channel:       task.Channel,
		startedAt:     theLoop.options.Clock.Now(),
		roundsAllowed: budgetRounds(task, theLoop.options.Caps),
		timeAllowed:   budgetTime(task, theLoop.options.Caps),
		// No failure has been written yet, so the first nudge is the plain one.
		roundsSinceAFailureWrite: NudgeAfterRoundsWithoutProgress + 3,
	}
	if err := running.takeANumber(ctx); err != nil {
		return nil, err
	}
	// The recent work is gathered here, once, while the task starts, and reused
	// for every call it makes. It is read before the resume below writes this
	// task's own first running checkpoint, so a task picked up again sees the
	// work finished before it and not, wrongly, itself.
	jobID := ""
	if task.FromJob != nil {
		jobID = task.FromJob.JobID
	}
	recent, err := recentFinishedWork(ctx, theLoop.options.Store, theLoop.options.Memory, running.number, jobID)
	if err != nil {
		return nil, err
	}
	running.recentWork = recent
	if err := running.resume(ctx); err != nil {
		return nil, err
	}
	if err := running.useTheTaskRegistry(); err != nil {
		return nil, err
	}
	if err := running.readWhatRidesInFront(ctx); err != nil {
		return nil, err
	}
	if snap, ok := theLoop.options.Context.(knownSnapshotter); ok {
		known, err := snap.SnapshotKnown()
		if err != nil {
			return nil, err
		}
		running.known = &known
	}
	if theLoop.options.Memory != nil {
		if hint, err := theLoop.options.Memory.Hint(ctx, strings.TrimSpace(task.Message.Text)); err == nil {
			running.memoryHintSnap = hint
		}
	}
	running.openTheWindow(ctx, task)
	// The ask is written under the number the task has just taken rather than
	// under the record's, which does not exist until the first tool call, so
	// that the one event saying which screen the task came from is the task's
	// own. A restart reads it back to know whose task is waiting.
	if err := theLoop.logEvent(ctx, running.number, contract.EventMessage, task.Message); err != nil {
		return nil, err
	}
	// The answer a record-less job task is started afresh on follows the task's
	// own words, in front of the model and in the log, so that a restart reads
	// the same two messages the model was given. The question it answers goes
	// between the two as the model's own words, so the model reads question
	// then answer; it is already in the log, under the run that asked it.
	if task.Answer.Text != "" || len(task.Answer.Attachments) > 0 {
		running.remember(contract.Message{Role: contract.RoleAssistant, Text: task.Question})
		running.rememberUserMessage(task.Answer)
		if err := theLoop.logEvent(ctx, running.number, contract.EventMessage, task.Answer); err != nil {
			return nil, err
		}
	}
	if task.Correction.Text != "" {
		if err := running.steerFromTheStart(ctx, task.Correction.Text); err != nil {
			return nil, err
		}
	}
	return running, nil
}

// takeANumber gives the task the number its record will carry. It is settled
// before the first call, because the tools that write the record are built with
// it, and a task that never needs a record simply never uses it.
func (running *run) takeANumber(ctx context.Context) error {
	if running.task.ResumeID != "" {
		running.number = running.task.ResumeID
		return nil
	}
	number, err := running.theLoop.nextTaskNumber(ctx)
	if err != nil {
		return err
	}
	running.number = number
	return nil
}

// taskID is the record's number, and is empty until the first tool call makes
// one.
func (running *run) taskID() string {
	if running.keeper == nil {
		return ""
	}
	return running.keeper.ID()
}

// play runs the rounds, and ends the task as failed when a round could not be
// finished and the record still stands at running: a write that failed because
// the turn was cut off under it used to come straight back out of the loop,
// leaving the record at running with nobody working on it, which is a task the
// program has lost. The ending is written under a context of its own, so it
// lands even when the turn's is cancelled.
func (running *run) play(ctx context.Context) (Outcome, error) {
	outcome, err := running.playTheRounds(ctx)
	if err != nil && running.standsAtRunning() {
		return running.failHere(ctx, err)
	}
	return outcome, err
}

// standsAtRunning says whether the task has a record and that record still
// says it is running, which is the state nothing may leave a task in.
func (running *run) standsAtRunning() bool {
	return running.keeper != nil && running.keeper.Record().Header.Status == contract.StatusRunning
}

// playTheRounds runs round after round until the task reaches an end state. A
// task with a round budget is also held to that many rounds and the two spare
// ones here, as a second wall behind the check at the top of every round. A
// task with no round budget, which is the default, has no wall: what ends it is
// its own answer, a stop line, the person's stop, the detector, a failure, or
// the context it runs under being cancelled, and nothing else.
func (running *run) playTheRounds(ctx context.Context) (Outcome, error) {
	for round := 0; running.mayPlayRound(round); round++ {
		outcome, more, err := running.oneRound(ctx)
		if err != nil {
			return outcome, err
		}
		if !more {
			return outcome, nil
		}
		if outcome, paced, err := running.paceAgainstTheJob(ctx); paced || err != nil {
			return outcome, err
		}
	}
	return running.finalReport(ctx, "the task used every round it was allowed")
}

// oneRound is one turn of the loop: orient, call, guard, permit, run, update.
// It returns false when the task has reached an end state.
func (running *run) oneRound(ctx context.Context) (Outcome, bool, error) {
	if spent := running.budgetIsSpent(); spent != "" {
		outcome, err := running.finalReport(ctx, spent)
		return outcome, false, err
	}
	if running.theLoop.stopAsked() {
		outcome, err := running.stopForThePerson(ctx, "the user asked the task to stop")
		return outcome, false, err
	}
	reply, err := running.callTheModel(ctx)
	if err != nil {
		// A call that was cancelled because somebody asked the task to stop is
		// a stop, not a failure: the person pressed Escape and is owed the
		// stopped report rather than an error about a cancelled context.
		if running.theLoop.stopAsked() {
			outcome, stopped := running.stopForThePerson(ctx, "the user asked the task to stop")
			return outcome, false, stopped
		}
		if ctx.Err() != nil {
			outcome, cut := running.cutOffHere(ctx, err)
			return outcome, false, cut
		}
		outcome, failed := running.failHere(ctx, err)
		return outcome, false, failed
	}
	running.roundsUsed++
	if running.theLoop.options.ReplyEnded != nil {
		running.theLoop.options.ReplyEnded()
	}
	found := repair.Find(reply, running.specs(), running.failedParses)
	running.orient(found.Text, reply.Text)
	running.markFromTheFirstLine(ctx, running.lastOrient)
	if err := running.writeCostAndBudget(ctx, reply.Usage); err != nil {
		return Outcome{}, false, err
	}
	// One model call is one checkpoint, taken here: after the call and before
	// anything this round does, so that it carries this round's budget and the
	// whole of the round before it, which is where a replay reads the boundary.
	if err := running.saveTheRound(ctx); err != nil {
		return Outcome{}, false, err
	}
	if reply.Finish == contract.FinishLength && running.cutOffsInARow < MaxCutOffsSentBack {
		running.cutOffsInARow++
		running.remember(contract.Message{Role: contract.RoleUser, Text: theCutOffLine(reply.Usage.OutputTokens)})
		return Outcome{}, true, nil
	}
	if reply.Finish != contract.FinishLength {
		running.cutOffsInARow = 0
	}
	if found.Problem != "" {
		running.failedParses++
		running.remember(contract.Message{Role: contract.RoleUser, Text: found.Problem + "\n" + ThreeOptions})
		return Outcome{}, true, nil
	}
	running.failedParses = 0
	if len(found.Calls) == 0 {
		return running.endOfTurn(ctx, found.Text, reply.Reasoning, reply.Finish)
	}
	return running.runTheCalls(ctx, found, reply.Reasoning)
}

// callTheModel builds the working context and makes one call, streaming the
// reply as it arrives. Retries and the fallback chain live in the provider, so
// one call here is one call.
func (running *run) callTheModel(ctx context.Context) (contract.Reply, error) {
	request, err := running.buildRequest(ctx, false)
	if err != nil {
		return contract.Reply{}, err
	}

	// The call gets a context of its own so that a stop can cancel it without
	// cancelling the task, which still has a stopped report to write and send.
	calling, stopTheCall := context.WithCancel(ctx)
	defer stopTheCall()
	running.theLoop.holdTheCall(stopTheCall)
	defer running.theLoop.releaseTheCall()
	return running.theLoop.options.Model.Send(calling, request, running.theLoop.options.Deltas)
}

// buildRequest asks the working-context builder for one call's prompt.
func (running *run) buildRequest(ctx context.Context, toolsOff bool) (contract.Request, error) {
	request, err := running.theLoop.options.Context.Build(ctx, BuildInput{
		Record:        running.recordOrNothing(),
		TaskAsk:       running.task.Message.Text,
		ContextLength: running.theLoop.options.Model.ContextLength(),
		JobSummary:    running.jobSummary,
		StandingOrder: running.standingOrder,
		RecentWork:    running.recentWork,
		Messages:      running.messages,
		Tools:         running.specs(),
		Pinned:        running.pinned,
		ToolsOff:      toolsOff,
		Known:         running.known,
		MemoryHint:    running.memoryHint(ctx),
	})
	if err != nil {
		return contract.Request{}, fmt.Errorf("cannot build the working context for this call: %w", err)
	}
	// How hard to think is not part of the working context, so it goes on here,
	// beside the model it was chosen for: the provider reads it off the request
	// and falls back to the level in config.toml when the request names none.
	request.Think = running.theLoop.thinkFor(running.theLoop.options.Model.Name())
	return request, nil
}

// recordOrNothing is the record to put in front of the model, or nil when the
// task has not made one yet.
func (running *run) recordOrNothing() *contract.Record {
	if running.keeper == nil {
		return nil
	}
	held := running.keeper.Record()
	return &held
}

// specs is what the model is told about the tools. When the registry holds no
// task tool, which is what a registry built without the record of the task
// running now looks like, the loop adds the one it applies itself, so that the
// model is always told how to write its half of the record.
func (running *run) specs() []contract.ToolSpec {
	specs := withTheMarkFields(running.tools().Specs())
	if _, found := running.tools().Lookup(contract.ToolTask); !found {
		specs = append(specs, TheTaskToolSpec)
	}
	return specs
}

// memoryHint returns the per-task memory hint snapshotted at task start.
func (running *run) memoryHint(_ context.Context) []string {
	return running.memoryHintSnap
}
