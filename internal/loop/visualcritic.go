package loop

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

const (
	// MaxVisualCriticPictures is how many newest screenshots ride into the
	// fresh-context visual critic check at task closeout.
	MaxVisualCriticPictures = 2
	// MaxVisualCriticRefusals caps how many times the visual critic may send
	// the builder back so every visual task gets one crisp catch-and-fix pass
	// without burning a multi-task job's time budget on aesthetic nitpicks.
	MaxVisualCriticRefusals = 1
)

// TheVisualCriticPrompt asks a clean, zero-history vision call to judge the
// latest screenshots against the task goal without sunk-cost builder bias.
const TheVisualCriticPrompt = `You are an independent visual QA critic inspecting the latest screenshot(s) for this task.
Judge ONLY what THIS task's goal and done lines claim to build; ignore features scheduled for later tasks.
Look for concrete visible defects in what this task built:
- Broken, detached, floating, clipping, or inverted geometry or graphics
- Blank or obscured views where this task's content should appear
- Clipped, overlapping, cut-off, or misaligned text, gauges, labels, or controls
- Obvious unfinished placeholders or missing elements required by this task's done lines

Reply with PASS on line 1 if the screenshots genuinely meet this task's done lines.
Otherwise reply with FAIL on line 1, followed by concise bullet points naming each concrete defect.
` + TheToolsAreOffLine

// labeledPicture pairs a captured screenshot with its result label.
type labeledPicture struct {
	label   string
	picture string
}

// noteScreenshotForCritic keeps the newest MaxVisualCriticPictures screenshots
// taken by browser_screenshot during this task so closeout can critique them.
func (running *run) noteScreenshotForCritic(label string, picture string) {
	if picture == "" {
		return
	}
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
	if running.visualCriticRefusals >= MaxVisualCriticRefusals {
		return "", nil
	}
	fingerprint := fingerprintPictures(running.recentPictures)
	if fingerprint == running.visualCriticPassedHash {
		return "", nil
	}
	reviewCtx, done := running.theLoop.timeForTheReview(ctx)
	defer done()
	reply := running.theLoop.askVisualCritic(reviewCtx, visualCriticBrief(held), running.recentPictures)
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
		"\nFix these defects, take fresh screenshots to verify, then close.", nil
}

// askVisualCritic sends a zero-history, tools-off request carrying only the
// task goal, done lines, and latest screenshots.
func (theLoop *Loop) askVisualCritic(ctx context.Context, brief string, pictures []labeledPicture) string {
	results := make([]contract.ToolResult, 0, len(pictures))
	for _, entry := range pictures {
		results = append(results, contract.ToolResult{Label: entry.label, Picture: entry.picture})
	}
	request, err := theLoop.options.Context.Build(ctx, BuildInput{
		Messages: []contract.Message{
			{Role: contract.RoleUser, Text: brief, ToolResults: results},
			{Role: contract.RoleUser, Text: TheVisualCriticPrompt},
		},
		ToolsOff:      true,
		ContextLength: theLoop.options.Model.ContextLength(),
	})
	if err != nil {
		return ""
	}
	request.Think = theLoop.toolsOffThink()
	reply, err := theLoop.options.Model.Send(ctx, request, nil)
	if err != nil {
		return ""
	}
	return reply.Text
}

// visualCriticBrief formats only the task's goal and done lines for the critic
// so zero builder conversation history biases the verdict.
func visualCriticBrief(held contract.Record) string {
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
	return builder.String()
}

// ParseVisualCriticVerdict reads the critic's reply and says whether the first
// non-empty line is FAIL, returning the defect description when it is.
func ParseVisualCriticVerdict(reply string) (bool, string) {
	lines := strings.Split(reply, "\n")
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
