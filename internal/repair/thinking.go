// Taking a reasoning model's thinking out before anything else reads the reply
// is ZeroClaw's design. Its parser at
// ~/Code/zeroclaw/crates/zeroclaw-tool-call-parser/src/lib.rs strips the tags
// before it looks for a single call, and its channel orchestrator at
// ~/Code/zeroclaw/crates/zeroclaw-channels/src/orchestrator/mod.rs drops the
// tail of a block that never closes rather than leak half a thought. Both rules
// are written fresh here.

package repair

import (
	"regexp"
	"strings"
)

// StripThinking removes <think>...</think> blocks and leading orphan </think>
// tags from a plain-text model reply (such as tools-off review, architecture,
// visual critic, or rethink calls).
func StripThinking(text string) string {
	parts, _ := withoutThinking(text)
	return strings.TrimSpace(strings.Join(parts, ""))
}

// The tags a reasoning model puts around the part of its reply it is saying to
// itself. They are matched whatever case the model wrote them in, and they are
// compiled once because they are looked for on every reply.
var (
	thinkOpenTag  = regexp.MustCompile(`(?i)<think>`)
	thinkCloseTag = regexp.MustCompile(`(?i)</think>`)
)

// withoutThinking returns the pieces of the text that sit outside the think
// blocks, and says whether a block was still open when the text ran out.
//
// A model that reasons aloud writes tool calls to itself that it has not decided
// to make, so nothing between the tags is ever read as a call, and nothing
// between them is ever handed back as the answer. A block that never closes
// swallows the rest of the text, because half a thought is still a thought. The
// pieces come back separately rather than joined so that a block taken out of
// the middle of a reply leaves no gap behind, which is the same treatment a
// tool-call envelope gets.
//
// The loop is bounded by the length of the text: every turn of it moves past at
// least one opening tag, so it can run no more times than the text has room for.
func withoutThinking(text string) ([]string, bool) {
	kept := []string{}
	// A chat template that prefills an opening think tag in the prompt, or a
	// server that closes reasoning_content early on a token budget while the
	// model finishes thinking in content, leaves the reply starting mid-thought
	// and ending with an orphan closing tag (either on its own line or flush
	// against the thought and answer). An inline prose mention stays ordinary text.
	at := orphanThinkCloseEnd(text)
	for at < len(text) {
		opening := thinkOpenTag.FindStringIndex(text[at:])
		if opening == nil {
			break
		}
		kept = append(kept, text[at:at+opening[0]])
		after := at + opening[1]
		closing := thinkCloseTag.FindStringIndex(text[after:])
		if closing == nil {
			return kept, true
		}
		at = after + closing[1]
	}
	return append(kept, text[at:]), false
}

// orphanThinkCloseEnd returns the byte offset right after a leading orphan
// closing think tag (before any opening think tag), or 0 if none is present.
func orphanThinkCloseEnd(text string) int {
	prefix := text
	if firstOpen := thinkOpenTag.FindStringIndex(text); firstOpen != nil {
		prefix = text[:firstOpen[0]]
	}
	for _, span := range thinkCloseTag.FindAllStringIndex(prefix, -1) {
		if isOrphanThinkClose(text, span[0], span[1]) {
			return skipLineEndingAfter(text, span[1])
		}
	}
	return 0
}

// isOrphanThinkClose distinguishes a model-emitted closing think tag from a
// prose mention such as "The tag </think> is what ends a block." or "`</think>`".
func isOrphanThinkClose(text string, start, end int) bool {
	atStart := isAtLineStart(text, start)
	atEnd := isAtLineEnd(text, end)
	if atStart && atEnd {
		return true
	}
	beforeOK := atStart || isThoughtEndingBeforeTag(text[start-1])
	afterOK := atEnd || isAnswerStartingAfterTag(text[end])
	return beforeOK && afterOK
}

func isAtLineStart(text string, offset int) bool {
	for i := offset - 1; i >= 0; i-- {
		if text[i] == '\n' {
			return true
		}
		if text[i] != ' ' && text[i] != '\t' && text[i] != '\r' {
			return false
		}
	}
	return true
}

func isAtLineEnd(text string, offset int) bool {
	for i := offset; i < len(text); i++ {
		if text[i] == '\n' || text[i] == '\r' {
			return true
		}
		if text[i] != ' ' && text[i] != '\t' {
			return false
		}
	}
	return true
}

func isThoughtEndingBeforeTag(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '`', '"', '\'', '(', '[', '{':
		return false
	default:
		return true
	}
}

func isAnswerStartingAfterTag(b byte) bool {
	switch b {
	case ' ', '\t', '\r', '\n', '`', '"', '\'', ')', ']', '}', '.', ',', ';', ':', '!', '?':
		return false
	default:
		return true
	}
}

func skipLineEndingAfter(text string, offset int) int {
	i := offset
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	if i < len(text) && text[i] == '\r' {
		i++
	}
	if i < len(text) && text[i] == '\n' {
		return i + 1
	}
	if i == len(text) {
		return i
	}
	return offset
}
