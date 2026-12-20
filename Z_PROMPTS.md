# Z_PROMPTS: reusable prompts for working on Nerd Genie

This file holds three prompts a person pastes into a fresh AI agent session, one at a time. Each prompt is complete on its own: it names every file the agent must read, every command it may run, and the shape of the report it must give back. Copy one section from its heading down to the line of dashes that ends it, and paste it as the first message of the session. The pattern is borrowed from the HomeRecon project's `Z_PROMPTS.md`.

Everything in this file assumes the agent is running on the Linux development machine, the development machine, with this repository checked out at `~/Code/nerdgenie`. That is the only machine with the local model, the sandbox tools, the visible Chrome window, and the signed-in command-line programs the tests need. Nothing in this repository is built or tested anywhere else.

The last section, "Drift found on 2026-09-05", is not a prompt. It lists the places where the documents had fallen out of step with the code or with each other on the day this file was written.

---

## 1. Onboarding: "get up to speed on Nerd Genie"

Y
---

## 2. QA: "test Nerd Genie for real on this machine"

You are testing Nerd Genie the way a careful person would: by running the real program on the real local model, reading what it wrote down, measuring what it cost, and watching the screen. Nerd Genie is an AI agent that keeps a short task record instead of re-reading its whole conversation, and the point of this session is to find out whether that promise holds on a long run and whether the screen and the log tell the truth. Read `CLAUDE.md` first for the rules, then this prompt to the end before you run anything. Nothing here is a drill, and nothing here needs you to guess: every number you report comes from a file on disk.

### Before you start

You are on the development machine, in `~/Code/nerdgenie`. The local model is a Qwen 3.8 27B served by a `llama-server` daemon (a program that runs in the background) at `http://127.0.0.1:19091/v1` under the model name `local-coder`, with a 262,144-token window. Check it with `curl -s http://127.0.0.1:19091/health`; the only good answer is `{"status":"ok"}`. If it is down, start it with exactly this line and wait for that answer:

```
setsid ~/llm/igo.sh Vulkan1 19091 262144 mtp > ~/llm/logs/19091.log 2>&1 < /dev/null &
```

Other people and other agents share that daemon. Never restart it while it is answering, and never start it with different arguments.

### Step 1: the gate

Run `make check` and read every line of its output. It runs `gofmt`, `go vet`, `staticcheck`, the plain-English style checker, the repo-map drift test, the coverage gate (`scripts/coverage.sh`, ninety percent per package, seventy for `internal/tui`), and then `make test`. Write down any package under its threshold, any failing test with its name and file, and any style violation. A red gate is a finding on its own, and it is also a reason to stop and report before running anything else, because the numbers below mean nothing on a broken build.

### Step 2: the functional suite

The functional suite in `test/functional/` builds the binary, starts a real `nerdgenie serve` against a temporary home and a scripted fake model, attaches over the same socket the terminal uses, and drives whole tasks through it. Run it on its own so you can read it:

```
go test ./test/functional/... 2>&1 | tail -40
```

Then run the browser and desktop tests, which start a real Chrome without a window:

```
make test-browser
```

Do not run `make live`. It spends the user's Claude and ChatGPT subscriptions, and it is run by the orchestrator at a wave gate, not by QA, unless a person asks you for it by name.

### Step 3: a scratch serve on a home of your own

Never test against `~/.nerdgenie`, which is the user's own home, and never touch `~/work/ng-show`, which is a home the user is using. Make your own. `NERDGENIE_HOME` is the only environment variable the program reads; it moves the whole home folder (the configuration, the database, the persona, the vault, the socket) to the folder it names.

```
cd ~/Code/nerdgenie
make build
export NERDGENIE_HOME=~/work/qa-$(date +%Y%m%d)/home
mkdir -p "$NERDGENIE_HOME" "$(dirname "$NERDGENIE_HOME")/work"
cp ~/work/ng-show/home/config.toml "$NERDGENIE_HOME/config.toml"
```

Open the copied `config.toml` and change `sandbox_roots` to your new `work` folder, so the run writes nowhere you care about. Leave every other line alone: `default_model = "local"` is the daemon above, `sandbox = "off"` runs commands straight on the machine with the ask-me-first list as the only gate, and the three caps under `[caps]` are off, which is the shipped behaviour. Then check the home and start the program, keeping its exact process id:

```
./bin/nerdgenie doctor
./bin/nerdgenie serve > "$NERDGENIE_HOME/serve.log" 2>&1 &
echo $! > "$NERDGENIE_HOME/serve.pid"
```

