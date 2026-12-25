package modal

import (
	"strconv"
	"strings"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/runtime"

	"github.com/jim-ww/kage/ui/sty"

	"github.com/jim-ww/kage/ui/zone"
)

var tabKey = keyname.Key{Code: keyname.KeyTab}

// Tab is one tab of a Tabs: its title and what it shows.
type Tab struct {
	Title string
	Body  Component
}

// TabResult is what a Tabs submits: which tab, and what its body
// submitted.
type TabResult struct {
	Tab   int
	Value any
}

// Tabs shows one of several components, picked by its title row: tab
// cycles them, and each title is clickable. It's as tall as its tallest
// tab, so switching never moves the titles out from under the pointer.
type Tabs struct {
	Tabs   []Tab
	Styles TabStyles
	// Inline leaves the title row out of what it shows, for whoever shows
	// it to put TitleRow elsewhere: a screen's title row.
	Inline bool

	active int
	hover  int
	zone   *zone.Manager
	id     string
	width  int
	height int
}

// TabStyles are the title row's styles.
type TabStyles struct {
	Active   sty.Style
	Inactive sty.Style
	Hover    sty.Style
}

// NewTabs shows tabs, the first one first.
func NewTabs(tabs ...Tab) *Tabs {
	return &Tabs{
		Tabs: tabs,
		Styles: TabStyles{
			Active:   sty.NewStyle().Bold(true).Reverse(true),
			Inactive: sty.NewStyle().Faint(true),
			Hover:    sty.NewStyle().Underline(true),
		},
		hover: -1,
	}
}

// tabbed is a body that is, or embeds, a Tabs.
type tabbed interface{ asTabs() *Tabs }

func (t *Tabs) asTabs() *Tabs { return t }

// Active is the index of the tab showing.
func (t *Tabs) Active() int { return t.active }

// Select shows tab i.
func (t *Tabs) Select(i int) runtime.Cmd {
	if i < 0 || i >= len(t.Tabs) || i == t.active {
		return nil
	}
	if f, ok := t.Tabs[t.active].Body.(Focuser); ok {
		f.Blur()
	}
	t.active = i
	if f, ok := t.Tabs[i].Body.(Focuser); ok {
		return f.Focus()
	}
	return nil
}

func (t *Tabs) titleID(i int) string { return t.id + "-tab-" + strconv.Itoa(i) }

// bodyID is tab i's body's zone ID prefix - apart from its title's, since a
// body may mark its whole area with exactly the prefix it's given.
func (t *Tabs) bodyID(i int) string { return t.id + "-body-" + strconv.Itoa(i) }

func (t *Tabs) titleAt(msg event.MouseMsg) int {
	if t.zone == nil {
		return -1
	}
	for i := range t.Tabs {
		if t.zone.Get(t.titleID(i)).InBounds(msg) {
			return i
		}
	}
	return -1
}

func (t *Tabs) Update(msg runtime.Msg) (runtime.Cmd, Outcome) {
	switch msg := msg.(type) {
	case keyname.Key:
		if msg.String() == tabKey.String() {
			return t.Select((t.active + 1) % len(t.Tabs)), Continue
		}
		if msg.String() == "shift+tab" {
			return t.Select((t.active + len(t.Tabs) - 1) % len(t.Tabs)), Continue
		}
	case event.MouseClick:
		if i := t.titleAt(msg); i >= 0 {
			return t.Select(i), Continue
		}
	case event.MouseMotion:
		t.hover = t.titleAt(msg)
	}
	cmd, outcome := t.Tabs[t.active].Body.Update(msg)
	if outcome.kind == submitted {
		outcome = Submit(TabResult{Tab: t.active, Value: outcome.value})
	}
	return cmd, outcome
}

func (t *Tabs) View() string {
	body := t.Tabs[t.active].Body.View()
	if pad := t.tallest() - (strings.Count(body, "\n") + 1); pad > 0 {
		body += strings.Repeat("\n", pad)
	}
	if t.Inline {
		return body
	}
	return t.TitleRow() + "\n" + body
}

// TitleRow is the tabs' titles, each marked for clicks.
func (t *Tabs) TitleRow() string {
	titles := make([]string, len(t.Tabs))
	for i, tab := range t.Tabs {
		style := t.Styles.Inactive
		switch {
		case i == t.active:
			style = t.Styles.Active
		case i == t.hover:
			style = t.Styles.Hover
		}
		titles[i] = style.Render(tabLabel(tab.Title))
		if t.zone != nil {
			titles[i] = t.zone.Mark(t.titleID(i), titles[i])
		}
	}
	return strings.Join(titles, tabGap)
}

// tabLabel is a tab's title as shown: padded, so its style's background
// makes it a tab.
func tabLabel(title string) string { return " " + title + " " }

// tabGap separates tabs.
const tabGap = " "

