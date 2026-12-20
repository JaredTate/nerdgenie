package context

import (
	"errors"
	"fmt"
	"strings"

	"github.com/JaredTate/nerdgenie/internal/contract"
)

// ErrNoRoomForTheRecord means the model cannot hold even the things that must be
// in every prompt. There is nothing the builder can drop, so the caller has to
// use a model with a longer window.
var ErrNoRoomForTheRecord = errors.New("the rules, the persona, the tools and the task record do not fit in this model's window, so use a model with a longer context")

// ErrPinnedEvidenceTooLarge means the pins alone fill the window. A pin never
// leaves on its own, so the build refuses and names one to let go of rather than
// quietly dropping something the user asked to keep.
var ErrPinnedEvidenceTooLarge = errors.New("the pinned evidence alone does not fit in this model's window, so unpin something")

// messagesFor builds everything below the cache line and applies the one rule of
// the design: the window is the model's context length, less the output cap,
// less everything above the cache line, less the parts of the record that can
// never be dropped. What is left is filled with the most recent results, in
// full, newest first.
//
// The order is the order of how often each part changes, so that a provider's
// prompt cache can reuse as much as possible. First what changes from one task
// to the next and holds still within one: what the agent knows from USER.md and
// MEMORY.md, the job summary, the standing order, the recent work, the record's
// goal and rules, and the per-task memory hint. Then the messages and tool
// results oldest first, which are only ever appended to, with every picture
// taken off them. Then the newest pictures in one message of their own when
// present, and last of all one single coalesced tail message holding everything
// a turn may change: any pinned evidence, the record's body, the list of
// results that have left the table, the two lines of the record's header, and
// the step line naming the step the model is on.
//
// The record's body used to sit above the messages, and a measurement on the
// local daemon says what that cost. On one Nerd Genie call it reported 18,658 prompt
// tokens of which 4,322 were reused, which is the system blocks and not one
// byte more, so 14,336 tokens were read from scratch: forty seconds of prefill
// for forty-five generated tokens, while opencode on the same model and the
// same task read about six hundred tokens a call. A block that is rewritten
// every turn drags everything under it along with it, so a growing,
// otherwise-identical conversation under the body was thrown away on every
// call.
func (builder *Builder) messagesFor(input BuildInput, parts recordParts, known string, request contract.Request) ([]contract.Message, error) {
	above := EstimateRequestTokens(request)
	recordBody := sectionBlock(recordSecondHalfHeading, parts.Body)
	// The window is settled against the list of results whole, and the list is
	// cut to what has left the table only afterwards, so that the list never
	// widens the window it is cut against: the count is a little low, never
	// high, which is the safe side.
	recordResults := ""
	if parts.Results != "" {
		recordResults = sectionBlock(recordResultsHeading, MarkResultLines(builder.boundary, parts.Results))
	}
	recordHeader := sectionBlock(recordHeaderHeading, parts.Standing)
	pinnedTextBody := pinnedBody(input.Pinned, builder.boundary)
	pinnedBlock := sectionBlock(pinnedHeading, pinnedTextBody)
	pinnedCost := totalTokens(optionalUserMessage(pinnedHeading, pinnedTextBody))
	whatIsKnown := optionalUserMessage(whatIsKnownHeading, known)
	hint := optionalUserMessage(memoryHintHeading, memoryHintBody(input.MemoryHint))
	perTask := perTaskFront(input, parts)
	pictureLimit := MaxPicturesShown
	if input.Auxiliary || input.Record.Header.ID == "" {
		pictureLimit = MaxToolsOffPicturesShown
	}
	conversation, pictures := withoutPicturesUpTo(input.Messages, pictureLimit)
	pictured := picturesMessage(pictures)
	nextStep := ""
	if !input.Auxiliary {
		nextStep = NextStepLine(input.Record)
	}
	tail := coalesceTailMessage(recordBody, recordResults, recordHeader, nextStep)

	fixed := above + totalTokens(perTask) + totalTokens(whatIsKnown) + totalTokens(pictured) + totalTokens(tail)
	room, err := builder.roomForTheConversation(input, fixed, pinnedCost, totalTokens(hint))
	if err != nil {
		return nil, err
	}

	fitTaskID := input.Record.Header.ID
	if input.Auxiliary {
		fitTaskID = ""
	}
	onTheTable := builder.fitConversation(fitTaskID, wrapToolResults(conversation, builder.boundary), room)
	recordResults = ""
	if listed := resultsThatLeftTheTable(parts.Results, labelsOn(onTheTable)); listed != "" {
		recordResults = sectionBlock(recordResultsHeading, MarkResultLines(builder.boundary, listed))
	}
	tail = coalesceTailMessage(pinnedBlock, recordBody, recordResults, recordHeader, nextStep)

	below := make([]contract.Message, 0,
		len(whatIsKnown)+len(perTask)+len(hint)+len(onTheTable)+len(pictured)+len(tail))
	below = append(below, whatIsKnown...)
	below = append(below, perTask...)
	below = append(below, hint...)
	below = append(below, onTheTable...)
	below = append(below, pictured...)
	return append(below, tail...), nil
}

