package loop

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// The progress meter. The same-call guard sees a call repeated word for word;
// it is blind to a stall that changes a character each round, which is what
// the fourth game build's sixty rounds on two tests looked like, and what the
// fifth build's eleven launches of an unnamed application looked like once
// their intents were counted. Progress is something the harness can see for
// itself: a test run that improves, a plan step or a done line marked, a page
// that changed under an action, a new file written, a look at something not
// looked at before. Rounds with none of it
// are counted, and the count climbs a ladder: one line in the harness's own
// words, then the conversation cleared with the stall written into the
// record, then, when the cleared conversation stalls the same way again, a
// stop that asks the person.
const (
	// NudgeAfterRoundsWithoutProgress is when the model is sent TheStallLine.
	NudgeAfterRoundsWithoutProgress = 10
	// StallsBeforeStop is how many stalls of RewindAfterRoundsWithoutProgress
	// rounds the meter allows before it stops the task: each but the last
	// cuts the stalled rounds and starts the count again, and the last stops.
	// Two was the number until 7 September 2026, and on the 5070 Ti machine's three-bit
	// model most long tasks hit a second stall and were stopped; a cut has
	// been cheap since the rewind became a cut, because the rounds before the
	// stall keep their place and their cache, so a weaker model earns three
	// cuts before the stop.
	StallsBeforeStop = 4
	// RewindAfterRoundsWithoutProgress is when the conversation is cleared, the
	// first time, and when the task stops, the second time.
	RewindAfterRoundsWithoutProgress = 20
	// TestStallWarnRounds is when Situation starts showing that failing tests
	// have stopped improving even if diagnostic probes keep running.
	TestStallWarnRounds = 8
	// TestStallNudgeRounds is when the harness injects TheTestStallLine and
	// stops letting diagnostic shell probes mask a test-regression stall.
	TestStallNudgeRounds = 12
	// MaxBrowserProbesWithoutAction is how many browser_read or browser_open
	// calls may run without an edit, new screenshot, browser action, or marked
	// step before browser probes stop resetting roundsSinceProgress.
	MaxBrowserProbesWithoutAction = 8
)

// TheBrowserProbeStallLine is injected once when a task repeats browser_read
// or browser_open MaxBrowserProbesWithoutAction times with no intervening
// edit, screenshot, browser action, or marked step.
const TheBrowserProbeStallLine = "Eight browser_read or browser_open calls have run without an edit, a new screenshot, a browser action, or a marked step. Stop probing the page in circles: drive inputs with browser_act, fix the underlying code, or record what blocks you."

// TheTestStallLine is injected once when failing tests have not beaten their
// best count for TestStallNudgeRounds rounds.
const TheTestStallLine = "Twelve rounds have passed without beating your best failing-test count. Stop tweaking constants or re-running probes in circles: revert the edits that made tests worse, or step back to a simpler design that passes cleanly."

// TheStallLine is what the model reads after NudgeAfterRoundsWithoutProgress
// rounds in which nothing the harness can measure moved.
const TheStallLine = "That is ten rounds in which no test went green, no plan step or done line was marked, no page changed under an action, no new file was written and nothing new was read. Write what these rounds showed into the record as a failure with its cause. Then name the symptom in one line, name two causes that could explain it, and make your next call the one that tells those two apart; more of the same will not move the count."

// RoundsAfterAllMarked is how many rounds of tool calls a task may go on
// for once every done line and every plan step is marked done before it is
// told to answer: the fresh Tetris build's yeti task had everything marked by
// round 174 and went on into the next task's work for twenty rounds more.
const RoundsAfterAllMarked = 3

// TheAllMarkedLine is what the model reads then.
const TheAllMarkedLine = "Every done line and every plan step is marked done. Answer the user now to end this task; anything more belongs to the next task, or to a new done line."

// CallsBeforeTheFinishNudge is how many tool calls one task may make before
// the harness asks it, once, to finish. Run 23's visual QA task spent 157
// calls and 45 minutes polishing one SVG ring: every round read something
// new or changed the page, so the meter above saw progress in all of them,
// and nothing ever said "enough". The cap is a nudge and never a stop.
const CallsBeforeTheFinishNudge = 100

// TheFinishNudgeLine is what the model reads at the cap.
const TheFinishNudgeLine = "This task has made 100 calls. If its done lines are met, run the suite and finish. If not, write what blocks you as a failure and finish."

