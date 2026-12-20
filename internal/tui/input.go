package tui

import "strings"

// The bounds on what a person can type. A message longer than the cap is a
// mistake or a runaway paste, and either way the screen refuses the rest rather
// than growing without end.
const (
	// maxInputRunes is the most one message may hold.
	maxInputRunes = 8000
	// maxInputRows is the tallest the input box grows before it scrolls inside.
	maxInputRows = 5
	// maxHistoryEntries is how many past messages Up walks back through.
	maxHistoryEntries = 100
	// composerPlaceholder invites typing when the composer box is empty.
	composerPlaceholder = "Type a message, drag an image here, or press / for commands..."
	// composerTitle labels the top rail of the elevated composer box.
	composerTitle = "Message Nerd Genie"
	// composerRightHint sits on the right end of the composer's top rail.
	composerRightHint = "drag images here · /help"
	// composerRailGlyph draws the side walls of the elevated composer box.
	composerRailGlyph = '│'
	// composerCursorGlyph draws a bright crisp block-bar cursor at the end of
	// input without colliding with the welcome wordmark's full block glyph or
	// emitting ANSI codes on NO_COLOR terminals.
	composerCursorGlyph = '▍'
	// minFramedComposerHeight is the shortest terminal that draws the full
	// 5-row rounded composer box with top and bottom breathing room.
	minFramedComposerHeight = 22
)

// editor is the input box's own state: the letters typed so far, where the
// cursor is among them, and whether what is typed is hidden.
type editor struct {
	// letters is what has been typed, as characters rather than bytes.
	letters []rune
	// cursor is where the next character goes, from zero to the length.
	cursor int
	// secret is true while the program is asking for a password, and then
	// nothing typed is ever drawn, kept, or logged.
	secret bool
}

// text is what has been typed, as a string.
func (typed editor) text() string {
	return string(typed.letters)
}

// setText replaces everything typed and puts the cursor at the end.
func (typed *editor) setText(text string) {
	typed.letters = []rune(text)
	if len(typed.letters) > maxInputRunes {
		typed.letters = typed.letters[:maxInputRunes]
	}
	typed.cursor = len(typed.letters)
}

// clear empties the box and puts the cursor back at the start.
func (typed *editor) clear() {
	typed.letters = nil
	typed.cursor = 0
}

// insert puts text in at the cursor, and refuses whatever would take the message
// past the cap.
func (typed *editor) insert(text string) {
	added := []rune(text)
	room := maxInputRunes - len(typed.letters)
	if room <= 0 {
		return
	}
	if len(added) > room {
		added = added[:room]
	}
	rest := append([]rune{}, typed.letters[typed.cursor:]...)
	typed.letters = append(append(typed.letters[:typed.cursor:typed.cursor], added...), rest...)
	typed.cursor += len(added)
}

// backspace removes the character before the cursor.
func (typed *editor) backspace() {
	if typed.cursor == 0 {
		return
	}
	typed.letters = append(typed.letters[:typed.cursor-1], typed.letters[typed.cursor:]...)
	typed.cursor--
}

// deleteForward removes the character sitting under the cursor.
func (typed *editor) deleteForward() {
	if typed.cursor >= len(typed.letters) {
		return
	}
	typed.letters = append(typed.letters[:typed.cursor], typed.letters[typed.cursor+1:]...)
}

// deleteWordBack removes the word (and trailing spaces) before the cursor.
func (typed *editor) deleteWordBack() {
	if typed.cursor == 0 {
		return
	}
	end := typed.cursor
	start := end
	for start > 0 && (typed.letters[start-1] == ' ' || typed.letters[start-1] == '\t') {
		start--
	}
	for start > 0 && typed.letters[start-1] != ' ' && typed.letters[start-1] != '\t' && typed.letters[start-1] != '\n' {
		start--
	}
	if start == end && start > 0 {
		start--
	}
	typed.letters = append(typed.letters[:start], typed.letters[end:]...)
	typed.cursor = start
}

