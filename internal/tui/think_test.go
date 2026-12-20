package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

func TestEveryThinkLevelHasADistinctColourAcrossDepths(t *testing.T) {
	levels := contract.ThinkLevels()
	for name, settings := range map[string]map[string]string{
		"truecolor": {"COLORTERM": "truecolor", "TERM": "xterm-256color"},
		"256-color": {"TERM": "xterm-256color"},
		"16-color":  {"TERM": "xterm"},
	} {
		colors := themeFor(settings)
		seen := map[string]contract.Think{}
		for _, level := range levels {
			code := colors.code(thinkStyle(level))
			if code == "" {
				t.Errorf("on %s level %q has no colour code", name, level)
			}
			if other, dup := seen[code]; dup {
				t.Errorf("on %s levels %q and %q share the same escape code %q", name, other, level, code)
			}
			seen[code] = level
		}
	}
}

func TestHeaderAndWelcomeShowColouredThinkIndicatorBesideModel(t *testing.T) {
	for _, width := range []int{80, 120, 160} {
		for _, level := range contract.ThinkLevels() {
			screen := newThemedScreen(width, 40)
			screen.Update(linkMessage{up: true})
			send(screen, contract.SocketEnvelope{Type: contract.SocketStatus, Fields: map[string]string{
				contract.StatusFieldModel: "local",
				contract.StatusFieldThink: string(level),
				contract.StatusFieldState: contract.StateIdle,
			}})

			glyph := filledDotGlyph
			if level == contract.ThinkOff {
				glyph = hollowDotGlyph
			}
			wantPlain := "think " + string(glyph) + " " + string(level)
			wantPainted := screen.colors.wrap(thinkStyle(level), string(glyph)+" "+string(level))

			header := headerOf(screen)
			if !strings.Contains(plainText(header), "local · "+wantPlain) {
				t.Errorf("at %d cols level %q header is %q, want %q right beside model", width, level, plainText(header), "local · "+wantPlain)
			}
			if !strings.Contains(header, wantPainted) {
				t.Errorf("at %d cols level %q header does not paint indicator in its level style", width, level)
			}
			if got := displayWidth(header); got > width {
				t.Errorf("at %d cols level %q header is %d columns wide, exceeds %d", width, level, got, width)
			}

			frame := screen.frame()
			if !strings.Contains(plainText(frame), "model local · "+wantPlain) {
				t.Errorf("at %d cols level %q welcome does not show %q:\n%s", width, level, "model local · "+wantPlain, plainText(frame))
			}
		}
	}
}

func TestLiveThinkingIndicatorShowsColouredLevelInStripAndNowPanel(t *testing.T) {
	for _, width := range []int{80, 120, 160} {
		screen := newThemedScreen(width, 40)
		screen.Update(linkMessage{up: true})
		send(screen, contract.SocketEnvelope{Type: contract.SocketStatus, Fields: map[string]string{
			contract.StatusFieldModel:       "local",
			contract.StatusFieldThink:       string(contract.ThinkHigh),
			contract.StatusFieldState:       contract.StateThinking,
			contract.StatusFieldCallStarted: screen.now.Add(-14 * time.Second).Format(time.RFC3339),
			contract.StatusFieldStreamed:    "72",
			contract.StatusFieldBudget:      "86 rounds, 51 min left",
		}})

		wantMark := string(filledDotGlyph) + " high"
		wantPainted := screen.colors.wrap(styleThinkHigh, wantMark)

		strip := statusStrip(screen)
		if !strings.Contains(plainText(strip), "thinking · "+wantMark+" · 14 s · 72 tokens") {
			t.Errorf("at %d cols status strip is %q, want live thinking indicator with level and tokens", width, plainText(strip))
		}
		if !strings.Contains(strip, wantPainted) {
			t.Errorf("at %d cols status strip does not paint %q in high style", width, wantMark)
		}
		if got := displayWidth(strip); got > width {
			t.Errorf("at %d cols status strip is %d columns wide, exceeds %d", width, got, width)
		}

		if width >= panelFrom {
			panel := strings.Join(panelRowsOf(screen), "\n")
			if !strings.Contains(panel, "think "+wantMark) {
				t.Errorf("at %d cols MODEL panel does not show %q:\n%s", width, "think "+wantMark, panel)
			}
			if !strings.Contains(panel, "thinking · "+wantMark) {
				t.Errorf("at %d cols NOW panel does not show %q:\n%s", width, "thinking · "+wantMark, panel)
			}
		}
	}
}

