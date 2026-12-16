package loop

import (
	"context"
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"

	"github.com/JaredTate/nerdgenie/internal/contract"
	"github.com/JaredTate/nerdgenie/internal/repair"
)

var verdictLinePattern = regexp.MustCompile(`(?i)^(?:final\s+|overall\s+)?verdict\s*[:\-—]\s*(PASS|FAIL)\b`)

const (
	// MaxVisualCriticPictures is how many newest screenshots ride into the
	// fresh-context visual critic check at task closeout. Three keeps an
	// exterior verification view even when two cockpit/detail shots follow it.
	MaxVisualCriticPictures = 3
	// MaxVisualCriticRefusals caps how many times the visual critic may send
	// the builder back so a fix after refusal #1 is re-checked with a fresh
	// screenshot without burning a multi-task job's time budget.
	MaxVisualCriticRefusals = 2
)

// VisualRefusalProbeGuidance directs the builder to measure 3D occlusion,
// positions, or pixel brightness via one browser_read probe before editing.
const VisualRefusalProbeGuidance = "Before editing 3D positions, cameras, or lighting, run one browser_read probe (raycast, bounding box, or pixel RGB check) to measure the exact geometry/brightness instead of guessing coordinates across multiple screenshots."

// TheVisualCriticPrompt asks a clean, zero-history vision call to judge the
// latest screenshots against the task goal without sunk-cost builder bias.
const TheVisualCriticPrompt = `You are an independent visual QA critic inspecting the latest screenshot(s) for this task.
Judge ONLY what THIS task's goal and done lines claim to build; ignore features scheduled for later tasks.
Write 3-4 short bullet observations FIRST covering:
- Visibility, fog/haze, lighting, and contrast (flag washed-out/whiteout fog, pitch-black views, grazing darkness, tone-mapping seams, or obscured scenes)
- 3D geometry, textures/materials, alignment, and craft (flag detached, floating, clipping, inverted, or crude untextured/untapered box parts, unlit MeshBasicMaterial hacks on lit surfaces, or flat featureless terrain lacking elevation/horizon blend)
- HUD/UI layout and legibility (flag clipped, overlapping, cut-off, or misaligned text, gauges, labels, or controls)
- Missing elements or obvious unfinished placeholders required by THIS task's done lines (do not excuse crude visuals as software-rendering/SwiftShader limits)

Then on the LAST line write exactly one of:
VERDICT: PASS
VERDICT: FAIL
` + TheToolsAreOffLine

// labeledPicture pairs a captured screenshot with its result label.
type labeledPicture struct {
	label   string
	picture string
}

// noteScreenshotForCritic keeps the newest MaxVisualCriticPictures screenshots
// taken during this task so closeout can critique them.
func (running *run) noteScreenshotForCritic(label string, picture string) {
	if picture == "" {
		return
	}
	running.changedSinceLastShot = false
	running.recentPictures = append(running.recentPictures, labeledPicture{label: label, picture: picture})
	if len(running.recentPictures) > MaxVisualCriticPictures {
		running.recentPictures = running.recentPictures[len(running.recentPictures)-MaxVisualCriticPictures:]
	}
}

// critiqueThePictures runs a fresh-context, tools-off vision check on the latest
// screenshots before closing a visual task. It returns empty on PASS, when
// vision or screenshots are absent, on model failure, or past the refusal cap.
func (running *run) critiqueThePictures(ctx context.Context, held contract.Record) (string, error) {
	if !running.theLoop.options.Vision || len(running.recentPictures) == 0 || len(held.Goal.DoneWhen) == 0 {
		return "", nil
	}
	if running.changedSinceLastShot && running.staleShotRefusals < MaxVisualCriticRefusals {
		running.staleShotRefusals++
		running.refusedByACheck = true
		return "You edited files after taking your latest screenshot. Reload the page and take a fresh screenshot to verify your changes before closing.", nil
	}
	if running.visualCriticRefusals >= MaxVisualCriticRefusals {
		return "", nil
	}
	fingerprint := fingerprintPictures(running.recentPictures)
	if fingerprint == running.visualCriticPassedHash {
		return "", nil
	}
	reviewCtx, done := running.theLoop.timeForTheReview(ctx)
	defer done()
	reply := running.askVisualCritic(reviewCtx, visualCriticBrief(held, running.upcomingJobTasks), running.recentPictures)
	if strings.TrimSpace(reply) == "" {
		return "", nil
	}
	failed, defects := ParseVisualCriticVerdict(reply)
	if !failed {
		running.visualCriticPassedHash = fingerprint
		running.theLoop.logTheQuestion(ctx, running.taskID(), "visual critic", TheVisualCriticPrompt, reply, "passed visual QA")
		return "", nil
	}
	running.visualCriticRefusals++
	running.refusedByACheck = true
	running.recentPictures = nil
	running.theLoop.logTheQuestion(ctx, running.taskID(), "visual critic", TheVisualCriticPrompt, reply, "refused closeout on visual defects")
	if running.keeper != nil {
		_, _ = running.keeper.AddResult(ctx, "visual critic: FAIL", reply)
	}
	return "Independent visual QA found defects in the latest screenshots:\n" + defects +
		"\n" + VisualRefusalProbeGuidance +
		"\nFix these defects, take fresh screenshots to verify, then close.", nil
}

