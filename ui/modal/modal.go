// Package modal is one overlay system for the UI: a Stack of
// Modals, each a frame (a title, a body, a row of hints) around a
// Component - a text input, a yes/no question, a calendar, tabs of other
// components, anything implementing the interface. The Stack routes all
// input to the top modal, draws it, and hands its result back through the
// modal's OnSubmit, so the program embedding it only says what to show and
// what to do with the answer.
//
// Everything works with the keyboard alone and with the mouse alone: the
// hint row's hints are buttons that send their key when clicked, esc (and
// its always-shown hint, and a click outside) closes, and components take
// both keys and clicks. And it's built for small terminals: title and hints
// sit in the frame's border, the border goes away when space is short, and
// a body taller than the space scrolls.
//
// It knows nothing about the program embedding it beyond the H type its
// callbacks receive (the program's model, typically a pointer to it).
package modal

import (
	"reflect"
	"strconv"
	"strings"
	"unicode"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/runtime"

	"github.com/jim-ww/kage/ui/ansi"
	"github.com/jim-ww/kage/ui/sty"

	"github.com/jim-ww/kage/ui/zone"
)

// Component is what a modal shows. Update gets every message meant for it
// - keys, mouse, paste, and the program's other messages (a text input's
// cursor blink) - and says through its Outcome whether it's done.
type Component interface {
	Update(msg runtime.Msg) (runtime.Cmd, Outcome)
	View() string
}

// Optional Component interfaces.
type (
	// Sizer is told the space its View has: width columns, height rows.
	Sizer interface{ SetSize(width, height int) }
	// Hinter lists the keys it takes, most important first, for the hint
	// row (which adds esc itself).
	Hinter interface{ Hints() []Hint }
	// Binder is given the zone manager and a zone ID prefix of its own,
	// to mark what it draws for mouse hit-testing.
	Binder interface {
		Bind(z *zone.Manager, id string)
	}
	// Focuser takes focus when its modal (or its tab) is showing.
	Focuser interface {
		Focus() runtime.Cmd
		Blur()
	}
	// Widther says how wide it would like to be; the frame is otherwise as
	// wide as the body's View.
	Widther interface{ PreferredWidth() int }
	// Cursorer says which line of its View has the cursor, kept in view
	// when the body scrolls; -1 for none.
	Cursorer interface{ CursorLine() int }
	// Busier is busy with something it started that can't be walked away
	// from: while it is, esc and a click outside don't close its modal.
	Busier interface{ Busy() bool }
)

// Outcome is what a Component's Update says about the modal: keep going
// (the zero value), submit a value, or cancel.
type Outcome struct {
	kind  outcomeKind
	value any
}

type outcomeKind int

const (
	keepGoing outcomeKind = iota
	submitted
	canceled
	acted
)

// Continue keeps the modal open.
var Continue = Outcome{}

// Submit closes the modal and hands value to its OnSubmit.
func Submit(value any) Outcome { return Outcome{kind: submitted, value: value} }

// Cancel closes the modal as esc does.
func Cancel() Outcome { return Outcome{kind: canceled} }

// Acted is the value an Act outcome acts with - for a component wrapping
// another, to handle some of its actions itself.
func (o Outcome) Acted() (any, bool) { return o.value, o.kind == acted }

// Act hands value to the modal's OnAct and keeps it open: an action taken
// from inside it (copy this, toggle that), as opposed to its answer.
func Act(value any) Outcome { return Outcome{kind: acted, value: value} }

// Hint is one entry of the hint row: a key and what it does. Clicking it
// sends Key to the modal as if pressed, so every key shown is also a
// button.
type Hint struct {
	Key   keyname.Key
	Label string
}

// KeyHint is a Hint for key, labeled label.
func KeyHint(key keyname.Key, label string) Hint { return Hint{Key: key, Label: label} }