// tallest is the height of the tallest tab's body.
func (t *Tabs) tallest() int {
	h := 0
	for _, tab := range t.Tabs {
		h = max(h, strings.Count(tab.Body.View(), "\n")+1)
	}
	return h
}

func (t *Tabs) SetSize(width, height int) {
	t.width, t.height = width, height
	if !t.Inline {
		height--
	}
	for _, tab := range t.Tabs {
		if s, ok := tab.Body.(Sizer); ok {
			s.SetSize(width, max(1, height))
		}
	}
}

// titleRows is the rows the title row takes in what it shows.
func (t *Tabs) titleRows() int {
	if t.Inline {
		return 0
	}
	return 1
}

func (t *Tabs) PreferredWidth() int {
	w := 0
	for _, tab := range t.Tabs {
		if p, ok := tab.Body.(Widther); ok {
			w = max(w, p.PreferredWidth())
		} else {
			w = max(w, sty.Width(tab.Body.View()))
		}
	}
	return w
}

func (t *Tabs) Bind(z *zone.Manager, id string) {
	t.zone, t.id = z, id
	for i, tab := range t.Tabs {
		if b, ok := tab.Body.(Binder); ok {
			b.Bind(z, t.bodyID(i))
		}
	}
}

func (t *Tabs) Focus() runtime.Cmd {
	if f, ok := t.Tabs[t.active].Body.(Focuser); ok {
		return f.Focus()
	}
	return nil
}

func (t *Tabs) Blur() {
	if f, ok := t.Tabs[t.active].Body.(Focuser); ok {
		f.Blur()
	}
}

// CursorLine is the active tab's body's cursor line, under the title row;
// -1, none, for a body without a cursor.
func (t *Tabs) CursorLine() int {
	if c, ok := t.Tabs[t.active].Body.(Cursorer); ok {
		if line := c.CursorLine(); line >= 0 {
			return t.titleRows() + line
		}
	}
	return -1
}

func (t *Tabs) Hints() []Hint {
	var hints []Hint
	if h, ok := t.Tabs[t.active].Body.(Hinter); ok {
		hints = h.Hints()
	}
	next := t.Tabs[(t.active+1)%len(t.Tabs)].Title
	return append(hints, KeyHint(tabKey, strings.ToLower(next)))
}

// tabsDrawer is Tabs drawn into cells: the title row, then the active
// tab's body (natively if it can, else from its View's lines), as tall as
// the tallest tab.
type tabsDrawer struct{ *Tabs }

func (t tabsDrawer) Rows() int {
	return t.titleRows() + max(t.tallest(), bodyRows(t.Tabs.Tabs[t.active].Body))
}

func (t tabsDrawer) Draw(r draw.Region, first int) {
	w, h := r.Size()
	at := r.Bounds()
	row := -first
	if t.Inline {
		row-- // as if the title row were above, out of sight
	}
	if row == 0 {
		x := 0
		// ellipsis is the style at column w-1, where a row too wide for r
		// is cut with "…" as padTo cuts it.
		var ellipsis draw.Style
		for i, tab := range t.Tabs.Tabs {
			if i > 0 {
				if x <= w-1 && w-1 < x+len(tabGap) {
					ellipsis = draw.Style{}
				}
				r.Print(x, 0, tabGap, draw.Style{})
				x += len(tabGap)
			}
			style := t.Styles.Inactive
			switch {
			case i == t.active:
				style = t.Styles.Active
			case i == t.hover:
				style = t.Styles.Hover
			}
			r.PrintSty(x, 0, tabLabel(tab.Title), style)
			tw := draw.Width(tabLabel(tab.Title))
			if x <= w-1 && w-1 < x+tw {
				ellipsis = draw.FromSty(style)
			}
			if t.zone != nil && tw > 0 {
				if x < w {
					t.zone.Set(t.titleID(i), zone.ZoneInfo{StartX: at.X + x, StartY: at.Y, EndX: at.X + min(x+tw, w) - 1, EndY: at.Y})
				}
			}
			x += tw
		}
		if x > w {
			r.Print(w-1, 0, "…", ellipsis)
		}
	}
	body := t.Tabs.Tabs[t.active].Body
	top := max(0, row+1)
	skip := max(0, -(row + 1))
	if d := drawerOf(body); d != nil {
		d.Draw(r.Sub(draw.Rect{Y: top, W: w, H: h - top}), skip)
		return
	}
	lines := strings.Split(body.View(), "\n")
	for i := skip; i < len(lines) && top+i-skip < h; i++ {
		y := top + i - skip
		line := padTo(lines[i], w)
		if t.zone != nil {
			line = t.zone.ScanAt(line, at.X, at.Y+y)
		}
		draw.Blit(r.Sub(draw.Rect{Y: y, W: w, H: 1}), line)
	}
}
