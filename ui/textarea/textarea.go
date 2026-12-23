// Package textarea is the compose box's multi-line editor: soft-wrapped
// text with a prompt column, growing with its content between a minimum
// and maximum height and scrolling past that, with readline-style editing
// keys and a keyboard selection.
//
// Its behaviour is that of Bubbles' textarea (MIT, Copyright (c) 2020-2025
// Charmbracelet, Inc), which it replaced.
package textarea

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/uax29/v2/graphemes"

	"github.com/jim-ww/kage/ui/cursor"
	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/key"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/runtime"
)

const (
	minHeight        = 1
	defaultHeight    = 6
	defaultWidth     = 40
	defaultMaxHeight = 99
	defaultMaxWidth  = 500
	maxLines         = 10000
	wheelDelta       = 3
)

// pasteMsg is the clipboard's text, read for the paste key.
type pasteMsg string

// KeyMap is the editor's keys.
type KeyMap struct {
	CharacterBackward          key.Binding
	CharacterForward           key.Binding
	DeleteAfterCursor          key.Binding
	DeleteBeforeCursor         key.Binding
	DeleteCharacterBackward    key.Binding
	DeleteCharacterForward     key.Binding
	DeleteWordBackward         key.Binding
	DeleteWordForward          key.Binding
	InsertNewline              key.Binding
	LineEnd                    key.Binding
	LineNext                   key.Binding
	LinePrevious               key.Binding
	LineStart                  key.Binding
	PageUp                     key.Binding
	PageDown                   key.Binding
	Paste                      key.Binding
	WordBackward               key.Binding
	WordForward                key.Binding
	InputBegin                 key.Binding
	InputEnd                   key.Binding
	UppercaseWordForward       key.Binding
	LowercaseWordForward       key.Binding
	CapitalizeWordForward      key.Binding
	TransposeCharacterBackward key.Binding
	SelectCharacterForward     key.Binding
	SelectCharacterBackward    key.Binding
	SelectWordForward          key.Binding
	SelectWordBackward         key.Binding
	SelectLineUp               key.Binding
	SelectLineDown             key.Binding
	SelectAll                  key.Binding
	CopySelection              key.Binding
}

// DefaultKeyMap is readline-like editing keys.
func DefaultKeyMap() KeyMap {
	b := func(help, desc string, keys ...string) key.Binding {
		return key.NewBinding(key.WithKeys(keys...), key.WithHelp(help, desc))
	}
	return KeyMap{
		CharacterForward:           b("right", "character forward", "right", "ctrl+f"),
		CharacterBackward:          b("left", "character backward", "left", "ctrl+b"),
		WordForward:                b("alt+right", "word forward", "alt+right", "ctrl+right", "alt+f"),
		WordBackward:               b("alt+left", "word backward", "alt+left", "ctrl+left", "alt+b"),
		LineNext:                   b("down", "next line", "down", "ctrl+n"),
		LinePrevious:               b("up", "previous line", "up", "ctrl+p"),
		DeleteWordBackward:         b("alt+backspace", "delete word backward", "alt+backspace", "ctrl+w", "ctrl+backspace"),
		DeleteWordForward:          b("alt+delete", "delete word forward", "alt+delete", "alt+d", "ctrl+delete"),
		DeleteAfterCursor:          b("ctrl+k", "delete after cursor", "ctrl+k"),
		DeleteBeforeCursor:         b("ctrl+u", "delete before cursor", "ctrl+u"),
		InsertNewline:              b("enter", "insert newline", "enter", "ctrl+m"),
		DeleteCharacterBackward:    b("backspace", "delete character backward", "backspace", "shift+backspace", "ctrl+h"),
		DeleteCharacterForward:     b("delete", "delete character forward", "delete", "ctrl+d"),
		LineStart:                  b("home", "line start", "home", "ctrl+a"),
		LineEnd:                    b("end", "line end", "end", "ctrl+e"),
		PageUp:                     b("pgup", "page up", "pgup"),
		PageDown:                   b("pgdown", "page down", "pgdown"),
		Paste:                      b("ctrl+v", "paste", "ctrl+v"),
		InputBegin:                 b("alt+<", "input begin", "alt+<", "ctrl+home"),
		InputEnd:                   b("alt+>", "input end", "alt+>", "ctrl+end"),
		CapitalizeWordForward:      b("alt+c", "capitalize word forward", "alt+c"),
		LowercaseWordForward:       b("alt+l", "lowercase word forward", "alt+l"),
		UppercaseWordForward:       b("alt+u", "uppercase word forward", "alt+u"),
		TransposeCharacterBackward: b("ctrl+t", "transpose character backward", "ctrl+t"),
		SelectCharacterForward:     b("shift+right", "select character forward", "shift+right"),
		SelectCharacterBackward:    b("shift+left", "select character backward", "shift+left"),
		SelectWordForward:          b("alt+shift+right", "select word forward", "ctrl+shift+right", "alt+shift+right", "alt+shift+f"),
		SelectWordBackward:         b("alt+shift+left", "select word backward", "ctrl+shift+left", "alt+shift+left", "alt+shift+b"),
		SelectLineUp:               b("shift+up", "select line up", "shift+up"),
		SelectLineDown:             b("shift+down", "select line down", "shift+down"),
		SelectAll:                  b("ctrl+g", "select all", "ctrl+g"),
		CopySelection:              b("ctrl+shift+c", "copy selection", "ctrl+shift+c"),
	}
}

// LineInfo is where the cursor is within its (soft-wrapped) line.
type LineInfo struct {
	// Width is the runes in the cursor's wrapped row.
	Width int
	// CharWidth is that row's width in columns.
	CharWidth int
	// Height is the rows the line wraps to.
	Height int
	// StartColumn is the rune index the row starts at.
	StartColumn int
	// ColumnOffset is the cursor's rune index within the row.
	ColumnOffset int
	// RowOffset is the row the cursor is on, within the line.
	RowOffset int
	// CharOffset is the cursor's column within the row.
	CharOffset int
}