// moveBy walks the cursor left or right, and never off either end.
func (typed *editor) moveBy(places int) {
	typed.cursor += places
	if typed.cursor < 0 {
		typed.cursor = 0
	}
	if typed.cursor > len(typed.letters) {
		typed.cursor = len(typed.letters)
	}
}

// shownLetters is what the input box draws: the letters themselves, or one
// bullet for each of them while the program is asking for a secret. It is always
// a fresh slice, so that nothing the box draws can reach back into what was
// typed.
func (typed editor) shownLetters() []rune {
	shown := make([]rune, len(typed.letters))
	for at := range shown {
		shown[at] = typed.letters[at]
		if typed.secret {
			shown[at] = maskGlyph
		}
	}
	return shown
}

// usesFramedComposer says whether this terminal is tall enough for the full
// 5-row rounded elevated composer box with interior breathing room.
func (screen *Screen) usesFramedComposer() bool {
	return screen.height >= minFramedComposerHeight
}

// inputRows draws the composer section at the bottom of the frame: on normal
// terminals, a full rounded box (top header rail, top breathing row or image
// chip bar, roomy typing rows, bottom breathing row, bottom rounded border)
// followed by the footer key hints. On tiny terminals it stays compact.
func (screen *Screen) inputRows() []string {
	drawn := []string{}
	for _, line := range wrapText(screen.inputTitle(), screen.width-2*marginColumns) {
		if line == "" {
			continue
		}
		above := row{}
		above.blanks(marginColumns)
		above.add(styleDim, line)
		drawn = append(drawn, above.render(screen.colors))
	}
	if !screen.usesFramedComposer() {
		if len(screen.attachments) > 0 {
			drawn = append(drawn, screen.attachmentChipRow())
		}
		drawn = append(drawn, screen.editorRows()...)
		return append(drawn, screen.hintsRow())
	}
	drawn = append(drawn, screen.composerTopBorderRow())
	if len(screen.attachments) > 0 {
		drawn = append(drawn, screen.attachmentChipRow())
	} else {
		drawn = append(drawn, screen.composerPadRow())
	}
	drawn = append(drawn, screen.editorRows()...)
	drawn = append(drawn, screen.composerPadRow())
	drawn = append(drawn, screen.composerBottomBorderRow())
	return append(drawn, screen.hintsRow())
}

// composerBoxWidth is the outer width of the full-width rounded composer box.
func (screen *Screen) composerBoxWidth() int {
	return max(screen.width-2*marginColumns, 10)
}

// composerBorderStyle draws the glowing accent box frame while typing is
// active, red while recording voice, amber while transcribing, or dim when a
// card holds keyboard focus.
func (screen *Screen) composerBorderStyle() style {
	switch {
	case screen.voiceMode == voiceRecording:
		return styleBad
	case screen.voiceMode == voiceTranscribing:
		return styleWarn
	case screen.focusedCard() != nil:
		return styleDim
	default:
		return styleAccent
	}
}

// composerBarStyle returns the bright accent wall on the card fill while typing
// is active, or a quieter wall while a card owns keyboard focus.
func (screen *Screen) composerBarStyle() style {
	if screen.focusedCard() != nil {
		return styleCardDim
	}
	return stylePersonBar
}

// composerTopBorderRow draws the rounded top border with embedded title,
// optional live voice status, drag/help hint, and clickable voice button.
func (screen *Screen) composerTopBorderRow() string {
	boxWidth := screen.composerBoxWidth()
	border := screen.composerBorderStyle()
	title, titleStyle := screen.composerHeaderTitle()
	line := row{}
	line.blanks(marginColumns)
	line.add(border, "╭─ ")
	line.add(titleStyle, cutTo(title, max(boxWidth-6, 1)))
	line.add(border, " ")
	screen.appendComposerRightChrome(&line, boxWidth, border)
	return line.render(screen.colors)
}

// composerHeaderTitle chooses the left-side title and style for the composer's
// top rail based on whether voice capture, secret entry, or normal chat is active.
func (screen *Screen) composerHeaderTitle() (string, style) {
	switch {
	case screen.voiceMode == voiceRecording:
		return "● RECORDING " + screen.voiceDurationLabel(), styleBad
	case screen.voiceMode == voiceTranscribing:
		return "◐ Transcribing voice...", styleWarn
	case screen.input.secret:
		return "Secret Input", styleBold
	case screen.askingWhyNot:
		return "Rejection Reason", styleBold
	case screen.focusedCard() != nil:
		return composerTitle, styleDim
	default:
		return composerTitle, styleBold
	}
}