// askVisualCritic sends a zero-history, tools-off request carrying only the
// task goal, done lines, upcoming out-of-scope tasks, and latest screenshots.
// Keeping Tools (with ToolsOff: true) and Known matches the active task's
// cached prefix so the local daemon reuses KV cache instead of cold-prefilling.
func (running *run) askVisualCritic(ctx context.Context, brief string, pictures []labeledPicture) string {
	results := make([]contract.ToolResult, 0, len(pictures))
	for _, entry := range pictures {
		results = append(results, contract.ToolResult{Label: entry.label, Picture: entry.picture})
	}
	request, err := running.theLoop.options.Context.Build(ctx, BuildInput{
		Messages: []contract.Message{
			{Role: contract.RoleUser, Text: brief},
			{Role: contract.RoleUser, ToolResults: results},
			{Role: contract.RoleUser, Text: TheVisualCriticPrompt},
		},
		Tools:         running.specs(),
		Known:         running.known,
		ToolsOff:      true,
		ContextLength: running.theLoop.options.Model.ContextLength(),
	})
	if err != nil {
		return ""
	}
	running.theLoop.applyToolsOffThink(&request)
	reply, err := running.theLoop.options.Model.Send(ctx, request, nil)
	if err != nil {
		return ""
	}
	return repair.StripThinking(reply.Text)
}

// visualCriticBrief formats only the task's goal, done lines, and upcoming
// out-of-scope job tasks for the critic so zero builder history biases the verdict.
func visualCriticBrief(held contract.Record, upcoming []string) string {
	var builder strings.Builder
	builder.WriteString("Task goal:\n")
	if held.Goal.Ask != "" {
		builder.WriteString(held.Goal.Ask)
		builder.WriteString("\n")
	}
	if held.Goal.Why != "" {
		builder.WriteString("Why: ")
		builder.WriteString(held.Goal.Why)
		builder.WriteString("\n")
	}
	builder.WriteString("Done lines:\n")
	for _, line := range held.Goal.DoneWhen {
		builder.WriteString("- ")
		builder.WriteString(line.Text)
		builder.WriteString("\n")
	}
	if len(upcoming) > 0 {
		builder.WriteString("Out of scope (scheduled for later tasks):\n")
		for _, task := range upcoming {
			builder.WriteString("- ")
			builder.WriteString(task)
			builder.WriteString("\n")
		}
	}
	return builder.String()
}

// ParseVisualCriticVerdict reads the critic's reply and says whether the
// verdict is FAIL, returning the defect observations when it is. It supports
// observations-first replies ending in "VERDICT: FAIL" / "VERDICT: PASS" as
// well as legacy line-1 "FAIL" / "PASS" replies.
func ParseVisualCriticVerdict(reply string) (bool, string) {
	reply = repair.StripThinking(reply)
	lines := strings.Split(reply, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		cleaned := strings.TrimSpace(strings.Trim(lines[index], "*#_` "))
		if cleaned == "" {
			continue
		}
		// Strip inline bold/code markers around the label (e.g. "**Verdict** - FAIL").
		normalized := strings.ReplaceAll(strings.ReplaceAll(cleaned, "*", ""), "`", "")
		if match := verdictLinePattern.FindStringSubmatch(normalized); match != nil {
			if strings.EqualFold(match[1], "FAIL") {
				obs := strings.TrimSpace(strings.Join(lines[:index], "\n"))
				if obs != "" {
					return true, obs
				}
				return true, cleaned
			}
			return false, ""
		}
	}
	for index, line := range lines {
		cleaned := strings.TrimSpace(strings.Trim(line, "*#_` "))
		if cleaned == "" {
			continue
		}
		upper := strings.ToUpper(cleaned)
		if upper == "FAIL" || strings.HasPrefix(upper, "FAIL:") || strings.HasPrefix(upper, "FAIL ") || strings.HasPrefix(upper, "FAIL-") {
			rest := strings.TrimSpace(strings.Join(lines[index+1:], "\n"))
			if rest != "" {
				return true, rest
			}
			return true, cleaned
		}
		return false, ""
	}
	return false, ""
}

// fingerprintPictures hashes the ordered screenshot payloads so identical
// screenshots are not critiqued twice.
func fingerprintPictures(pictures []labeledPicture) string {
	hasher := sha256.New()
	for _, entry := range pictures {
		fmt.Fprintf(hasher, "%s:%s\n", entry.label, entry.picture)
	}
	return fmt.Sprintf("%x", hasher.Sum(nil))
}