// PromptInfo is what a prompt function is asked for a row.
type PromptInfo struct {
	LineNumber int
	Focused    bool
}

// StyleState is the editor's styles in one focus state.
type StyleState struct {
	Text        draw.Style
	CursorLine  draw.Style
	EndOfBuffer draw.Style
	Placeholder draw.Style
	Prompt      draw.Style
	Selection   draw.Style
}

// Styles is the editor's styles, focused and not, and its cursor's colour.
type Styles struct {
	Focused     StyleState
	Blurred     StyleState
	CursorColor draw.Color
}

// DefaultStyles are styles for a dark terminal.
func DefaultStyles() Styles {
	fg := func(c draw.Color) draw.Style { return draw.Style{Fg: c} }
	black, grey, light := draw.Basic(0), draw.Indexed(240), draw.Basic(7)
	return Styles{
		Focused: StyleState{
			CursorLine:  draw.Style{Bg: black},
			EndOfBuffer: fg(black),
			Placeholder: fg(grey),
			Prompt:      fg(light),
			Selection:   draw.Style{Bg: draw.Basic(8)},
		},
		Blurred: StyleState{
			CursorLine:  fg(light),
			EndOfBuffer: fg(black),
			Placeholder: fg(grey),
			Prompt:      fg(light),
			Selection:   draw.Style{Bg: draw.Basic(8)},
			Text:        fg(light),
		},
		CursorColor: light,
	}
}

// Position is a place in the text: a line and a rune index in it.
type Position struct {
	Row int
	Col int
}

func (p Position) before(q Position) bool {
	if p.Row != q.Row {
		return p.Row < q.Row
	}
	return p.Col < q.Col
}

// scroll is the rows in view: the editor's own, shared by its copies (a
// View on a copy settles it for the next Update, as it did when this was
// a Bubbles viewport behind a pointer).
type scroll struct {
	y, height int
	// lines is the rows the last laid-out content had.
	lines int
}

func (s *scroll) maxY() int { return max(0, s.lines-s.height) }

func (s *scroll) setY(n int) { s.y = min(max(n, 0), s.maxY()) }

func (s *scroll) setContent(lines int) {
	s.lines = lines
	if s.y > s.maxY() {
		s.setY(s.maxY())
	}
}

func (s *scroll) down(n int) {
	if s.y >= s.maxY() || n == 0 || s.lines == 0 {
		return
	}
	s.setY(s.y + n)
}

func (s *scroll) up(n int) {
	if s.y <= 0 || n == 0 || s.lines == 0 {
		return
	}
	s.setY(s.y - n)
}

func (s *scroll) top() {
	if s.y > 0 {
		s.setY(0)
	}
}

// Model is the editor.
type Model struct {
	Prompt               string
	Placeholder          string
	EndOfBufferCharacter rune
	KeyMap               KeyMap
	// CharLimit caps the text's length in runes (0: none).
	CharLimit int
	// MaxHeight caps the rows shown; MaxWidth the columns.
	MaxHeight int
	MaxWidth  int
	// DynamicHeight grows the editor with its content, between MinHeight
	// and MaxHeight.
	DynamicHeight bool
	MinHeight     int
	// MaxContentHeight caps the rows the text may wrap to (0: none).
	MaxContentHeight int

	cache       wrapCache
	cursor      cursor.Model
	styles      Styles
	promptFunc  func(PromptInfo) string
	promptWidth int
	width       int
	height      int
	value       [][]rune
	focus       bool
	col, row    int
	// lastCharOffset keeps the cursor's column across up and down.
	lastCharOffset int
	vp             *scroll

	selAnchor, selHead Position
	hasSelection       bool
}

// New is an empty, unfocused editor.
func New() Model {
	m := Model{
		MaxHeight:            defaultMaxHeight,
		MaxWidth:             defaultMaxWidth,
		Prompt:               "┃ ",
		styles:               DefaultStyles(),
		cache:                wrapCache{},
		EndOfBufferCharacter: ' ',
		cursor:               cursor.New(),
		KeyMap:               DefaultKeyMap(),
		value:                make([][]rune, minHeight, maxLines),
		vp:                   &scroll{},
	}
	// The cursor takes its colour from SetStyles only.
	m.SetHeight(defaultHeight)
	m.SetWidth(defaultWidth)
	return m
}

// Styles is the editor's styles.
func (m Model) Styles() Styles { return m.styles }

// SetStyles sets the editor's styles.
func (m *Model) SetStyles(s Styles) {
	m.styles = s
	m.cursor.Style = draw.Style{Fg: s.CursorColor}
}

// SetValue replaces the text, the cursor at its end.
func (m *Model) SetValue(s string) {
	m.Reset()
	m.InsertString(s)
	m.recalculateHeight()
	m.repositionView()
}

// InsertString inserts s at the cursor.
func (m *Model) InsertString(s string) {
	m.insert([]rune(s))
	m.recalculateHeight()
}

// InsertRune inserts r at the cursor.
func (m *Model) InsertRune(r rune) {
	m.insert([]rune{r})
	m.recalculateHeight()
}

// sanitize is text as the editor holds it: CRLF and CR as newlines, tabs
// as four spaces, other control characters dropped.
func sanitize(runes []rune) []rune {
	out := make([]rune, 0, len(runes))
	for _, r := range runes {
		switch {
		case r == utf8.RuneError:
		case r == '\r' || r == '\n':
			out = append(out, '\n')
		case r == '\t':
			out = append(out, ' ', ' ', ' ', ' ')
		case unicode.IsControl(r):
		default:
			out = append(out, r)
		}
	}
	return out
}

