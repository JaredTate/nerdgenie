package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// A "looks" check is the harness looking at a page the way a person does at
// the end of a build: at each width the line names, is anything wider than
// the window, and is the console clean. Run 23's visual QA task spent forty
// rounds proving that by hand at three widths, one screenshot and one read
// at a time. The check goes through the browser tools the model has, so the
// permission function and the log see it as they see the model's own calls,
// and its result holds the pictures it took, so the model can look at the
// width that failed and nothing else.

// TheLooksHeight is the page height every width is looked at, tall enough
// for a page laid out for a desktop or a phone and short enough to fit a
// screen.
const TheLooksHeight = 900

// TheOverflowAsk is the expression the page answers with either horizontal
// overflow pixels ("0" when clean, "42" when overflowing) or a "clip: ..."
// summary when visible text/control boxes overflow their own bounds.
const TheOverflowAsk = `(() => {
  const over = Math.max(0, document.documentElement.scrollWidth - window.innerWidth);
  if (over > 0) return String(over);
  const clipped = [];
  for (const el of document.querySelectorAll('button,a,label,h1,h2,h3,[id],[class]')) {
    const style = getComputedStyle(el);
    if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') continue;
    const rect = el.getBoundingClientRect();
    if (rect.width < 12 || rect.height < 10 || rect.right <= 0 || rect.left >= window.innerWidth) continue;
    if ((style.overflowX === 'hidden' || style.overflowX === 'clip') && el.scrollWidth > el.clientWidth + 6 && el.textContent.trim()) {
      const name = el.id ? '#' + el.id : (el.tagName.toLowerCase() + ' "' + el.textContent.trim().slice(0, 20) + '"');
      clipped.push(name + ' overflows by ' + Math.round(el.scrollWidth - el.clientWidth) + 'px');
      if (clipped.length >= 3) break;
    }
  }
  return clipped.length ? 'clip: ' + clipped.join('; ') : '0';
})()`

// checkThePageLooks opens the page, then for each width resizes, photographs
// and asks the page whether it overflows and what its errors are, and stops
// at the first width that fails.
func (running *run) checkThePageLooks(ctx context.Context, url string, widths []int) (checkOutcome, error) {
	tools, missing := running.theLooksTools()
	if missing != "" {
		return checkOutcome{said: "there is no browser tool on this machine to " + missing + " with"}, nil
	}
	opened, err := running.useTheTool(ctx, tools[contract.ToolBrowserOpen], "looks-open", map[string]any{"url": url, "intent": "the done check looks at the page"})
	if err != nil && theBrowserIsBeingStartedAgain(err) {
		opened, err = running.useTheTool(ctx, tools[contract.ToolBrowserOpen], "looks-open-again", map[string]any{"url": url, "intent": "the done check looks at the page"})
	}
	if err != nil {
		return checkOutcome{said: "the page could not be opened: " + err.Error()}, nil
	}
	var output strings.Builder
	output.WriteString(opened + "\n")
	var fits []string
	for _, width := range widths {
		seen, said, err := running.lookAtOneWidth(ctx, tools, width)
		output.WriteString(seen)
		if err != nil {
			return checkOutcome{said: fmt.Sprintf("at %d the page could not be looked at: %s", width, err.Error()), output: output.String()}, nil
		}
		if said != "" {
			return checkOutcome{said: said, output: output.String()}, nil
		}
		fits = append(fits, strconv.Itoa(width))
	}
	return checkOutcome{passed: true, said: "the page fits at " + joinWidths(fits) + " with no page errors", output: output.String()}, nil
}

// theLooksTools finds the four browser tools the check uses, or names the
// step the missing one was for.
func (running *run) theLooksTools() (map[string]contract.Tool, string) {
	tools := map[string]contract.Tool{}
	for _, step := range []struct{ name, does string }{
		{contract.ToolBrowserOpen, "open it"}, {contract.ToolBrowserResize, "resize it"},
		{contract.ToolBrowserScreenshot, "photograph it"}, {contract.ToolBrowserRead, "read it"},
	} {
		tool, found := running.tools().Lookup(step.name)
		if !found {
			return nil, step.does
		}
		tools[step.name] = tool
	}
	return tools, ""
}

