// Package textinput is a one-line text field: a prompt, the text scrolled
// sideways to keep the cursor in view, a placeholder while empty, and an
// optional password echo.
package textinput

import (
	"slices"
	"strings"
	"unicode"

	"github.com/atotto/clipboard"

	"github.com/jim-ww/kage/ui/cursor"
	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/key"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/runtime"
)

// EchoMode is how the text shows.
type EchoMode int

const (
	// EchoNormal shows the text as typed.
	EchoNormal EchoMode = iota
	// EchoPassword shows an EchoCharacter per column.
	EchoPassword
	// EchoNone shows nothing.
	EchoNone
)

// KeyMap is the field's editing keys.
type KeyMap struct {
	CharacterForward        key.Binding
	CharacterBackward       key.Binding
	WordForward             key.Binding
	WordBackward            key.Binding
	DeleteWordBackward      key.Binding
	DeleteWordForward       key.Binding
	DeleteAfterCursor       key.Binding
	DeleteBeforeCursor      key.Binding
	DeleteCharacterBackward key.Binding
	DeleteCharacterForward  key.Binding
	LineStart               key.Binding
	LineEnd                 key.Binding
	Paste                   key.Binding
}

// DefaultKeyMap is the emacs-like editing keys.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		CharacterForward:        key.NewBinding(key.WithKeys("right", "ctrl+f")),
		CharacterBackward:       key.NewBinding(key.WithKeys("left", "ctrl+b")),
		WordForward:             key.NewBinding(key.WithKeys("alt+right", "ctrl+right", "alt+f")),
		WordBackward:            key.NewBinding(key.WithKeys("alt+left", "ctrl+left", "alt+b")),
		DeleteWordBackward:      key.NewBinding(key.WithKeys("alt+backspace", "ctrl+w", "ctrl+backspace")),
		DeleteWordForward:       key.NewBinding(key.WithKeys("alt+delete", "alt+d", "ctrl+delete")),
		DeleteAfterCursor:       key.NewBinding(key.WithKeys("ctrl+k")),
		DeleteBeforeCursor:      key.NewBinding(key.WithKeys("ctrl+u")),
		DeleteCharacterBackward: key.NewBinding(key.WithKeys("backspace", "shift+backspace", "ctrl+h")),
		DeleteCharacterForward:  key.NewBinding(key.WithKeys("delete", "ctrl+d")),
		LineStart:               key.NewBinding(key.WithKeys("home", "ctrl+a")),
		LineEnd:                 key.NewBinding(key.WithKeys("end", "ctrl+e")),
		Paste:                   key.NewBinding(key.WithKeys("ctrl+v")),
	}
}

// StyleState is the field's styles in one focus state.
type StyleState struct {
	Text        draw.Style
	Placeholder draw.Style
	Prompt      draw.Style
}

// Styles is the field's styles, focused and not, and its cursor's colour.
type Styles struct {
	Focused     StyleState
	Blurred     StyleState
	CursorColor draw.Color
}

// DefaultStyles are styles for a dark terminal.
func DefaultStyles() Styles {
	grey, light := draw.Indexed(240), draw.Basic(7)
	return Styles{
		Focused: StyleState{
			Placeholder: draw.Style{Fg: grey},
			Prompt:      draw.Style{Fg: light},
		},
		Blurred: StyleState{
			Placeholder: draw.Style{Fg: grey},
			Prompt:      draw.Style{Fg: light},
			Text:        draw.Style{Fg: light},
		},
		CursorColor: light,
	}
}

// pasteMsg is the clipboard's text, read for the paste key.
type pasteMsg string

// Model is one text field.
type Model struct {
	Prompt        string
	Placeholder   string
	EchoMode      EchoMode
	EchoCharacter rune
	// CharLimit caps the text's length in runes (0: none).
	CharLimit int
	KeyMap    KeyMap

	styles Styles
	cursor cursor.Model
	width  int
	value  []rune
	focus  bool
	pos    int
	// offset and offsetRight are the runes of value in view when it's
	// wider than the field.
	offset, offsetRight int
}