func (m *Model) insert(runes []rune) {
	runes = sanitize(runes)
	if m.CharLimit > 0 {
		avail := m.CharLimit - m.Length()
		if avail <= 0 {
			return
		}
		if avail < len(runes) {
			runes = runes[:avail]
		}
	}
	var lines [][]rune
	lstart := 0
	for i := range runes {
		if runes[i] == '\n' {
			lines = append(lines, runes[lstart:i:i])
			lstart = i + 1
		}
	}
	if lstart <= len(runes) {
		lines = append(lines, runes[lstart:])
	}
	if len(m.value)+len(lines)-1 > maxLines {
		lines = lines[:max(0, maxLines-len(m.value)+1)]
	}
	if m.MaxContentHeight > 0 {
		budget := m.MaxContentHeight - m.totalVisualLines()
		for len(lines) > 1 && m.visualLinesForInsert(lines) > budget {
			lines = lines[:len(lines)-1]
		}
		if m.visualLinesForInsert(lines) > budget {
			return
		}
	}
	if len(lines) == 0 {
		return
	}
	tail := slices.Clone(m.value[m.row][m.col:])
	m.value[m.row] = append(m.value[m.row][:m.col], lines[0]...)
	m.col += len(lines[0])
	if extra := len(lines) - 1; extra > 0 {
		var grid [][]rune
		if cap(m.value) >= len(m.value)+extra {
			grid = m.value[:len(m.value)+extra]
		} else {
			grid = make([][]rune, len(m.value)+extra)
			copy(grid, m.value[:m.row+1])
		}
		copy(grid[m.row+1+extra:], m.value[m.row+1:])
		m.value = grid
		for _, l := range lines[1:] {
			m.row++
			m.value[m.row] = l
			m.col = len(l)
		}
	}
	m.value[m.row] = append(m.value[m.row], tail...)
	m.lastCharOffset = 0
}

// Value is the text, lines joined by newlines.
func (m Model) Value() string {
	if m.value == nil {
		return ""
	}
	var v strings.Builder
	for i, l := range m.value {
		if i > 0 {
			v.WriteByte('\n')
		}
		v.WriteString(string(l))
	}
	return v.String()
}

// Length is the text's length in runes, newlines counted.
func (m *Model) Length() int {
	l := 0
	for _, row := range m.value {
		l += len(row)
	}
	return l + len(m.value) - 1
}

// LineCount is the lines of text (not wrapped rows).
func (m *Model) LineCount() int { return len(m.value) }

// Line is the cursor's line.
func (m Model) Line() int { return m.row }

// Column is the cursor's rune index in its line.
func (m Model) Column() int { return m.col }

// ScrollYOffset is the first row in view.
func (m Model) ScrollYOffset() int { return m.vp.y }

func (m *Model) setCursorLineRelative(delta int) {
	if delta == 0 {
		return
	}
	li := m.LineInfo()
	charOffset := max(m.lastCharOffset, li.CharOffset)
	m.lastCharOffset = charOffset
	const trailingSpace = 2
	if delta > 0 {
		for range delta {
			if li.RowOffset+1 >= li.Height && m.row < len(m.value)-1 {
				m.row++
				m.col = 0
			} else {
				m.col = min(li.StartColumn+li.Width+trailingSpace, len(m.value[m.row]))
			}
			li = m.LineInfo()
		}
	} else {
		for range -delta {
			if li.RowOffset <= 0 && m.row > 0 {
				m.row--
				m.col = len(m.value[m.row])
			} else {
				m.col = li.StartColumn - trailingSpace
			}
			li = m.LineInfo()
		}
	}
	nli := m.LineInfo()
	m.col = nli.StartColumn
	if nli.Width <= 0 {
		m.repositionView()
		return
	}
	offset := 0
	for offset < charOffset {
		if m.row >= len(m.value) || m.col >= len(m.value[m.row]) || offset >= nli.CharWidth-1 {
			break
		}
		_, end := graphemeAt(m.value[m.row], m.col)
		offset += draw.Width(string(m.value[m.row][m.col:end]))
		m.col = end
	}
	if m.col < len(m.value[m.row]) {
		m.col, _ = graphemeAt(m.value[m.row], m.col)
	}
	m.repositionView()
}

// CursorDown moves the cursor a wrapped row down.
func (m *Model) CursorDown() { m.setCursorLineRelative(1) }

// CursorUp moves the cursor a wrapped row up.
func (m *Model) CursorUp() { m.setCursorLineRelative(-1) }

// SetCursorColumn moves the cursor to rune col of its line (to the start
// of the grapheme there).
func (m *Model) SetCursorColumn(col int) {
	m.col = min(max(col, 0), len(m.value[m.row]))
	if m.col < len(m.value[m.row]) {
		m.col, _ = graphemeAt(m.value[m.row], m.col)
	}
	m.lastCharOffset = 0
}

// CursorStart moves the cursor to its line's start.
func (m *Model) CursorStart() { m.SetCursorColumn(0) }

// CursorEnd moves the cursor to its line's end.
func (m *Model) CursorEnd() { m.SetCursorColumn(len(m.value[m.row])) }

// Focused reports whether the editor takes input.
func (m Model) Focused() bool { return m.focus }

func (m Model) active() StyleState {
	if m.focus {
		return m.styles.Focused
	}
	return m.styles.Blurred
}

// Focus makes the editor take input; its cursor's blink is the command.
func (m *Model) Focus() runtime.Cmd {
	m.focus = true
	return m.cursor.Focus()
}

// Blur stops the editor taking input.
func (m *Model) Blur() {
	m.focus = false
	m.cursor.Blur()
}

// Reset empties the editor.
func (m *Model) Reset() {
	m.value = make([][]rune, minHeight, maxLines)
	m.col, m.row = 0, 0
	m.vp.top()
	m.SetCursorColumn(0)
	m.recalculateHeight()
	m.ClearSelection()
}

func (m *Model) deleteBeforeCursor() {
	m.value[m.row] = m.value[m.row][m.col:]
	m.SetCursorColumn(0)
}

func (m *Model) deleteAfterCursor() {
	m.value[m.row] = m.value[m.row][:m.col]
	m.SetCursorColumn(len(m.value[m.row]))
}

