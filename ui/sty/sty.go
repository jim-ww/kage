// Package sty styles text as escape-coded strings, for the parts of the UI
// still laid out as text: colours and attributes, padding, a width to wrap
// and pad to, a height, borders and alignment, and joining and placing
// blocks of such text.
//
// It renders as lipgloss (MIT, Copyright (c) 2021-2025 Charmbracelet, Inc)
// did, for the features kage used.
package sty

import (
	"image/color"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// NoColor is no colour: the terminal's default.
type NoColor struct{}

// RGBA implements color.Color, fully transparent.
func (NoColor) RGBA() (r, g, b, a uint32) { return 0, 0, 0, 0 }

var noColor = NoColor{}

// Color is a colour from a string: "#rgb" or "#rrggbb", or an ANSI number
// (0-15 the basic colours, up to 255 the palette's).
func Color(s string) color.Color {
	if strings.HasPrefix(s, "#") {
		c, ok := parseHex(s)
		if !ok {
			return noColor
		}
		return c
	}
	i, err := strconv.Atoi(s)
	if err != nil {
		return noColor
	}
	if i < 0 {
		i = -i
	}
	switch {
	case i < 16:
		return ansi.BasicColor(i)
	case i < 256:
		return ansi.IndexedColor(i)
	}
	return color.RGBA{uint8(i >> 16 & 0xff), uint8(i >> 8 & 0xff), uint8(i & 0xff), 0xff}
}

func parseHex(s string) (c color.RGBA, ok bool) {
	c.A = 0xff
	ok = true
	hex := func(b byte) byte {
		switch {
		case b >= '0' && b <= '9':
			return b - '0'
		case b >= 'a' && b <= 'f':
			return b - 'a' + 10
		case b >= 'A' && b <= 'F':
			return b - 'A' + 10
		}
		ok = false
		return 0
	}
	switch len(s) {
	case 7:
		c.R, c.G, c.B = hex(s[1])<<4+hex(s[2]), hex(s[3])<<4+hex(s[4]), hex(s[5])<<4+hex(s[6])
	case 4:
		c.R, c.G, c.B = hex(s[1])*17, hex(s[2])*17, hex(s[3])*17
	default:
		ok = false
	}
	return c, ok
}

// Position is where in the space given text goes: 0 the top or left, 1
// the bottom or right.
type Position float64

func (p Position) value() float64 { return min(1, max(0, float64(p))) }

const (
	Top    Position = 0.0
	Bottom Position = 1.0
	Center Position = 0.5
	Left   Position = 0.0
	Right  Position = 1.0
)

// Border is the characters a border is drawn with.
type Border struct {
	Top, Bottom, Left, Right                                 string
	TopLeft, TopRight, BottomLeft, BottomRight               string
	MiddleLeft, MiddleRight, Middle, MiddleTop, MiddleBottom string
}

// NormalBorder is square corners and thin lines.
func NormalBorder() Border {
	return Border{Top: "─", Bottom: "─", Left: "│", Right: "│", TopLeft: "┌", TopRight: "┐", BottomLeft: "└", BottomRight: "┘",
		MiddleLeft: "├", MiddleRight: "┤", Middle: "┼", MiddleTop: "┬", MiddleBottom: "┴"}
}

// RoundedBorder is rounded corners and thin lines.
func RoundedBorder() Border {
	b := NormalBorder()
	b.TopLeft, b.TopRight, b.BottomLeft, b.BottomRight = "╭", "╮", "╰", "╯"
	return b
}

type prop uint64

const (
	pBold prop = 1 << iota
	pItalic
	pUnderline
	pStrike
	pReverse
	pBlink
	pFaint
	pFg
	pBg
	pULColor
	pWidth
	pHeight
	pAlignH
	pAlignV
	pPadTop
	pPadRight
	pPadBottom
	pPadLeft
	pBorderStyle
	pBorderTop
	pBorderRight
	pBorderBottom
	pBorderLeft
	pBorderTopFg
	pBorderRightFg
	pBorderBottomFg
	pBorderLeftFg
	pInline
	pMaxWidth
	pMaxHeight
	pMarginBg
)

// Style is how text is rendered. The zero value renders text as it is.
type Style struct {
	props prop
	value string

	bold, italic, strike, reverse, blink, faint bool
	ul                                          ansi.UnderlineStyle
	fg, bg, ulColor, marginBg                   color.Color
	width, height, maxWidth, maxHeight          int
	alignH, alignV                              Position
	padTop, padRight, padBottom, padLeft        int
	border                                      Border
	borderTop, borderRight, borderBottom        bool
	borderLeft, inline                          bool
	borderTopFg, borderRightFg                  color.Color
	borderBottomFg, borderLeftFg                color.Color
}

// NewStyle is a style that renders text as it is.
func NewStyle() Style { return Style{} }

func (s Style) isSet(p prop) bool { return s.props&p != 0 }

func (s *Style) set(p prop) { s.props |= p }

func (s Style) Bold(v bool) Style          { s.bold = v; s.set(pBold); return s }
func (s Style) Italic(v bool) Style        { s.italic = v; s.set(pItalic); return s }
func (s Style) Strikethrough(v bool) Style { s.strike = v; s.set(pStrike); return s }
func (s Style) Reverse(v bool) Style       { s.reverse = v; s.set(pReverse); return s }
func (s Style) Blink(v bool) Style         { s.blink = v; s.set(pBlink); return s }
func (s Style) Faint(v bool) Style         { s.faint = v; s.set(pFaint); return s }
func (s Style) Inline(v bool) Style        { s.inline = v; s.set(pInline); return s }

// Underline sets a single underline, or none.
func (s Style) Underline(v bool) Style {
	if v {
		return s.UnderlineStyle(ansi.UnderlineSingle)
	}
	return s.UnderlineStyle(ansi.UnderlineNone)
}

// UnderlineStyle sets the underline's style.
func (s Style) UnderlineStyle(u ansi.UnderlineStyle) Style { s.ul = u; s.set(pUnderline); return s }

func (s Style) Foreground(c color.Color) Style     { s.fg = c; s.set(pFg); return s }
func (s Style) Background(c color.Color) Style     { s.bg = c; s.set(pBg); return s }
func (s Style) UnderlineColor(c color.Color) Style { s.ulColor = c; s.set(pULColor); return s }

// UnsetBackground drops the background.
func (s Style) UnsetBackground() Style { s.bg = nil; s.props &^= pBg; return s }

// Width sets the width text is wrapped and padded to.
func (s Style) Width(w int) Style { s.width = w; s.set(pWidth); return s }

// Height sets the lines text is padded to.
func (s Style) Height(h int) Style { s.height = h; s.set(pHeight); return s }

// MaxWidth cuts rendered lines to w columns.
func (s Style) MaxWidth(w int) Style { s.maxWidth = w; s.set(pMaxWidth); return s }

// MaxHeight keeps the first h rendered lines.
func (s Style) MaxHeight(h int) Style { s.maxHeight = h; s.set(pMaxHeight); return s }

// Align sets the horizontal alignment, and the vertical one if given.
func (s Style) Align(p ...Position) Style {
	if len(p) > 0 {
		s.alignH = p[0]
		s.set(pAlignH)
	}
	if len(p) > 1 {
		s.alignV = p[1]
		s.set(pAlignV)
	}
	return s
}

// sides spreads one to four values over top, right, bottom and left, as
// CSS does.
func sides[T any](v ...T) (top, right, bottom, left T, ok bool) {
	switch len(v) {
	case 1:
		return v[0], v[0], v[0], v[0], true
	case 2:
		return v[0], v[1], v[0], v[1], true
	case 3:
		return v[0], v[1], v[2], v[1], true
	case 4:
		return v[0], v[1], v[2], v[3], true
	}
	return top, right, bottom, left, false
}

// Padding sets the padding, CSS-style.
func (s Style) Padding(v ...int) Style {
	top, right, bottom, left, ok := sides(v...)
	if !ok {
		return s
	}
	s.padTop, s.padRight, s.padBottom, s.padLeft = top, right, bottom, left
	s.set(pPadTop | pPadRight | pPadBottom | pPadLeft)
	return s
}

func (s Style) PaddingLeft(n int) Style  { s.padLeft = n; s.set(pPadLeft); return s }
func (s Style) PaddingRight(n int) Style { s.padRight = n; s.set(pPadRight); return s }

// Border sets the border, on the sides given CSS-style (all if none).
func (s Style) Border(b Border, on ...bool) Style {
	s.border = b
	s.set(pBorderStyle)
	top, right, bottom, left, ok := sides(on...)
	if !ok {
		top, right, bottom, left = true, true, true, true
	}
	s.borderTop, s.borderRight, s.borderBottom, s.borderLeft = top, right, bottom, left
	s.set(pBorderTop | pBorderRight | pBorderBottom | pBorderLeft)
	return s
}

// BorderForeground sets the border's colours, CSS-style.
func (s Style) BorderForeground(c ...color.Color) Style {
	top, right, bottom, left, ok := sides(c...)
	if !ok {
		return s
	}
	s.borderTopFg, s.borderRightFg, s.borderBottomFg, s.borderLeftFg = top, right, bottom, left
	s.set(pBorderTopFg | pBorderRightFg | pBorderBottomFg | pBorderLeftFg)
	return s
}

// SetString sets text Render puts before what it's given; String renders
// it alone.
func (s Style) SetString(str ...string) Style { s.value = strings.Join(str, " "); return s }

// String is the style's own text, rendered.
func (s Style) String() string { return s.Render() }

func (s Style) GetBold() bool                          { return s.bold }
func (s Style) GetItalic() bool                        { return s.italic }
func (s Style) GetStrikethrough() bool                 { return s.strike }
func (s Style) GetReverse() bool                       { return s.reverse }
func (s Style) GetBlink() bool                         { return s.blink }
func (s Style) GetFaint() bool                         { return s.faint }
func (s Style) GetUnderline() bool                     { return s.ul != ansi.UnderlineNone }
func (s Style) GetUnderlineStyle() ansi.UnderlineStyle { return s.ul }
func (s Style) GetPaddingLeft() int                    { return s.padLeft }
func (s Style) GetPaddingRight() int                   { return s.padRight }

func orNoColor(c color.Color, set bool) color.Color {
	if !set || c == nil {
		return noColor
	}
	return c
}

func (s Style) GetForeground() color.Color     { return orNoColor(s.fg, s.isSet(pFg)) }
func (s Style) GetBackground() color.Color     { return orNoColor(s.bg, s.isSet(pBg)) }
func (s Style) GetUnderlineColor() color.Color { return orNoColor(s.ulColor, s.isSet(pULColor)) }

// Inherit takes i's properties s doesn't set, but not its padding.
func (s Style) Inherit(i Style) Style {
	if i.isSet(pBg) && !s.isSet(pMarginBg) && !i.isSet(pMarginBg) {
		s.marginBg = i.bg
		s.set(pMarginBg)
	}
	take := func(p prop, copyField func()) {
		if i.isSet(p) && !s.isSet(p) {
			copyField()
			s.set(p)
		}
	}
	take(pBold, func() { s.bold = i.bold })
	take(pItalic, func() { s.italic = i.italic })
	take(pUnderline, func() { s.ul = i.ul })
	take(pStrike, func() { s.strike = i.strike })
	take(pReverse, func() { s.reverse = i.reverse })
	take(pBlink, func() { s.blink = i.blink })
	take(pFaint, func() { s.faint = i.faint })
	take(pFg, func() { s.fg = i.fg })
	take(pBg, func() { s.bg = i.bg })
	take(pULColor, func() { s.ulColor = i.ulColor })
	take(pWidth, func() { s.width = i.width })
	take(pHeight, func() { s.height = i.height })
	take(pAlignH, func() { s.alignH = i.alignH })
	take(pAlignV, func() { s.alignV = i.alignV })
	take(pBorderStyle, func() { s.border = i.border })
	take(pBorderTop, func() { s.borderTop = i.borderTop })
	take(pBorderRight, func() { s.borderRight = i.borderRight })
	take(pBorderBottom, func() { s.borderBottom = i.borderBottom })
	take(pBorderLeft, func() { s.borderLeft = i.borderLeft })
	take(pBorderTopFg, func() { s.borderTopFg = i.borderTopFg })
	take(pBorderRightFg, func() { s.borderRightFg = i.borderRightFg })
	take(pBorderBottomFg, func() { s.borderBottomFg = i.borderBottomFg })
	take(pBorderLeftFg, func() { s.borderLeftFg = i.borderLeftFg })
	take(pInline, func() { s.inline = i.inline })
	take(pMaxWidth, func() { s.maxWidth = i.maxWidth })
	take(pMaxHeight, func() { s.maxHeight = i.maxHeight })
	take(pMarginBg, func() { s.marginBg = i.marginBg })
	return s
}

func (s Style) borderSet() bool {
	return s.isSet(pBorderStyle) && s.border != (Border{})
}

func (s Style) hasBorder(side bool) bool {
	if s.borderSet() && !s.isSet(pBorderTop|pBorderRight|pBorderBottom|pBorderLeft) {
		return true
	}
	return side
}

// horizontalBorderSize is the columns the left and right border take.
func (s Style) horizontalBorderSize() int {
	if !s.borderSet() {
		return 0
	}
	n := 0
	if s.hasBorder(s.borderLeft) {
		n += maxRuneWidth(orSpace(s.border.Left))
	}
	if s.hasBorder(s.borderRight) {
		n += maxRuneWidth(orSpace(s.border.Right))
	}
	return n
}

func (s Style) verticalBorderSize() int {
	if !s.borderSet() {
		return 0
	}
	n := 0
	if s.hasBorder(s.borderTop) {
		n++
	}
	if s.hasBorder(s.borderBottom) {
		n++
	}
	return n
}

func orSpace(s string) string {
	if s == "" {
		return " "
	}
	return s
}

func colorOf(c color.Color) ansi.Color {
	if c == nil {
		return nil
	}
	return c
}

func isNoColor(c color.Color) bool {
	if c == nil {
		return true
	}
	_, ok := c.(NoColor)
	return ok
}

// Render renders strs, joined by spaces, in the style.
func (s Style) Render(strs ...string) string {
	if s.value != "" {
		strs = append([]string{s.value}, strs...)
	}
	str := strings.Join(strs, " ")
	if s.props == 0 {
		return convertTabs(str)
	}
	var te, teSpace, teWhitespace ansi.Style
	underline := s.ul != ansi.UnderlineNone
	underlineSpaces := underline
	strikeSpaces := s.strike
	useSpaceStyler := underlineSpaces || strikeSpaces
	fg, bg, ul := orNoColor(s.fg, s.isSet(pFg)), orNoColor(s.bg, s.isSet(pBg)), orNoColor(s.ulColor, s.isSet(pULColor))

	if s.bold {
		te = te.Bold()
	}
	if s.italic {
		te = te.Italic(true)
	}
	if underline {
		te = te.Underline(true)
	}
	if s.reverse {
		teWhitespace = teWhitespace.Reverse(true)
		te = te.Reverse(true)
	}
	if s.blink {
		te = te.Blink(true)
	}
	if s.faint {
		te = te.Faint()
	}
	if !isNoColor(fg) {
		te = te.ForegroundColor(colorOf(fg))
		if s.reverse {
			teWhitespace = teWhitespace.ForegroundColor(colorOf(fg))
		}
		if useSpaceStyler {
			teSpace = teSpace.ForegroundColor(colorOf(fg))
		}
	}
	if !isNoColor(bg) {
		te = te.BackgroundColor(colorOf(bg))
		teWhitespace = teWhitespace.BackgroundColor(colorOf(bg))
		if useSpaceStyler {
			teSpace = teSpace.BackgroundColor(colorOf(bg))
		}
	}
	if !isNoColor(ul) {
		te = te.UnderlineColor(colorOf(ul))
		teWhitespace = teWhitespace.UnderlineColor(colorOf(ul))
		if useSpaceStyler {
			teSpace = teSpace.UnderlineColor(colorOf(ul))
		}
	}
	if underline {
		te = te.UnderlineStyle(s.ul)
	}
	if s.strike {
		te = te.Strikethrough(true)
	}
	if underlineSpaces {
		teSpace = teSpace.Underline(true)
	}
	if strikeSpaces {
		teSpace = teSpace.Strikethrough(true)
	}

	str = convertTabs(str)
	str = strings.ReplaceAll(str, "\r\n", "\n")
	if s.inline {
		str = strings.ReplaceAll(str, "\n", " ")
	}
	width := s.width - s.horizontalBorderSize()
	height := s.height - s.verticalBorderSize()
	if !s.inline && width > 0 {
		str = Wrap(str, width-s.padLeft-s.padRight, "")
	}

	var b strings.Builder
	for i, line := range strings.Split(str, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		if !useSpaceStyler {
			b.WriteString(te.Styled(line))
			continue
		}
		var state byte
		for len(line) > 0 {
			seq, w, n, newState := ansi.DecodeSequence(line, state, nil)
			if n == 0 {
				break
			}
			switch {
			case w == 0:
				b.WriteString(seq)
			case isSpaceSequence(seq):
				b.WriteString(teSpace.Styled(seq))
			default:
				b.WriteString(te.Styled(seq))
			}
			line = line[n:]
			state = newState
		}
	}
	str = b.String()

	if !s.inline {
		if s.padLeft > 0 {
			str = pad(str, -s.padLeft, &teWhitespace)
		}
		if s.padRight > 0 {
			str = pad(str, s.padRight, &teWhitespace)
		}
		if s.padTop > 0 {
			str = strings.Repeat("\n", s.padTop) + str
		}
		if s.padBottom > 0 {
			str += strings.Repeat("\n", s.padBottom)
		}
	}
	if height > 0 {
		str = alignVertical(str, s.alignV, height)
	}
	if strings.Count(str, "\n") != 0 || width != 0 {
		str = alignHorizontal(str, s.alignH, width, &teWhitespace)
	}
	if !s.inline {
		str = s.applyBorder(str)
	}
	if s.maxWidth > 0 {
		lines := strings.Split(str, "\n")
		for i := range lines {
			lines[i] = ansi.Truncate(lines[i], s.maxWidth, "")
		}
		str = strings.Join(lines, "\n")
	}
	if s.maxHeight > 0 {
		lines := strings.Split(str, "\n")
		str = strings.Join(lines[:min(s.maxHeight, len(lines))], "\n")
	}
	return str
}

// convertTabs is str with tabs as four spaces.
func convertTabs(str string) string { return strings.ReplaceAll(str, "\t", "    ") }

func isSpaceSequence(s string) bool {
	for _, r := range s {
		if !unicode.IsSpace(r) {
			return false
		}
	}
	return s != ""
}

// pad pads every line of str with n spaces, on the right (n > 0) or left.
func pad(str string, n int, st *ansi.Style) string {
	if n == 0 {
		return str
	}
	sp := strings.Repeat(" ", max(n, -n))
	if st != nil {
		sp = st.Styled(sp)
	}
	var b strings.Builder
	for i, line := range strings.Split(str, "\n") {
		if i > 0 {
			b.WriteByte('\n')
		}
		if n > 0 {
			b.WriteString(line)
			b.WriteString(sp)
		} else {
			b.WriteString(sp)
			b.WriteString(line)
		}
	}
	return b.String()
}

// getLines is str's lines (tabs as four spaces) and the widest one's
// width.
func getLines(str string) ([]string, int) {
	str = convertTabs(strings.ReplaceAll(str, "\r\n", "\n"))
	lines := strings.Split(str, "\n")
	widest := 0
	for _, l := range lines {
		widest = max(widest, ansi.StringWidth(l))
	}
	return lines, widest
}

func alignHorizontal(str string, pos Position, width int, st *ansi.Style) string {
	lines, widest := getLines(str)
	var b strings.Builder
	for i, l := range lines {
		lw := ansi.StringWidth(l)
		short := widest - lw
		short += max(0, width-(short+lw))
		if short > 0 {
			switch pos {
			case Right:
				l = st.Styled(strings.Repeat(" ", short)) + l
			case Center:
				left := short / 2
				right := left + short%2
				l = st.Styled(strings.Repeat(" ", left)) + l + st.Styled(strings.Repeat(" ", right))
			default:
				l += st.Styled(strings.Repeat(" ", short))
			}
		}
		b.WriteString(l)
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func alignVertical(str string, pos Position, height int) string {
	h := strings.Count(str, "\n") + 1
	if height < h {
		return str
	}
	switch pos {
	case Top:
		return str + strings.Repeat("\n", height-h)
	case Center:
		top, bottom := (height-h)/2, (height-h)/2
		if h+top+bottom > height {
			top--
		} else if h+top+bottom < height {
			bottom++
		}
		return strings.Repeat("\n", top) + str + strings.Repeat("\n", bottom)
	case Bottom:
		return strings.Repeat("\n", height-h) + str
	}
	return str
}

func (s Style) applyBorder(str string) string {
	border := s.border
	top, right, bottom, left := s.hasBorder(s.borderTop), s.hasBorder(s.borderRight), s.hasBorder(s.borderBottom), s.hasBorder(s.borderLeft)
	if !s.borderSet() || (!top && !right && !bottom && !left) {
		return str
	}
	lines, width := getLines(str)
	if left {
		border.Left = orSpace(border.Left)
		width += maxRuneWidth(border.Left)
	}
	if right {
		border.Right = orSpace(border.Right)
		width += maxRuneWidth(border.Right)
	}
	if top && left && border.TopLeft == "" {
		border.TopLeft = " "
	}
	if top && right && border.TopRight == "" {
		border.TopRight = " "
	}
	if bottom && left && border.BottomLeft == "" {
		border.BottomLeft = " "
	}
	if bottom && right && border.BottomRight == "" {
		border.BottomRight = " "
	}
	if top {
		if !left {
			border.TopLeft = ""
		}
		if !right {
			border.TopRight = ""
		}
	}
	if bottom {
		if !left {
			border.BottomLeft = ""
		}
		if !right {
			border.BottomRight = ""
		}
	}
	border.TopLeft, border.TopRight = firstRune(border.TopLeft), firstRune(border.TopRight)
	border.BottomLeft, border.BottomRight = firstRune(border.BottomLeft), firstRune(border.BottomRight)
	topFg := orNoColor(s.borderTopFg, s.isSet(pBorderTopFg))
	rightFg := orNoColor(s.borderRightFg, s.isSet(pBorderRightFg))
	bottomFg := orNoColor(s.borderBottomFg, s.isSet(pBorderBottomFg))
	leftFg := orNoColor(s.borderLeftFg, s.isSet(pBorderLeftFg))

	var out strings.Builder
	if top {
		out.WriteString(styleBorder(horizontalEdge(border.TopLeft, border.Top, border.TopRight, width), topFg))
		out.WriteByte('\n')
	}
	leftRunes, rightRunes := []rune(border.Left), []rune(border.Right)
	li, ri := 0, 0
	for i, l := range lines {
		if left {
			out.WriteString(styleBorder(string(leftRunes[li]), leftFg))
			li = (li + 1) % len(leftRunes)
		}
		out.WriteString(l)
		if right {
			out.WriteString(styleBorder(string(rightRunes[ri]), rightFg))
			ri = (ri + 1) % len(rightRunes)
		}
		if i < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	if bottom {
		out.WriteByte('\n')
		out.WriteString(styleBorder(horizontalEdge(border.BottomLeft, border.Bottom, border.BottomRight, width), bottomFg))
	}
	return out.String()
}

func horizontalEdge(left, middle, right string, width int) string {
	middle = orSpace(middle)
	lw, rw := ansi.StringWidth(left), ansi.StringWidth(right)
	runes := []rune(middle)
	var out strings.Builder
	out.WriteString(left)
	for i, j := 0, 0; i < width-lw-rw; j = (j + 1) % len(runes) {
		r := runes[j]
		out.WriteRune(r)
		i += max(1, ansi.StringWidth(string(r)))
	}
	out.WriteString(right)
	return out.String()
}

func styleBorder(border string, fg color.Color) string {
	if isNoColor(fg) {
		return border
	}
	var st ansi.Style
	return st.ForegroundColor(colorOf(fg)).Styled(border)
}

func maxRuneWidth(str string) int {
	w := 0
	for _, r := range str {
		w = max(w, ansi.StringWidth(string(r)))
	}
	return w
}

func firstRune(str string) string {
	if str == "" {
		return str
	}
	_, size := utf8.DecodeRuneInString(str)
	return str[:size]
}

// Width is the widest line's width in columns (a tab counted as none).
func Width(str string) int {
	w := 0
	for _, l := range strings.Split(str, "\n") {
		w = max(w, ansi.StringWidth(l))
	}
	return w
}

// Height is str's lines.
func Height(str string) int { return strings.Count(str, "\n") + 1 }

// StyleRunes renders the runes of str at indices in matched, the rest in
// unmatched.
func StyleRunes(str string, indices []int, matched, unmatched Style) string {
	m := make(map[int]struct{}, len(indices))
	for _, i := range indices {
		m[i] = struct{}{}
	}
	var out, group strings.Builder
	runes := []rune(str)
	for i, r := range runes {
		group.WriteRune(r)
		_, matches := m[i]
		_, next := m[i+1]
		if matches != next || i == len(runes)-1 {
			st := unmatched
			if matches {
				st = matched
			}
			out.WriteString(st.Render(group.String()))
			group.Reset()
		}
	}
	return out.String()
}

// JoinHorizontal sets blocks side by side, the shorter ones aligned at
// pos and padded.
func JoinHorizontal(pos Position, strs ...string) string {
	switch len(strs) {
	case 0:
		return ""
	case 1:
		return strs[0]
	}
	blocks := make([][]string, len(strs))
	widths := make([]int, len(strs))
	maxHeight := 0
	for i, str := range strs {
		blocks[i], widths[i] = getLines(str)
		maxHeight = max(maxHeight, len(blocks[i]))
	}
	for i := range blocks {
		n := maxHeight - len(blocks[i])
		if n <= 0 {
			continue
		}
		extra := make([]string, n)
		switch pos {
		case Top:
			blocks[i] = append(blocks[i], extra...)
		case Bottom:
			blocks[i] = append(extra, blocks[i]...)
		default:
			split := int(roundHalfAway(float64(n) * pos.value()))
			top := n - split
			bottom := n - top
			blocks[i] = append(extra[top:], blocks[i]...)
			blocks[i] = append(blocks[i], extra[bottom:]...)
		}
	}
	var b strings.Builder
	for i := range blocks[0] {
		for j, block := range blocks {
			b.WriteString(block[i])
			b.WriteString(strings.Repeat(" ", widths[j]-ansi.StringWidth(block[i])))
		}
		if i < len(blocks[0])-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// JoinVertical stacks blocks, the narrower lines aligned at pos and
// padded.
func JoinVertical(pos Position, strs ...string) string {
	switch len(strs) {
	case 0:
		return ""
	case 1:
		return strs[0]
	}
	blocks := make([][]string, len(strs))
	maxWidth := 0
	for i := range strs {
		var w int
		blocks[i], w = getLines(strs[i])
		maxWidth = max(maxWidth, w)
	}
	var b strings.Builder
	for i, block := range blocks {
		for j, line := range block {
			w := maxWidth - ansi.StringWidth(line)
			switch pos {
			case Left:
				b.WriteString(line)
				b.WriteString(strings.Repeat(" ", w))
			case Right:
				b.WriteString(strings.Repeat(" ", w))
				b.WriteString(line)
			default:
				if w < 1 {
					b.WriteString(line)
					break
				}
				split := int(roundHalfAway(float64(w) * pos.value()))
				right := w - split
				left := w - right
				b.WriteString(strings.Repeat(" ", left))
				b.WriteString(line)
				b.WriteString(strings.Repeat(" ", right))
			}
			if i != len(blocks)-1 || j != len(block)-1 {
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

// roundHalfAway is math.Round.
func roundHalfAway(f float64) float64 {
	if f < 0 {
		return -roundHalfAway(-f)
	}
	return float64(int64(f + 0.5))
}

// Place places str in width by height at the positions given, padding
// with spaces.
func Place(width, height int, hPos, vPos Position, str string) string {
	return PlaceVertical(height, vPos, PlaceHorizontal(width, hPos, str))
}

// PlaceHorizontal places str in width columns at pos.
func PlaceHorizontal(width int, pos Position, str string) string {
	lines, contentWidth := getLines(str)
	gap := width - contentWidth
	if gap <= 0 {
		return str
	}
	var b strings.Builder
	for i, l := range lines {
		short := max(0, contentWidth-ansi.StringWidth(l))
		switch pos {
		case Left:
			b.WriteString(l)
			b.WriteString(strings.Repeat(" ", gap+short))
		case Right:
			b.WriteString(strings.Repeat(" ", gap+short))
			b.WriteString(l)
		default:
			total := gap + short
			split := int(roundHalfAway(float64(total) * pos.value()))
			left := total - split
			b.WriteString(strings.Repeat(" ", left))
			b.WriteString(l)
			b.WriteString(strings.Repeat(" ", total-left))
		}
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// PlaceVertical places str in height lines at pos.
func PlaceVertical(height int, pos Position, str string) string {
	gap := height - (strings.Count(str, "\n") + 1)
	if gap <= 0 {
		return str
	}
	_, width := getLines(str)
	empty := strings.Repeat(" ", width)
	var b strings.Builder
	switch pos {
	case Top:
		b.WriteString(str)
		b.WriteByte('\n')
		for i := range gap {
			b.WriteString(empty)
			if i < gap-1 {
				b.WriteByte('\n')
			}
		}
	case Bottom:
		b.WriteString(strings.Repeat(empty+"\n", gap))
		b.WriteString(str)
	default:
		split := int(roundHalfAway(float64(gap) * pos.value()))
		top := gap - split
		b.WriteString(strings.Repeat(empty+"\n", top))
		b.WriteString(str)
		for range gap - top {
			b.WriteByte('\n')
			b.WriteString(empty)
		}
	}
	return b.String()
}
