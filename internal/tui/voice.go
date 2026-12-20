package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
)

// voiceState tracks where the composer's local voice-to-text capture stands.
type voiceState int

const (
	voiceIdle voiceState = iota
	voiceRecording
	voiceTranscribing
)

// voiceTranscribeTimeout bounds how long local speech-to-text may run.
const voiceTranscribeTimeout = 45 * time.Second

// VoiceCapture is one active microphone recording that can be stopped for
// transcription or cancelled and discarded.
type VoiceCapture interface {
	// Stop finishes recording and returns the WAV file path.
	Stop() (string, error)
	// Cancel aborts recording and removes the temporary audio file.
	Cancel()
}

// VoiceDriver records microphone audio and transcribes it to plain text.
type VoiceDriver interface {
	// StartRecording opens the microphone and starts capturing audio.
	StartRecording() (VoiceCapture, error)
	// Transcribe turns one recorded WAV file into plain text.
	Transcribe(ctx context.Context, wavPath string) (string, error)
}

// voiceTranscriptMessage delivers the asynchronous speech-to-text result back
// into Bubble Tea's Update loop.
type voiceTranscriptMessage struct {
	text string
	err  error
}

// LocalVoiceDriver records via PipeWire (pw-record) or ALSA (arecord) and
// transcribes locally on CPU with whisper-cli, using zero GPU VRAM.
type LocalVoiceDriver struct {
	whisperBin string
	modelPath  string
}

// NewLocalVoiceDriver builds the default local microphone + whisper-cli driver.
func NewLocalVoiceDriver() *LocalVoiceDriver {
	return &LocalVoiceDriver{
		whisperBin: findWhisperBinary(),
		modelPath:  findWhisperModel(),
	}
}

// StartRecording starts pw-record (or arecord) into a temporary 16 kHz mono WAV.
func (driver *LocalVoiceDriver) StartRecording() (VoiceCapture, error) {
	if driver.whisperBin == "" {
		return nil, errors.New("whisper-cli is not installed; install it at ~/.local/bin/whisper-cli to use voice input")
	}
	if driver.modelPath == "" {
		return nil, errors.New("no local Whisper model found; download ggml-small.en-q5_1.bin into ~/llm/models/whisper")
	}
	file, err := os.CreateTemp("", "nerdgenie-voice-*.wav")
	if err != nil {
		return nil, fmt.Errorf("cannot create temporary audio file: %w", err)
	}
	wavPath := file.Name()
	_ = file.Close()

	command, err := buildRecordCommand(wavPath)
	if err != nil {
		_ = os.Remove(wavPath)
		return nil, err
	}
	if err := command.Start(); err != nil {
		_ = os.Remove(wavPath)
		return nil, fmt.Errorf("cannot start microphone capture: %w", err)
	}
	return &processVoiceCapture{command: command, wavPath: wavPath}, nil
}

// Transcribe runs whisper-cli on CPU against wavPath and removes wavPath once
// done, returning cleaned plain-text speech.
func (driver *LocalVoiceDriver) Transcribe(ctx context.Context, wavPath string) (string, error) {
	defer func() { _ = os.Remove(wavPath) }()
	if driver.whisperBin == "" || driver.modelPath == "" {
		return "", errors.New("local Whisper binary or model is missing, so voice transcription cannot run")
	}
	bounded, cancel := context.WithTimeout(ctx, voiceTranscribeTimeout)
	defer cancel()
	command := exec.CommandContext(bounded, driver.whisperBin,
		"-m", driver.modelPath,
		"-f", wavPath,
		"-l", "en",
		"-t", "8",
		"--no-timestamps",
		"-np",
	)
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("voice transcription failed; check whisper-cli and model path: %w", err)
	}
	return cleanWhisperTranscript(string(output)), nil
}

// processVoiceCapture wraps a running pw-record or arecord child process.
type processVoiceCapture struct {
	command *exec.Cmd
	wavPath string
}

// Stop sends SIGINT so the recorder flushes the WAV header cleanly, waits for
// exit, and returns the recorded file path.
func (capture *processVoiceCapture) Stop() (string, error) {
	if capture.command != nil && capture.command.Process != nil {
		_ = capture.command.Process.Signal(syscall.SIGINT)
		_ = capture.command.Wait()
	}
	info, err := os.Stat(capture.wavPath)
	if err != nil || info.Size() <= 44 {
		_ = os.Remove(capture.wavPath)
		return "", errors.New("no microphone audio was captured; check that your headset mic is unmuted")
	}
	return capture.wavPath, nil
}

// Cancel terminates recording immediately and removes the temporary audio file.
func (capture *processVoiceCapture) Cancel() {
	if capture.command != nil && capture.command.Process != nil {
		_ = capture.command.Process.Kill()
		_ = capture.command.Wait()
	}
	_ = os.Remove(capture.wavPath)
}

// buildRecordCommand picks pw-record first (PipeWire native) and falls back to
// arecord for 16 kHz 16-bit mono WAV capture.
func buildRecordCommand(wavPath string) (*exec.Cmd, error) {
	if bin, err := exec.LookPath("pw-record"); err == nil {
		return exec.Command(bin, "--rate", "16000", "--channels", "1", "--format", "s16", wavPath), nil
	}
	if bin, err := exec.LookPath("arecord"); err == nil {
		return exec.Command(bin, "-q", "-f", "S16_LE", "-r", "16000", "-c", "1", wavPath), nil
	}
	return nil, errors.New("neither pw-record nor arecord is on PATH, so microphone capture cannot start")
}