func (m *Model) transposeLeft() {
	if m.col == 0 || len(m.value[m.row]) < 2 {
		return
	}
	if m.col >= len(m.value[m.row]) {
		m.SetCursorColumn(m.col - 1)
	}
	if m.col == 0 {
		return
	}
	line := m.value[m.row]
	prev, _ := graphemeAt(line, m.col-1)
	_, end := graphemeAt(line, m.col)
	copy(line[prev:end], append(slices.Clone(line[m.col:end]), line[prev:m.col]...))
	m.SetCursorColumn(end)
}

func (m *Model) deleteWordLeft() {
	if m.col == 0 || len(m.value[m.row]) == 0 {
		return
	}
	oldCol := m.col
	m.SetCursorColumn(m.col - 1)
	for unicode.IsSpace(m.value[m.row][m.col]) {
		if m.col <= 0 {
			break
		}
		m.SetCursorColumn(m.col - 1)
	}
	for m.col > 0 {
		if !unicode.IsSpace(m.value[m.row][m.col]) {
			m.SetCursorColumn(m.col - 1)
		} else {
			if m.col > 0 {
				m.characterRight()
			}
			break
		}
	}
	if oldCol > len(m.value[m.row]) {
		m.value[m.row] = m.value[m.row][:m.col]
	} else {
		m.value[m.row] = append(m.value[m.row][:m.col], m.value[m.row][oldCol:]...)
	}
}

func (m *Model) deleteWordRight() {
	if m.col >= len(m.value[m.row]) || len(m.value[m.row]) == 0 {
		return
	}
	oldCol := m.col
	for m.col < len(m.value[m.row]) && unicode.IsSpace(m.value[m.row][m.col]) {
		m.characterRight()
	}
	for m.col < len(m.value[m.row]) && !unicode.IsSpace(m.value[m.row][m.col]) {
		m.characterRight()
	}
	if m.col > len(m.value[m.row]) {
		m.value[m.row] = m.value[m.row][:oldCol]
	} else {
		m.value[m.row] = append(m.value[m.row][:oldCol], m.value[m.row][m.col:]...)
	}
	m.SetCursorColumn(oldCol)
}

func (m *Model) characterRight() {
	if m.col < len(m.value[m.row]) {
		_, end := graphemeAt(m.value[m.row], m.col)
		m.SetCursorColumn(end)
	} else if m.row < len(m.value)-1 {
		m.row++
		m.CursorStart()
	}
}

func (m *Model) characterLeft(insideLine bool) {
	if m.col == 0 && m.row != 0 {
		m.row--
		m.CursorEnd()
		if !insideLine {
			return
		}
	}
	if m.col > 0 {
		start, _ := graphemeAt(m.value[m.row], m.col-1)
		m.SetCursorColumn(start)
	}
}

func (m *Model) wordLeft() {
	for {
		oldRow, oldCol := m.row, m.col
		m.characterLeft(true)
		if m.row == oldRow && m.col == oldCol {
			return
		}
		if m.col < len(m.value[m.row]) && !unicode.IsSpace(m.value[m.row][m.col]) {
			break
		}
	}
	for m.col > 0 {
		if unicode.IsSpace(m.value[m.row][m.col-1]) {
			break
		}
		m.SetCursorColumn(m.col - 1)
	}
}

func (m *Model) wordRight() { m.doWordRight(func(int, int) {}) }

func (m *Model) doWordRight(fn func(charIdx int, pos int)) {
	for m.col >= len(m.value[m.row]) || unicode.IsSpace(m.value[m.row][m.col]) {
		if m.row == len(m.value)-1 && m.col == len(m.value[m.row]) {
			break
		}
		m.characterRight()
	}
	charIdx := 0
	for m.col < len(m.value[m.row]) {
		if unicode.IsSpace(m.value[m.row][m.col]) {
			break
		}
		fn(charIdx, m.col)
		m.characterRight()
		charIdx++
	}
}

func (m *Model) uppercaseRight() {
	m.doWordRight(func(_ int, i int) { m.value[m.row][i] = unicode.ToUpper(m.value[m.row][i]) })
}

func (m *Model) lowercaseRight() {
	m.doWordRight(func(_ int, i int) { m.value[m.row][i] = unicode.ToLower(m.value[m.row][i]) })
}

func (m *Model) capitalizeRight() {
	m.doWordRight(func(charIdx int, i int) {
		if charIdx == 0 {
			m.value[m.row][i] = unicode.ToTitle(m.value[m.row][i])
		}
	})
}

// LineInfo is where the cursor is within its wrapped line.
func (m Model) LineInfo() LineInfo {
	grid := m.wrapped(m.value[m.row])
	counter := 0
	for i, line := range grid {
		if counter+len(line) == m.col && i+1 < len(grid) {
			return LineInfo{
				Height:      len(grid),
				RowOffset:   i + 1,
				StartColumn: m.col,
				Width:       len(grid[i+1]),
				CharWidth:   draw.Width(string(line)),
			}
		}
		if counter+len(line) >= m.col {
			return LineInfo{
				CharOffset:   draw.Width(string(line[:max(0, m.col-counter)])),
				ColumnOffset: m.col - counter,
				Height:       len(grid),
				RowOffset:    i,
				StartColumn:  counter,
				Width:        len(line),
				CharWidth:    draw.Width(string(line)),
			}
		}
		counter += len(line)
	}
	return LineInfo{}
}

func (m *Model) repositionView() {
	if m.totalVisualLines() <= m.vp.height {
		m.vp.top()
		return
	}
	lo := m.vp.y
	hi := lo + m.vp.height - 1
	if row := m.cursorLineNumber(); row < lo {
		m.vp.up(lo - row)
	} else if row > hi {
		m.vp.down(row - hi)
	}
}

// Width is the columns the text gets, past the prompt.
func (m Model) Width() int { return m.width }