// TheStallLineAfterAFailure opens the nudge said instead of TheStallLine when
// the model wrote a failure within the last ten rounds: the nightly game
// build wrote its line-clear failure, was told by the stall line, which stays
// in the window, to write what the rounds showed as a failure, and wrote the
// same one six more times, each refused as already held, until the same-call
// guard stopped the task. The nudge after a fresh failure names it, quotes its
// cause, and asks for a change and no more failures.
const TheStallLineAfterAFailure = "That is ten rounds in which no test went green, no plan step or done line was marked, no page changed under an action, no new file was written and nothing new was read, and the record already holds "

// theToolsThatRead are the tools whose answer is new information when what
// they are pointed at is new: a task that reads a different file every round
// is moving, and one that reads the same file every round is not.
var theToolsThatRead = []string{contract.ToolRead, "search", "web", "browser_open", "browser_read", contract.ToolBrowserResize}

// noteAReadOfSomethingNew reads a look at something this task has not looked
// at before as progress. The fourth game build's stall re-read one file; a
// research task that reads a hundred different files is a hundred rounds of
// progress, and the meter must not stop it.
func (running *run) noteAReadOfSomethingNew(call contract.ToolCall) {
	if !slices.Contains(theToolsThatRead, call.Name) {
		return
	}
	if isBrowserProbeTool(call.Name) && running.browserProbesWithoutAction >= MaxBrowserProbesWithoutAction {
		return
	}
	key := call.Name + "\x00" + whatTheCallSays(call)
	if running.thingsRead == nil {
		running.thingsRead = map[string]bool{}
	}
	if !running.thingsRead[key] {
		running.thingsRead[key] = true
		running.noteProgress()
	}
}

// noteAResultThatSaysSomethingNew reads a look or a command as progress when
// what came back is something this task has not seen before, whatever the
// call was. The twelfth nightly run's engine task, with two tests left red,
// read its five-hundred-line engine in eighty-line windows, probed it with
// small node scripts and searched it with grep, each answering something new,
// and the meter counted the file once and the commands not at all, so it
// cleared the conversation in the middle of the search. The same answer
// again is more of the same, however the call was worded, which is what the
// nudge after a failure stands on; a test run is judged by its own rule, and
// a poll is waiting.
func (running *run) noteAResultThatSaysSomethingNew(call contract.ToolCall, text string) {
	if call.Name != contract.ToolShell && !slices.Contains(theToolsThatRead, call.Name) {
		return
	}
	if onlyPolls([]contract.ToolCall{call}) {
		return
	}
	if _, isATestRun := testStateIn(text); isATestRun {
		return
	}
	if call.Name == contract.ToolShell && running.sawATestRun && running.lastFailedCount > 0 && running.roundsSinceTestStall >= TestStallNudgeRounds {
		return
	}
	if isBrowserProbeTool(call.Name) && running.browserProbesWithoutAction >= MaxBrowserProbesWithoutAction {
		return
	}
	said := strings.TrimSpace(text)
	if said == "" {
		return
	}
	key := normalizedFingerprint(said)
	if call.Name == contract.ToolBrowserRead {
		key = telemetryFingerprint(said)
	}
	if running.thingsSaid == nil {
		running.thingsSaid = map[string]bool{}
	}
	if !running.thingsSaid[key] {
		running.thingsSaid[key] = true
		running.noteProgress()
	}
}

// theSignsOfAChangedPage are the first lines of a browser result that mean
// the action did something to the page.
var theSignsOfAChangedPage = []string{"what was expected happened", "the page moved to", "new on the page:", "a new tab opened"}

// noteProgress says the round moved the work: the count starts again.
func (running *run) noteProgress() {
	running.progressThisRound = true
}

// noteTheTestsImprovedOrNot reads a test run as progress when it is the first
// run seen or fewer tests fail than on the run before, and remembers the
// count for the next run.
func (running *run) noteTheTestsImprovedOrNot(state testState) {
	// Progress is fewer failing tests than ever before in this task, or the
	// first run. Run 28's minimax task ran forty minutes with the failing
	// count flipping between two and three, and every drop from three to
	// two counted against the run before it, so the meter never spoke.
	if !running.sawATestRun || state.failed < running.fewestFailed || state.failed == 0 {
		if !running.sawATestRun || state.failed < running.fewestFailed {
			running.noteProgress()
			running.fewestFailed = state.failed
		}
		running.testImprovedThisRound = true
		running.roundsSinceTestStall = 0
	}
	running.sawATestRun = true
	running.lastFailedCount = state.failed
}

// noteAChangedPage reads a browser action's result as progress when its
// first line says the page changed under it.
func (running *run) noteAChangedPage(text string) {
	first := strings.ToLower(firstLine(text))
	for _, sign := range theSignsOfAChangedPage {
		if strings.HasPrefix(first, sign) {
			running.noteProgress()
			return
		}
	}
}

