package loop_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/loop"
	"github.com/JaredTate/nerdgenie/internal/testkit"
)

func TestUserAttachedImageReachesVisionModelOnTurnOne(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	imgPath := filepath.Join(t.TempDir(), "Screenshot From 2026-12-20.png")
	if err := os.WriteFile(imgPath, pngBytes, 0o600); err != nil {
		t.Fatalf("cannot write temp png: %v", err)
	}

	built := newHarnessThatSees(t, []testkit.Step{answerStep("I see the screenshot and will improve the chat box.")})
	if _, err := built.loop.Run(t.Context(), loop.Task{
		Message: contract.Inbound{
			ID:          "m1",
			Sender:      "terminal",
			Text:        "make the chat box easier to see",
			Attachments: []string{imgPath},
			Channel:     "terminal",
		},
		Channel: built.channel,
	}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	requests := built.model.Requests()
	if len(requests) == 0 {
		t.Fatal("model was not called")
	}
	wantB64 := base64.StdEncoding.EncodeToString(pngBytes)
	foundPicture := false
	for _, message := range requests[0].Messages {
		for _, result := range message.ToolResults {
			if result.Picture == wantB64 && strings.Contains(result.Label, "Screenshot From 2026-12-20.png") {
				foundPicture = true
			}
		}
	}
	if !foundPicture {
		t.Fatalf("attached user PNG did not reach vision model request:\n%+v", requests[0].Messages)
	}
}

func TestUserAttachedImageTellsBlindModelItCannotSeeThePicture(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	imgPath := filepath.Join(t.TempDir(), "screen.png")
	if err := os.WriteFile(imgPath, pngBytes, 0o600); err != nil {
		t.Fatalf("cannot write temp png: %v", err)
	}

	built := newHarness(t, []testkit.Step{answerStep("Okay.")})
	if _, err := built.loop.Run(t.Context(), loop.Task{
		Message: contract.Inbound{
			ID:          "m2",
			Sender:      "terminal",
			Text:        "check this",
			Attachments: []string{imgPath},
			Channel:     "terminal",
		},
		Channel: built.channel,
	}); err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	whole := firstRequestText(t, built)
	if !strings.Contains(whole, loop.ThePictureIsNotShown) || !strings.Contains(whole, "screen.png") {
		t.Fatalf("blind model was not told about attached image:\n%s", whole)
	}
}