// MoveToBegin moves the cursor to the start of the text.
func (m *Model) MoveToBegin() {
	m.row = 0
	m.SetCursorColumn(0)
	m.repositionView()
}

// MoveToEnd moves the cursor to the end of the text.
func (m *Model) MoveToEnd() {
	m.row = len(m.value) - 1
	m.SetCursorColumn(len(m.value[m.row]))
	m.repositionView()
}

// PageUp moves the cursor a page up.
func (m *Model) PageUp() {
	if offset := m.vp.y - m.cursorLineNumber(); offset < 0 {
		m.setCursorLineRelative(offset)
		return
	}
	m.setCursorLineRelative(-m.height)
}

// PageDown moves the cursor a page down.
func (m *Model) PageDown() {
	if offset := m.cursorLineNumber() - m.vp.y; offset < m.height-1 {
		m.setCursorLineRelative(m.height - 1 - offset)
		return
	}
	m.setCursorLineRelative(m.height)
}

// SetWidth sets the editor's whole width, prompt included.
func (m *Model) SetWidth(w int) {
	if m.promptFunc == nil {
		m.promptWidth = draw.Width(m.Prompt)
	}
	minWidth := m.promptWidth + 1
	inputWidth := max(w, minWidth)
	if m.MaxWidth > 0 {
		inputWidth = min(inputWidth, max(m.MaxWidth, minWidth))
	}
	m.width = inputWidth - m.promptWidth
	m.recalculateHeight()
}

// SetPromptFunc sets each row's prompt to fn's, right-aligned in
// promptWidth columns.
func (m *Model) SetPromptFunc(promptWidth int, fn func(PromptInfo) string) {
	m.promptFunc = fn
	m.promptWidth = promptWidth
}

// Height is the rows shown.
func (m Model) Height() int { return m.height }

// SetHeight sets the rows shown, within MaxHeight.
func (m *Model) SetHeight(h int) {
	if m.MaxHeight > 0 {
		m.height = min(max(h, minHeight), m.MaxHeight)
	} else {
		m.height = max(h, minHeight)
	}
	m.vp.height = m.height
	m.repositionView()
}

// Update edits on a key press or paste, while focused, scrolls on the
// wheel, and blinks the cursor.
func (m Model) Update(msg runtime.Msg) (Model, runtime.Cmd) {
	if !m.focus {
		m.cursor.Blur()
		return m, nil
	}
	oldRow, oldCol := m.cursorLineNumber(), m.col
	var cmds []runtime.Cmd
	if m.value[m.row] == nil {
		m.value[m.row] = make([]rune, 0)
	}
	switch msg := msg.(type) {
	case event.Paste:
		m.deleteSelection()
		m.insert([]rune(msg.Content))
	case keyname.Key:
		if cmd, stop := m.key(msg); stop {
			return m, cmd
		} else if cmd != nil {
			cmds = append(cmds, cmd)
		}
	case pasteMsg:
		m.deleteSelection()
		m.insert([]rune(msg))
	}
	m.recalculateHeight()
	_, lines := m.view()
	m.vp.setContent(lines)
	if w, ok := msg.(event.MouseWheel); ok {
		switch {
		case w.Button == event.MouseWheelDown && !w.Mod.Contains(keyname.ModShift):
			m.vp.down(wheelDelta)
		case w.Button == event.MouseWheelUp && !w.Mod.Contains(keyname.ModShift):
			m.vp.up(wheelDelta)
		}
	}
	var cmd runtime.Cmd
	m.cursor, cmd = m.cursor.Update(msg)
	if newRow, newCol := m.cursorLineNumber(), m.col; (newRow != oldRow || newCol != oldCol) && m.cursor.Mode() == cursor.Blink {
		m.cursor.Hidden = false
		cmd = m.cursor.BlinkCmd()
	}
	cmds = append(cmds, cmd)
	m.repositionView()
	return m, runtime.Batch(cmds...)
}

