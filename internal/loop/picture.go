package loop

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"

	workingcontext "github.com/JaredTate/nerdgenie/internal/context"
	"github.com/JaredTate/nerdgenie/internal/contract"
)

// A picture a tool hands back rides to a model that can see, and is dropped
// with a line saying so for one that cannot. Pictures are dear: a 1024 by 768
// screenshot came to about eight hundred tokens on the local daemon on 6
// September 2026, so only the newest few are kept, and the working context
// puts them in one message at the end of the prompt rather than beside their
// results, so that a picture coming or going changes no byte above the tail.

// MaxPicturesShown is how many pictures ride in the prompt at once.
const MaxPicturesShown = workingcontext.MaxPicturesShown

// ThePictureIsNotShown says plainly what a picture is to a model with no eyes:
// the fifth game build's play-test task asked for a screenshot four times
// running and read the same window list each time, because nothing said the
// picture went nowhere.
const ThePictureIsNotShown = "the picture itself is not shown to you; you read the lines above in its place"

// ThePictureIsNoLongerShown is what the pictures message says of the older
// pictures that have left the prompt.
const ThePictureIsNoLongerShown = workingcontext.ThePictureIsNoLongerShown

// savedPictureMarker is the phrase browsershot uses to name the PNG file on disk.
const savedPictureMarker = "the picture is saved at "

// maxReattachedPictureBytes caps how large a saved PNG file the loop will read
// back when re-attaching a deduplicated screenshot.
const maxReattachedPictureBytes = 8 << 20

// withOrWithoutThePicture decides what a tool's picture becomes: the result's
// own for a model that can see, and a line for one that cannot. When
// browser_screenshot deduplicates an unchanged page (returning an empty
// picture alongside its saved path) and the model did not already see a
// picture on the previous turn, the saved PNG is re-attached so the model is
// never blinded after coding turns or a visual critic refusal.
func (running *run) withOrWithoutThePicture(callName string, text string, picture string) (string, string) {
	if picture == "" {
		if callName == contract.ToolBrowserScreenshot && running.theLoop.options.Vision && !running.lastTurnHadPicture() {
			if reattached := readSavedPictureBase64(text); reattached != "" {
				return text, reattached
			}
		}
		return text, ""
	}
	if running.theLoop.options.Vision {
		return text, picture
	}
	return text + "\n" + ThePictureIsNotShown, ""
}

// lastTurnHadPicture reports whether the turn immediately before the current
// assistant call already carried a picture to the model.
func (running *run) lastTurnHadPicture() bool {
	end := len(running.messages) - 1
	if end >= 0 && running.messages[end].Role == contract.RoleAssistant {
		end--
	}
	if end < 0 {
		return false
	}
	prev := running.messages[end]
	if prev.Role != contract.RoleUser || len(prev.ToolResults) == 0 {
		return false
	}
	for _, result := range prev.ToolResults {
		if result.Picture != "" {
			return true
		}
	}
	return false
}

// readSavedPictureBase64 extracts the saved screenshot path from a
// browser_screenshot result and returns its base64 PNG contents, or empty.
func readSavedPictureBase64(text string) string {
	idx := strings.Index(text, savedPictureMarker)
	if idx < 0 {
		return ""
	}
	rest := text[idx+len(savedPictureMarker):]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		rest = rest[:nl]
	}
	rest = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), ")"))
	if rest == "" {
		return ""
	}
	info, err := os.Stat(rest)
	if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > maxReattachedPictureBytes {
		return ""
	}
	raw, err := os.ReadFile(rest)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// keepTheNewestPictures drops every picture but the newest MaxPicturesShown
// from the conversation the loop holds. The result's text is left as it was
// written: the prompt says in its pictures message that older pictures are no
// longer shown, so nothing in the conversation is rewritten.
func (running *run) keepTheNewestPictures() {
	kept := 0
	for at := len(running.messages) - 1; at >= 0; at-- {
		results := running.messages[at].ToolResults
		for back := len(results) - 1; back >= 0; back-- {
			if results[back].Picture == "" {
				continue
			}
			if kept < MaxPicturesShown {
				kept++
				continue
			}
			results[back].Picture = ""
		}
	}
}

// pictureOf is the picture of a tool's output, or nothing.
func pictureOf(output contract.ToolOutput) string {
	return output.Picture
}

// rememberUserMessage puts a user's message and any attached image files into
// the model's conversation. When the model supports vision, valid PNG, JPEG,
// GIF, or WebP files ride in the prompt's pictures tail; when it cannot see,
// the model is told plainly that each attached picture is not shown.
func (running *run) rememberUserMessage(message contract.Inbound) {
	text := message.Text
	if len(message.Attachments) == 0 {
		running.remember(contract.Message{Role: contract.RoleUser, Text: text})
		return
	}
	results := []contract.ToolResult{}
	notes := []string{}
	for _, rawPath := range message.Attachments {
		if len(results) >= MaxPicturesShown {
			break
		}
		path := filepath.Clean(strings.TrimSpace(rawPath))
		encoded := readAttachedImageBase64(path)
		if encoded == "" {
			continue
		}
		name := filepath.Base(path)
		if running.theLoop.options.Vision {
			results = append(results, contract.ToolResult{Label: name, Picture: encoded})
			notes = append(notes, "[attached image: "+name+" ("+path+")]")
		} else {
			notes = append(notes, "[attached image: "+name+" ("+path+") — "+ThePictureIsNotShown+"]")
		}
	}
	if len(notes) > 0 {
		if strings.TrimSpace(text) != "" {
			text = text + "\n" + strings.Join(notes, "\n")
		} else {
			text = strings.Join(notes, "\n")
		}
	}
	running.remember(contract.Message{Role: contract.RoleUser, Text: text, ToolResults: results})
}

// readAttachedImageBase64 reads an attached PNG, JPEG, GIF, or WebP image file
// up to maxReattachedPictureBytes and returns its base64 encoding, or empty.
func readAttachedImageBase64(path string) string {
	if path == "" || !filepath.IsAbs(path) {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > maxReattachedPictureBytes {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil || !hasImageHeader(raw) {
		return ""
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// hasImageHeader checks leading magic bytes for PNG, JPEG, GIF, or WebP.
func hasImageHeader(raw []byte) bool {
	switch {
	case len(raw) >= 8 && bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return true
	case len(raw) >= 3 && raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff:
		return true
	case len(raw) >= 6 && (bytes.HasPrefix(raw, []byte("GIF87a")) || bytes.HasPrefix(raw, []byte("GIF89a"))):
		return true
	case len(raw) >= 12 && bytes.HasPrefix(raw, []byte("RIFF")) && bytes.Equal(raw[8:12], []byte("WEBP")):
		return true
	default:
		return false
	}
}