// Modal is one overlay: Body in a frame titled Title.
type Modal[H any] struct {
	// ID, if set, finds the modal again (Stack.Find) - to update it when
	// something it shows changes, or close it when an answer it waits on
	// arrives.
	ID    string
	Title string
	Body  Component
	// MaxWidth caps the frame's width (0: 60 columns); it's never wider
	// than the space it's shown in.
	MaxWidth int
	// Fill makes it a screen rather than a dialog: all the space it's shown
	// in, whatever its body asks for, with no border - a top row of "‹",
	// which closes it, its title and, for a Tabs body, the tabs; the body;
	// the hint row. For something read, browsed or set up, rather than
	// answered.
	Fill bool
	// OnSubmit gets the value the body submitted, after the modal closed.
	OnSubmit func(h H, value any) runtime.Cmd
	// OnCancel, if set, runs when the modal is closed without a value.
	OnCancel func(h H) runtime.Cmd
	// OnAct gets the values the body acts with (see Act); the modal stays
	// open.
	OnAct func(h H, value any) runtime.Cmd

	scroll int // first body line shown, when the body is taller than the space
	width  int // outer width, fixed when shown or resized - see sizeTop
}

const defaultMaxWidth = 60

// Styles are the frame's styles.
type Styles struct {
	Border    sty.Style
	Title     sty.Style
	HintKey   sty.Style
	HintLabel sty.Style
	HintHover sty.Style
}

// DefaultStyles are plain, theme-agnostic styles.
func DefaultStyles() Styles {
	return Styles{
		Border:    sty.NewStyle().Faint(true),
		Title:     sty.NewStyle().Bold(true),
		HintKey:   sty.NewStyle().Bold(true),
		HintLabel: sty.NewStyle().Faint(true),
		HintHover: sty.NewStyle().Reverse(true),
	}
}

// Stack holds the open modals, the top one receiving input. The zero value
// is usable; set Zone for mouse support.
type Stack[H any] struct {
	Zone   *zone.Manager
	ID     string  // zone ID prefix; "modal" if empty
	Styles *Styles // DefaultStyles if nil
	// Mark, when set, is told where each image marker (ansi.ImageMarker)
	// in a body laid out from its View lands, and the modal's frame.
	Mark func(x, y, id int, frame draw.Rect)

	modals        []*Modal[H]
	width, height int
	hoverHint     int // index into the top modal's hints under the pointer, or -1
	// memo keeps bodies' views for one frame (see Frame); shared by the
	// stack's copies made while it's drawn.
	memo *viewMemo
}

// viewMemo is bodies' views while a frame is drawn.
type viewMemo struct {
	on    bool
	views map[Component]string
}

// Frame runs draw with each body's view taken once: a frame asks for it
// for its layout, its rows, its hints and its drawing, and nothing changes
// a body while it's drawn.
func (s *Stack[H]) Frame(draw func()) {
	if s.memo == nil {
		s.memo = &viewMemo{views: map[Component]string{}}
	}
	s.memo.on = true
	defer func() {
		s.memo.on = false
		clear(s.memo.views)
	}()
	draw()
}

// bodyView is body's view, from the frame's memo while one is drawn.
func (s *Stack[H]) bodyView(body Component) string {
	if s.memo == nil || !s.memo.on || !reflect.TypeOf(body).Comparable() {
		return body.View()
	}
	v, ok := s.memo.views[body]
	if !ok {
		v = body.View()
		s.memo.views[body] = v
	}
	return v
}

var (
	escKey     = keyname.Key{Code: keyname.KeyEscape}
	scrollUp   = keyname.Key{Code: 'u', Mod: keyname.ModCtrl}
	scrollDown = keyname.Key{Code: 'd', Mod: keyname.ModCtrl}
)

// Open reports whether any modal is open.
func (s Stack[H]) Open() bool { return len(s.modals) > 0 }

// Top is the modal receiving input, or nil.
func (s Stack[H]) Top() *Modal[H] {
	if len(s.modals) == 0 {
		return nil
	}
	return s.modals[len(s.modals)-1]
}

// Find is the topmost open modal with id, or nil.
func (s Stack[H]) Find(id string) *Modal[H] {
	for i := len(s.modals) - 1; i >= 0; i-- {
		if s.modals[i].ID == id {
			return s.modals[i]
		}
	}
	return nil
}

// Remove closes the modal with id wherever it is in the stack, without
// running its callbacks - when what it shows is gone.
func (s *Stack[H]) Remove(id string) runtime.Cmd {
	for i := len(s.modals) - 1; i >= 0; i-- {
		if s.modals[i].ID != id {
			continue
		}
		if i == len(s.modals)-1 {
			return s.Close()
		}
		s.modals = append(s.modals[:i], s.modals[i+1:]...)
		return nil
	}
	return nil
}

