package context

import (
	"strings"
	"unicode/utf8"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// truncatedNote marks text shortened only because the newest turn alone
// exceeded the remaining context window.
const truncatedNote = "[truncated to fit context window]"

// fitNewestTurnTruncated keeps the newest turn (the newest message plus its
// matching tool-calling assistant message when present), trimming oversized
// reasoning, text, or tool-result bodies to fit inside room.
func fitNewestTurnTruncated(messages []contract.Message, room int) []contract.Message {
	turn := newestTurn(messages)
	if len(turn) == 0 {
		return nil
	}
	if totalTokens(turn) <= room {
		return turn
	}
	if len(turn) == 2 {
		trimLeadingAssistant(&turn[0], totalTokens(turn)-room)
	}
	remaining := room
	if len(turn) == 2 {
		remaining -= estimateMessage(turn[0])
	}
	trimMessageContent(&turn[len(turn)-1], remaining)
	return turn
}

// newestTurn clones the newest message, pairing it with its preceding
// tool-calling assistant message when it carries tool results with call IDs.
func newestTurn(messages []contract.Message) []contract.Message {
	last := cloneMessage(messages[len(messages)-1])
	needed := map[string]bool{}
	for _, result := range last.ToolResults {
		if result.CallID != "" {
			needed[result.CallID] = true
		}
	}
	if len(needed) == 0 {
		return []contract.Message{last}
	}
	for at := len(messages) - 2; at >= 0; at-- {
		if definesAllCalls(messages[at], needed) {
			return []contract.Message{cloneMessage(messages[at]), last}
		}
	}
	return nil
}

// definesAllCalls reports whether message declares every tool call ID in needed.
func definesAllCalls(message contract.Message, needed map[string]bool) bool {
	if len(message.ToolCalls) == 0 {
		return false
	}
	present := make(map[string]bool, len(message.ToolCalls))
	for _, call := range message.ToolCalls {
		present[call.ID] = true
	}
	for id := range needed {
		if !present[id] {
			return false
		}
	}
	return true
}

// cloneMessage makes a shallow copy of message with independent slices so
// truncation never mutates the caller's conversation history.
func cloneMessage(message contract.Message) contract.Message {
	copied := message
	if len(message.ToolCalls) > 0 {
		copied.ToolCalls = append([]contract.ToolCall(nil), message.ToolCalls...)
	}
	if len(message.ToolResults) > 0 {
		copied.ToolResults = append([]contract.ToolResult(nil), message.ToolResults...)
	}
	return copied
}

// trimLeadingAssistant trims reasoning and then text on the assistant message
// paired with an oversized tool result so the newest tool result keeps the room.
func trimLeadingAssistant(assistant *contract.Message, excess int) {
	if excess <= 0 {
		return
	}
	if assistant.Reasoning != "" {
		reasoningCost := TokensPerMessage + EstimateTokens(assistant.Reasoning)
		if excess >= reasoningCost {
			assistant.Reasoning = ""
			excess -= reasoningCost
		} else {
			keep := EstimateTokens(assistant.Reasoning) - excess
			assistant.Reasoning = truncateWithNote(assistant.Reasoning, keep)
			return
		}
	}
	if excess > 0 && assistant.Text != "" {
		keep := EstimateTokens(assistant.Text) - excess
		if keep < 0 {
			keep = 0
		}
		assistant.Text = truncateWithNote(assistant.Text, keep)
	}
}

// trimMessageContent shrinks oversized text or tool-result bodies inside
// message so its estimated token count fits within budget, leaving smaller
// results untouched.
func trimMessageContent(message *contract.Message, budget int) {
	if estimateMessage(*message) <= budget {
		return
	}
	fields := nonEmptyTextFields(message)
	if len(fields) == 0 {
		return
	}
	contentCost := 0
	for _, field := range fields {
		contentCost += EstimateTokens(*field)
	}
	available := budget - (estimateMessage(*message) - contentCost)
	if available < 0 {
		available = 0
	}
	distributeBudget(fields, available)
}

// nonEmptyTextFields collects pointers to every non-empty text and tool-result
// body on message so they can share the remaining token budget.
func nonEmptyTextFields(message *contract.Message) []*string {
	fields := make([]*string, 0, 1+len(message.ToolResults))
	if message.Text != "" {
		fields = append(fields, &message.Text)
	}
	for index := range message.ToolResults {
		if message.ToolResults[index].Text != "" {
			fields = append(fields, &message.ToolResults[index].Text)
		}
	}
	return fields
}

// distributeBudget leaves fields that fit within their fair share untouched and
// truncates only the oversized fields to fit the remaining token budget.
func distributeBudget(fields []*string, available int) {
	active := append([]*string(nil), fields...)
	for len(active) > 0 {
		share := available / len(active)
		shrunk := false
		next := active[:0]
		for _, field := range active {
			cost := EstimateTokens(*field)
			if cost <= share {
				available -= cost
				shrunk = true
			} else {
				next = append(next, field)
			}
		}
		active = next
		if !shrunk {
			for _, field := range active {
				*field = truncateWithNote(*field, share)
			}
			break
		}
	}
}

// truncateWithNote cuts text to at most maxTokens estimated tokens on a UTF-8
// rune boundary, appending truncatedNote while preserving any closing tool-data
// boundary marker line.
func truncateWithNote(text string, maxTokens int) string {
	if EstimateTokens(text) <= maxTokens {
		return text
	}
	body, suffix := splitClosingDataMarker(text)
	tail := "\n" + truncatedNote + suffix
	maxBytes := 0
	if maxTokens > 0 {
		maxBytes = maxTokens * 100 / TokensPerHundredCharacters
	}
	bodyBudget := maxBytes - len(tail)
	if bodyBudget <= 0 {
		return truncatedNote + suffix
	}
	if bodyBudget > len(body) {
		bodyBudget = len(body)
	}
	cut := bodyBudget
	for cut > 0 && !utf8.RuneStart(body[cut]) {
		cut--
	}
	return body[:cut] + tail
}

// splitClosingDataMarker separates a trailing DataMarkerClose line from text so
// truncation never strips the harness's closing tool-result boundary.
func splitClosingDataMarker(text string) (string, string) {
	newline := strings.LastIndexByte(text, '\n')
	if newline < 0 {
		return text, ""
	}
	lastLine := text[newline+1:]
	if strings.HasPrefix(lastLine, "--- end tool result, boundary ") && strings.HasSuffix(lastLine, " ---") {
		return text[:newline], "\n" + lastLine
	}
	return text, ""
}