`serve` is alive when `ls "$NERDGENIE_HOME/run/"` shows the socket. Talk to it from a second terminal with the same `NERDGENIE_HOME` exported. `nerdgenie run --wait "<prompt>"` sends one prompt and prints the reply, and with `--wait` it keeps reading until the task ends rather than stopping at the first reply; raise `--timeout` for a long task. `nerdgenie tui` opens the terminal screen, which is what the bare `nerdgenie` command opens too. Start with a short task that needs one tool, then the long one in step 5:

```
./bin/nerdgenie run --wait "write the word hello to greeting.txt in the work folder and read it back"
./bin/nerdgenie tui
```

When you are done, stop the program by its recorded id and nothing else:

```
kill "$(cat "$NERDGENIE_HOME/serve.pid")"
```

### Step 4: reading the event log

Everything the program did is in one SQLite file, `$NERDGENIE_HOME/nerdgenie.db`. Open it read-only, with the `mode=ro` address below, so a running `serve` is never disturbed. The `events` table has five columns: `sequence`, a number that only grows; `occurred`, the time in UTC as text; `task_id`, the task's number as text such as `6`, or `j3` for a job, or empty; `kind`, one of eight words; and `body`, the event's own fields as JSON. The eight kinds are `message`, `tool call`, `tool result`, `permission decision`, `file change`, `record change`, `checkpoint`, and `reply`. A `checkpoint` is saved once per model call and its body has three fields: `number`, `askFrom`, and `text`, where `text` is the printed record exactly as the model sees it. For a task, the first line of `text` is the header, such as `# task 6   running   from terminal   no budget`, and the second line is the cost line, `this turn: 9.1k tokens in, 4.5k of them cached, 0.2k out`, where `9.1k` means about 9,100. A job's checkpoint has a header of its own, such as `# job 3   waiting   1 of 11 tasks done   next: task t2 now`, and no cost line. A `tool call` body has `ID`, `Name`, and `Input`; a `tool result` has `id`, `summary`, and `text`; a `reply` has `text`.

```python
import json, os, re, sqlite3
home = os.environ["NERDGENIE_HOME"]
con = sqlite3.connect(f"file:{home}/nerdgenie.db?mode=ro", uri=True)
cost = re.compile(r"this turn: ([\d.]+)k tokens in, ([\d.]+)k of them cached, ([\d.]+)k out")
task = "6"
rows = con.execute("select sequence, occurred, kind, body from events where task_id = ? order by sequence", (task,))
for sequence, occurred, kind, body in rows:
    body = json.loads(body)
    if kind == "checkpoint":
        lines = body["text"].splitlines()
        found = cost.search(lines[1]) if len(lines) > 1 else None
        print(sequence, occurred, lines[0], found.groups() if found else "no cost line")
    elif kind == "tool call":
        print(sequence, occurred, "call", body["Name"], json.dumps(body["Input"])[:80])
```

Print the last checkpoint's `text` in full for every task and read it as a person would.

### Step 5: the long run, and what to measure

Give it a task that takes tens of rounds. The trial checklist in `docs/TRIAL.md` uses "build a small snake game in a new folder: a plan, the HTML, the CSS, the JavaScript, and a README, then a note of what is left", which should land as a job with a task list rather than one flat task. Drive it with `nerdgenie run --wait` and a generous `--timeout`, and watch it in `nerdgenie tui` from a third terminal at the same time. When it ends, measure these from the log, one row per round (one round is one checkpoint):