// Push opens m on top of whatever is open.
func (s *Stack[H]) Push(m *Modal[H]) runtime.Cmd {
	if top := s.Top(); top != nil {
		if f, ok := top.Body.(Focuser); ok {
			f.Blur()
		}
	}
	s.modals = append(s.modals, m)
	s.hoverHint = -1
	if b, ok := m.Body.(Binder); ok && s.Zone != nil {
		b.Bind(s.Zone, s.id()+"-"+strconv.Itoa(len(s.modals)))
	}
	s.sizeTop()
	if f, ok := m.Body.(Focuser); ok {
		return f.Focus()
	}
	return nil
}

// Close closes the top modal without running its callbacks.
func (s *Stack[H]) Close() runtime.Cmd {
	if len(s.modals) == 0 {
		return nil
	}
	s.modals = s.modals[:len(s.modals)-1]
	s.hoverHint = -1
	if top := s.Top(); top != nil {
		s.sizeTop()
		if f, ok := top.Body.(Focuser); ok {
			return f.Focus()
		}
	}
	return nil
}

// Size is the space modals are shown in.
func (s Stack[H]) Size() (width, height int) { return s.width, s.height }

// Screen reports whether a screen (Fill) is open, on top or under a
// dialog opened from it.
func (s Stack[H]) Screen() bool {
	for _, m := range s.modals {
		if m.Fill {
			return true
		}
	}
	return false
}

// SetSize is the space modals are shown in.
func (s *Stack[H]) SetSize(width, height int) {
	s.width, s.height = width, height
	s.sizeTop()
}

func (s *Stack[H]) id() string {
	if s.ID == "" {
		return "modal"
	}
	return s.ID
}

func (s *Stack[H]) styles() Styles {
	if s.Styles == nil {
		return DefaultStyles()
	}
	return *s.Styles
}

// Update routes msg to the top modal. Input - keys, mouse, paste - is
// consumed (true): nothing under a modal sees it. Anything else also
// reaches the program, which still has to handle its own messages.
func (s *Stack[H]) Update(h H, msg runtime.Msg) (runtime.Cmd, bool) {
	top := s.Top()
	if top == nil {
		return nil, false
	}
	busy := false
	if b, ok := top.Body.(Busier); ok {
		busy = b.Busy()
	}
	switch msg := msg.(type) {
	case keyname.Key:
		if busy && msg.String() == escKey.String() {
			return nil, true
		}
		return s.key(h, top, msg), true
	case event.MouseClick:
		if msg.Button != event.MouseLeft {
			return nil, true
		}
		if i := s.hintAt(msg); i >= 0 {
			hints, _ := s.hints(top)
			return s.key(h, top, hints[i].Key), true
		}
		if s.Zone != nil && top.Fill && !busy && s.Zone.Get(s.backID()).InBounds(msg) {
			return s.finish(h, Cancel()), true
		}
		// Outside the frame closes - when where the frame is is known: a
		// click can land before a fresh frame's zone is recorded.
		if s.Zone != nil {
			if z := s.Zone.Get(s.frameID()); !busy && !z.IsZero() && !z.InBounds(msg) {
				return s.finish(h, Cancel()), true
			}
		}
		return s.body(h, top, msg), true
	case event.MouseMotion:
		s.hoverHint = s.hintAt(msg)
		return s.body(h, top, msg), true
	case event.MouseWheel:
		if s.overflows(top) {
			if msg.Button == event.MouseWheelUp {
				s.scrollBy(top, -1)
			} else if msg.Button == event.MouseWheelDown {
				s.scrollBy(top, 1)
			}
			return nil, true
		}
		return s.body(h, top, msg), true
	case event.MouseMsg, event.Paste:
		return s.body(h, top, msg), true
	}
	cmd, outcome := top.Body.Update(msg)
	return runtime.Batch(cmd, s.finish(h, outcome)), false
}

func (s *Stack[H]) key(h H, top *Modal[H], msg keyname.Key) runtime.Cmd {
	switch {
	case msg.String() == escKey.String():
		return s.finish(h, Cancel())
	case s.overflows(top) && msg.String() == scrollUp.String():
		s.scrollBy(top, -s.bodyHeight()/2)
		return nil
	case s.overflows(top) && msg.String() == scrollDown.String():
		s.scrollBy(top, s.bodyHeight()/2)
		return nil
	}
	return s.body(h, top, msg)
}