// key acts on a key press. stop is set when Update returns at once, with
// cmd.
func (m *Model) key(msg keyname.Key) (cmd runtime.Cmd, stop bool) {
	km := m.KeyMap
	switch {
	case key.Matches(msg, km.DeleteAfterCursor):
		if m.HasSelection() {
			m.deleteSelection()
			break
		}
		m.col = min(max(m.col, 0), len(m.value[m.row]))
		if m.col >= len(m.value[m.row]) {
			m.mergeLineBelow(m.row)
			break
		}
		m.deleteAfterCursor()
	case key.Matches(msg, km.DeleteBeforeCursor):
		if m.HasSelection() {
			m.deleteSelection()
			break
		}
		m.col = min(max(m.col, 0), len(m.value[m.row]))
		if m.col <= 0 {
			m.mergeLineAbove(m.row)
			break
		}
		m.deleteBeforeCursor()
	case key.Matches(msg, km.DeleteCharacterBackward):
		if m.HasSelection() {
			m.deleteSelection()
			break
		}
		m.col = min(max(m.col, 0), len(m.value[m.row]))
		if m.col <= 0 {
			m.mergeLineAbove(m.row)
			break
		}
		if len(m.value[m.row]) > 0 {
			start := m.col - 1
			if s, _ := graphemeAt(m.value[m.row], start); deletesWhole(m.value[m.row][s:m.col]) {
				start = s
			}
			m.value[m.row] = append(m.value[m.row][:start], m.value[m.row][m.col:]...)
			m.SetCursorColumn(start)
		}
	case key.Matches(msg, km.DeleteCharacterForward):
		if m.HasSelection() {
			m.deleteSelection()
			break
		}
		if len(m.value[m.row]) > 0 && m.col < len(m.value[m.row]) {
			_, end := graphemeAt(m.value[m.row], m.col)
			m.value[m.row] = slices.Delete(m.value[m.row], m.col, end)
		}
		if m.col >= len(m.value[m.row]) {
			m.mergeLineBelow(m.row)
		}
	case key.Matches(msg, km.DeleteWordBackward):
		if m.HasSelection() {
			m.deleteSelection()
			break
		}
		if m.col <= 0 {
			m.mergeLineAbove(m.row)
			break
		}
		m.deleteWordLeft()
	case key.Matches(msg, km.DeleteWordForward):
		if m.HasSelection() {
			m.deleteSelection()
			break
		}
		m.col = min(max(m.col, 0), len(m.value[m.row]))
		if m.col >= len(m.value[m.row]) {
			m.mergeLineBelow(m.row)
			break
		}
		m.deleteWordRight()
	case key.Matches(msg, km.InsertNewline):
		m.deleteSelection()
		if m.atContentLimit() {
			return nil, true
		}
		m.col = min(max(m.col, 0), len(m.value[m.row]))
		m.splitLine(m.row, m.col)
	case key.Matches(msg, km.LineEnd):
		m.ClearSelection()
		m.CursorEnd()
	case key.Matches(msg, km.LineStart):
		m.ClearSelection()
		m.CursorStart()
	case key.Matches(msg, km.CharacterForward):
		m.ClearSelection()
		m.characterRight()
	case key.Matches(msg, km.LineNext):
		m.ClearSelection()
		m.CursorDown()
	case key.Matches(msg, km.WordForward):
		m.ClearSelection()
		m.wordRight()
	case key.Matches(msg, km.Paste):
		m.deleteSelection()
		return readClipboard, true
	case key.Matches(msg, km.CharacterBackward):
		m.ClearSelection()
		m.characterLeft(false)
	case key.Matches(msg, km.LinePrevious):
		m.ClearSelection()
		m.CursorUp()
	case key.Matches(msg, km.WordBackward):
		m.ClearSelection()
		m.wordLeft()
	case key.Matches(msg, km.InputBegin):
		m.ClearSelection()
		m.MoveToBegin()
	case key.Matches(msg, km.InputEnd):
		m.ClearSelection()
		m.MoveToEnd()
	case key.Matches(msg, km.PageUp):
		m.ClearSelection()
		m.PageUp()
	case key.Matches(msg, km.PageDown):
		m.ClearSelection()
		m.PageDown()
	case key.Matches(msg, km.LowercaseWordForward):
		m.lowercaseRight()
	case key.Matches(msg, km.UppercaseWordForward):
		m.uppercaseRight()
	case key.Matches(msg, km.CapitalizeWordForward):
		m.capitalizeRight()
	case key.Matches(msg, km.TransposeCharacterBackward):
		m.transposeLeft()
	case key.Matches(msg, km.SelectCharacterForward):
		m.startKeyboardSelection()
		m.characterRight()
		m.updateKeyboardSelection()
	case key.Matches(msg, km.SelectCharacterBackward):
		m.startKeyboardSelection()
		m.characterLeft(false)
		m.updateKeyboardSelection()
	case key.Matches(msg, km.SelectWordForward):
		m.startKeyboardSelection()
		m.wordRight()
		m.updateKeyboardSelection()
	case key.Matches(msg, km.SelectWordBackward):
		m.startKeyboardSelection()
		m.wordLeft()
		m.updateKeyboardSelection()
	case key.Matches(msg, km.SelectLineUp):
		m.startKeyboardSelection()
		m.CursorUp()
		m.updateKeyboardSelection()
	case key.Matches(msg, km.SelectLineDown):
		m.startKeyboardSelection()
		m.CursorDown()
		m.updateKeyboardSelection()
	case key.Matches(msg, km.SelectAll):
		m.SelectAll()
	case key.Matches(msg, km.CopySelection):
		return m.CopySelection(), false
	default:
		if msg.Text == "" {
			break
		}
		m.deleteSelection()
		m.insert([]rune(msg.Text))
	}
	return nil, false
}

// readClipboard is the clipboard's text, for the paste key.
func readClipboard() runtime.Msg {
	s, err := clipboard.ReadAll()
	if err != nil {
		return nil
	}
	return pasteMsg(s)
}

// Span is a run of text in one style.
type Span struct {
	Text  string
	Style draw.Style
}

// Row is one row as drawn: its spans, left to right.
type Row []Span

// over is outer with inner's set colours and attributes on top: text
// styled inner, inside text styled outer.
func over(outer, inner draw.Style) draw.Style {
	if !inner.Fg.IsDefault() {
		outer.Fg = inner.Fg
	}
	if !inner.Bg.IsDefault() {
		outer.Bg = inner.Bg
	}
	outer.Attrs |= inner.Attrs
	if inner.Underline != draw.UnderlineNone {
		outer.Underline, outer.UL = inner.Underline, inner.UL
	}
	return outer
}

// cursorCell is the cursor's cell style: shown, reversed in its colour;
// hidden, in text.
func (m Model) cursorCell(text draw.Style) draw.Style {
	if m.cursor.Hidden {
		return text
	}
	return m.cursor.Style.With(draw.Reverse)
}

