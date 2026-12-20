package tui

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// maxInputAttachments is the most images one user message may carry at once.
const maxInputAttachments = 4

// imageExtensions lists the image file endings recognised when a file is
// dragged or pasted onto the terminal.
var imageExtensions = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".webp": true,
	".gif":  true,
}

// attachImages adds unique existing image paths onto the composer up to the cap.
func (screen *Screen) attachImages(paths []string) {
	for _, path := range paths {
		if len(screen.attachments) >= maxInputAttachments || hasAttachment(screen.attachments, path) {
			continue
		}
		screen.attachments = append(screen.attachments, path)
	}
}

// hasAttachment reports whether path is already attached to the composer.
func hasAttachment(listed []string, path string) bool {
	for _, existing := range listed {
		if existing == path {
			return true
		}
	}
	return false
}

// attachmentChipRow draws the shaded chip strip inside the top of the composer
// box when one or more images are attached, naming each file clearly.
func (screen *Screen) attachmentChipRow() string {
	boxWidth := screen.composerBoxWidth()
	rightWallAt := marginColumns + boxWidth - 1
	line := row{}
	line.blanks(marginColumns)
	line.add(screen.composerBarStyle(), string(composerRailGlyph))
	line.padWith(styleCard, 2)
	line.add(styleCardDim, "attached:")
	for _, path := range screen.attachments {
		label := " " + filepath.Base(path) + " "
		if line.width+displayWidth(label)+2 >= rightWallAt {
			break
		}
		line.padWith(styleCard, 1)
		line.add(styleKey, label)
	}
	hint := " (Backspace clears)"
	if line.width+displayWidth(hint)+1 < rightWallAt {
		line.add(styleCardDim, hint)
	}
	if remaining := rightWallAt - line.width; remaining > 0 {
		line.padWith(styleCard, remaining)
	}
	line.add(screen.composerBarStyle(), string(composerRailGlyph))
	return line.render(screen.colors)
}

// extractDroppedImages scans pasted or typed text for dragged image paths
// (single-quoted, double-quoted, file:// URIs, or shell-escaped paths) that
// exist on disk, returning the resolved paths and the remaining message text.
func extractDroppedImages(text string) ([]string, string) {
	tokens := scanDropTokens(text)
	if len(tokens) == 0 {
		return nil, text
	}
	found := []string{}
	kept := []string{}
	for _, token := range tokens {
		if path, isImage := resolveImageToken(token); isImage {
			if !hasAttachment(found, path) {
				found = append(found, path)
			}
			continue
		}
		kept = append(kept, token)
	}
	if len(found) == 0 {
		return nil, text
	}
	return found, strings.TrimSpace(strings.Join(kept, " "))
}

// scanDropTokens splits text into whitespace-delimited tokens while keeping
// single-quoted, double-quoted, and backslash-escaped segments intact.
func scanDropTokens(text string) []string {
	tokens := []string{}
	runes := []rune(text)
	index := 0
	for index < len(runes) {
		for index < len(runes) && isDropSpace(runes[index]) {
			index++
		}
		if index >= len(runes) {
			break
		}
		start := index
		quote := rune(0)
		for index < len(runes) {
			letter := runes[index]
			if quote != 0 {
				if letter == quote {
					quote = 0
				}
				index++
				continue
			}
			if letter == '\'' || letter == '"' {
				quote = letter
				index++
				continue
			}
			if letter == '\\' && index+1 < len(runes) {
				index += 2
				continue
			}
			if isDropSpace(letter) {
				break
			}
			index++
		}
		tokens = append(tokens, string(runes[start:index]))
	}
	return tokens
}

// isDropSpace reports whether letter separates dropped file tokens.
func isDropSpace(letter rune) bool {
	return letter == ' ' || letter == '\t' || letter == '\n' || letter == '\r'
}

// resolveImageToken unwraps quotes, file:// URIs, and backslash escapes, then
// checks that the path names an existing image file on disk.
func resolveImageToken(token string) (string, bool) {
	candidate := strings.TrimSpace(token)
	if len(candidate) >= 2 && ((candidate[0] == '\'' && candidate[len(candidate)-1] == '\'') ||
		(candidate[0] == '"' && candidate[len(candidate)-1] == '"')) {
		candidate = candidate[1 : len(candidate)-1]
	} else {
		candidate = unescapeDropSpaces(candidate)
	}
	if strings.HasPrefix(strings.ToLower(candidate), "file://") {
		parsed, err := url.Parse(candidate)
		if err != nil {
			return "", false
		}
		unescaped, err := url.PathUnescape(parsed.Path)
		if err != nil {
			return "", false
		}
		candidate = unescaped
	}
	if !filepath.IsAbs(candidate) {
		return "", false
	}
	extension := strings.ToLower(filepath.Ext(candidate))
	if !imageExtensions[extension] {
		return "", false
	}
	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return "", false
	}
	return filepath.Clean(candidate), true
}

// unescapeDropSpaces turns shell-escaped spaces ("\ ") in dragged paths into
// plain spaces.
func unescapeDropSpaces(text string) string {
	if !strings.Contains(text, `\`) {
		return text
	}
	built := strings.Builder{}
	for index := 0; index < len(text); index++ {
		if text[index] == '\\' && index+1 < len(text) {
			index++
		}
		built.WriteByte(text[index])
	}
	return built.String()
}

// formatPersonWithAttachments appends compact image labels to the person's
// transcript bubble so sent screenshots are visible in the conversation log.
func formatPersonWithAttachments(text string, attachments []string) string {
	if len(attachments) == 0 {
		return text
	}
	labels := make([]string, 0, len(attachments))
	for _, path := range attachments {
		labels = append(labels, "[image: "+filepath.Base(path)+"]")
	}
	return strings.Join(labels, " ") + "\n" + text
}
