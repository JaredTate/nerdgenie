package browser

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// stopGracePeriod is how long a worker is given to close Chrome and go quietly
// after its standard input is closed, before it is made to go.
const stopGracePeriod = 10 * time.Second

// mostLogLineBytes caps one line of the worker's own logging, so that a worker
// writing nonsense to standard error cannot fill this program's memory.
const mostLogLineBytes = 4096

// The environment the worker is handed. Everything else is left behind, because
// the worker drives another company's browser and has no business holding a key.
// The display variables are here because rule two of the protocol says the
// window is visible on the machine's own display, and Chrome cannot draw one
// without them. The design is Hermes' sanitized child environment at
// ~/Code/hermes-agent/tools/computer_use/permissions.py.
//
// The session message bus is deliberately not on this list. The wave 6 security
// review found that handing Chrome DBUS_SESSION_BUS_ADDRESS let it reach the
// desktop's accessibility bus, which set org.gnome.desktop.interface
// toolkit-accessibility to true and started the screen reader, so a voice read
// the screen aloud through the user's speakers while these tests ran. Chrome
// needs no bus of ours: it draws its window on the display and talks to this
// program down a pipe. DBUS_SESSION_BUS_PID and AT_SPI_BUS_ADDRESS are the other
// two names that lead to the same bus, and they are not on this list either.
var environmentPassedOn = []string{
	"PATH",
	"HOME",
	"LANG",
	"DISPLAY",
	"WAYLAND_DISPLAY",
	"XDG_SESSION_TYPE",
	"XDG_RUNTIME_DIR",
	"XAUTHORITY",
}

// bridgeOff switches a toolkit's accessibility bridge off. Leaving the session
// bus behind stops Chrome finding the accessibility bus by the usual name, and
// this says plainly, in the way every toolkit on Linux understands, that no
// bridge is to be loaded at all. It is added to the worker's environment even
// when the caller's own environment sets it to something else.
const bridgeOff = "NO_AT_BRIDGE=1"

// headlessVariable is the name `make test-browser` sets so that a test run does
// not put a Chrome window on the screen of whoever is running it. Nothing else
// sets it: design section 11 says a logged-in account is only safe in a window
// the user can see, so an ordinary run always opens the visible window.
const headlessVariable = "NERDGENIE_HEADLESS_TESTS"

// headlessFlag is what the worker is asked for when that name is set. The worker
// turns it into Chrome's own --headless=new.
const headlessFlag = "--headless"

// chromeFlag is how the worker is told which Chrome to start. Without it the
// worker starts the first google-chrome on its PATH by name, which on
// the Linux test box on 7 September 2026 was a wrapper script forcing headless, so
// the window the design promises never existed.
const chromeFlag = "--chrome"

// ProcessStart returns a Start that runs the browser worker as a child process,
// such as `node bin/workers/browser/main.js`. The profile folder is the agent's
// own Chrome profile and never the user's daily one; it is made with mode 0700
// before the first launch, and it lives outside the sandbox. The worker is ended
// only by the exact process identifier it was started with, never by anything
// that matches a name.
func ProcessStart(command []string, profile string, pacing Pacing, note func(format string, arguments ...any)) (Start, error) {
	if len(command) == 0 || strings.TrimSpace(command[0]) == "" {
		return nil, errors.New("the browser worker command is empty, so say which program to run and with what arguments")
	}
	if strings.TrimSpace(profile) == "" {
		return nil, errors.New("the browser worker needs its own profile folder, and it must never be the user's daily Chrome profile")
	}
	if pacing != PacingHuman && pacing != PacingFast {
		return nil, fmt.Errorf("the browser pacing %q is not one of human or fast, so ask for one of those two", pacing)
	}
	if note == nil {
		note = func(string, ...any) {}
	}

	whole := workerArguments(command, profile, pacing)
	return func(ctx context.Context) (*Connection, error) {
		if err := makeProfileFolder(profile); err != nil {
			return nil, err
		}
		return startProcess(ctx, whole, note)
	}, nil
}

