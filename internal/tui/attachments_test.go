package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// samplePNGBytes is a valid 1x1 PNG header+payload for drag-and-drop tests.
var samplePNGBytes = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}

func writeTempImage(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, samplePNGBytes, 0o600); err != nil {
		t.Fatalf("cannot write temp image: %v", err)
	}
	return path
}

func TestDraggingAnImageAttachesItAndSendsInEnvelope(t *testing.T) {
	screen, link := attachedScreen(t)
	imagePath := writeTempImage(t, "Screenshot From 2026-12-20 10-53-20.png")

	// Terminals like ptyxis paste single-quoted paths on drag-and-drop.
	screen.Update(tea.PasteMsg{Content: "'" + imagePath + "'"})
	if len(screen.attachments) != 1 || screen.attachments[0] != imagePath {
		t.Fatalf("expected attachment %q, got %v (input=%q)", imagePath, screen.attachments, screen.input.text())
	}
	if screen.input.text() != "" {
		t.Errorf("dragged image path polluted text input: %q", screen.input.text())
	}
	if !strings.Contains(screen.frame(), "Screenshot From 2026-12-20 10-53-20.png") {
		t.Errorf("attached image chip missing from frame:\n%s", screen.frame())
	}

	typeWord(screen, "fix the chat box")
	pressKey(screen, tea.KeyEnter)

	if len(link.sent) != 1 {
		t.Fatalf("expected 1 sent envelope, got %d", len(link.sent))
	}
	sent := link.sent[0]
	if sent.Type != contract.SocketMessage || sent.Text != "fix the chat box" {
		t.Errorf("unexpected envelope text: %+v", sent)
	}
	if len(sent.Attachments) != 1 || sent.Attachments[0] != imagePath {
		t.Errorf("envelope attachments = %v, want [%s]", sent.Attachments, imagePath)
	}
	if len(screen.attachments) != 0 {
		t.Errorf("attachments were not cleared after send: %v", screen.attachments)
	}
}

func TestDraggingFileURIAndInlineQuotedPathAndClearingWithBackspace(t *testing.T) {
	screen, link := attachedScreen(t)
	imagePath := writeTempImage(t, "my mockup.png")
	uri := "file://" + strings.ReplaceAll(imagePath, " ", "%20")

	screen.Update(tea.PasteMsg{Content: uri})
	if len(screen.attachments) != 1 || screen.attachments[0] != imagePath {
		t.Fatalf("file:// URI did not attach: got %v, want [%s]", screen.attachments, imagePath)
	}
	// Backspace on empty input removes the attached image cleanly.
	pressKey(screen, tea.KeyBackspace)
	if len(screen.attachments) != 0 {
		t.Fatalf("Backspace on empty input did not remove attachment: %v", screen.attachments)
	}

	// Dragging path + instructions together in one paste attaches the image and keeps the text!
	screen.Update(tea.PasteMsg{Content: "'" + imagePath + "' make this cleaner"})
	if len(screen.attachments) != 1 || screen.input.text() != "make this cleaner" {
		t.Fatalf("mixed paste got attachments=%v text=%q", screen.attachments, screen.input.text())
	}
	pressKey(screen, tea.KeyEnter)
	if len(link.sent) != 1 || len(link.sent[0].Attachments) != 1 || link.sent[0].Text != "make this cleaner" {
		t.Fatalf("mixed paste send failed: %+v", link.sent)
	}
}

func TestSendingOnlyADraggedImageWithNoTextStillSends(t *testing.T) {
	screen, link := attachedScreen(t)
	imagePath := writeTempImage(t, "bug.jpg")

	screen.Update(tea.PasteMsg{Content: "'" + imagePath + "'"})
	pressKey(screen, tea.KeyEnter)
	if len(link.sent) != 1 || len(link.sent[0].Attachments) != 1 || strings.TrimSpace(link.sent[0].Text) == "" {
		t.Fatalf("image-only send failed: %+v", link.sent)
	}
}

func FuzzExtractDroppedImages(f *testing.F) {
	f.Add("'/tmp/shot 1.png' look at this")
	f.Add("file:///tmp/my%20photo.jpg")
	f.Add(`/tmp/escaped\ space.webp`)
	f.Add("plain text without any paths")
	f.Add("")
	f.Add("'''\"\"\"file://%ZZ.png")
	f.Fuzz(func(t *testing.T, text string) {
		_, _ = extractDroppedImages(text)
	})
}
