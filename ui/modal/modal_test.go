package modal

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/runtime"

	"github.com/jim-ww/kage/ui/ansi"

	"github.com/jim-ww/kage/ui/datepicker"
	"github.com/jim-ww/kage/ui/zone"
)

// host stands in for the embedding program: it records what its modals
// handed back.
type host struct {
	submitted []any
	canceled  int
}

func newStack(width, height int) (*Stack[*host], *zone.Manager) {
	zm := zone.New()
	s := &Stack[*host]{Zone: zm}
	s.SetSize(width, height)
	return s, zm
}

func open(s *Stack[*host], title string, body Component) {
	s.Push(&Modal[*host]{
		Title:    title,
		Body:     body,
		OnSubmit: func(h *host, v any) runtime.Cmd { h.submitted = append(h.submitted, v); return nil },
		OnCancel: func(h *host) runtime.Cmd { h.canceled++; return nil },
	})
}

// renderZones renders the stack's view through the zone manager and waits for
// zone to be recorded (bubblezone records asynchronously).
func renderZones(t *testing.T, s *Stack[*host], zm *zone.Manager, zoneID string) *zone.ZoneInfo {
	t.Helper()
	zm.Scan(s.View())
	z := zm.Get(zoneID)
	if z.IsZero() {
		t.Fatalf("zone %q not drawn", zoneID)
	}
	return z
}

func click(z *zone.ZoneInfo) event.MouseClick {
	return event.MouseClick{X: z.StartX, Y: z.StartY, Button: event.MouseLeft}
}

func typeText(s *Stack[*host], h *host, text string) {
	for _, r := range text {
		s.Update(h, keyname.Key{Code: r, Text: string(r)})
	}
}

func TestInputKeyboardOnly(t *testing.T) {
	s, _ := newStack(80, 20)
	h := &host{}
	open(s, "Rename", NewInput("", ""))
	typeText(s, h, "bob")
	s.Update(h, enterKey)
	if s.Open() || len(h.submitted) != 1 || h.submitted[0] != "bob" {
		t.Fatalf("enter: open=%v submitted=%v, want \"bob\" and closed", s.Open(), h.submitted)
	}
}

func TestInputMouseOnly(t *testing.T) {
	s, zm := newStack(80, 20)
	h := &host{}
	open(s, "Rename", NewInput("bob", ""))
	// The hint row's "enter ok" is a button doing what enter does.
	s.Update(h, click(renderZones(t, s, zm, s.hintID(0))))
	if s.Open() || len(h.submitted) != 1 || h.submitted[0] != "bob" {
		t.Fatalf("clicking enter's hint: submitted=%v", h.submitted)
	}
	// So is esc's, and clicking outside closes too.
	open(s, "Rename", NewInput("", ""))
	hints, _ := s.hints(s.Top())
	s.Update(h, click(renderZones(t, s, zm, s.hintID(len(hints)-1))))
	open(s, "Rename", NewInput("", ""))
	renderZones(t, s, zm, s.frameID())
	s.Update(h, event.MouseClick{X: 0, Y: 0, Button: event.MouseLeft})
	if s.Open() || h.canceled != 2 {
		t.Fatalf("esc's hint and a click outside: canceled %d times, want 2", h.canceled)
	}
}

func TestConfirmBothWays(t *testing.T) {
	s, zm := newStack(80, 20)
	h := &host{}
	open(s, "Delete?", NewConfirm("bob: hi"))
	s.Update(h, keyname.Key{Code: 'y', Text: "y"})
	open(s, "Delete?", NewConfirm("bob: hi"))
	s.Update(h, keyname.Key{Code: 'n', Text: "n"})
	open(s, "Delete?", NewConfirm("bob: hi"))
	s.Update(h, click(renderZones(t, s, zm, s.hintID(0)))) // "y yes"
	open(s, "Delete?", NewConfirm("bob: hi"))
	s.Update(h, click(renderZones(t, s, zm, s.hintID(1)))) // "n no"
	if len(h.submitted) != 2 || h.canceled != 2 {
		t.Fatalf("y, n, click yes, click no: submitted %v, canceled %d", h.submitted, h.canceled)
	}

	h = &host{}
	c := NewConfirm("join?")
	c.NoAnswers = true
	open(s, "Join?", c)
	s.Update(h, keyname.Key{Code: 'n', Text: "n"})
	open(s, "Join?", c)
	s.Update(h, keyname.Key{Code: keyname.KeyEscape})
	if len(h.submitted) != 1 || h.submitted[0] != false || h.canceled != 1 {
		t.Fatalf("NoAnswers, n then esc: submitted %v, canceled %d", h.submitted, h.canceled)
	}
}

