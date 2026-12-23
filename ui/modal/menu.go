package modal

import (
	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/runtime"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/jim-ww/kage/ui/keyname"

	"github.com/jim-ww/kage/ui/zone"
)

// MenuItem is one entry of a Menu. Key, if set, picks it straight away and
// is shown at the end of its row.
type MenuItem struct {
	Label string
	Key   rune
}

// Menu is a list to pick one entry from: ↑↓ (or k/j, ctrl+k/ctrl+j), a
// half page at a time with ctrl+u/ctrl+d (or pgup/pgdown), first and last
// with g/G (or home/end), and enter; an item's
// own key, or a click. It submits the picked item's index. Longer than the
// space it has, it scrolls, keeping the cursor in view.
type Menu struct {
	Items  []MenuItem
	Styles MenuStyles
	// MatchKey decides whether a key press is r (the press's text if nil)
	// - for an embedder matching letters its own way, by physical key
	// position, say.
	MatchKey func(msg tea.KeyMsg, r rune) bool
	// ActOnPick makes picking an item act with its index (see Act) and
	// keep the menu open, rather than submit it: a list whose items have
	// actions of their own, like opening a menu of options for one.
	ActOnPick bool
	// Empty is shown when there are no items.
	Empty string

	cursor int
	hover  int
	scroll int
	width  int
	height int
	zone   *zone.Manager
	id     string
}

// MenuStyles style a Menu's rows.
type MenuStyles struct {
	Item   lipgloss.Style
	Cursor lipgloss.Style
	Hover  lipgloss.Style
	Key    lipgloss.Style
}

// NewMenu lists items, the cursor on the first.
func NewMenu(items ...MenuItem) *Menu {
	return &Menu{
		Items: items,
		Styles: MenuStyles{
			Item:   lipgloss.NewStyle(),
			Cursor: lipgloss.NewStyle().Reverse(true),
			Hover:  lipgloss.NewStyle().Underline(true),
			Key:    lipgloss.NewStyle().Faint(true),
		},
		hover: -1,
	}
}

// Cursor is the index of the item under the keyboard cursor.
func (m *Menu) Cursor() int { return m.cursor }

// SetCursor puts the keyboard cursor on item i.
func (m *Menu) SetCursor(i int) {
	m.cursor = max(0, min(i, len(m.Items)-1))
	m.show(m.cursor)
}

// SetItems replaces the items - a menu that follows something changing
// while it's open - keeping the cursor in range.
func (m *Menu) SetItems(items ...MenuItem) {
	m.Items = items
	m.cursor = max(0, min(m.cursor, len(items)-1))
	m.show(m.cursor)
}

func (m *Menu) visible() int {
	if m.height <= 0 {
		return len(m.Items)
	}
	return m.height
}

// Window is the items in view: from start up to, not including, end.
func (m *Menu) Window() (start, end int) {
	return m.scroll, min(len(m.Items), m.scroll+m.visible())
}

// show scrolls item i into view.
func (m *Menu) show(i int) {
	if i < m.scroll {
		m.scroll = i
	} else if i >= m.scroll+m.visible() {
		m.scroll = i - m.visible() + 1
	}
	m.scroll = max(0, min(m.scroll, len(m.Items)-m.visible()))
}

func (m *Menu) itemID(i int) string { return m.id + "-item-" + strconv.Itoa(i) }

func (m *Menu) itemAt(msg event.MouseMsg) int {
	if m.zone == nil {
		return -1
	}
	for i := m.scroll; i < min(len(m.Items), m.scroll+m.visible()); i++ {
		if m.zone.Get(m.itemID(i)).InBounds(msg) {
			return i
		}
	}
	return -1
}

func (m *Menu) matches(msg tea.KeyMsg, r rune) bool {
	if m.MatchKey != nil {
		return m.MatchKey(msg, r)
	}
	return keyname.Of(msg) == string(r)
}

// pick is the outcome of picking item i.
func (m *Menu) pick(i int) Outcome {
	if m.ActOnPick {
		return Act(i)
	}
	return Submit(i)
}

func (m *Menu) Update(msg runtime.Msg) (runtime.Cmd, Outcome) {
	if len(m.Items) == 0 {
		return nil, Continue
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		// An item's own key first: it may be a letter the cursor keys use.
		for i, item := range m.Items {
			if item.Key != 0 && m.matches(msg, item.Key) {
				return nil, m.pick(i)
			}
		}
		half := max(1, m.visible()/2)
		switch s := keyname.Of(msg); {
		case s == "up" || s == "ctrl+k" || m.matches(msg, 'k'):
			m.cursor = (m.cursor - 1 + len(m.Items)) % len(m.Items)
		case s == "down" || s == "ctrl+j" || m.matches(msg, 'j'):
			m.cursor = (m.cursor + 1) % len(m.Items)
		case s == "pgup" || s == "ctrl+u":
			m.cursor = max(0, m.cursor-half)
		case s == "pgdown" || s == "ctrl+d":
			m.cursor = min(len(m.Items)-1, m.cursor+half)
		case s == "home" || m.matches(msg, 'g'):
			m.cursor = 0
		case s == "end" || m.matches(msg, 'G'):
			m.cursor = len(m.Items) - 1
		case s == "enter":
			return nil, m.pick(m.cursor)
		default:
			return nil, Continue
		}
		m.show(m.cursor)
	case event.MouseMotion:
		m.hover = m.itemAt(msg)
	case event.MouseClick:
		if i := m.itemAt(msg); i >= 0 && msg.Button == event.MouseLeft {
			m.cursor = i
			return nil, m.pick(i)
		}
	case event.MouseWheel:
		switch msg.Button {
		case event.MouseWheelUp:
			m.scroll = max(0, m.scroll-1)
		case event.MouseWheelDown:
			m.scroll = max(0, min(m.scroll+1, len(m.Items)-m.visible()))
		}
	}
	return nil, Continue
}

