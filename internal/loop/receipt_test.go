package loop

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInferProjectFolderAndExtractLocalPorts(t *testing.T) {
	home, _ := os.UserHomeDir()
	proj := filepath.Join(t.TempDir(), "Flight Simulator")
	if got := inferProjectFolder("", nil, []string{
		filepath.Join(proj, "src", "aircraft.js"),
		filepath.Join(proj, "tests", "flight.test.js"),
	}); got != proj {
		t.Errorf("inferProjectFolder = %q, want %q", got, proj)
	}
	if got := inferProjectFolder("", []string{"project folder: " + proj}, nil); got != proj {
		t.Errorf("inferProjectFolder from situation = %q, want %q", got, proj)
	}
	if got := inferProjectFolder("/", nil, nil); got != "" {
		t.Errorf("inferProjectFolder accepted root /: %q", got)
	}
	if home != "" {
		if got := inferProjectFolder(home, nil, nil); got != "" {
			t.Errorf("inferProjectFolder accepted bare home: %q", got)
		}
	}

	ports := extractLocalPorts(
		"Serving at http://localhost:8092/index.html and https://127.0.0.1:8443/api",
		"duplicate localhost:8092 and short :1 and bogus localhost:999999",
	)
	want := []string{"https://localhost:8443", "http://localhost:8092"}
	if !slices.Equal(ports, want) {
		t.Errorf("extractLocalPorts = %v, want %v", ports, want)
	}
}

func TestParseReviewExtrasStrippedBeforeFourthAnswer(t *testing.T) {
	reply := "1. Build Cessna.\n2. Built Cessna.\n3. Wing dihedral was flat.\n4. Always inspect side view screenshots.\nSUMMARY: Fixed Cessna wings in /home/jared/Desktop/Flight Simulator on :8092\nALIASES: cessna 172, flight sim, dihedral"
	summary, aliases := parseReviewExtras(reply)
	if !strings.Contains(summary, "Flight Simulator") {
		t.Errorf("summary = %q, want Flight Simulator", summary)
	}
	if !strings.Contains(aliases, "cessna 172") {
		t.Errorf("aliases = %q, want cessna 172", aliases)
	}
	fourth := fourthAnswerIn(reply)
	if fourth != "Always inspect side view screenshots." {
		t.Errorf("fourthAnswerIn = %q, want fourth line without SUMMARY/ALIASES leak", fourth)
	}

	// Short 2-line reply + SUMMARY must never leak SUMMARY into fourthAnswerIn!
	shortReply := "1. Quick fix.\n2. Keep tests green.\nSUMMARY: Patched main.go"
	if got := fourthAnswerIn(shortReply); got != "Keep tests green." {
		t.Errorf("short fourthAnswerIn leaked metadata: %q", got)
	}
}

func FuzzExtractLocalPorts(f *testing.F) {
	f.Add("http://localhost:8092/path")
	f.Add("https://127.0.0.1:443")
	f.Add("localhost:999999999 localhost:a")
	f.Add("")
	f.Fuzz(func(t *testing.T, text string) {
		ports := extractLocalPorts(text)
		seen := map[string]bool{}
		for _, port := range ports {
			if seen[port] {
				t.Fatalf("duplicate port %q from %q", port, text)
			}
			seen[port] = true
			if !strings.HasPrefix(port, "http://localhost:") && !strings.HasPrefix(port, "https://localhost:") {
				t.Fatalf("unexpected port format %q from %q", port, text)
			}
		}
	})
}

func FuzzParseReviewExtras(f *testing.F) {
	f.Add("1. A\n2. B\n3. C\n4. D\nSUMMARY: S\nALIASES: X, Y")
	f.Add("SUMMARY: only summary")
	f.Add("")
	f.Fuzz(func(t *testing.T, text string) {
		_, _ = parseReviewExtras(text)
		fourth := fourthAnswerIn(text)
		upper := strings.ToUpper(strings.TrimSpace(fourth))
		if strings.HasPrefix(upper, "SUMMARY:") || strings.HasPrefix(upper, "ALIASES:") {
			t.Fatalf("fourthAnswerIn leaked extra metadata line: %q", fourth)
		}
	})
}
