package tui

import "github.com/JaredTate/nerdgenie/internal/contract"

// thinkStyle returns the colour style for one thinking level, so the header,
// welcome screen, status strip, and side panel paint each level the same way.
func thinkStyle(level contract.Think) style {
	switch level {
	case contract.ThinkOff:
		return styleThinkOff
	case contract.ThinkLow:
		return styleThinkLow
	case contract.ThinkMedium:
		return styleThinkMedium
	case contract.ThinkHigh:
		return styleThinkHigh
	case contract.ThinkXHigh:
		return styleThinkXHigh
	case contract.ThinkMax:
		return styleThinkMax
	default:
		return styleDim
	}
}

// thinkMark is the glyph and level name, such as "○ off" or "● high", drawn in
// the level's own colour, or empty when no level is set. Using a hollow dot for
// off and a filled dot for active levels keeps the indicator readable even on
// terminals with no colour.
func (screen *Screen) thinkMark() span {
	if screen.thinkLevel == contract.ThinkDefault {
		return span{}
	}
	glyph := filledDotGlyph
	if screen.thinkLevel == contract.ThinkOff {
		glyph = hollowDotGlyph
	}
	return span{
		style: thinkStyle(screen.thinkLevel),
		text:  string(glyph) + " " + string(screen.thinkLevel),
	}
}

// thinkParts are the dim "think " label and the coloured indicator beside it,
// such as "think ● high", or nil when no thinking level is set.
func (screen *Screen) thinkParts() []span {
	mark := screen.thinkMark()
	if mark.text == "" {
		return nil
	}
	return []span{
		{style: styleDim, text: "think "},
		mark,
	}
}