func TestTabsBothWays(t *testing.T) {
	s, zm := newStack(80, 24)
	h := &host{}
	day := time.Date(2026, time.June, 10, 0, 0, 0, 0, time.Local)
	tabs := NewTabs(Tab{Title: "Text", Body: NewInput("", "")}, Tab{Title: "Date", Body: NewDate(datepicker.New(day))})
	open(s, "Search", tabs)

	s.Update(h, tabKey)
	if tabs.Active() != 1 {
		t.Fatal("tab didn't switch tabs")
	}
	s.Update(h, click(renderZones(t, s, zm, tabs.titleID(0))))
	if tabs.Active() != 0 {
		t.Fatal("clicking a tab's title didn't switch to it")
	}
	typeText(s, h, "needle")
	s.Update(h, enterKey)
	if r, ok := h.submitted[0].(TabResult); !ok || r.Tab != 0 || r.Value != "needle" {
		t.Fatalf("text tab submitted %#v", h.submitted[0])
	}

	open(s, "Search", tabs)
	tabs.Select(1)
	day3 := renderZones(t, s, zm, tabs.bodyID(1)+"-day-20260603")
	s.Update(h, click(day3))
	if r, ok := h.submitted[1].(TabResult); !ok || r.Tab != 1 || !r.Value.(time.Time).Equal(day.AddDate(0, 0, -7)) {
		t.Fatalf("clicking 3 June submitted %#v", h.submitted[1])
	}
}

func TestSmallScreens(t *testing.T) {
	// Room for the border: the frame costs 2 rows, title and hints in it.
	s, _ := newStack(40, 10)
	open(s, "Delete message?", NewConfirm("bob: hi"))
	lines := strings.Split(strings.TrimRight(ansi.Strip(s.View()), "\n "), "\n")
	var frame []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			frame = append(frame, strings.TrimSpace(l))
		}
	}
	if len(frame) != 3 || !strings.Contains(frame[0], "Delete message?") || !strings.Contains(frame[2], "esc close") {
		t.Fatalf("want title in the top border, one body row, hints in the bottom one:\n%s", strings.Join(frame, "\n"))
	}

	// Too narrow for a border: none, and hints that don't fit give way,
	// esc last of all.
	s, _ = newStack(24, 10)
	open(s, "Search", NewTabs(Tab{Title: "Text", Body: NewInput("", "")}, Tab{Title: "Date", Body: NewDate(datepicker.New(time.Now()))}))
	view := ansi.Strip(s.View())
	if strings.Contains(view, "╭") || !strings.Contains(view, "esc close") {
		t.Fatalf("narrow: want no border and esc kept:\n%s", view)
	}
	for _, l := range strings.Split(view, "\n") {
		if ansi.StringWidth(l) > 24 {
			t.Fatalf("narrow: line wider than the space: %q", l)
		}
	}

	// Too short for the body: it scrolls, and says so.
	s, _ = newStack(60, 6)
	h := &host{}
	open(s, "Pick a day", NewDate(datepicker.New(time.Now())))
	if !strings.Contains(ansi.Strip(s.View()), "scroll") {
		t.Fatal("an overflowing body doesn't offer scrolling")
	}
	before := ansi.Strip(s.View())
	s.Update(h, scrollDown)
	if ansi.Strip(s.View()) == before {
		t.Fatal("ctrl+d didn't scroll the overflowing body")
	}
	if got := strings.Count(ansi.Strip(s.View()), "\n") + 1; got > 6 {
		t.Fatalf("view is %d rows in a 6-row space", got)
	}
}

func TestOtherMessagesReachTheProgram(t *testing.T) {
	s, _ := newStack(80, 20)
	h := &host{}
	open(s, "Rename", NewInput("", ""))
	type incoming struct{}
	if _, consumed := s.Update(h, incoming{}); consumed {
		t.Fatal("a non-input message was swallowed by the modal")
	}
	if _, consumed := s.Update(h, event.Paste{Content: "x"}); !consumed {
		t.Fatal("a paste leaked past the modal")
	}
}