// view lays every row out, the text's and m.height rows of end of buffer
// after them, and the lines the scroll counts them as.
func (m Model) view() ([]Row, int) {
	if len(m.Value()) == 0 && m.row == 0 && m.col == 0 && m.Placeholder != "" {
		return m.placeholderView()
	}
	var (
		rows     []Row
		lineInfo = m.LineInfo()
		st       = m.active()
	)
	display := 0
	for l, line := range m.value {
		wrappedLines := m.wrapped(line)
		style := st.Text
		if m.row == l {
			style = st.CursorLine
		}
		base := 0
		for wl, wrappedLine := range wrappedLines {
			row := Row{{m.promptText(display), over(style, st.Prompt)}}
			display++
			strwidth := draw.Width(string(wrappedLine))
			padding := m.width - strwidth
			if strwidth > m.width {
				wrappedLine = []rune(strings.TrimSuffix(string(wrappedLine), " "))
				padding -= m.width - strwidth
			}
			if from, to, selected := m.selectionSpanFor(l, base, len(wrappedLine)); selected {
				row = append(row, Span{string(wrappedLine[:from]), style},
					Span{string(wrappedLine[from:to]), over(st.Text, st.Selection)},
					Span{string(wrappedLine[to:]), style})
			} else if m.row == l && lineInfo.RowOffset == wl {
				row = append(row, Span{string(wrappedLine[:lineInfo.ColumnOffset]), style})
				if m.col >= len(line) && lineInfo.CharOffset >= m.width {
					row = append(row, Span{" ", m.cursorCell(st.CursorLine)})
				} else {
					_, end := graphemeAt(wrappedLine, lineInfo.ColumnOffset)
					row = append(row, Span{string(wrappedLine[lineInfo.ColumnOffset:end]), over(style, m.cursorCell(st.CursorLine))},
						Span{string(wrappedLine[end:]), style})
				}
			} else {
				row = append(row, Span{string(wrappedLine), style})
			}
			base += len(wrappedLine)
			row = append(row, Span{strings.Repeat(" ", max(0, padding)), style})
			rows = append(rows, row)
		}
	}
	for range m.height {
		rows = append(rows, Row{
			{m.promptText(display), st.Prompt},
			{string(m.EndOfBufferCharacter) + strings.Repeat(" ", max(0, m.width-draw.Width(string(m.EndOfBufferCharacter)))), st.EndOfBuffer},
		})
		display++
	}
	// A line more: the laid-out text ended in a newline.
	return rows, len(rows) + 1
}

// promptText is row display's prompt, right-aligned in the prompt width.
func (m Model) promptText(display int) string {
	if m.promptFunc == nil {
		return m.Prompt
	}
	prompt := m.promptFunc(PromptInfo{LineNumber: display, Focused: m.focus})
	if w := draw.Width(prompt); w < m.promptWidth {
		prompt = strings.Repeat(" ", m.promptWidth-w) + prompt
	}
	return prompt
}

// placeholderView lays out the placeholder's rows, as many as the editor
// is high. They were scrolled once as content of their own, then counted
// as just the rows in view.
func (m Model) placeholderView() ([]Row, int) {
	st := m.active()
	wrapped := ansi.Hardwrap(ansi.Wordwrap(m.Placeholder, m.width, ""), m.width, true)
	plines := strings.Split(strings.TrimSpace(wrapped), "\n")
	var rows []Row
	for i := range m.height {
		lineStyle := st.Placeholder
		if len(plines) > i {
			lineStyle = st.CursorLine
		}
		row := Row{{m.promptText(i), over(lineStyle, st.Prompt)}}
		switch {
		case i == 0:
			ch := firstGrapheme(plines[0])
			rest := plines[0][len(ch):]
			row = append(row, Span{ch, over(lineStyle, m.cursorCell(st.Placeholder))},
				Span{rest, over(lineStyle, st.Placeholder)},
				Span{strings.Repeat(" ", max(0, m.width-draw.Width(plines[0]))), lineStyle})
		case len(plines) > i:
			gap := strings.Repeat(" ", max(0, m.width-draw.Width(plines[i])))
			row = append(row, Span{plines[i] + gap, lineStyle})
		default:
			row = append(row, Span{string(m.EndOfBufferCharacter), st.EndOfBuffer})
		}
		rows = append(rows, row)
	}
	m.vp.setContent(len(rows) + 1)
	rows = rows[min(m.vp.y, len(rows)):]
	return rows, m.height
}

func firstGrapheme(s string) string {
	g := graphemes.FromString(s)
	if g.Next() {
		return g.Value()
	}
	return ""
}

// Rows is the rows in view, as drawn.
func (m Model) Rows() []Row {
	rows, lines := m.view()
	m.vp.setContent(lines)
	start := min(m.vp.y, len(rows))
	end := min(start+m.vp.height, len(rows))
	out := rows[start:end]
	for len(out) < m.vp.height {
		out = append(out, nil)
	}
	return out
}

// View is the rows in view as styled text, each padded to the editor's
// width.
func (m Model) View() string {
	var b strings.Builder
	full := m.promptWidth + m.width
	for i, row := range m.Rows() {
		if i > 0 {
			b.WriteByte('\n')
		}
		w := 0
		for _, s := range row {
			text := s.Text
			if sw := draw.Width(text); w+sw > full {
				// A wide character can overflow a row: cut at the edge.
				text = draw.Truncate(text, full-w, "")
			}
			b.WriteString(styled(text, s.Style))
			w += draw.Width(text)
		}
		if w < full {
			b.WriteString(strings.Repeat(" ", full-w))
		}
	}
	return b.String()
}

func styled(s string, st draw.Style) string {
	if s == "" || st == (draw.Style{}) {
		return s
	}
	return draw.SGR(st) + s + "\x1b[m"
}

// Draw draws the rows in view into r.
func (m Model) Draw(r draw.Region) {
	for y, row := range m.Rows() {
		x := 0
		for _, s := range row {
			x += r.Print(x, y, s.Text, s.Style)
		}
	}
}

// Blink is a command starting focused editors' cursors blinking.
func Blink() runtime.Msg { return cursor.StartBlink() }

func (m *Model) deleteSelection() {
	if !m.HasSelection() {
		return
	}
	start, end, _ := m.Selection()
	if start.Row == end.Row {
		line := m.value[start.Row]
		endCol := min(end.Col, len(line))
		startCol := min(start.Col, endCol)
		m.value[start.Row] = append(line[:startCol], line[endCol:]...)
		m.row = start.Row
		m.SetCursorColumn(startCol)
	} else {
		head, tail := m.value[start.Row], m.value[end.Row]
		endCol := min(end.Col, len(tail))
		startCol := min(start.Col, len(head))
		merged := make([]rune, 0, startCol+len(tail)-endCol)
		merged = append(merged, head[:startCol]...)
		merged = append(merged, tail[endCol:]...)
		value := make([][]rune, 0, len(m.value)-(end.Row-start.Row))
		value = append(value, m.value[:start.Row]...)
		value = append(value, merged)
		value = append(value, m.value[end.Row+1:]...)
		m.value = value
		m.row = start.Row
		m.SetCursorColumn(startCol)
	}
	m.ClearSelection()
}