// appendComposerRightChrome fills the right side of the composer's top rail
// with the optional hint text and clickable voice button chip.
func (screen *Screen) appendComposerRightChrome(line *row, boxWidth int, border style) {
	button := screen.voiceButtonText()
	buttonStyle := styleChip
	if screen.voiceMode == voiceRecording {
		buttonStyle = styleBad
	} else if screen.voiceMode == voiceTranscribing {
		buttonStyle = styleWarn
	}
	hint := composerRightHint
	if screen.voiceMode == voiceRecording {
		hint = "Enter to stop · Esc cancel"
	}

	remaining := marginColumns + boxWidth - line.width
	buttonWidth := displayWidth(button)
	if button != "" && remaining >= buttonWidth+4 {
		hintBlock := " " + hint + "  "
		if remaining >= displayWidth(hintBlock)+buttonWidth+4 {
			fill := remaining - displayWidth(hintBlock) - buttonWidth - 2
			line.add(border, strings.Repeat(string(ruleGlyph), fill))
			line.add(styleDim, hintBlock)
			line.add(buttonStyle, button)
			line.add(border, "─╮")
			return
		}
		fill := remaining - buttonWidth - 2
		line.add(border, strings.Repeat(string(ruleGlyph), max(fill, 0)))
		line.add(buttonStyle, button)
		line.add(border, "─╮")
		return
	}
	rightLabel := " " + hint + " ─╮"
	if remaining >= displayWidth(rightLabel)+2 {
		fill := remaining - displayWidth(rightLabel)
		line.add(border, strings.Repeat(string(ruleGlyph), fill))
		line.add(styleDim, " "+hint+" ")
		line.add(border, "─╮")
	} else if remaining >= 1 {
		if remaining > 1 {
			line.add(border, strings.Repeat(string(ruleGlyph), remaining-1))
		}
		line.add(border, "╮")
	}
}

// composerBottomBorderRow draws the rounded bottom border of the composer box.
func (screen *Screen) composerBottomBorderRow() string {
	boxWidth := screen.composerBoxWidth()
	border := screen.composerBorderStyle()
	line := row{}
	line.blanks(marginColumns)
	line.add(border, "╰"+strings.Repeat(string(ruleGlyph), max(boxWidth-2, 0))+"╯")
	return line.render(screen.colors)
}

// composerPadRow draws one shaded breathing row inside the rounded composer box.
func (screen *Screen) composerPadRow() string {
	boxWidth := screen.composerBoxWidth()
	line := row{}
	line.blanks(marginColumns)
	line.add(screen.composerBarStyle(), string(composerRailGlyph))
	line.padWith(styleCard, max(boxWidth-2, 0))
	line.add(screen.composerBarStyle(), string(composerRailGlyph))
	return line.render(screen.colors)
}

// inputTitle is the dim line above the box: what secret the program is asking
// for, or the question that comes with rejecting a preview.
func (screen *Screen) inputTitle() string {
	switch {
	case screen.input.secret:
		return screen.secretPrompt
	case screen.askingWhyNot:
		return "Why not? Type a reason and press Enter."
	default:
		return ""
	}
}

// promptText is the glyph at the left of the box: the accent chevron normally,
// and a padlock while a secret is being typed, or a star where the terminal
// cannot draw one.
func (screen *Screen) promptText() string {
	if !screen.input.secret {
		return string(promptGlyph)
	}
	if screen.canDrawEmoji {
		return string(lockGlyph)
	}
	return "*"
}

// inputSlice is one visual row of the composer together with its rune start
// index in the underlying slice, so multi-line text tracks cursor placement.
type inputSlice struct {
	runes []rune
	start int
}