// TestFrameKeepsItsWidth: what a frame is wide for changes as it's used
// (another tab has other hints), but it must not resize under the pointer.
func TestFrameKeepsItsWidth(t *testing.T) {
	s, _ := newStack(80, 24)
	open(s, "Search", NewTabs(Tab{Title: "Text", Body: NewInput("", "")}, Tab{Title: "Go to date", Body: NewDate(datepicker.New(time.Now()))}))
	width := func() int {
		return ansi.StringWidth(strings.TrimSpace(strings.Split(strings.TrimLeft(ansi.Strip(s.View()), "\n "), "\n")[0]))
	}
	before := width()
	s.Update(&host{}, tabKey)
	if after := width(); after != before {
		t.Fatalf("frame went from %d to %d columns wide on switching tabs", before, after)
	}
}

func TestMenuBothWays(t *testing.T) {
	s, zm := newStack(80, 20)
	h := &host{}
	items := []MenuItem{{Label: "Copy", Key: 'y'}, {Label: "Reply", Key: 'r'}, {Label: "Info"}}
	open(s, "Message", NewMenu(items...))
	s.Update(h, keyname.Key{Code: keyname.KeyDown})
	s.Update(h, enterKey)
	open(s, "Message", NewMenu(items...))
	s.Update(h, keyname.Key{Code: 'r', Text: "r"})
	open(s, "Message", NewMenu(items...))
	menu := s.Top().Body.(*Menu)
	s.Update(h, click(renderZones(t, s, zm, menu.itemID(2))))
	if len(h.submitted) != 3 || h.submitted[0] != 1 || h.submitted[1] != 1 || h.submitted[2] != 2 {
		t.Fatalf("↓ enter, r, click Info: submitted %v, want [1 1 2]", h.submitted)
	}
}

func TestMenuScrollsToTheCursor(t *testing.T) {
	s, _ := newStack(60, 8) // a 6-row body
	items := make([]MenuItem, 20)
	for i := range items {
		items[i] = MenuItem{Label: "item " + strconv.Itoa(i)}
	}
	open(s, "Pick", NewMenu(items...))
	for range 10 {
		s.Update(&host{}, keyname.Key{Code: keyname.KeyDown})
	}
	if view := ansi.Strip(s.View()); !strings.Contains(view, "item 10") || strings.Contains(view, "item 0 ") {
		t.Fatalf("cursor on item 10 isn't in view:\n%s", view)
	}
}

func TestFormBothWaysAndBusy(t *testing.T) {
	s, zm := newStack(80, 20)
	var acted [][]string
	form := NewForm("note", NewInput("", "jid"), NewPassword("password"))
	s.Push(&Modal[*host]{Title: "Add", Body: form, OnAct: func(_ *host, v any) runtime.Cmd {
		acted = append(acted, v.([]string))
		return nil
	}})
	h := &host{}
	typeText(s, h, "bob")
	s.Update(h, tabKey)
	typeText(s, h, "pw")
	s.Update(h, enterKey)
	if len(acted) != 1 || acted[0][0] != "bob" || acted[0][1] != "pw" || !s.Open() {
		t.Fatalf("type, tab, type, enter: acted %v, open %v - want [bob pw] and still open", acted, s.Open())
	}
	// A click focuses a field.
	s.Update(h, click(renderZones(t, s, zm, form.fieldID(0))))
	typeText(s, h, "!")
	if form.Values()[0] != "bob!" {
		t.Fatalf("after clicking the first field and typing: %v", form.Values())
	}
	// Busy: no input, and esc doesn't close it.
	form.SetBusy("connecting…")
	typeText(s, h, "x")
	s.Update(h, escKey)
	if !s.Open() || form.Values()[0] != "bob!" {
		t.Fatalf("busy: open=%v values=%v - want still open and untouched", s.Open(), form.Values())
	}
	form.SetBusy("")
	s.Update(h, escKey)
	if s.Open() {
		t.Fatal("esc didn't close the form once it wasn't busy")
	}
}

