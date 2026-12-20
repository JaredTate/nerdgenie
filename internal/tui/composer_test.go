package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestComposerShowsPlaceholderWhenEmptyAndHidesItOnceTypingBegins(t *testing.T) {
	screen, _ := newTestScreen(80, 24)
	emptyRow := screen.editorRows()[0]
	if !strings.Contains(emptyRow, composerPlaceholder) {
		t.Errorf("empty composer row missing placeholder %q: %q", composerPlaceholder, emptyRow)
	}
	if !strings.Contains(emptyRow, string(composerRailGlyph)) {
		t.Errorf("composer row missing left rail glyph: %q", emptyRow)
	}

	typeWord(screen, "hello")
	typedRow := screen.editorRows()[0]
	if strings.Contains(typedRow, composerPlaceholder) {
		t.Errorf("placeholder stayed visible after typing: %q", typedRow)
	}
	if !strings.Contains(typedRow, "hello") {
		t.Errorf("typed text missing from composer row: %q", typedRow)
	}
}

func TestComposerSupportsMultilineNewlinesAndEditorShortcuts(t *testing.T) {
	screen, _ := screenWithLink()
	typeWord(screen, "first line")
	pressWithControl(screen, 'j')
	typeWord(screen, "second line")

	rows := screen.editorRows()
	if len(rows) != 2 {
		t.Fatalf("Ctrl+J multiline text rendered %d rows, want 2: %q", len(rows), rows)
	}
	if !strings.Contains(rows[0], "first line") || !strings.Contains(rows[1], "second line") {
		t.Errorf("multiline rows wrong: %q", rows)
	}

	// Ctrl+W deletes the last word ("line").
	pressWithControl(screen, 'w')
	if got := screen.input.text(); got != "first line\nsecond " {
		t.Errorf("after Ctrl+W text is %q, want %q", got, "first line\nsecond ")
	}
	// Ctrl+A jumps to start, Delete removes 'f', Ctrl+E jumps to end.
	pressWithControl(screen, 'a')
	pressKey(screen, tea.KeyDelete)
	if !strings.HasPrefix(screen.input.text(), "irst line") {
		t.Errorf("after Ctrl+A + Delete text is %q", screen.input.text())
	}
	pressWithControl(screen, 'e')
	if screen.input.cursor != len(screen.input.letters) {
		t.Errorf("Ctrl+E left cursor at %d, want %d", screen.input.cursor, len(screen.input.letters))
	}
	// Ctrl+U clears the composer cleanly.
	pressWithControl(screen, 'u')
	if screen.input.text() != "" || screen.input.cursor != 0 {
		t.Errorf("Ctrl+U left %q (cursor %d)", screen.input.text(), screen.input.cursor)
	}
}

func TestInputHistoryPersistsAcrossRestartsAndRestoresDraft(t *testing.T) {
	historyPath := t.TempDir() + "/input-history.json"
	first := New(Options{Clock: testkitClock(), Environment: plainEnvironment, Width: 80, Height: 24, HistoryFile: historyPath})
	first.link = &recordingLink{}
	typeWord(first, "first question")
	pressKey(first, tea.KeyEnter)
	typeWord(first, "second question")
	pressKey(first, tea.KeyEnter)

	// A brand-new screen on the same HistoryFile recalls previous prompts on Up!
	restarted := New(Options{Clock: testkitClock(), Environment: plainEnvironment, Width: 80, Height: 24, HistoryFile: historyPath})
	restarted.link = &recordingLink{}
	typeWord(restarted, "wip draft")
	pressKey(restarted, tea.KeyUp)
	if got := restarted.input.text(); got != "second question" {
		t.Fatalf("first Up recalled %q, want %q", got, "second question")
	}
	pressKey(restarted, tea.KeyUp)
	if got := restarted.input.text(); got != "first question" {
		t.Fatalf("second Up recalled %q, want %q", got, "first question")
	}
	pressKey(restarted, tea.KeyDown)
	pressKey(restarted, tea.KeyDown)
	if got := restarted.input.text(); got != "wip draft" {
		t.Fatalf("Down past newest restored %q, want %q", got, "wip draft")
	}
}