// New is an empty, unfocused field.
func New() Model {
	m := Model{
		Prompt:        "> ",
		EchoCharacter: '*',
		styles:        DefaultStyles(),
		cursor:        cursor.New(),
		KeyMap:        DefaultKeyMap(),
	}
	m.cursor.Style = draw.Style{Fg: m.styles.CursorColor}
	return m
}

// Styles is the field's styles.
func (m Model) Styles() Styles { return m.styles }

// SetStyles sets the field's styles.
func (m *Model) SetStyles(s Styles) {
	m.styles = s
	m.cursor.Style = draw.Style{Fg: s.CursorColor}
}

// Width is the columns the text gets, past the prompt.
func (m Model) Width() int { return m.width }

// SetWidth sets the columns the text gets, past the prompt.
func (m *Model) SetWidth(w int) { m.width = w }

// SetValue replaces the text (tabs and newlines become spaces).
func (m *Model) SetValue(s string) {
	m.setValue(sanitize([]rune(s)))
}

func (m *Model) setValue(runes []rune) {
	empty := len(m.value) == 0
	if m.CharLimit > 0 && len(runes) > m.CharLimit {
		m.value = runes[:m.CharLimit]
	} else {
		m.value = runes
	}
	if (m.pos == 0 && empty) || m.pos > len(m.value) {
		m.SetCursor(len(m.value))
	}
	m.handleOverflow()
}

// Value is the text.
func (m Model) Value() string { return string(m.value) }

// Position is the cursor's index in the text, in runes.
func (m Model) Position() int { return m.pos }

// SetCursor moves the cursor to rune pos.
func (m *Model) SetCursor(pos int) {
	m.pos = min(max(pos, 0), len(m.value))
	m.handleOverflow()
}

// CursorStart moves the cursor to the start.
func (m *Model) CursorStart() { m.SetCursor(0) }

// CursorEnd moves the cursor to the end.
func (m *Model) CursorEnd() { m.SetCursor(len(m.value)) }

// Focused reports whether the field takes input.
func (m Model) Focused() bool { return m.focus }

// Focus makes the field take input; its cursor's blink is the command.
func (m *Model) Focus() runtime.Cmd {
	m.focus = true
	return m.cursor.Focus()
}

// Blur stops the field taking input.
func (m *Model) Blur() {
	m.focus = false
	m.cursor.Blur()
}

// Reset empties the field.
func (m *Model) Reset() {
	m.value = nil
	m.SetCursor(0)
}

// Blink is a command starting focused fields' cursors blinking.
func Blink() runtime.Msg { return cursor.StartBlink() }

// sanitize is text as the field holds it: tabs, CRs and newlines as
// spaces, other control characters dropped.
func sanitize(runes []rune) []rune {
	out := make([]rune, 0, len(runes))
	for _, r := range runes {
		switch {
		case r == unicode.ReplacementChar:
		case r == '\t', r == '\r', r == '\n':
			out = append(out, ' ')
		case unicode.IsControl(r):
		default:
			out = append(out, r)
		}
	}
	return out
}

func (m *Model) insert(v []rune) {
	paste := sanitize(v)
	avail := 0
	if m.CharLimit > 0 {
		avail = m.CharLimit - len(m.value)
		if avail <= 0 {
			return
		}
		if avail < len(paste) {
			paste = paste[:avail]
		}
	}
	head := slices.Clone(m.value[:m.pos])
	tail := slices.Clone(m.value[m.pos:])
	head = append(head, paste...)
	m.pos += len(paste)
	m.setValue(append(head, tail...))
}

func runeWidth(r rune) int { return draw.Width(string(r)) }

// handleOverflow scrolls the text so the cursor stays in view.
func (m *Model) handleOverflow() {
	if m.width <= 0 || draw.Width(string(m.value)) <= m.width {
		m.offset = 0
		m.offsetRight = len(m.value)
		return
	}
	m.offsetRight = min(m.offsetRight, len(m.value))
	if m.pos < m.offset {
		m.offset = m.pos
		w, i := 0, 0
		runes := m.value[m.offset:]
		for i < len(runes) && w <= m.width {
			w += runeWidth(runes[i])
			if w <= m.width+1 {
				i++
			}
		}
		m.offsetRight = m.offset + i
	} else if m.pos >= m.offsetRight {
		m.offsetRight = m.pos
		w := 0
		runes := m.value[:m.offsetRight]
		i := len(runes) - 1
		for i > 0 && w < m.width {
			w += runeWidth(runes[i])
			if w <= m.width {
				i--
			}
		}
		m.offset = m.offsetRight - (len(runes) - 1 - i)
	}
}