func TestColumnsUseTheWidth(t *testing.T) {
	sections := []Section{
		{Title: "One", Lines: []string{"a", "b", "c"}},
		{Title: "Two", Lines: []string{"d", "e"}},
		{Title: "Three", Lines: []string{"f"}},
	}
	// Room for two whole sections a column: two columns, nothing split.
	wide := NewColumns(sections...)
	wide.SetSize(80, 9)
	if view := wide.View(); strings.Count(view, "\n")+1 != 8 || !strings.Contains(strings.Split(view, "\n")[0], "Three") {
		t.Fatalf("wide: want One and Two in the first column, Three beside them:\n%s", view)
	}
	// Shorter than a section: it goes on in the next column, titled again.
	short := NewColumns(sections...)
	short.SetSize(80, 3)
	if view := short.View(); !strings.Contains(view, "One (cont.)") {
		t.Fatalf("short: want One split with its title repeated:\n%s", view)
	}
	narrow := NewColumns(sections...)
	narrow.SetSize(6, 20)
	if got := strings.Count(narrow.View(), "\n") + 1; got != 4+3+2+2 {
		t.Fatalf("narrow: %d rows, want everything in one column:\n%s", got, narrow.View())
	}
}

// A Fill modal is a screen: all the space, no border, "‹" and its title
// on top, the body a column in.
func TestFillTakesTheSpace(t *testing.T) {
	s, _ := newStack(80, 20)
	s.Push(&Modal[*host]{Title: "Help", Body: TextLines("short"), Fill: true})
	lines := strings.Split(ansi.Strip(s.View()), "\n")
	if len(lines) != 20 || ansi.StringWidth(lines[0]) != 80 {
		t.Fatalf("a Fill modal is %d rows, first %q - want all 20 rows, 80 wide", len(lines), lines[0])
	}
	if !strings.HasPrefix(lines[0], " ‹ Help") || lines[1] != " short"+strings.Repeat(" ", 74) {
		t.Fatalf("want a top row and the body a column in, no border:\n%s", strings.Join(lines, "\n"))
	}
	if strings.ContainsAny(strings.Join(lines, ""), "╭│╰") {
		t.Fatal("a screen has a border")
	}
}

// A screen's "‹" closes it, as esc does; its tabs share its top row.
func TestScreenBackAndTabs(t *testing.T) {
	s, zm := newStack(80, 20)
	h := &host{}
	tabs := NewTabs(Tab{Title: "One", Body: TextLines("first")}, Tab{Title: "Two", Body: TextLines("second")})
	s.Push(&Modal[*host]{Title: "Settings", Body: tabs, Fill: true, OnCancel: func(h *host) runtime.Cmd { h.canceled++; return nil }})
	lines := strings.Split(ansi.Strip(zm.Scan(s.View())), "\n")
	if !strings.Contains(lines[0], "Settings") || !strings.Contains(lines[0], "One") || !strings.Contains(lines[1], "first") {
		t.Fatalf("want the tabs on the top row, the body under it:\n%s", strings.Join(lines, "\n"))
	}
	s.Update(h, click(zm.Get(s.backID())))
	if h.canceled != 1 || s.Open() {
		t.Fatalf("‹: canceled %d, open %v", h.canceled, s.Open())
	}
}

// TestMenuVimKeys guards the menu's movement keys beyond the arrows: j/k
// and ctrl+j/ctrl+k by one, ctrl+d/ctrl+u by half a page, g/G to the ends.
func TestMenuVimKeys(t *testing.T) {
	items := make([]MenuItem, 20)
	for i := range items {
		items[i] = MenuItem{Label: "item"}
	}
	m := NewMenu(items...)
	m.SetSize(20, 10)
	steps := []struct {
		key  keyname.Key
		want int
	}{
		{keyname.Key{Code: 'j', Text: "j"}, 1},
		{keyname.Key{Code: 'j', Mod: keyname.ModCtrl}, 2},
		{keyname.Key{Code: 'k', Text: "k"}, 1},
		{keyname.Key{Code: 'd', Mod: keyname.ModCtrl}, 6},
		{keyname.Key{Code: 'u', Mod: keyname.ModCtrl}, 1},
		{keyname.Key{Code: 'g', Text: "G", Mod: keyname.ModShift}, 19},
		{keyname.Key{Code: 'g', Text: "g"}, 0},
		{keyname.Key{Code: 'k', Mod: keyname.ModCtrl}, 19},
	}
	for i, s := range steps {
		m.Update(s.key)
		if m.Cursor() != s.want {
			t.Fatalf("step %d (%s): cursor %d, want %d", i, s.key, m.Cursor(), s.want)
		}
	}
}