func (s *Stack[H]) body(h H, top *Modal[H], msg runtime.Msg) runtime.Cmd {
	cmd, outcome := top.Body.Update(msg)
	if c, ok := top.Body.(Cursorer); ok && s.overflows(top) && c.CursorLine() >= 0 {
		line, height := c.CursorLine(), s.bodyHeight()
		switch {
		case line < top.scroll:
			top.scroll = line
		case line >= top.scroll+height:
			top.scroll = line - height + 1
		}
	}
	return runtime.Batch(cmd, s.finish(h, outcome))
}

// finish closes the top modal on a submit or cancel and runs its callback
// - after closing, so the callback can open another modal.
func (s *Stack[H]) finish(h H, o Outcome) runtime.Cmd {
	top := s.Top()
	switch o.kind {
	case keepGoing:
		return nil
	case acted:
		if top.OnAct != nil {
			return top.OnAct(h, o.value)
		}
		return nil
	}
	focus := s.Close()
	switch {
	case o.kind == submitted && top.OnSubmit != nil:
		return runtime.Batch(focus, top.OnSubmit(h, o.value))
	case o.kind == canceled && top.OnCancel != nil:
		return runtime.Batch(focus, top.OnCancel(h))
	}
	return focus
}

// ── Layout ──────────────────────────────────────────────────────────────

// bordered reports whether the top modal is drawn in a border, which a
// screen never is and a dialog is where there's room: without it, the
// frame is a title row, the body and the hint row, edge to edge.
func (s *Stack[H]) bordered() bool { return s.width >= 30 && s.height >= 8 && !s.screen() }

// screen reports whether the top modal is a screen (Fill).
func (s *Stack[H]) screen() bool {
	top := s.Top()
	return top != nil && top.Fill
}

func (s *Stack[H]) chrome() (cols, rows int) {
	switch {
	case s.bordered():
		return 4, 2 // "│ " … " │"; title and hints sit in the border rows
	case s.screen() && s.width >= 30:
		return 2, 2 // a column of margin either side
	}
	return 0, 2
}

// margin is the columns left of the top modal's rows, within its frame.
func (s *Stack[H]) margin() int {
	if s.bordered() {
		return 2
	}
	cols, _ := s.chrome()
	return cols / 2
}

func (s *Stack[H]) backID() string { return s.id() + "-back" }

// titleRow is the top modal's title row as it's shown, within width: a
// screen's starts with its clickable "‹" and ends with its tabs.
func (s *Stack[H]) titleRow(top *Modal[H], width int) string {
	st := s.styles()
	if !top.Fill {
		return st.Title.Render(ansi.Truncate(top.Title, max(1, width-2), "…"))
	}
	back := st.HintKey.Render("‹")
	if s.Zone != nil {
		back = s.Zone.Mark(s.backID(), back)
	}
	row := back + " " + st.Title.Render(top.Title)
	if t, ok := top.Body.(tabbed); ok {
		row += "   " + t.asTabs().TitleRow()
	}
	return row
}

func (s *Stack[H]) bodyHeight() int {
	_, rows := s.chrome()
	return max(1, s.height-rows)
}

// frameWidth is the top modal's outer width: wide enough for its body (or
// what the body asks for) and its title, within MaxWidth and the space.
func (s *Stack[H]) frameWidth(m *Modal[H]) int {
	cols, _ := s.chrome()
	if !s.bordered() || m.Fill {
		return max(1, s.width)
	}
	limit := m.MaxWidth
	if limit <= 0 {
		limit = defaultMaxWidth
	}
	want := 0
	if w, ok := m.Body.(Widther); ok {
		want = w.PreferredWidth()
	} else {
		want = sty.Width(s.bodyView(m.Body))
	}
	// Wide enough for its hints too, where the space allows: dropping
	// them is for small screens, not for short bodies.
	hints, kept := s.hints(m)
	want = max(want, sty.Width(m.Title)+4, sty.Width(ansi.Strip(s.hintRow(hints, kept, 1<<16)))+2, 20)
	return max(1, min(want+cols, limit, s.width))
}