// roomForTheConversation is the window rule's arithmetic: the model's context
// less the reserved output headroom (capped at a quarter of the window so a
// large output cap never starves conversation room), less everything that must
// ride, less the pins and the hint, and the refusal that names what did not fit
// when nothing is left.
func (builder *Builder) roomForTheConversation(input BuildInput, fixed int, pinned int, hint int) (int, error) {
	reserved := builder.reservedOutputTokens(input.ContextLength)
	room := input.ContextLength - reserved - fixed
	if room <= 0 {
		return 0, roomRanOut(fixed, input, reserved)
	}
	room -= pinned + hint
	if room < 0 {
		if len(input.Pinned) > 0 {
			return 0, pinsDoNotFit(input.Pinned, pinned)
		}
		return 0, roomRanOut(fixed+hint, input, reserved)
	}
	return room, nil
}

// reservedOutputTokens caps the output headroom subtracted during window sizing
// at a quarter of ContextLength so a large output_tokens_per_call setting
// cannot starve conversation room on a smaller-context model.
func (builder *Builder) reservedOutputTokens(contextLength int) int {
	reserved := builder.maxOutputTokens
	if capOut := contextLength / 4; capOut > 0 && reserved > capOut {
		reserved = capOut
	}
	return reserved
}

// sectionBlock joins a heading and body with a blank line, or returns empty
// when the body is empty.
func sectionBlock(heading string, body string) string {
	if body == "" {
		return ""
	}
	return heading + "\n\n" + body
}

// optionalUserMessage returns a single-element slice holding one user message
// when body is non-empty, and nil otherwise.
func optionalUserMessage(heading string, body string) []contract.Message {
	if body == "" {
		return nil
	}
	return []contract.Message{asUserMessage(heading, body)}
}

// pinnedBody renders the pinned evidence or returns empty when there are none.
func pinnedBody(pins []Pin, boundary string) string {
	if len(pins) == 0 {
		return ""
	}
	return pinnedText(pins, boundary)
}

// memoryHintBody renders the memory hint or returns empty when there are none.
func memoryHintBody(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return memoryHintText(lines)
}

// coalesceTailMessage combines every non-empty mutable tail section into one
// user message separated by blank lines so the tail introduces at most one user
// turn boundary after the conversation.
func coalesceTailMessage(sections ...string) []contract.Message {
	present := make([]string, 0, len(sections))
	for _, section := range sections {
		if section != "" {
			present = append(present, section)
		}
	}
	if len(present) == 0 {
		return nil
	}
	return []contract.Message{{Role: contract.RoleUser, Text: strings.Join(present, "\n\n")}}
}