// noteAllMarked counts the rounds of tool calls since every done line and
// every plan step was marked done, and at RoundsAfterAllMarked says to answer.
func (running *run) noteAllMarked() {
	if !running.allMarked() {
		running.roundsAllMarked = 0
		return
	}
	running.roundsAllMarked++
	if running.roundsAllMarked >= RoundsAfterAllMarked && (running.roundsAllMarked-RoundsAfterAllMarked)%5 == 0 {
		running.remember(contract.Message{Role: contract.RoleUser, Text: TheAllMarkedLine})
	}
}

// allMarked says whether the record holds a done list with every line done and
// no plan step left open.
func (running *run) allMarked() bool {
	if running.keeper == nil {
		return false
	}
	held := running.keeper.Record()
	if len(held.Goal.DoneWhen) == 0 {
		return false
	}
	for _, line := range held.Goal.DoneWhen {
		if !line.Done {
			return false
		}
	}
	for _, step := range held.Work.Plan {
		if !step.Done {
			return false
		}
	}
	return true
}

// marksMade counts the plan steps and the done lines the record holds marked
// done, which is what the round is measured against.
func (running *run) marksMade() int {
	if running.keeper == nil {
		return 0
	}
	held := running.keeper.Record()
	marks := 0
	for _, step := range held.Work.Plan {
		if step.Done {
			marks++
		}
	}
	for _, line := range held.Goal.DoneWhen {
		if line.Done {
			marks++
		}
	}
	return marks
}

// onlyPolls says whether every call of the round asked after a command that
// is still running, which is waiting rather than a round of work.
func onlyPolls(calls []contract.ToolCall) bool {
	if len(calls) == 0 {
		return false
	}
	for _, call := range calls {
		if call.Name != contract.ToolShell {
			return false
		}
		if action := fieldOfCall(call, "action"); action != "poll" && action != "tail" {
			return false
		}
	}
	return true
}

// countTheRound settles the round against the meter once its calls have run:
// progress starts the count again, a round of polls is not counted, and the
// count climbing to a rung of the ladder does what that rung says. It hands
// back the ending when the rung is the stop.
func (running *run) countTheRound(ctx context.Context, marksBefore int, calls []contract.ToolCall) (*Outcome, error) {
	markedThisRound := running.marksMade() > marksBefore
	moved := running.progressThisRound || markedThisRound
	running.progressThisRound = false
	running.roundsSinceAFailureWrite++
	if markedThisRound {
		running.sinceAMarkMade = 0
		running.browserProbesWithoutAction = 0
		running.browserProbeNudged = false
	} else {
		running.sinceAMarkMade++
	}
	running.noteAllMarked()
	running.noteTestStall(calls)
	running.noteBrowserProbeNudge()
	running.noteTheCalls(calls)
	// The wall is read before the meter, because a wall is the case the meter
	// reads as progress: one result coming back over and over while the model
	// writes a new file each round. A wall fired here even on a round the
	// meter would count as moving.
	if ended, stalled, err := running.wallStalls(ctx, calls); stalled {
		return ended, err
	}
	switch {
	case moved:
		running.roundsSinceProgress = 0
		running.keepThrough = len(running.messages)
		return nil, nil
	case onlyPolls(calls):
		return nil, nil
	}
	running.roundsSinceProgress++
	switch running.roundsSinceProgress {
	case NudgeAfterRoundsWithoutProgress:
		running.remember(contract.Message{Role: contract.RoleUser, Text: running.theNudge()})
	case RewindAfterRoundsWithoutProgress:
		if running.stallsAfterARewind >= StallsBeforeStop-1 {
			ended, err := running.stopOnTheGuard(ctx, fmt.Sprintf("%d rounds without progress, %d times over", RewindAfterRoundsWithoutProgress, StallsBeforeStop))
			return &ended, err
		}
		running.stallsAfterARewind++
		running.rewindDue = true
		running.stallText = fmt.Sprintf("stalled: %d rounds in which no test went green, no step or done line was marked, no page changed, no new file was written and nothing new was read, so those rounds were cut from the conversation",
			RewindAfterRoundsWithoutProgress)
		// The meter has no one call to blame, so the rethink closes the
		// newest one that is not the tests.
		running.stallMark = running.theMarkToCloseAfterTheMeter(calls)
	}
	return nil, nil
}

// noteTheCalls counts the task's tool calls and says the finish nudge once,
// the round the count reaches the cap, whatever the meter made of the rounds.
// A line that would fill the window is held for the next round, because a
// fresh window opens on a full one and keeps nothing said just before it.
func (running *run) noteTheCalls(calls []contract.ToolCall) {
	running.callsMade += len(calls)
	if running.finishNudged || running.callsMade < CallsBeforeTheFinishNudge || len(running.messages)+1 > MaxMessagesKept {
		return
	}
	running.finishNudged = true
	running.remember(contract.Message{Role: contract.RoleUser, Text: TheFinishNudgeLine})
}