// sizeTop fits the top modal to the space. Its width is decided here, not
// on every draw: what it's wide for (its hints, say) changes as it's used -
// another tab - and a frame resizing then would move what's under the
// pointer.
func (s *Stack[H]) sizeTop() {
	top := s.Top()
	if top == nil {
		return
	}
	if t, ok := top.Body.(tabbed); ok {
		t.asTabs().Inline = top.Fill // a screen's tabs are on its title row
	}
	top.width = s.frameWidth(top)
	if sz, ok := top.Body.(Sizer); ok {
		cols, _ := s.chrome()
		sz.SetSize(max(1, top.width-cols), s.bodyHeight())
		// How wide a body wants to be can depend on how tall it may be
		// (Columns): asked again now that it knows.
		if w := s.frameWidth(top); w != top.width {
			top.width = w
			sz.SetSize(max(1, w-cols), s.bodyHeight())
		}
	}
	s.scrollBy(top, 0)
}

func (s *Stack[H]) overflows(m *Modal[H]) bool {
	return max(1, s.rows(m.Body)) > s.bodyHeight()
}

func (s *Stack[H]) scrollBy(m *Modal[H], n int) {
	lines := max(1, s.rows(m.Body))
	m.scroll = max(0, min(m.scroll+n, lines-s.bodyHeight()))
}

// rows is bodyRows, the view taken from the frame's memo.
func (s *Stack[H]) rows(body Component) int {
	if d := drawerOf(body); d != nil {
		return d.Rows()
	}
	view := s.bodyView(body)
	if view == "" {
		return 0
	}
	return strings.Count(view, "\n") + 1
}

// bodyRows is how many rows body takes: none for an empty one.
func bodyRows(body Component) int {
	if d := drawerOf(body); d != nil {
		return d.Rows()
	}
	view := body.View()
	if view == "" {
		return 0
	}
	return strings.Count(view, "\n") + 1
}

// ── View ────────────────────────────────────────────────────────────────

func (s *Stack[H]) frameID() string { return s.id() + "-frame" }

func (s *Stack[H]) hintID(i int) string { return s.id() + "-hint-" + strconv.Itoa(i) }

// hints is the top modal's hint row: its body's, then scrolling's when the
// body overflows, then esc. kept is how many of the last are never dropped
// for space: esc, so the modal can always be closed, and scrolling, the
// only way to the rest of an overflowing body.
func (s *Stack[H]) hints(m *Modal[H]) (hints []Hint, kept int) {
	if h, ok := m.Body.(Hinter); ok {
		hints = append(hints, h.Hints()...)
	}
	kept = 1
	if s.overflows(m) {
		hints = append(hints, KeyHint(scrollDown, "scroll"))
		kept = 2
	}
	if b, ok := m.Body.(Busier); ok && b.Busy() {
		return hints, min(kept-1, len(hints)) // nothing closes it while busy
	}
	return append(hints, KeyHint(escKey, "close")), kept
}

func (s *Stack[H]) hintAt(msg event.MouseMsg) int {
	if s.Zone == nil || s.Top() == nil {
		return -1
	}
	hints, _ := s.hints(s.Top())
	for i := range hints {
		if s.Zone.Get(s.hintID(i)).InBounds(msg) {
			return i
		}
	}
	return -1
}

// hintRow renders as many of hints as fit in width, keeping the last kept
// whatever happens: the others are dropped from their end, least important
// first.
func (s *Stack[H]) hintRow(hints []Hint, kept int, width int) string {
	st := s.styles()
	short := false // keys only, when even the kept hints don't fit
	render := func(i int) string {
		h := hints[i]
		key := keyName(h.Key)
		text, plain := KeyLabel(key, h.Label, st.HintKey, st.HintLabel)
		if short {
			text, plain = st.HintKey.Render(key), key
		}
		if i == s.hoverHint {
			text = st.HintHover.Render(plain)
		}
		if s.Zone != nil {
			text = s.Zone.Mark(s.hintID(i), text)
		}
		return text
	}
	sep := "  "
	first := len(hints) - kept
	var tail []string
	used := 0
	for _, short = range []bool{false, true} {
		tail, used = nil, 0
		for i := first; i < len(hints); i++ {
			tail = append(tail, render(i))
			used += sty.Width(tail[len(tail)-1]) + sty.Width(sep)
		}
		if used-sty.Width(sep) <= width {
			break
		}
	}
	var parts []string
	for i := range first {
		part := render(i)
		if used+sty.Width(part)+sty.Width(sep) > width+sty.Width(sep) {
			break
		}
		parts = append(parts, part)
		used += sty.Width(part) + sty.Width(sep)
	}
	return strings.Join(append(parts, tail...), sep)
}