// lookAtOneWidth resizes the page, photographs it and reads its overflow and
// its errors. It hands back what it saw, for the check's output, and the
// reason the width failed, or nothing when the page fits and is clean.
func (running *run) lookAtOneWidth(ctx context.Context, tools map[string]contract.Tool, width int) (string, string, error) {
	intent := fmt.Sprintf("the done check looks at the page %d wide", width)
	if _, err := running.useTheTool(ctx, tools[contract.ToolBrowserResize], "looks-resize", map[string]any{"intent": intent, "width": width, "height": TheLooksHeight}); err != nil {
		return "", "", err
	}
	shotOut, err := running.useTheToolOutput(ctx, tools[contract.ToolBrowserScreenshot], "looks-shot", map[string]any{"intent": intent, "marks": false})
	if err != nil {
		return "", "", err
	}
	picture := shotOut.Text
	if shotOut.Picture != "" {
		running.noteScreenshotForCritic(fmt.Sprintf("looks-shot-%d", width), shotOut.Picture)
	}
	read, err := running.useTheTool(ctx, tools[contract.ToolBrowserRead], "looks-read", map[string]any{"intent": intent, "ask": TheOverflowAsk})
	if err != nil {
		return "", "", err
	}
	seen := fmt.Sprintf("at %d: %s\n", width, firstLine(picture))
	overflow, clipDetail, measured := theAnswerIn(read)
	firstError := theFirstPageErrorIn(read)
	switch {
	case !measured:
		return seen, fmt.Sprintf("at %d the page's width could not be measured", width), nil
	case overflow > 0:
		return seen, fmt.Sprintf("at %d the page overflows by %d pixels", width, overflow), nil
	case clipDetail != "":
		return seen, fmt.Sprintf("at %d UI elements clip or overlap: %s", width, clipDetail), nil
	case firstError != "":
		return seen, fmt.Sprintf("at %d the console holds: %s", width, firstError), nil
	}
	return seen, "", nil
}

// useTheTool runs one browser tool for the check under the time limit and
// hands back its text.
func (running *run) useTheTool(ctx context.Context, tool contract.Tool, id string, fields map[string]any) (string, error) {
	output, err := running.useTheToolOutput(ctx, tool, id, fields)
	if err != nil {
		return "", err
	}
	return output.Text, nil
}

// useTheToolOutput runs one browser tool for the check under the time limit and
// hands back its full ToolOutput, including any captured screenshot.
func (running *run) useTheToolOutput(ctx context.Context, tool contract.Tool, id string, fields map[string]any) (contract.ToolOutput, error) {
	arguments, err := json.Marshal(fields)
	if err != nil {
		return contract.ToolOutput{}, err
	}
	return running.underTheTimeLimit(ctx, tool, contract.ToolCall{ID: "done-check-" + id, Name: tool.Spec().Name, Input: arguments})
}

// theAnswerIn reads the page's answer to TheOverflowAsk off the read tool's
// text: either a whole-pixel overflow count or a "clip: ..." detail line.
func theAnswerIn(text string) (int, string, bool) {
	for _, line := range strings.Split(text, "\n") {
		answer, found := strings.CutPrefix(strings.TrimSpace(line), "the page answered: ")
		if !found {
			continue
		}
		trimmed := strings.TrimSpace(strings.Trim(answer, `"`))
		if detail, isClip := strings.CutPrefix(trimmed, "clip:"); isClip {
			return 0, strings.TrimSpace(detail), true
		}
		pixels, err := strconv.Atoi(trimmed)
		if err != nil {
			return 0, "", false
		}
		return pixels, "", true
	}
	return 0, "", false
}

// theFirstPageErrorIn reads the first line under "page errors:" off the read
// tool's text, or nothing when the page had none.
func theFirstPageErrorIn(text string) string {
	lines := strings.Split(text, "\n")
	for at, line := range lines {
		if strings.TrimSpace(line) != "page errors:" || at+1 >= len(lines) {
			continue
		}
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[at+1]), "- "))
	}
	return ""
}

// joinWidths writes the widths the way a sentence lists them: "1440, 768 and
// 390".
func joinWidths(widths []string) string {
	if len(widths) <= 1 {
		return strings.Join(widths, "")
	}
	return strings.Join(widths[:len(widths)-1], ", ") + " and " + widths[len(widths)-1]
}