// workerArguments is the whole command the worker is started with: the program
// and the arguments the caller gave, then the profile folder and the pacing,
// then the real Chrome when one was found on the PATH, and then the headless
// flag when the tests have asked for a browser with no window. When no Chrome
// is found the worker is started without one, looks by name itself, and
// reports its own failure.
func workerArguments(command []string, profile string, pacing Pacing) []string {
	whole := append([]string{}, command...)
	whole = append(whole, "--profile", profile, "--pacing", string(pacing))
	if chrome, _, err := contract.FindChrome(); err == nil {
		whole = append(whole, chromeFlag, chrome)
	}
	if os.Getenv(headlessVariable) != "" {
		whole = append(whole, headlessFlag)
	}
	return whole
}

// makeProfileFolder makes the agent's own Chrome profile folder, readable by
// nobody else, because it holds the cookies that are the agent's logins.
func makeProfileFolder(profile string) error {
	if err := os.MkdirAll(profile, contract.HomeFolderMode); err != nil {
		return fmt.Errorf("the browser profile folder %s could not be made: %w", profile, err)
	}
	if err := os.Chmod(profile, contract.HomeFolderMode); err != nil {
		return fmt.Errorf("the browser profile folder %s could not be made private: %w", profile, err)
	}
	return checkProfileIsPrivate(profile)
}

// checkProfileIsPrivate refuses a profile folder anybody else on the machine
// could read, because its cookies are the agent's logins.
func checkProfileIsPrivate(profile string) error {
	about, err := os.Stat(profile)
	if err != nil {
		return fmt.Errorf("the browser profile folder %s could not be looked at: %w", profile, err)
	}
	if about.Mode().Perm()&^fs.FileMode(0o700) != 0 {
		return fmt.Errorf("the browser profile folder %s is readable by somebody other than this account, so run chmod 700 %s before using the browser", profile, profile)
	}
	return nil
}

// startProcess starts one worker and wires its three streams.
func startProcess(ctx context.Context, command []string, note func(format string, arguments ...any)) (*Connection, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("the %s worker was not started because the call that wanted it had already ended: %w", "browser", err)
	}
	// The worker lives across tool calls, so it is deliberately not tied to the
	// context of the call that happened to start it: exec.CommandContext would
	// kill the worker the moment that first call ended or was stopped with
	// Escape, leaving Chrome running on its own and every later call talking to
	// a dead pipe. Stop ends it, by its exact process id.
	running := exec.Command(command[0], command[1:]...)
	running.Env = workerEnvironment()
	running.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	requests, err := running.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("the browser worker's input could not be opened: %w", err)
	}
	answers, err := running.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("the browser worker's output could not be read: %w", err)
	}
	complaints, err := running.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("the browser worker's log could not be read: %w", err)
	}
	if err := running.Start(); err != nil {
		return nil, fmt.Errorf("the browser worker %s could not be started: %w", command[0], err)
	}

	go readLog(complaints, note)
	pid := running.Process.Pid
	return &Connection{
		Requests:  requests,
		Responses: answers,
		ProcessID: pid,
		Stop:      func() error { return stopProcess(running, requests, pid) },
	}, nil
}

// stopProcess ends one worker: its input is closed, which is how the worker is
// asked to close Chrome and go, and then the process group started under that
// one exact process identifier is asked to go, and made to go if it will not.
// No process is ever found by name.
func stopProcess(running *exec.Cmd, requests io.Closer, pid int) error {
	_ = requests.Close()
	done := make(chan error, 1)
	go func() { done <- running.Wait() }()
	select {
	case <-done:
		return nil
	case <-time.After(stopGracePeriod):
	}
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("the browser worker with process id %d would not take a stop signal: %w", pid, err)
	}
	select {
	case <-done:
		return nil
	case <-time.After(stopGracePeriod):
	}
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("the browser worker with process id %d could not be killed: %w", pid, err)
	}
	<-done
	return nil
}