// perTaskFront is what changes from one task to the next and holds still within
// one: the job summary, the recent work, and the record's goal and rules. They
// used to ride in the system prompt, ahead of the tools, and every task start
// then re-read the whole tool list; below the tools they cost only themselves.
func perTaskFront(input BuildInput, parts recordParts) []contract.Message {
	front := []contract.Message{}
	if input.JobSummary != "" {
		front = append(front, asUserMessage(jobHeading, input.JobSummary))
	}
	if input.StandingOrder != "" {
		front = append(front, standingOrderMessage(input.StandingOrder))
	}
	if len(input.RecentWork) > 0 {
		front = append(front, asUserMessage(recentWorkHeading, recentWorkText(input.RecentWork)))
	}
	stable := parts.Stable
	if stable == "" && input.TaskAsk != "" {
		stable = splitRecord(contract.Record{
			Header: contract.Header{Kind: contract.RecordTask},
			Goal:   contract.Goal{Ask: input.TaskAsk},
		}).Stable
	}
	if stable != "" {
		front = append(front, asUserMessage(recordFirstHalfHeading, stable))
	}
	return front
}

// labelsOn is the label of every result whose full text is in the window.
func labelsOn(messages []contract.Message) map[string]bool {
	labels := map[string]bool{}
	for _, message := range messages {
		for _, result := range message.ToolResults {
			if result.Label != "" {
				labels[result.Label] = true
			}
		}
	}
	return labels
}

// resultsThatLeftTheTable keeps only the lines of the record's list of results
// whose full text is not in the window, because a result on the table carries
// its own label and needs no line. The live game build re-read a hundred and
// twenty of these lines on every call, three thousand tokens, while a hundred
// of the results they named sat in full a few messages up. A list with nothing
// left in it is nothing at all, label line and all, so the model is not sent a
// heading over a blank.
func resultsThatLeftTheTable(listed string, onTheTable map[string]bool) string {
	if listed == "" {
		return ""
	}
	lines := strings.Split(listed, "\n")
	kept := make([]string, 0, len(lines))
	items := 0
	for _, line := range lines {
		if strings.HasPrefix(line, resultItemMark) {
			trimmed := strings.TrimPrefix(line, resultItemMark)
			trimmed = strings.TrimPrefix(trimmed, "[pinned] ")
			label, _, _ := strings.Cut(trimmed, " ")
			if onTheTable[label] {
				continue
			}
			items++
		}
		kept = append(kept, line)
	}
	if items == 0 {
		return ""
	}
	return strings.Join(kept, "\n")
}

// evictionHeadroomPercent is the share of conversation room kept after an
// overflow eviction, leaving a buffer so the next turns append to a stable
// prefix instead of shifting the window and busting the KV cache every turn.
const evictionHeadroomPercent = 55

// fitConversation applies the builder's chunk-eviction watermark for the active
// task so turns after an eviction keep a stable prefix until the buffer fills
// again. When messages overflow room, it evicts down to evictionHeadroomPercent
// of room and records the new watermark.
func (builder *Builder) fitConversation(taskID string, messages []contract.Message, room int) []contract.Message {
	if len(messages) == 0 {
		return nil
	}
	// Auxiliary tools-off calls (visual critic, review, architecture section,
	// rethink) pass an empty taskID and must never overwrite the active task's
	// eviction watermark.
	if taskID == "" {
		candidate := withoutOrphanResults(messages)
		if totalTokens(candidate) <= room {
			return candidate
		}
		return fitNewestFirst(messages, room)
	}
	firstText := messages[0].Text
	builder.evictGuard.Lock()
	start := 0
	if builder.evictTaskID == taskID && builder.evictFirstText == firstText && builder.evictFrom > 0 && builder.evictFrom < len(messages) {
		start = builder.evictFrom
	} else {
		builder.evictTaskID = taskID
		builder.evictFirstText = firstText
		builder.evictFrom = 0
	}
	builder.evictGuard.Unlock()

	candidate := withoutOrphanResults(messages[start:])
	if totalTokens(candidate) <= room {
		return candidate
	}
	target := room * evictionHeadroomPercent / 100
	kept := fitNewestFirstWhole(messages, target)
	if len(kept) == 0 {
		kept = fitNewestFirst(messages, room)
	}
	newStart := len(messages) - len(kept)
	builder.evictGuard.Lock()
	if builder.evictTaskID == taskID && builder.evictFirstText == firstText {
		builder.evictFrom = newStart
	}
	builder.evictGuard.Unlock()
	return kept
}