func TestThinkIndicatorUpdatesImmediatelyWhenStatusChangesAndIgnoresUnknownValues(t *testing.T) {
	screen := newThemedScreen(120, 40)
	screen.Update(linkMessage{up: true})
	send(screen, contract.SocketEnvelope{Type: contract.SocketStatus, Fields: map[string]string{
		contract.StatusFieldModel: "local",
		contract.StatusFieldThink: string(contract.ThinkOff),
		contract.StatusFieldState: contract.StateThinking,
	}})

	if !strings.Contains(plainText(headerOf(screen)), "think ○ off") {
		t.Fatalf("initial header is %q, want think ○ off", plainText(headerOf(screen)))
	}
	if !strings.Contains(plainText(statusStrip(screen)), "thinking · ○ off") {
		t.Fatalf("initial strip is %q, want thinking · ○ off", plainText(statusStrip(screen)))
	}

	// Simulate /think xhigh arriving from the daemon.
	send(screen, contract.SocketEnvelope{Type: contract.SocketStatus, Fields: map[string]string{
		contract.StatusFieldThink: string(contract.ThinkXHigh),
	}})
	if !strings.Contains(plainText(headerOf(screen)), "think ● xhigh") {
		t.Errorf("updated header is %q, want think ● xhigh", plainText(headerOf(screen)))
	}
	if !strings.Contains(headerOf(screen), screen.colors.wrap(styleThinkXHigh, "● xhigh")) {
		t.Error("updated header did not switch to xhigh colour")
	}
	if !strings.Contains(plainText(statusStrip(screen)), "thinking · ● xhigh") {
		t.Errorf("updated strip is %q, want thinking · ● xhigh", plainText(statusStrip(screen)))
	}

	// An unknown think level leaves the current badge untouched.
	send(screen, contract.SocketEnvelope{Type: contract.SocketStatus, Fields: map[string]string{
		contract.StatusFieldThink: "galactic",
	}})
	if !strings.Contains(plainText(headerOf(screen)), "think ● xhigh") {
		t.Errorf("unknown think level corrupted header: %q", plainText(headerOf(screen)))
	}

	// Switching to idle keeps the header badge and drops the live thinking mark from the strip.
	send(screen, contract.SocketEnvelope{Type: contract.SocketStatus, Fields: map[string]string{
		contract.StatusFieldState: contract.StateIdle,
	}})
	if !strings.Contains(plainText(headerOf(screen)), "think ● xhigh") {
		t.Errorf("idle header dropped think badge: %q", plainText(headerOf(screen)))
	}
	if strings.Contains(plainText(statusStrip(screen)), "xhigh") {
		t.Errorf("idle status strip still shows think level: %q", plainText(statusStrip(screen)))
	}

	// Empty think level clears the badge cleanly.
	send(screen, contract.SocketEnvelope{Type: contract.SocketStatus, Fields: map[string]string{
		contract.StatusFieldThink: "",
	}})
	if strings.Contains(plainText(headerOf(screen)), "think") {
		t.Errorf("empty think level did not clear header badge: %q", plainText(headerOf(screen)))
	}
}