// readLog copies the worker's own log lines into this program's log, one line at
// a time and each one capped, always draining any oversized remainder so a long
// error line can never stop stderr from being read and deadlock the worker.
func readLog(complaints io.Reader, note func(format string, arguments ...any)) {
	reader := bufio.NewReaderSize(complaints, mostLogLineBytes)
	var line []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if len(line) < mostLogLineBytes {
			take := min(len(chunk), mostLogLineBytes-len(line))
			line = append(line, chunk[:take]...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if len(line) > 0 || err == nil {
			text := strings.TrimRight(string(line), "\r\n")
			note("browser worker: %s", text)
			line = line[:0]
		}
		if err != nil {
			return
		}
	}
}

// workerEnvironment is the environment the worker is handed, which carries the
// display Chrome draws on, the accessibility bridge switched off, and nothing
// secret. It is built from the list above and never from the caller's whole
// environment, so a name that is not on the list cannot arrive by accident.
//
// When DISPLAY is set and XAUTHORITY is unset or points to a missing file, it
// discovers the current user's live Xwayland/GDM Xauthority cookie from
// XDG_RUNTIME_DIR (or /run/user/<uid>) so Chrome does not crash with
// "Invalid MIT-MAGIC-COOKIE-1 key" when nerdgenie serve runs from a script,
// SSH, or systemd.
func workerEnvironment() []string {
	handed := []string{}
	display := ""
	runtimeDir := ""
	for _, name := range environmentPassedOn {
		if name == "XAUTHORITY" {
			continue
		}
		if value, set := os.LookupEnv(name); set {
			handed = append(handed, name+"="+value)
			if name == "DISPLAY" {
				display = value
			} else if name == "XDG_RUNTIME_DIR" {
				runtimeDir = value
			}
		}
	}
	if runtimeDir == "" && display != "" {
		candidate := fmt.Sprintf("/run/user/%d", os.Getuid())
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			runtimeDir = candidate
			handed = append(handed, "XDG_RUNTIME_DIR="+runtimeDir)
		}
	}
	if xauth := os.Getenv("XAUTHORITY"); readableNonEmptyFile(xauth) {
		handed = append(handed, "XAUTHORITY="+xauth)
	} else if display != "" {
		if found := discoverXAuthority(runtimeDir); found != "" {
			handed = append(handed, "XAUTHORITY="+found)
		} else if raw, set := os.LookupEnv("XAUTHORITY"); set {
			handed = append(handed, "XAUTHORITY="+raw)
		}
	} else if raw, set := os.LookupEnv("XAUTHORITY"); set {
		handed = append(handed, "XAUTHORITY="+raw)
	}
	return append(handed, bridgeOff)
}

// readableNonEmptyFile reports whether path exists as a non-empty regular file.
func readableNonEmptyFile(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

// discoverXAuthority finds the newest live GNOME Xwayland or GDM Xauthority
// cookie inside runtimeDir (defaulting to /run/user/<uid>).
func discoverXAuthority(runtimeDir string) string {
	if runtimeDir == "" {
		runtimeDir = fmt.Sprintf("/run/user/%d", os.Getuid())
	}
	patterns := []string{
		filepath.Join(runtimeDir, ".mutter-Xwaylandauth.*"),
		filepath.Join(runtimeDir, "gdm", "Xauthority"),
	}
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		bestPath := ""
		var bestMod time.Time
		for _, candidate := range matches {
			info, err := os.Stat(candidate)
			if err != nil || info.IsDir() || info.Size() == 0 {
				continue
			}
			if bestPath == "" || info.ModTime().After(bestMod) {
				bestPath = candidate
				bestMod = info.ModTime()
			}
		}
		if bestPath != "" {
			return bestPath
		}
	}
	return ""
}