func (m *Model) deleteBeforeCursor() {
	m.value = m.value[m.pos:]
	m.offset = 0
	m.SetCursor(0)
}

func (m *Model) deleteAfterCursor() {
	m.value = m.value[:m.pos]
	m.SetCursor(len(m.value))
}

func (m *Model) deleteWordBackward() {
	if m.pos == 0 || len(m.value) == 0 {
		return
	}
	if m.EchoMode != EchoNormal {
		m.deleteBeforeCursor()
		return
	}
	oldPos := m.pos
	m.SetCursor(m.pos - 1)
	for unicode.IsSpace(m.value[m.pos]) {
		if m.pos <= 0 {
			break
		}
		m.SetCursor(m.pos - 1)
	}
	for m.pos > 0 {
		if !unicode.IsSpace(m.value[m.pos]) {
			m.SetCursor(m.pos - 1)
		} else {
			if m.pos > 0 {
				m.SetCursor(m.pos + 1)
			}
			break
		}
	}
	if oldPos > len(m.value) {
		m.value = m.value[:m.pos]
	} else {
		m.value = append(m.value[:m.pos], m.value[oldPos:]...)
	}
}

func (m *Model) deleteWordForward() {
	if m.pos >= len(m.value) || len(m.value) == 0 {
		return
	}
	if m.EchoMode != EchoNormal {
		m.deleteAfterCursor()
		return
	}
	oldPos, end := m.pos, m.pos
	for end < len(m.value) && unicode.IsSpace(m.value[end]) {
		end++
	}
	for end < len(m.value) && !unicode.IsSpace(m.value[end]) {
		end++
	}
	m.value = append(m.value[:oldPos], m.value[end:]...)
	m.SetCursor(oldPos)
}

func (m *Model) wordBackward() {
	if m.pos == 0 || len(m.value) == 0 {
		return
	}
	if m.EchoMode != EchoNormal {
		m.CursorStart()
		return
	}
	i := m.pos - 1
	for i >= 0 && unicode.IsSpace(m.value[i]) {
		m.SetCursor(m.pos - 1)
		i--
	}
	for i >= 0 && !unicode.IsSpace(m.value[i]) {
		m.SetCursor(m.pos - 1)
		i--
	}
}

func (m *Model) wordForward() {
	if m.pos >= len(m.value) || len(m.value) == 0 {
		return
	}
	if m.EchoMode != EchoNormal {
		m.CursorEnd()
		return
	}
	i := m.pos
	for i < len(m.value) && unicode.IsSpace(m.value[i]) {
		m.SetCursor(m.pos + 1)
		i++
	}
	for i < len(m.value) && !unicode.IsSpace(m.value[i]) {
		m.SetCursor(m.pos + 1)
		i++
	}
}

func (m Model) echo(v string) string {
	switch m.EchoMode {
	case EchoPassword:
		return strings.Repeat(string(m.EchoCharacter), draw.Width(v))
	case EchoNone:
		return ""
	}
	return v
}