// findWhisperBinary searches ~/.local/bin and PATH for whisper-cli.
func findWhisperBinary() string {
	if home, err := os.UserHomeDir(); err == nil {
		local := filepath.Join(home, ".local", "bin", "whisper-cli")
		if info, err := os.Stat(local); err == nil && !info.IsDir() {
			return local
		}
	}
	if bin, err := exec.LookPath("whisper-cli"); err == nil {
		return bin
	}
	return ""
}

// findWhisperModel checks the standard local folders for a ggml Whisper model.
func findWhisperModel() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	candidates := []string{
		filepath.Join(home, "llm", "models", "whisper", "ggml-small.en-q5_1.bin"),
		filepath.Join(home, "llm", "models", "whisper", "ggml-base.en.bin"),
		filepath.Join(home, ".nerdgenie", "models", "ggml-small.en-q5_1.bin"),
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Size() > 0 {
			return candidate
		}
	}
	return ""
}

// timestampBracketPattern strips leading Whisper timestamp spans if present.
var timestampBracketPattern = regexp.MustCompile(`\[[0-9:.]+ --> [0-9:.]+\]`)

// cleanWhisperTranscript strips Whisper noise tags and flattens whitespace.
func cleanWhisperTranscript(raw string) string {
	cleaned := timestampBracketPattern.ReplaceAllString(raw, " ")
	for _, noise := range []string{"[BLANK_AUDIO]", "[Silence]", "(silence)", "(music)", "[MUSIC]"} {
		cleaned = strings.ReplaceAll(cleaned, noise, " ")
	}
	return strings.Join(strings.Fields(withoutControls(cleaned)), " ")
}

// toggleVoice starts recording when idle, or stops and starts async
// transcription when currently recording.
func (screen *Screen) toggleVoice() tea.Cmd {
	if screen.voice == nil {
		screen.showTrouble("Voice input is not configured in this screen.")
		return nil
	}
	switch screen.voiceMode {
	case voiceIdle:
		capture, err := screen.voice.StartRecording()
		if err != nil {
			screen.showTrouble(err.Error())
			return nil
		}
		screen.voiceCapture = capture
		screen.voiceMode = voiceRecording
		screen.voiceStarted = screen.now
		return nil
	case voiceRecording:
		return screen.finishVoiceRecording()
	default:
		return nil
	}
}

// finishVoiceRecording stops the active capture and kicks off CPU transcription.
func (screen *Screen) finishVoiceRecording() tea.Cmd {
	capture := screen.voiceCapture
	screen.voiceCapture = nil
	if capture == nil {
		screen.voiceMode = voiceIdle
		return nil
	}
	wavPath, err := capture.Stop()
	if err != nil {
		screen.voiceMode = voiceIdle
		screen.showTrouble(err.Error())
		return nil
	}
	screen.voiceMode = voiceTranscribing
	driver := screen.voice
	return func() tea.Msg {
		text, err := driver.Transcribe(context.Background(), wavPath)
		return voiceTranscriptMessage{text: text, err: err}
	}
}

// cancelVoice aborts an active recording and returns the composer to idle.
func (screen *Screen) cancelVoice() {
	if screen.voiceCapture != nil {
		screen.voiceCapture.Cancel()
		screen.voiceCapture = nil
	}
	screen.voiceMode = voiceIdle
}

// applyVoiceTranscript handles the asynchronous transcription result by
// inserting the spoken words straight into the composer box.
func (screen *Screen) applyVoiceTranscript(result voiceTranscriptMessage) {
	screen.voiceMode = voiceIdle
	if result.err != nil {
		screen.showTrouble(result.err.Error())
		return
	}
	spoken := strings.TrimSpace(result.text)
	if spoken == "" {
		return
	}
	existing := screen.input.text()
	if existing != "" && !strings.HasSuffix(existing, " ") && !strings.HasSuffix(existing, "\n") {
		screen.input.insert(" ")
	}
	screen.input.insert(spoken)
}

// voiceButtonText returns the clickable button text rendered in the composer's
// top border, or empty when no voice driver is attached.
func (screen *Screen) voiceButtonText() string {
	if screen.voice == nil {
		return ""
	}
	switch screen.voiceMode {
	case voiceRecording:
		return " ■ Stop "
	case voiceTranscribing:
		return " ◐ ... "
	default:
		if screen.canDrawEmoji {
			return " 🎤 Voice "
		}
		return " * Voice "
	}
}

// voiceButtonBounds returns the screen row and [startCol, endCol) display
// columns of the clickable voice button on the framed composer's top border.
func (screen *Screen) voiceButtonBounds() (row int, startCol int, endCol int, visible bool) {
	label := screen.voiceButtonText()
	if label == "" || !screen.usesFramedComposer() {
		return 0, 0, 0, false
	}
	shape := screen.shape()
	// Frame rows: header (0), top rule (1), middle (transcript + palette),
	// then inputRows starting with any wrapped inputTitle lines, then top border.
	titleLines := 0
	for _, line := range wrapText(screen.inputTitle(), screen.width-2*marginColumns) {
		if line != "" {
			titleLines++
		}
	}
	borderRow := 2 + shape.transcriptHeight + len(shape.palette) + titleLines
	boxWidth := screen.composerBoxWidth()
	buttonWidth := displayWidth(label)
	// Top border ends with: <button> ─╮ (2 columns after button).
	end := marginColumns + boxWidth - 2
	start := end - buttonWidth
	if start < marginColumns+10 {
		return 0, 0, 0, false
	}
	return borderRow, start, end, true
}

// voiceDurationLabel formats how long the current recording has been running.
func (screen *Screen) voiceDurationLabel() string {
	elapsed := max(int(screen.now.Sub(screen.voiceStarted).Seconds()), 0)
	return fmt.Sprintf("%d:%02d", elapsed/60, elapsed%60)
}
