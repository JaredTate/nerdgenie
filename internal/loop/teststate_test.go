package loop

import (
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// theNodeTestRun is what Node's own test runner prints on a run with two
// failures, as the shell tool hands it back, exit line and all.
const theNodeTestRun = `finished with exit code 1
✔ board starts empty (0.5ms)
✖ dragon triggers when the roll is below DRAGON_CHANCE (0.6ms)
✔ pieces rotate (0.2ms)
✖ yeti pushes the piece as far left as it can go (0.1ms)
ℹ tests 51
ℹ suites 0
ℹ pass 49
ℹ fail 2
ℹ cancelled 0
ℹ skipped 0
ℹ todo 0
ℹ duration_ms 120
✖ failing tests:
✖ dragon triggers when the roll is below DRAGON_CHANCE (0.6ms)
✖ yeti pushes the piece as far left as it can go (0.1ms)
exit 1`

// TestTheTestStateIsReadOffANodeTestRun reads the counts and the names off
// Node's test runner. The names come once each, although the runner prints the
// failing ones twice.
func TestTheTestStateIsReadOffANodeTestRun(t *testing.T) {
	state, found := testStateIn(theNodeTestRun)
	if !found {
		t.Fatal("a Node test run was not read as a test run")
	}
	if state.total != 51 || state.failed != 2 {
		t.Errorf("the run reads %d tests and %d failing, want 51 and 2", state.total, state.failed)
	}
	wanted := []string{"dragon triggers when the roll is below DRAGON_CHANCE", "yeti pushes the piece as far left as it can go"}
	if strings.Join(state.failing, "|") != strings.Join(wanted, "|") {
		t.Errorf("the failing tests read %v, want %v, each once and without its timing", state.failing, wanted)
	}
	if line := state.line(); line != "tests: 2 failing of 51: dragon triggers when the roll is below DRAGON_CHANCE; yeti pushes the piece as far left as it can go (exit 1)" {
		t.Errorf("the situation line reads %q", line)
	}
}

// TestTheTestStateIsReadOffJestPytestAndGo holds the three other runners a
// project on this machine is likely to use, on their summary lines.
func TestTheTestStateIsReadOffJestPytestAndGo(t *testing.T) {
	for _, run := range []struct {
		name, text, line string
	}{
		{"jest", "  ✕ clears a full row (3 ms)\n  ✓ spawns\nTests:       1 failed, 5 passed, 6 total\nexit 1",
			"tests: 1 failing of 6: clears a full row"},
		{"pytest", "FAILED tests/test_game.py::test_draw - AssertionError\n===== 1 failed, 5 passed in 0.12s =====\nexit 1",
			"tests: 1 failing of 6: tests/test_game.py::test_draw"},
		{"go", "--- FAIL: TestTheBoardClears (0.00s)\n    board_test.go:12: the row stayed\nFAIL\nFAIL\tgame\t0.004s\nexit 1",
			"tests: 1 failing: TestTheBoardClears"},
		// Jest without --verbose names a failing test only in its failure
		// header, "● suite › test"; the fresh run of 6 September read "9
		// failing of 49" with no names and ran Jest itself four times in a
		// row, through grep, to learn them.
		{"jest headers", "FAIL tests/engine.test.js\n  ● Piece generation & spawning › pieces cycle through the given type sequence\n\n    Expected: \"O\"\n    Received: \"I\"\n\n  ● Line clears › clears a full row\n\n  ● Console\n\nTests:       2 failed, 47 passed, 49 total\nexit 1",
			"tests: 2 failing of 49: Piece generation & spawning › pieces cycle through the given type sequence; Line clears › clears a full row"},
		{"go green", "ok  \tgame\t0.004s\nexit 0", "tests: all passing"},
		// A package that does not build ran no test at all, and Go's only
		// summary line for it is "FAIL\tpackage [build failed]", which read
		// as all passing: the harness said the tests were green over a
		// change that did not compile.
		{"go build failure", "# github.com/x/y\n./a.go:12:3: undefined: foo\nFAIL\tgithub.com/x/y [build failed]\nexit 2",
			"tests: 1 failing: github.com/x/y did not build"},
		{"node green", "✔ board starts empty (0.5ms)\nℹ tests 51\nℹ pass 51\nℹ fail 0\nexit 0", "tests: all 51 passing"},
		// Vitest, which the eleventh nightly run's hazards task ran through
		// tail: its runs went from 36 failing to 16 and the harness read
		// "finished with exit code 1" both times, so the meter saw no
		// progress and cleared the conversation at twenty rounds.
		{"vitest", " ❯ tests/hazard.test.js > Dragon > forces a drop\n Test Files  1 failed (1)\n      Tests  16 failed | 56 passed (72)\n   Start at  05:53:36\nexit 1",
			"tests: 16 failing of 72"},
		{"vitest green", " ✓ tests/engine.test.js (23 tests) 12ms\n Test Files  1 passed (1)\n      Tests  23 passed (23)\n   Start at  05:40:12\nexit 0", "tests: all 23 passing"},
		// A file that could not be loaded is a red suite even when the one
		// test that ran passed.
		{"vitest broken file", " Test Files  2 failed | 1 passed (3)\n      Tests  1 passed (1)\n   Start at  05:54:06\nexit 1", "tests: 2 failing of 3"},
	} {
		state, found := testStateIn(run.text)
		if !found {
			t.Errorf("%s: the run was not read as a test run", run.name)
			continue
		}
		if line := state.line(); line != run.line {
			t.Errorf("%s: the situation line reads %q, want %q", run.name, line, run.line)
		}
	}
}

// TestOrdinaryCommandOutputIsNotATestRun keeps the reader from seeing a test
// run in a directory listing or a file, where a stray word would otherwise put
// a false line in the record.
func TestOrdinaryCommandOutputIsNotATestRun(t *testing.T) {
	for _, text := range []string{
		"finished with exit code 0\nsrc tests package.json\nexit 0",
		"finished with exit code 0\n// the tests pass when the board is empty\nexit 0",
		"",
	} {
		if _, found := testStateIn(text); found {
			t.Errorf("%q was read as a test run", text)
		}
	}
}

// TestTheFailingNamesAreBounded keeps the situation to one line: at most
// MaxFailingTestsNamed names, and a count of the rest.
func TestTheFailingNamesAreBounded(t *testing.T) {
	lines := []string{"finished with exit code 1"}
	for at := 1; at <= MaxFailingTestsNamed+3; at++ {
		lines = append(lines, "✖ case "+strings.Repeat("x", at)+" (1ms)")
	}
	lines = append(lines, "ℹ tests 20", "ℹ pass 12", "ℹ fail 8", "exit 1")
	state, found := testStateIn(strings.Join(lines, "\n"))
	if !found || len(state.failing) != MaxFailingTestsNamed+3 {
		t.Fatalf("the run reads %+v, want %d failing names found", state, MaxFailingTestsNamed+3)
	}
	line := state.line()
	if !strings.HasSuffix(line, "and 3 more (exit 1)") || strings.Count(line, "case ") != MaxFailingTestsNamed {
		t.Errorf("the situation line reads %q, want %d names and a count of the rest", line, MaxFailingTestsNamed)
	}
}

// TestShortNamesDeduplicatesRelativeAndFullPaths proves a file recorded once by
// its short path and once by its full path is named only once in the situation.
func TestShortNamesDeduplicatesRelativeAndFullPaths(t *testing.T) {
	got := shortNames([]string{
		"game.js",
		"index.html",
		"/tmp/work/game.js",
		"/tmp/work/index.html",
		"/tmp/work/tests/game.test.mjs",
	}, MaxFilesInTheSituation)
	want := "game.js, index.html, game.test.mjs"
	if got != want {
		t.Errorf("shortNames returned %q, want %q", got, want)
	}
}

// TestBrowserScreenshotAndBatchStepDoNotOverwritePageTitle proves a screenshot
// path or batch step summary never wipes out the real page title in situation.
func TestBrowserScreenshotAndBatchStepDoNotOverwritePageTitle(t *testing.T) {
	running := &run{}
	running.noteTheBrowserResult("Tic Tac Toe\nhttp://127.0.0.1:8097\n---")
	if running.browserFact != "browser: Tic Tac Toe" {
		t.Fatalf("initial browserFact = %q, want browser: Tic Tac Toe", running.browserFact)
	}
	running.noteTheBrowserResult("the picture is saved at /home/jared/run/screenshots/screenshot-1.png")
	if running.browserFact != "browser: Tic Tac Toe" {
		t.Errorf("screenshot overwrote browserFact to %q", running.browserFact)
	}
	running.noteTheBrowserResult("step 1 of 5\nwhat was expected happened")
	if running.browserFact != "browser: Tic Tac Toe" {
		t.Errorf("batch step overwrote browserFact to %q", running.browserFact)
	}
	running.noteTheBrowserResult("Flight Simulator\nhttp://127.0.0.1:8092\n---")
	if running.browserFact != "browser: Flight Simulator" {
		t.Errorf("new page did not update browserFact, got %q", running.browserFact)
	}
}

// TestHowItWentRecognisesUnstartedCommandsAndFailedExpectations proves shell
// outputs that could not run or missed their expectation are never recorded as
// "it worked".
func TestHowItWentRecognisesUnstartedCommandsAndFailedExpectations(t *testing.T) {
	for _, text := range []string{
		"the command could not be run: fork/exec /bin/bash: no such file or directory",
		"not as expected: expected contains 200, got empty output",
	} {
		if got := howItWent(text, false); got != "it failed" {
			t.Errorf("howItWent(%q, false) = %q, want it failed", text, got)
		}
	}
}

// TestInTheProjectFolderFallsBackToChangedFilesBeforeFolderIsLearned proves a
// Task 1 done-check like "[tests pass: npm test]" runs inside the newly created
// project folder rather than the daemon's own working directory.
func TestInTheProjectFolderFallsBackToChangedFilesBeforeFolderIsLearned(t *testing.T) {
	running := &run{
		filesChanged: []string{
			"/tmp/Desktop/Flight Simulator/package.json",
			"/tmp/Desktop/Flight Simulator/test/smoke.test.js",
		},
	}
	got := running.inTheProjectFolder("npm test")
	want := "cd '/tmp/Desktop/Flight Simulator' && npm test"
	if got != want {
		t.Errorf("inTheProjectFolder = %q, want %q", got, want)
	}
}

// TestUnderTheProjectFolderLeavesBareAskAlone proves "read ask" (with no
// heading) is never rewritten into a file path under the project folder.
func TestUnderTheProjectFolderLeavesBareAskAlone(t *testing.T) {
	if got := underTheProjectFolder("/tmp/Desktop/Tic Tac Toe", "read", "ask"); got != "ask" {
		t.Errorf("underTheProjectFolder rewrote bare ask to %q, want ask", got)
	}
	if got := underTheProjectFolder("/tmp/Desktop/Tic Tac Toe", "read", "ask Engineering"); got != "ask Engineering" {
		t.Errorf("underTheProjectFolder rewrote ask heading to %q, want ask Engineering", got)
	}
}

// TestBrowserPageErrorsPersistInSituationUntilCleared proves runtime console
// or script errors stay visible in pageErrorFact across screenshots and actions
// and clear once a clean reload/read reports no page errors.
func TestBrowserPageErrorsPersistInSituationUntilCleared(t *testing.T) {
	running := &run{}
	running.noteTheBrowserResult("Flight Simulator\nhttp://127.0.0.1:8092\npage errors:\n- script error: WebGL context lost\n- script http://127.0.0.1:8092/app.js answered 404\n")
	want := "browser error: script error: WebGL context lost (+1 more)"
	if running.pageErrorFact != want {
		t.Fatalf("pageErrorFact = %q, want %q", running.pageErrorFact, want)
	}
	running.noteTheBrowserResult("the picture is saved at /tmp/screenshot-1.png")
	if running.pageErrorFact != want {
		t.Errorf("screenshot cleared pageErrorFact: got %q", running.pageErrorFact)
	}
	running.noteTheBrowserResult("Flight Simulator\nhttp://127.0.0.1:8092\nno elements\n")
	if running.pageErrorFact != "" {
		t.Errorf("clean page reload did not clear pageErrorFact: got %q", running.pageErrorFact)
	}
}

// TestRepeatedBrowserReadTelemetryDoesNotResetProgress proves polling live
// floating-point telemetry with the same read intent does not mask a stall loop.
func TestRepeatedBrowserReadTelemetryDoesNotResetProgress(t *testing.T) {
	running := &run{}
	call := contract.ToolCall{Name: contract.ToolBrowserRead, Input: []byte(`{"intent":"check live flight telemetry","ask":"window.sim"}`)}

	running.noteAReadOfSomethingNew(call)
	running.noteAResultThatSaysSomethingNew(call, `the page answered: {"airspeed":12.3,"pitch":-0.12,"fps":60.0}`)
	if !running.progressThisRound {
		t.Fatalf("first browser_read did not count as progress")
	}

	running.progressThisRound = false
	running.noteAReadOfSomethingNew(call)
	running.noteAResultThatSaysSomethingNew(call, `the page answered: {"airspeed":14.9,"pitch":-0.48,"fps":59.8}`)
	if running.progressThisRound {
		t.Errorf("repeated browser_read with only drifting float telemetry falsely reset progress")
	}
}