func (m *Menu) View() string {
	if len(m.Items) == 0 {
		return m.Styles.Key.Render(m.Empty)
	}
	width := m.width
	if width <= 0 {
		width = m.PreferredWidth()
	}
	end := min(len(m.Items), m.scroll+m.visible())
	rows := make([]string, 0, end-m.scroll)
	for i := m.scroll; i < end; i++ {
		item := m.Items[i]
		key := ""
		if item.Key != 0 {
			key = string(item.Key)
		}
		label := item.Label
		if room := width - lipgloss.Width(key) - 1; lipgloss.Width(label) > room {
			label = truncate(label, max(1, room))
		}
		gap := max(1, width-lipgloss.Width(label)-lipgloss.Width(key))
		style := m.Styles.Item
		switch {
		case i == m.cursor:
			style = m.Styles.Cursor
		case i == m.hover:
			style = m.Styles.Hover
		}
		row := style.Render(label+strings.Repeat(" ", gap)) + m.Styles.Key.Render(key)
		if i == m.cursor {
			row = style.Render(label + strings.Repeat(" ", gap) + key)
		}
		if m.zone != nil {
			row = m.zone.Mark(m.itemID(i), row)
		}
		rows = append(rows, row)
	}
	return strings.Join(rows, "\n")
}

func (m *Menu) SetSize(width, height int) {
	m.width, m.height = width, height
	m.show(m.cursor)
}

// PreferredWidth fits the longest label with its key.
func (m *Menu) PreferredWidth() int {
	w := 0
	for _, item := range m.Items {
		w = max(w, lipgloss.Width(item.Label)+3)
	}
	return w
}

func (m *Menu) Bind(z *zone.Manager, id string) { m.zone, m.id = z, id }

func (m *Menu) Hints() []Hint {
	return []Hint{KeyHint(enterKey, "select")}
}

// rows is the items in view, or the empty text's row. Not Drawer's Rows:
// bodies embedding a Menu draw their own way (see drawerOf).
func (m *Menu) rows() int {
	if len(m.Items) == 0 {
		if m.Empty == "" {
			return 0
		}
		return 1
	}
	return min(len(m.Items), m.scroll+m.visible()) - m.scroll
}

// draw draws one item per row, its label left and its key right; the
// cursor's row in one style throughout.
func (m *Menu) draw(r draw.Region, first int) {
	if len(m.Items) == 0 {
		r.Print(0, 0, m.Empty, draw.FromLipgloss(m.Styles.Key))
		return
	}
	width := m.width
	if width <= 0 {
		width = m.PreferredWidth()
	}
	_, h := r.Size()
	end := min(len(m.Items), m.scroll+m.visible())
	at := r.Bounds()
	for row := 0; row < h; row++ {
		i := m.scroll + first + row
		if i >= end {
			break
		}
		item := m.Items[i]
		key := ""
		if item.Key != 0 {
			key = string(item.Key)
		}
		label := item.Label
		if room := width - draw.Width(key) - 1; draw.Width(label) > room {
			label = truncate(label, max(1, room))
		}
		gap := max(1, width-draw.Width(label)-draw.Width(key))
		style := m.Styles.Item
		switch {
		case i == m.cursor:
			style = m.Styles.Cursor
		case i == m.hover:
			style = m.Styles.Hover
		}
		st := draw.FromLipgloss(style)
		keySt := draw.FromLipgloss(m.Styles.Key)
		if i == m.cursor {
			keySt = st
		}
		x := r.Print(0, row, label+strings.Repeat(" ", gap), st)
		x += r.Print(x, row, key, keySt)
		if m.zone != nil {
			m.zone.Set(m.itemID(i), zone.ZoneInfo{StartX: at.X, StartY: at.Y + row, EndX: at.X + x - 1, EndY: at.Y + row})
		}
	}
}

// menuDrawer is a Menu shown as a modal's whole body.
type menuDrawer struct{ *Menu }

func (m menuDrawer) Rows() int                     { return m.rows() }
func (m menuDrawer) Draw(r draw.Region, first int) { m.draw(r, first) }