// CopySelection copies the selected text to the clipboard.
func (m *Model) CopySelection() runtime.Cmd {
	if !m.HasSelection() {
		return nil
	}
	text := m.SelectedText()
	return func() runtime.Msg {
		_ = clipboard.WriteAll(text)
		return nil
	}
}

func (m *Model) startKeyboardSelection() {
	if !m.hasSelection {
		m.selAnchor = Position{Row: m.row, Col: m.col}
	}
	m.hasSelection = true
	m.selHead = Position{Row: m.row, Col: m.col}
}

func (m *Model) updateKeyboardSelection() { m.selHead = Position{Row: m.row, Col: m.col} }

// SelectAll selects the whole text.
func (m *Model) SelectAll() {
	if len(m.value) == 0 {
		return
	}
	last := len(m.value) - 1
	m.selAnchor, m.selHead = Position{}, Position{Row: last, Col: len(m.value[last])}
	m.hasSelection = true
}

// ClearSelection drops the selection.
func (m *Model) ClearSelection() {
	m.hasSelection = false
	m.selAnchor, m.selHead = Position{}, Position{}
}

// HasSelection reports whether some text is selected.
func (m Model) HasSelection() bool { return m.hasSelection && m.selAnchor != m.selHead }

// Selection is the selected text's start and end, in order.
func (m Model) Selection() (start, end Position, ok bool) {
	if !m.HasSelection() {
		return Position{}, Position{}, false
	}
	start, end = m.selAnchor, m.selHead
	if end.before(start) {
		start, end = end, start
	}
	return start, end, true
}

// SelectedText is the selected text.
func (m Model) SelectedText() string {
	start, end, ok := m.Selection()
	if !ok {
		return ""
	}
	clampTo := func(v, n int) int { return min(max(v, 0), n) }
	if start.Row == end.Row {
		line := m.value[start.Row]
		return string(line[clampTo(start.Col, len(line)):clampTo(end.Col, len(line))])
	}
	var b strings.Builder
	for row := start.Row; row <= end.Row; row++ {
		line := m.value[row]
		switch row {
		case start.Row:
			b.WriteString(string(line[clampTo(start.Col, len(line)):]))
		case end.Row:
			b.WriteString(string(line[:clampTo(end.Col, len(line))]))
		default:
			b.WriteString(string(line))
		}
		if row < end.Row {
			b.WriteRune('\n')
		}
	}
	return b.String()
}

func (m Model) selectionSpanFor(row, base, length int) (from, to int, ok bool) {
	start, end, active := m.Selection()
	if !active || row < start.Row || row > end.Row {
		return 0, 0, false
	}
	n := len(m.value[row])
	rowFrom, rowTo := 0, n
	if row == start.Row {
		rowFrom = min(max(start.Col, 0), n)
	}
	if row == end.Row {
		rowTo = min(max(end.Col, 0), n)
	}
	from, to = max(rowFrom, base), min(rowTo, base+length)
	if from >= to {
		return 0, 0, false
	}
	return from - base, to - base, true
}

func (m Model) cursorLineNumber() int {
	line := 0
	for i := range m.row {
		line += len(m.wrapped(m.value[i]))
	}
	return line + m.LineInfo().RowOffset
}

func (m Model) totalVisualLines() int {
	n := 0
	for _, line := range m.value {
		n += len(m.wrapped(line))
	}
	return n
}

func (m *Model) recalculateHeight() {
	if !m.DynamicHeight {
		return
	}
	total := m.totalVisualLines()
	h := max(total, m.MinHeight, minHeight)
	if m.MaxHeight > 0 {
		h = min(h, m.MaxHeight)
	}
	if maxOffset := total - h; m.vp.y > maxOffset {
		m.vp.setY(max(0, maxOffset))
	}
	m.SetHeight(h)
}

func (m *Model) atContentLimit() bool {
	if m.MaxContentHeight > 0 {
		return m.totalVisualLines() >= m.MaxContentHeight
	}
	return m.MaxHeight > 0 && len(m.value) >= m.MaxHeight
}

func (m *Model) visualLinesForInsert(lines [][]rune) int {
	if len(lines) == 0 {
		return 0
	}
	current := len(m.wrapped(m.value[m.row]))
	merged := make([]rune, m.col+len(lines[0]))
	copy(merged, m.value[m.row][:m.col])
	copy(merged[m.col:], lines[0])
	if len(lines) == 1 {
		merged = append(merged, m.value[m.row][m.col:]...)
	}
	delta := len(m.wrapped(merged)) - current
	for i := 1; i < len(lines); i++ {
		content := lines[i]
		if i == len(lines)-1 {
			content = append(content, m.value[m.row][m.col:]...)
		}
		delta += len(m.wrapped(content))
	}
	return delta
}

func (m *Model) mergeLineBelow(row int) {
	if row >= len(m.value)-1 {
		return
	}
	m.value[row] = append(m.value[row], m.value[row+1]...)
	for i := row + 1; i < len(m.value)-1; i++ {
		m.value[i] = m.value[i+1]
	}
	m.value = m.value[:len(m.value)-1]
}

func (m *Model) mergeLineAbove(row int) {
	if row <= 0 {
		return
	}
	m.col = len(m.value[row-1])
	m.row--
	m.value[row-1] = append(m.value[row-1], m.value[row]...)
	for i := row; i < len(m.value)-1; i++ {
		m.value[i] = m.value[i+1]
	}
	m.value = m.value[:len(m.value)-1]
}

func (m *Model) splitLine(row, col int) {
	head, tail := m.value[row][:col], slices.Clone(m.value[row][col:])
	m.value = append(m.value[:row+1], m.value[row:]...)
	m.value[row] = head
	m.value[row+1] = tail
	m.col = 0
	m.row++
}
