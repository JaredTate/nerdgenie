package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

type fakeVoiceCapture struct {
	wavPath   string
	stopped   bool
	cancelled bool
}

func (capture *fakeVoiceCapture) Stop() (string, error) {
	capture.stopped = true
	return capture.wavPath, nil
}

func (capture *fakeVoiceCapture) Cancel() {
	capture.cancelled = true
}

type fakeVoiceDriver struct {
	capture    *fakeVoiceCapture
	transcript string
	startErr   error
	transErr   error
}

func (driver *fakeVoiceDriver) StartRecording() (VoiceCapture, error) {
	if driver.startErr != nil {
		return nil, driver.startErr
	}
	driver.capture = &fakeVoiceCapture{wavPath: "/tmp/fake-voice.wav"}
	return driver.capture, nil
}

func (driver *fakeVoiceDriver) Transcribe(_ context.Context, _ string) (string, error) {
	if driver.transErr != nil {
		return "", driver.transErr
	}
	return driver.transcript, nil
}

func screenWithFakeVoice(t *testing.T, transcript string) (*Screen, *fakeVoiceDriver) {
	t.Helper()
	driver := &fakeVoiceDriver{transcript: transcript}
	screen := New(Options{
		Clock:       testkitClock(),
		Environment: plainEnvironment,
		Width:       100,
		Height:      28,
		Voice:       driver,
	})
	screen.link = &recordingLink{}
	return screen, driver
}

func TestClickingVoiceButtonRecordsTranscribesAndFillsComposerBox(t *testing.T) {
	screen, driver := screenWithFakeVoice(t, "make the cessna wings taller")

	rowAt, startCol, endCol, ok := screen.voiceButtonBounds()
	if !ok {
		t.Fatal("voice button bounds not visible on 100x28 framed composer")
	}
	// Click inside the voice button starts recording.
	_, _ = screen.Update(tea.MouseClickMsg{X: startCol + 1, Y: rowAt, Button: tea.MouseLeft})
	if screen.voiceMode != voiceRecording {
		t.Fatalf("clicking voice button left voiceMode=%v, want voiceRecording", screen.voiceMode)
	}
	if !strings.Contains(screen.frame(), "RECORDING") {
		t.Errorf("recording indicator missing from frame:\n%s", screen.frame())
	}

	// Clicking the button again stops recording and returns a transcribe Cmd.
	rowAt, startCol, endCol, ok = screen.voiceButtonBounds()
	if !ok || endCol <= startCol {
		t.Fatal("stop voice button bounds missing while recording")
	}
	_, cmd := screen.Update(tea.MouseClickMsg{X: startCol + 1, Y: rowAt, Button: tea.MouseLeft})
	if !driver.capture.stopped || screen.voiceMode != voiceTranscribing {
		t.Fatalf("second click did not stop and start transcribing: stopped=%v mode=%v", driver.capture.stopped, screen.voiceMode)
	}
	if cmd == nil {
		t.Fatal("stopping voice recording returned nil Cmd")
	}
	// Run the async transcription command and feed its message back to Update.
	_, _ = screen.Update(cmd())
	if screen.voiceMode != voiceIdle {
		t.Fatalf("after transcription voiceMode=%v, want voiceIdle", screen.voiceMode)
	}
	if got := screen.input.text(); got != "make the cessna wings taller" {
		t.Fatalf("transcribed text in composer = %q, want %q", got, "make the cessna wings taller")
	}
}

func TestSlashVoiceCommandAndEscCancelWorkCleanly(t *testing.T) {
	screen, driver := screenWithFakeVoice(t, "hello world")

	typeWord(screen, "/voice")
	pressKey(screen, tea.KeyEnter)
	if screen.voiceMode != voiceRecording {
		t.Fatalf("/voice did not start recording: mode=%v", screen.voiceMode)
	}
	if screen.input.text() != "" {
		t.Errorf("/voice left text in input box: %q", screen.input.text())
	}

	// Esc cancels recording cleanly without inserting text.
	pressKey(screen, tea.KeyEsc)
	if !driver.capture.cancelled || screen.voiceMode != voiceIdle {
		t.Fatalf("Esc did not cancel recording: cancelled=%v mode=%v", driver.capture.cancelled, screen.voiceMode)
	}
}

func FuzzCleanWhisperTranscript(f *testing.F) {
	f.Add("  [BLANK_AUDIO]  hello world  (music) ")
	f.Add("[00:00:00.000 --> 00:00:02.000]  fix the wings\n")
	f.Add("")
	f.Add("\x00[Silence]\t\n")
	f.Fuzz(func(t *testing.T, raw string) {
		cleaned := cleanWhisperTranscript(raw)
		if strings.ContainsAny(cleaned, "\n\r\t") {
			t.Fatalf("cleanWhisperTranscript(%q) left control whitespace: %q", raw, cleaned)
		}
	})
}