// fitNewestFirst keeps as many of the most recent messages as the window holds,
// in full. When the newest turn alone exceeds room, it keeps that newest turn
// with oversized text truncated cleanly rather than dropping every message and
// leaving the model blind to what it just read.
func fitNewestFirst(messages []contract.Message, room int) []contract.Message {
	kept := fitNewestFirstWhole(messages, room)
	if len(kept) == 0 && len(messages) > 0 && room > 0 {
		return fitNewestTurnTruncated(messages, room)
	}
	return kept
}

// fitNewestFirstWhole keeps as many trailing whole messages as fit inside room,
// dropping any orphaned tool result whose call left the window.
func fitNewestFirstWhole(messages []contract.Message, room int) []contract.Message {
	kept := 0
	for at := len(messages) - 1; at >= 0; at-- {
		cost := estimateMessage(messages[at])
		if cost > room {
			break
		}
		room -= cost
		kept++
	}
	return withoutOrphanResults(messages[len(messages)-kept:])
}

// withoutOrphanResults drops any message answering a tool call that has left the
// window, because a result with no call behind it is refused on the wire.
func withoutOrphanResults(messages []contract.Message) []contract.Message {
	called := map[string]bool{}
	kept := make([]contract.Message, 0, len(messages))
	for _, message := range messages {
		if answersALostCall(message, called) {
			continue
		}
		for _, call := range message.ToolCalls {
			called[call.ID] = true
		}
		kept = append(kept, message)
	}
	return kept
}

// answersALostCall says whether a message carries a result for a call that is no
// longer in the window. A result with no CallID is a picture carrier rather
// than an answer to a tool call, so it is never treated as an orphan.
func answersALostCall(message contract.Message, called map[string]bool) bool {
	for _, result := range message.ToolResults {
		if result.CallID == "" {
			continue
		}
		if !called[result.CallID] {
			return true
		}
	}
	return false
}

// wrapToolResults marks every tool result as data, on a copy, because the caller
// keeps the conversation between turns and a result marked twice would carry two
// boundaries.
func wrapToolResults(messages []contract.Message, boundary string) []contract.Message {
	marked := make([]contract.Message, 0, len(messages))
	for _, message := range messages {
		if len(message.ToolResults) == 0 {
			marked = append(marked, message)
			continue
		}
		copied := message
		copied.ToolResults = make([]contract.ToolResult, 0, len(message.ToolResults))
		for _, result := range message.ToolResults {
			result.Text = WrapAsData(boundary, result.Text)
			// A result the record labelled carries that label on its first
			// line, in the harness's own words above the marker, so that the
			// model can name it in a pin or a done line without a line for it
			// in the record's list.
			if result.Label != "" {
				result.Text = result.Label + ":\n" + result.Text
			}
			copied.ToolResults = append(copied.ToolResults, result)
		}
		marked = append(marked, copied)
	}
	return marked
}

// totalTokens is what a run of messages costs.
func totalTokens(messages []contract.Message) int {
	counted := 0
	for _, message := range messages {
		counted += estimateMessage(message)
	}
	return counted
}

// roomRanOut says how far past the model's window the parts that can never be
// dropped already are.
func roomRanOut(needed int, input BuildInput, outputCap int) error {
	return fmt.Errorf("%w: they are about %d tokens and the model holds %d, of which %d are kept for the reply",
		ErrNoRoomForTheRecord, needed, input.ContextLength, outputCap)
}

// pinsDoNotFit names the pin to let go of, which is the largest one, because
// dropping it frees the most room.
func pinsDoNotFit(pins []Pin, cost int) error {
	largest := pins[0]
	for _, pin := range pins {
		if len(pin.Text) > len(largest.Text) {
			largest = pin
		}
	}
	return fmt.Errorf("%w: the pins are about %d tokens, and the largest is %s at about %d",
		ErrPinnedEvidenceTooLarge, cost, largest.ID, EstimateTokens(largest.Text))
}