// View draws the top modal, centered in the space set by SetSize.
func (s *Stack[H]) View() string {
	top := s.Top()
	if top == nil {
		return ""
	}
	st := s.styles()
	width := top.width
	cols, _ := s.chrome()
	inner := max(1, width-cols)

	var body []string // none at all for an empty body: a question needing no detail
	if view := s.bodyView(top.Body); view != "" {
		body = strings.Split(view, "\n")
	}
	if len(body) > s.bodyHeight() {
		end := min(len(body), top.scroll+s.bodyHeight())
		body = body[top.scroll:end]
	}
	for top.Fill && len(body) < s.bodyHeight() {
		body = append(body, "")
	}
	title := s.titleRow(top, inner)
	hintList, kept := s.hints(top)
	hintWidth := inner
	if s.bordered() {
		hintWidth = inner - 2 // what the border's corner dashes leave
	}
	hints := s.hintRow(hintList, kept, max(1, hintWidth))

	var lines []string
	if s.bordered() {
		edge := func(left, text, right string) string {
			fill := max(0, width-sty.Width(text)-5)
			return st.Border.Render(left+"─ ") + text + st.Border.Render(" "+strings.Repeat("─", fill)+right)
		}
		lines = append(lines, edge("╭", title, "╮"))
		for _, l := range body {
			lines = append(lines, st.Border.Render("│ ")+padTo(l, inner)+st.Border.Render(" │"))
		}
		lines = append(lines, edge("╰", hints, "╯"))
	} else {
		pad := strings.Repeat(" ", s.margin())
		lines = append(lines, pad+padTo(title, inner)+pad)
		for _, l := range body {
			lines = append(lines, pad+padTo(l, inner)+pad)
		}
		lines = append(lines, pad+padTo(hints, inner)+pad)
	}
	frame := strings.Join(lines, "\n")
	if s.Zone != nil {
		frame = s.Zone.Mark(s.frameID(), frame)
	}
	return sty.Place(s.width, s.height, sty.Center, sty.Center, frame)
}

// keyName is how a hint shows key: "^D" for ctrl+d, as terminals do,
// otherwise its usual name ("enter", "y").
func keyName(key keyname.Key) string {
	name := key.String()
	if rest, ok := strings.CutPrefix(name, "ctrl+"); ok && len(rest) == 1 {
		return "^" + strings.ToUpper(rest)
	}
	return name
}

// padTo pads (or cuts) a rendered line to exactly width columns.
func padTo(line string, width int) string {
	if w := sty.Width(line); w > width {
		return ansi.Truncate(line, width, "…")
	} else if w < width {
		return line + strings.Repeat(" ", width-w)
	}
	return line
}

// truncate cuts line to width columns, with an ellipsis.
func truncate(line string, width int) string { return ansi.Truncate(line, width, "…") }

// KeyLabel is a key hint as the hint rows show it, label first: a key
// that is a letter of its label is that letter in keyStyle, where it is
// (rename with its r); any other key comes first ("^A settings"). plain is
// the same without styles.
func KeyLabel(key, label string, keyStyle, labelStyle sty.Style) (text, plain string) {
	if at := letterIn(key, label); at >= 0 {
		size := len(string([]rune(label[at:])[0]))
		return labelStyle.Render(label[:at]) + keyStyle.Render(label[at:at+size]) + labelStyle.Render(label[at+size:]), label
	}
	return keyStyle.Render(key) + " " + labelStyle.Render(label), key + " " + label
}

// letterIn is where key, a single lower-case letter, is in label - a
// word's first letter before any other, in either case - or -1.
func letterIn(key, label string) int {
	r := []rune(key)
	// Not a capital: it's pressed with shift, which a letter of a word
	// doesn't say.
	if len(r) != 1 || !unicode.IsLetter(r[0]) || unicode.IsUpper(r[0]) {
		return -1
	}
	want := unicode.ToLower(r[0])
	first := -1
	prevLetter := false
	for i, c := range label {
		if unicode.ToLower(c) == want {
			if !prevLetter {
				return i
			}
			if first < 0 {
				first = i
			}
		}
		prevLetter = unicode.IsLetter(c)
	}
	return first
}