func TestRightSidePanelShowsAllSectionsWithoutOverflowDuringLongJobWithThink(t *testing.T) {
	status := contract.SocketEnvelope{Type: contract.SocketStatus, Fields: map[string]string{
		contract.StatusFieldModel:         "local",
		contract.StatusFieldModelFile:     "Muse-Glimmer-1.5-30B-INT4-Q4_K.gguf",
		contract.StatusFieldThink:         string(contract.ThinkXHigh),
		contract.StatusFieldPromptSpeed:   "1578",
		contract.StatusFieldOutputSpeed:   "235",
		contract.StatusFieldContextTokens: "34623",
		contract.StatusFieldContextWindow: "65536",
		contract.StatusFieldCachedTokens:  "33800",
		contract.StatusFieldTokensIn:      "3163884",
		contract.StatusFieldTokensOut:     "74909",
		contract.StatusFieldState:         contract.StateThinking,
		contract.StatusFieldCallStarted:   startOfTest.Add(-14 * time.Second).Format(time.RFC3339),
		contract.StatusFieldStreamed:      "2059",
		contract.StatusFieldTask:          "5",
		contract.StatusFieldTaskState:     "running",
		contract.StatusFieldTaskStarted:   startOfTest.Add(-2 * time.Minute).Format(time.RFC3339),
		contract.StatusFieldRound:         "8",
		contract.StatusFieldJob:           "2",
		contract.StatusFieldJobName:       "Flight Simulator",
		contract.StatusFieldJobStarted:    startOfTest.Add(-10 * time.Minute).Format(time.RFC3339),
		contract.StatusFieldJobTask:       "t5",
		contract.StatusFieldJobTasks: strings.Join([]string{
			"[x] t1 Scaffold project and smoke test",
			"[x] t2 Physics core and deterministic step",
			"[x] t3 Stall, ground contact, landing, crash",
			"[x] t4 Controls: keyboard and mouse",
			"[ ] t5 The world: realistic textured terrain",
			"[ ] t6 Sky and atmosphere",
			"[ ] t7 Sculpted Cessna 172 aircraft",
			"[ ] t8 Cameras: cockpit, chase, external, orbit",
			"[ ] t9 Instruments and HUD",
			"[ ] t10 Fly it in Chrome",
			"[ ] t11 Performance pass",
			"[ ] t12 Visual QA",
		}, "\n"),
		contract.StatusFieldPlan: strings.Join([]string{
			"[x] Add world tunables to config.js",
			"[x] Write tests/world.test.js first",
			"[ ] Build pure world.js terrain and airport",
			"[ ] Link physics to terrain height",
			"[ ] Render world in index.html",
			"[ ] Run npm test and visual check",
		}, "\n"),
		contract.StatusFieldSituation: "files changed in this task: config.js, world.test.js\n" +
			"last command: npm test, exit 0\n" +
			"tests: all 57 passing",
	}}

	for _, size := range [][2]int{{100, 32}, {120, 36}, {140, 40}, {190, 44}} {
		screen := newThemedScreen(size[0], size[1])
		screen.Update(linkMessage{up: true})
		send(screen, status)
		screen.remember(block{kind: blockPerson, text: "Build a realistic Cessna 172 flight simulator ✅"})
		screen.remember(block{kind: blockReply, text: "All tests passing ✅ — building world.js now."})

		raw := screen.frame()
		lines := strings.Split(plainText(raw), "\n")
		if len(lines) != size[1] {
			t.Fatalf("at %dx%d got %d rows, want %d", size[0], size[1], len(lines), size[1])
		}
		panelRows := []string{}
		for idx, line := range lines {
			if w := displayWidth(line); w > size[0] {
				t.Errorf("at %dx%d row %d overflows: width %d > %d: %q", size[0], size[1], idx+1, w, size[0], line)
			}
			// Slice at exact display column transcriptColumns() so 2-column emojis
			// in the transcript never shift the panel edge.
			if idx >= 2 && idx < 2+screen.shape().transcriptHeight {
				col := 0
				foundEdge := false
				for pos, r := range line {
					if col == screen.transcriptColumns() {
						if r == panelEdgeGlyph {
							foundEdge = true
							panelRows = append(panelRows, strings.TrimRight(line[pos:], " "))
						}
						break
					}
					col += runeWidth(r)
				}
				if !foundEdge {
					t.Errorf("at %dx%d middle row %d missing panel edge │ at display col %d: %q", size[0], size[1], idx+1, screen.transcriptColumns(), line)
				}
			}
		}
		panel := strings.Join(panelRows, "\n")
		wantAll := []string{"MODEL", "think ● xhigh", "prefill 1578", "output 235", "NOW", "JOB 2", "t5", "4 of 12 done", "STATE"}
		if size[1] >= 40 {
			wantAll = append(wantAll, "ROUND")
		}
		for _, want := range wantAll {
			if !strings.Contains(panel, want) {
				t.Errorf("at %dx%d right side panel missing %q:\n%s", size[0], size[1], want, panel)
			}
		}
	}
}

func TestPaintToClipsWideAnsiRowSoPanelNeverWraps(t *testing.T) {
	screen := newThemedScreen(120, 36)
	wide := screen.colors.wrap(styleCard, strings.Repeat("A", 140))
	clipped := screen.paintTo(wide, screen.transcriptColumns())
	if got := displayWidth(clipped); got != screen.transcriptColumns() {
		t.Errorf("paintTo produced %d display columns, want %d", got, screen.transcriptColumns())
	}
}