// theNudge is the line said at ten rounds without progress: the plain stall
// line, which asks for a failure with its cause, or, when the model wrote a
// failure within the last ten rounds, the line that names that failure,
// quotes its cause, and asks for a change and no more failures.
func (running *run) theNudge() string {
	// A failure written within the ten rounds the meter counts, or the two
	// before them, is a fresh one: the round it was written in and one round
	// of reading something new both sit before the count.
	if running.keeper == nil || running.roundsSinceAFailureWrite > NudgeAfterRoundsWithoutProgress+2 {
		return TheStallLine
	}
	failures := running.keeper.Record().Lessons.Failures
	if len(failures) == 0 {
		return TheStallLine
	}
	newest := failures[len(failures)-1]
	said := TheStallLineAfterAFailure + newest.ID
	if newest.Cause != "" {
		said += ", whose cause is \"" + newest.Cause + "\""
	}
	return said + ". Write no more failures: make the change it calls for, in the file it names, and run the tests."
}

// noteTestStall counts rounds where tests remain red without beating
// fewestFailed, injecting TheTestStallLine once at TestStallNudgeRounds.
func (running *run) noteTestStall(calls []contract.ToolCall) {
	improved := running.testImprovedThisRound
	running.testImprovedThisRound = false
	if !running.sawATestRun || running.lastFailedCount == 0 || improved {
		return
	}
	if onlyPolls(calls) {
		return
	}
	running.roundsSinceTestStall++
	if running.roundsSinceTestStall == TestStallNudgeRounds && len(running.messages)+1 <= MaxMessagesKept {
		running.remember(contract.Message{Role: contract.RoleUser, Text: TheTestStallLine})
	}
}

// isBrowserProbeTool says whether a tool only opens or inspects a browser page.
func isBrowserProbeTool(name string) bool {
	return name == contract.ToolBrowserRead || name == contract.ToolBrowserOpen
}

// resetsBrowserProbeCount says whether a succeeded tool call represents real
// forward work that ends a browser-probe spin streak.
func resetsBrowserProbeCount(call contract.ToolCall, text string) bool {
	switch call.Name {
	case contract.ToolWrite, contract.ToolEdit,
		contract.ToolBrowserAct, contract.ToolBrowserClick, contract.ToolBrowserType,
		contract.ToolBrowserLogin, contract.ToolBrowserHandoff,
		contract.ToolMemory, "web":
		return true
	case contract.ToolBrowserScreenshot:
		return !strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "the picture is the same as the last one:")
	case contract.ToolShell:
		_, isTest := testStateIn(text)
		return isTest
	}
	return false
}

// noteBrowserProbe tracks repeated browser_read/browser_open calls without
// intervening edits, actions, fresh screenshots, or tests.
func (running *run) noteBrowserProbe(call contract.ToolCall, text string, failed bool) {
	if isBrowserProbeTool(call.Name) {
		running.browserProbesWithoutAction++
		return
	}
	if !failed && resetsBrowserProbeCount(call, text) {
		running.browserProbesWithoutAction = 0
		running.browserProbeNudged = false
	}
}

// noteBrowserProbeNudge injects TheBrowserProbeStallLine once when browser
// probes reach MaxBrowserProbesWithoutAction without forward work.
func (running *run) noteBrowserProbeNudge() {
	if running.browserProbeNudged || running.browserProbesWithoutAction < MaxBrowserProbesWithoutAction {
		return
	}
	if len(running.messages)+1 > MaxMessagesKept {
		return
	}
	running.browserProbeNudged = true
	running.remember(contract.Message{Role: contract.RoleUser, Text: TheBrowserProbeStallLine})
}

// theProgressLine is the situation's line on the meter, and is empty while the
// work is moving.
func (running *run) theProgressLine() string {
	var parts []string
	if running.roundsSinceProgress > 0 {
		parts = append(parts, fmt.Sprintf("rounds since progress: %d", running.roundsSinceProgress))
	}
	if running.sawATestRun && running.lastFailedCount > 0 && running.roundsSinceTestStall >= TestStallWarnRounds {
		parts = append(parts, fmt.Sprintf("tests stalled: %d failing (best %d, %d rounds without improving)",
			running.lastFailedCount, running.fewestFailed, running.roundsSinceTestStall))
	}
	if running.browserProbesWithoutAction >= MaxBrowserProbesWithoutAction {
		parts = append(parts, fmt.Sprintf("browser probes without action: %d", running.browserProbesWithoutAction))
	}
	return strings.Join(parts, "\n")
}