- **Start with the report.** Copy the home's `nerdgenie.db`, its `-wal` and `-shm` beside it, into a scratch folder and run `go run ./scripts/runreport --log <the copy> --task N`; never point it at the file the agent is writing. It prints the rounds and minutes, the calls by tool, how many replies asked for more than one tool, how many rounds only wrote the record or only ran the tests, the tokens in and cached and out, and the rewinds and failures. Those are the numbers `docs/PROGRESS.md` carries from the fifth Tetris build on, and the ones below are how to read them by hand when you need the round-by-round view.
- **Prompt size per round**, the "tokens in" figure. It should hold roughly flat across the task, since the record stays small and the window of recent results slides. A prompt that grows round by round means the window is not sliding or the record is not being held to its size.
- **Cached share per round**, cached divided by tokens in. After the first round it should be high; `docs/PROGRESS.md` measured 84, 86, and 87 percent of the prompt shared between consecutive rounds at rounds 10, 20, and 30 of the forty-step fixture. A drop to near zero in the middle of a task means something above the cache line was rewritten, and that is a bug worth the sequence numbers around it.
- **Seconds per round**, the difference between consecutive checkpoints' `occurred` times. Cross-check it against the daemon's own log at `~/llm/logs/19091.log`, which you only read. Each call leaves a line like `prompt eval time = 8345.78 ms / 2776 tokens (3.01 ms per token, 332.62 tokens per second)`: the token count there is what the card had to read afresh on that call, not served from its cache, and the harness's "of them cached" figure should account for the rest. The `eval time` line beside it is the model writing its reply at about fifty-six tokens per second, and `total time` is both. So a round that reads three thousand tokens afresh and writes three hundred should take about fifteen seconds; a round far longer than that arithmetic is a hung tool (the tool deadline is seven minutes), a permission preview waiting for a yes, or the daemon serving someone else. The log is shared, so match calls by time, and remember that `grep 'prompt eval time'` over the whole file counts everybody's calls.
- **Rounds per task**, the number of checkpoints with that `task_id`. Expect tens, not hundreds. A tic-tac-toe game on this model took 24 and 55 calls in `QWEN_BENCHMARK.md`; a Tetris build once ran 145 rounds with no plan and no done list, and that number is the failure.
- **The record at the end.** Read the last checkpoint's `text` for each task and answer four yes-or-no questions: does the plan have check marks with result ids on the finished steps; does the done list have a line for each thing that must be true, each pointing at a result; are there failures with causes under Lessons; and, if the model ran a test runner, is there a situation line carrying the last run's counts (that line is written by the harness, `internal/loop/teststate.go`, from the runner's own summary).

### What the harness does on its own now, so you can tell a bug from the design

After every write or edit of a JavaScript, Python or Go file the harness runs the language's checker and, once the model has run the tests once, the tests, and puts both on the change's own result. Rounds in which nothing measurable moved are counted in the Situation as "rounds since progress"; ten earn one line, twenty clear the conversation with the stall written into the record as a failure, and twenty more stop the task. A call repeated with only its intent reworded is a repeat. A stopped or failed task is carried on by the next message. A browser result carries the page's errors, a click that changed nothing says so, a page whose script never yields is named as such with the loops in the changed scripts listed, and `browser_read` answers a question about a page served from this machine through its `ask` field. `pkill`, `killall` and `pgrep` are refused. Seeing any of these is the harness working, not a fault.

Since the night of 5 September the harness also: lists the loops of a page whose script hangs, from the scripts the page loads and the modules they import, `while` first, with the loop whose body never touches its condition marked and kept on the situation's browser line until the page answers again; refuses a failure the record already holds and a plan step already done, cuts every lesson to one line and keeps the newest eight; counts a browser read with a new intent, and the first edit of a file, as progress; answers a pin or a step mark with what each named result says; takes any result label the record reached as proof; reads a past result from an offset like a file; saves every screenshot under the home's `run/screenshots` folder and says the model reads words in its place; lets the model read the spill and screenshot folders inside its home; keeps the word "refused" on a tool line whatever the argument's length; and takes an ask of up to two thousand characters.

### Known failure shapes to look for

- **The same call repeated.** Consecutive `tool call` events with the same `Name` and `Input`. The guard allows a second identical call and refuses it with a message, and ends the turn at a hard cap; the numbers are `IdenticalCallsAllowed` and `SameCallHardCap` in `internal/loop/guard.go`, and on the screen a repeated call is counted on its pill as "× N". Three or more of the same call in a row is a finding.
- **Throwaway debug scripts.** `file change` events or `write` calls that make files such as `debug.js`, `test1.mjs`, or `tmp.py` that are not in the plan and are still in the work folder at the end.
- **A job put down on a trailing question.** A job task whose reply ends with a question mark while its done list is fully proven, so the job header reads `waiting` and no next task starts. The done-check now runs before the question is read (see `git log` for 2026-09-04), so if you see it, it is a regression: report the job's checkpoint header and the reply's sequence number.
- **A record with no done list.** A task whose last checkpoint has `Done when:` with nothing under it, or a task that ended `waiting` because a reply with no done list was read as a question rather than an answer.
- **A review answer saved as tool markup.** After a task worth reviewing, a memory fact or a skill whose text is `<tool_call>` markup or a JSON object rather than a sentence. Look in `$NERDGENIE_HOME/memory/`, `persona/MEMORY.md`, and `skills/`; `internal/loop/lessonguard_test.go` says such an answer is refused.

### The screen: a visual checklist at three sizes

Watch `nerdgenie tui` yourself at 80 by 24, 120 by 40, and 160 by 50, resizing the terminal window by hand or with `printf '\033[8;24;80t'` (the numbers are rows then columns) and confirming the size with `stty size`. At each size, check:

- the first frame is drawn at once, at the terminal's real size, before the program has answered anything;
- the header shows the model, the state, and the context and cost measure, and they change as the run goes;
- a reply streams word by word rather than arriving whole;
- tool lines appear as the model calls tools, a repeated call is counted on its pill as "× N", and a line that would overrun is cut at ninety characters rather than wrapped;
- a record line appears when the record changes, and `/tasks`, `/jobs`, and `/status` answer while the model is busy, without starting a task;
- an approval card is answered inline with `a`, `A`, or `r`, and `/vault add` asks for its secret on a prompt that never echoes;
- Escape stops a reply or a task, and `/` opens the command palette;
- while the program is idle the side panel keeps the last record line, how the last task or job ended, under LAST, and drops it the moment a task runs;
- at 100 columns and wider, the side panel down the right shows the job's tasks with a pointer at the running one, a check beside each finished one, and the running task's plan; at 80 columns there is no panel and the transcript uses the whole width;
- nothing is cut off mid-word, no line is drawn twice, and at 160 by 50 there is no empty band or stale frame left from the smaller size;
- resizing between the three sizes causes no flicker and leaves nothing behind.

### Never, during QA

- Never kill a process by name pattern (`pkill -f`, `killall`, `pgrep -af`); your own shell matches the pattern. Kill the exact id in `serve.pid`, and check liveness by the socket in `run/` or by the port.
- Never touch the daemon's tuned settings. Do not restart it with other arguments, do not edit `~/llm/igo.sh`, do not send it a temperature or any sampling field, and do not send `chat_template_kwargs` to turn thinking on. Nerd Genie sends thinking off, and that is the setting under test.
- Never run `ollama`, for anything. The local model is not Ollama.
- Never use port 8090, which is reserved for another program on the machine.
- Never write to `~/.nerdgenie` or to `~/work/ng-show`, and never run `make live` unless asked by name.

### The report

Give back two things. First, a table of measurements with one row per run:

| Run | Prompt (first words) | Task ids | Rounds | Tokens in per round (min / median / max) | Cached share per round (min / median) | Seconds per round (median / max) | Daemon tokens read afresh per call (median) | Plan / done list / failures / tests line at the end | Ended (done, waiting, stopped, failed) |
|---|---|---|---|---|---|---|---|---|---|

Second, a list of findings. Each finding has a one-line title; the file and line (`path:line`) in the code or the document where the cause is or where the fix belongs; what you saw, with the event sequence numbers or the name of a screenshot; what you expected and which document promised it; and one line that reproduces it. A number without a sequence number, and a finding without a file and line, are not finished.

---

## 3. Documentation update: "keep the docs honest after a change"

You have changed something in Nerd Genie, or you are checking a change someone else made, and your job now is to bring the documents back in line with what the code does today. Nerd Genie is an AI agent written in Go, and its documents are read by the next agent before it touches anything, so a stale sentence costs a wave. Read `CLAUDE.md` first for the rules and the plain-English standard (complete sentences, technical terms explained on first use, no jargon a new reader would trip on). Then use this prompt.

### Which document owns what

Every fact has one home. Fix a fact in its home, and let the other documents point at it.

| Document | Owns | Check it against |
|---|---|---|
| `CLAUDE.md` | The reading order, the hard rules, the machine facts, and the command table | The `Makefile` and `scripts/coverage.sh` for the commands and thresholds; the daemon for the model facts. Changes rarely and only by the orchestrator: propose, do not edit |
| `NERDGENIE.md` | The plain-words design and, in section 14, the check table that ties each claim to a design section, a brief, and a test | Each row's design section in `docs/NERDGENIE_PLAN.md`, its brief in `docs/WORK_PLAN.md`, and the named test, which must exist under `internal/` or `test/` with that exact name |
| `docs/NERDGENIE_PLAN.md` | The design: the loop (section 3), the four kinds of state and the record format (section 4), the instruction text (section 5), the tools (section 7), and the rest | The code copies it: section 5 is the constant in `internal/context/instructions.go`, and the example record in section 4 is the golden file read by `internal/record/goldenrecords_test.go`. When the design and the code disagree, the design is the intent and is changed first, on purpose, then the code follows |
| `ARCHITECTURE.md` | One section per package (its job, its exported names, what it imports, its bounds, its borrowed design) and the wave log at the end | The package itself: `doc.go`, the exported names, the import list, the constants; and the fact that every package in `internal/` has a section |
| `REPO_MAP.md` | Where every file lives | Generated by `make repo-map`; never hand-edited; the drift test in `make check` fails if a tracked file is missing from it |
| `docs/WORK_PLAN.md` | The rules, the four kinds of tests, the make targets, the three real models, the trial checklist, and the brief for every package | Part 1 must match `CLAUDE.md` and the `Makefile` today; Part 3's briefs are what a worker was told at the time and are not rewritten, so a brief that has been overtaken is answered in `ARCHITECTURE.md` and `docs/PROGRESS.md`, not by editing the brief |
| `docs/PROGRESS.md` | The record of what each wave did, what the live runs cost, and what the human trial found | Written as the work happens; append a section or a paragraph, never rewrite an old one |
| `docs/TUI_DESIGN.md` | The terminal screen's design | `internal/tui` |
| `docs/EXTENDING.md` | How to add a chat service, a tool, a skill, or a model provider | `internal/contract`, `internal/testkit`, and `examples/tools/wordcount` |
| `docs/DEPENDENCIES.md` | One line per outside library and why | `go.mod` and the two workers' `package.json` |
| `docs/TRIAL.md` | The human trial as commands | The subcommands and flags it names must exist |

### The rule for a changed package

If your branch changes a package's job, its interface, its dependencies, or one of its bounds, its section of `ARCHITECTURE.md` changes in the same branch. Not the next branch, not at the gate. Read the section top to bottom against the code and fix what is no longer true: the one-sentence job, the exported names, the imports, the numbers, the borrowed design. If the section does not exist because the package is new, write it in the same shape as its neighbours, and add the package to the table under "Packages and their one-sentence jobs" in build order. If you added, moved, or removed a file, run `make repo-map` and commit the regenerated `REPO_MAP.md` in the same branch. `make check` fails on a stale map, and the orchestrator reads `ARCHITECTURE.md` against the code at every gate.

### Adding a row to the check table

The check table in section 14 of `NERDGENIE.md` has four columns: what Nerd Genie does, the design section that says so, the brief that built it, and the test that proves it. A row is added when a claim is added to the document or when a behaviour worth promising lands with its test. To add one:

1. Write the claim in the first column as one plain sentence that a person could check.
2. Find, or write, the sentence in `docs/NERDGENIE_PLAN.md` that says the same thing, and put its section number in the second column. If the design does not say it, the design is changed first.
3. Put the brief number from `docs/WORK_PLAN.md` that owns the work in the third column, such as `3.1` for the loop.
4. Put the test's exact function name and its file in the fourth column, such as `TestAProvenDoneLineChangesNothingAboveTheCacheLine` in `internal/context/donelisttail_test.go`, and confirm with `grep -rn "func TestName("` that it exists.

If any one of the three, the design sentence, the brief, or the test, is missing, do not patch it in the wrong place. Report the gap.

### Keeping the instruction text

Section 5 of `docs/NERDGENIE_PLAN.md` is the text the model reads first on every call, and it must stay under five hundred words and identical to the constant in `internal/context/instructions.go`. Two tests hold it: `TestTheInstructionTextIsTheDesignsOwnWords` compares the constant to the design's block quote word for word, and `TestTheInstructionTextIsSmallEnoughToRideInEveryPrompt` counts the words of the text plus the skill-list heading in `internal/context/skills.go` against `MaxInstructionWords`, which is 500. To change it, edit the block quote in the design first, then copy it into the constant exactly, then run `go test ./internal/context/`. Nothing goes in without something coming out: the comment above the constant records every trade made so far, and a paragraph added is a paragraph read on every call to every model. Keep every sentence short. The same discipline applies to the example record in section 4 and the golden file in `internal/record`: change the design, then the golden file, then run `go test ./internal/record/`.

### Recording what happened

`docs/PROGRESS.md` gets a paragraph under the current wave for anything a person would want to know next week: what was built, what it changed in a contract, what a live run cost in tokens, and what a trial found in the person's own words. Numbers come from the event log or the daemon log, with a date. Do not tidy old sections.

### The checklist

1. Every package your change touched has a true section in `ARCHITECTURE.md`, and a new package is in the package table in build order.
2. `make repo-map` has been run if any file was added, moved, or removed, and `REPO_MAP.md` is in the branch.
3. Every claim your change added or altered is a row in the check table with a design section, a brief, and a test that exists.
4. If the instruction text or the example record changed, the design changed first, the code copies it word for word, and `go test ./internal/context/ ./internal/record/` is green.
5. A number that appears in more than one document (a threshold, a cap, a port, a model name) is the same in all of them, and matches the constant in the code.
6. `docs/PROGRESS.md` has a dated paragraph if the change is a wave, a live run, a trial, or a contract change.
7. Every sentence you wrote is a complete plain-English sentence with its technical terms explained on first use, and nothing was copied from another project's documents.
8. `make check` is green.

---

## Drift found on 2026-09-05

Fixed in place today with one-line edits, because each was small and certain:

- `Makefile` lines 101 to 104: the comment over `make live` said the suite needed an Anthropic key and an OpenAI key. There are no API keys on this machine; the two cloud models are reached through the signed-in `claude` and `codex` programs, as `CLAUDE.md` and `docs/PROGRESS.md` say. The comment now says so.
- `TEST.md` lines 56 and 151, and `QWEN_BENCHMARK.md` line 79: `COEUS_HOME` and `coeus serve` where the program reads `NERDGENIE_HOME` (`internal/config/home.go:16`) and the binary is `nerdgenie`; the benchmark scripts under `scripts/bench/` already use the new names.
- `docs/WORK_PLAN.md` line 349: "the design now says under four hundred words" where the design (section 5) and the code (`MaxInstructionWords = 500`, `internal/context/instructions.go:44`) say five hundred.

Found and left alone, because each is larger than a line or needs the owner's judgment:

- `ARCHITECTURE.md` lines 7 and 9: two near-duplicate paragraphs beginning "Wave 0 is built", one naming the sandbox, the vault, and `askpass` as built ahead of wave 2, the other naming `worker/browser`. Both end "everything else below describes what will exist once its wave is done, and is marked planned until then", which has been untrue since every wave landed (see `docs/PROGRESS.md`, "Waves 2 to 6"). The preamble wants rewriting as one paragraph that says the whole thing is built.
- `ARCHITECTURE.md` line 60: the `worker/desktop` row of the package table has a paragraph about `Socket.SendDelta` and `deltas.go` (brief 6.8) glued on as a fourth cell. It belongs in the channels section, "Channels: the queue, the router, the event stream, and the local socket", not in the table.
- `ARCHITECTURE.md` lines 1414 to 1474, the wave log: only three entries (wave 0 as planned, brief 3.4, and the orchestrator's files for waves 3 and 4), although `CLAUDE.md` and `docs/WORK_PLAN.md` Part 1 say the orchestrator adds a section at every gate. Waves 1, 2, 4, 5, and 6 have entries in `docs/PROGRESS.md` but none here. Its last paragraph also says `tuiSubcommand` is still to be added to the table in `main.go`; it is there (`cmd/nerdgenie/main.go:53`).
- `docs/PROGRESS.md` lines 70, 83, 145, 153, 157, 209, and 224: `cmd/coeus`, `coeus serve`, and `cmd/coeus/resuming.go` in the historical record, where the folder is `cmd/nerdgenie` and the file is `cmd/nerdgenie/resuming.go`. Whether a record of what happened should carry the old name is the owner's call; every other document was renamed.
- `docs/NERDGENIE_PLAN.md` line 9: "The name comes from Greek mythology. Nerd Genie was the Titan of intelligence." is a leftover of the rename from Coeus; the sentence needs either the old name back or removing.
- `docs/WORK_PLAN.md` line 232 (brief 3.1): "the task budget of one hundred rounds and one hour, which a skill can override" and line 248 (brief 4.1): "the fifteen-minute turn" limit. The design (section 3, rule 3) and the shipped `config.toml` put no budget on a task unless the user sets one, and `rounds_per_task`, `time_per_task`, and `time_per_turn` are all off. The briefs are what a worker was told at the time; the current truth is in the design and in `ARCHITECTURE.md`.
- `docs/WORK_PLAN.md` lines 305 and 356: "a missing key is a failure, not a skip" and line 338: "GPT-5.5 through the OpenAI API". There are no keys, and GPT-5.5 is reached through `codex exec` (line 92 of the same file, `CLAUDE.md`, and `test/functional/livehome_test.go:40`). Part 4 and Part 6 are the plan's own history of its reviews, so this is noted rather than rewritten.