// editorRows draws the composer text rows inside the shaded card, respecting
// explicit newlines and wrapping at the card's right wall up to maxInputRows.
func (screen *Screen) editorRows() []string {
	promptWidth := displayWidth(screen.promptText())
	// Card interior: left wall (1) + pad (2) + prompt + pad (2) + right pad (2) + right wall (1).
	textWidth := screen.composerBoxWidth() - promptWidth - 8
	if textWidth < 1 {
		textWidth = 1
	}

	letters := screen.input.shownLetters()
	empty := len(letters) == 0
	cursorAt := screen.input.cursor
	if cursorAt >= len(letters) {
		letters = append(letters, composerCursorGlyph)
		cursorAt = -1
	}
	slices := splitInputSlices(letters, textWidth)
	first := max(len(slices)-maxInputRows, 0)

	drawn := []string{}
	for number, part := range slices {
		if number >= first {
			showHint := empty && number == first && !screen.input.secret && !screen.askingWhyNot && screen.focusedCard() == nil
			drawn = append(drawn, screen.editorRow(number == first, part.runes, cursorAt-part.start, promptWidth, showHint))
		}
	}
	return drawn
}

// editorRow draws one roomy shaded composer row with glowing left and right
// walls, bold prompt, crisp white text, bright cursor, and optional placeholder.
func (screen *Screen) editorRow(withPrompt bool, piece []rune, cursorAt int, promptWidth int, showHint bool) string {
	boxWidth := screen.composerBoxWidth()
	line := row{}
	line.blanks(marginColumns)
	line.add(screen.composerBarStyle(), string(composerRailGlyph))
	line.padWith(styleCard, 2)
	if withPrompt {
		line.add(screen.composerBarStyle(), screen.promptText())
		line.padWith(styleCard, 2)
	} else {
		line.padWith(styleCard, promptWidth+2)
	}
	textStyle := screen.inputStyle()
	if cursorAt >= 0 && cursorAt < len(piece) {
		line.add(textStyle, string(piece[:cursorAt]))
		line.add(styleReverse, string(piece[cursorAt]))
		line.add(textStyle, string(piece[cursorAt+1:]))
	} else {
		line.add(textStyle, string(piece))
	}
	rightWallAt := marginColumns + boxWidth - 1
	if showHint {
		room := rightWallAt - 2 - line.width
		if room > 3 {
			line.padWith(styleCard, 1)
			line.add(styleCardDim, cutTo(composerPlaceholder, room-1))
		}
	}
	if remaining := rightWallAt - line.width; remaining > 0 {
		line.padWith(styleCard, remaining)
	}
	line.add(screen.composerBarStyle(), string(composerRailGlyph))
	return line.render(screen.colors)
}

// inputStyle draws typed text crisp white on the composer card, or dim while a
// card holds keyboard focus.
func (screen *Screen) inputStyle() style {
	if screen.focusedCard() != nil {
		return styleCardDim
	}
	return styleCard
}

// splitInputSlices breaks typed runes into visual rows, honouring explicit
// newlines first and then hard-wrapping each line to width.
func splitInputSlices(letters []rune, width int) []inputSlice {
	slices := []inputSlice{}
	index := 0
	for index <= len(letters) {
		lineEnd := index
		for lineEnd < len(letters) && letters[lineEnd] != '\n' {
			lineEnd++
		}
		segment := letters[index:lineEnd]
		if len(segment) == 0 {
			slices = append(slices, inputSlice{runes: nil, start: index})
		} else {
			offset := 0
			for offset < len(segment) {
				step := hardFit(segment[offset:], width)
				slices = append(slices, inputSlice{runes: segment[offset : offset+step], start: index + offset})
				offset += step
			}
		}
		if lineEnd == len(letters) {
			break
		}
		index = lineEnd + 1
	}
	if len(slices) == 0 {
		return []inputSlice{{}}
	}
	return slices
}

// canDrawEmoji says whether the terminal's language settings promise that it can
// draw an emoji, which is what decides between the padlock and the star.
func canDrawEmoji(environment func(string) string) bool {
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		setting := strings.ToLower(environment(name))
		if setting == "" {
			continue
		}
		return strings.Contains(setting, "utf-8") || strings.Contains(setting, "utf8")
	}
	return false
}