// Update edits the text on a key press or paste, while focused, and
// blinks the cursor.
func (m Model) Update(msg runtime.Msg) (Model, runtime.Cmd) {
	if !m.focus {
		return m, nil
	}
	oldPos := m.pos
	switch msg := msg.(type) {
	case keyname.Key:
		km := m.KeyMap
		switch {
		case key.Matches(msg, km.DeleteWordBackward):
			m.deleteWordBackward()
		case key.Matches(msg, km.DeleteCharacterBackward):
			if len(m.value) > 0 {
				m.value = append(m.value[:max(0, m.pos-1)], m.value[m.pos:]...)
				if m.pos > 0 {
					m.SetCursor(m.pos - 1)
				}
			}
		case key.Matches(msg, km.WordBackward):
			m.wordBackward()
		case key.Matches(msg, km.CharacterBackward):
			if m.pos > 0 {
				m.SetCursor(m.pos - 1)
			}
		case key.Matches(msg, km.WordForward):
			m.wordForward()
		case key.Matches(msg, km.CharacterForward):
			if m.pos < len(m.value) {
				m.SetCursor(m.pos + 1)
			}
		case key.Matches(msg, km.LineStart):
			m.CursorStart()
		case key.Matches(msg, km.DeleteCharacterForward):
			if len(m.value) > 0 && m.pos < len(m.value) {
				m.value = slices.Delete(m.value, m.pos, m.pos+1)
			}
		case key.Matches(msg, km.LineEnd):
			m.CursorEnd()
		case key.Matches(msg, km.DeleteAfterCursor):
			m.deleteAfterCursor()
		case key.Matches(msg, km.DeleteBeforeCursor):
			m.deleteBeforeCursor()
		case key.Matches(msg, km.Paste):
			return m, readClipboard
		case key.Matches(msg, km.DeleteWordForward):
			m.deleteWordForward()
		default:
			m.insert([]rune(msg.Text))
		}
	case event.Paste:
		m.insert([]rune(msg.Content))
	case pasteMsg:
		m.insert([]rune(msg))
	}
	var cmd runtime.Cmd
	m.cursor, cmd = m.cursor.Update(msg)
	if oldPos != m.pos && m.cursor.Mode() == cursor.Blink {
		m.cursor.Hidden = false
		cmd = m.cursor.BlinkCmd()
	}
	m.handleOverflow()
	return m, cmd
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

func (m Model) active() StyleState {
	if m.focus {
		return m.styles.Focused
	}
	return m.styles.Blurred
}

// Spans is the field as drawn, left to right: prompt, text with the cursor
// cell, padding to the width.
func (m Model) Spans() []Span {
	st := m.active()
	prompt := Span{m.Prompt, st.Prompt}
	if len(m.value) == 0 && m.Placeholder != "" {
		return append([]Span{prompt}, m.placeholderSpans()...)
	}
	cur := m.cursor
	cur.TextStyle = st.Text
	value := m.value[m.offset:m.offsetRight]
	pos := max(0, m.pos-m.offset)
	spans := []Span{prompt, {m.echo(string(value[:pos])), st.Text}}
	valWidth := draw.Width(string(value))
	cursorExtra := 1
	if pos < len(value) {
		cursorExtra = 0
		spans = append(spans, Span{m.echo(string(value[pos])), cur.CellStyle()},
			Span{m.echo(string(value[pos+1:])), st.Text})
	} else {
		spans = append(spans, Span{" ", cur.CellStyle()})
	}
	if m.width > 0 && valWidth <= m.width {
		pad := max(0, m.width+1-valWidth-cursorExtra)
		spans = append(spans, Span{strings.Repeat(" ", pad), st.Text})
	}
	return spans
}

func (m Model) placeholderSpans() []Span {
	st := m.active()
	cur := m.cursor
	cur.TextStyle = st.Placeholder
	runes := []rune(m.Placeholder)
	p := make([]rune, max(m.width+1, len(runes)))
	copy(p, runes)
	spans := []Span{{string(p[:1]), cur.CellStyle()}}
	if m.width < 1 && len(runes) <= 1 {
		return spans
	}
	if m.width > 0 {
		minWidth := draw.Width(m.Placeholder)
		avail := m.width - minWidth + 1
		if avail < 0 {
			minWidth += avail
			avail = 0
		}
		return append(spans, Span{string(p[1:minWidth]), st.Placeholder},
			Span{strings.Repeat(" ", avail), st.Placeholder})
	}
	return append(spans, Span{string(p[1:]), st.Placeholder})
}

// View is the field as styled text.
func (m Model) View() string {
	var b strings.Builder
	for _, s := range m.Spans() {
		b.WriteString(Styled(s.Text, s.Style))
	}
	return b.String()
}

// Styled is s in st, as an escape-coded string.
func Styled(s string, st draw.Style) string {
	if s == "" || st == (draw.Style{}) {
		return s
	}
	return draw.SGR(st) + s + "\x1b[m"
}

// Draw draws the field at the start of r's first row, returning the
// columns it took.
func (m Model) Draw(r draw.Region) int {
	x := 0
	for _, s := range m.Spans() {
		x += r.Print(x, 0, s.Text, s.Style)
	}
	return x
}
