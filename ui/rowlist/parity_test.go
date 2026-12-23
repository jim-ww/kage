package rowlist

import (
	"fmt"
	"io"
	"math/rand/v2"
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/uitest/teaconv"

	old "charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/runtime"
	"github.com/jim-ww/kage/ui/uitest/grid"
)

type item struct{ title, desc string }

func (i item) FilterValue() string { return i.title }
func (i item) Title() string       { return i.title }
func (i item) Description() string { return i.desc }

// delegate renders rows as Bubbles' DefaultDelegate does, set up as the
// chat list's: two rows, no spacing.
type delegate struct{ styles old.DefaultItemStyles }

func newDelegate() delegate {
	d := old.NewDefaultDelegate()
	return delegate{d.Styles}
}

func (delegate) Height() int                            { return 2 }
func (delegate) Spacing() int                           { return 0 }
func (delegate) Update(runtime.Msg, *Model) runtime.Cmd { return nil }

func (d delegate) Render(w io.Writer, m *Model, index int, it Item) {
	i := it.(item)
	s := &d.styles
	if m.Width() <= 0 {
		return
	}
	textwidth := m.Width() - s.NormalTitle.GetPaddingLeft() - s.NormalTitle.GetPaddingRight()
	title := ansi.Truncate(i.title, textwidth, "…")
	desc := ansi.Truncate(strings.Split(i.desc, "\n")[0], textwidth, "…")
	var matched []int
	emptyFilter := m.FilterState() == Filtering && m.FilterValue() == ""
	isFiltered := m.FilterState() == Filtering || m.FilterState() == FilterApplied
	if m.Filtered(index) {
		matched = m.MatchesForItem(index)
	}
	switch {
	case emptyFilter:
		title, desc = s.DimmedTitle.Render(title), s.DimmedDesc.Render(desc)
	case index == m.Index() && m.FilterState() != Filtering:
		if isFiltered {
			un := s.SelectedTitle.Inline(true)
			title = lipgloss.StyleRunes(title, matched, un.Inherit(s.FilterMatch), un)
		}
		title, desc = s.SelectedTitle.Render(title), s.SelectedDesc.Render(desc)
	default:
		if isFiltered {
			un := s.NormalTitle.Inline(true)
			title = lipgloss.StyleRunes(title, matched, un.Inherit(s.FilterMatch), un)
		}
		title, desc = s.NormalTitle.Render(title), s.NormalDesc.Render(desc)
	}
	fmt.Fprintf(w, "%s\n%s", title, desc)
}

var names = []string{"alice", "bob", "carol longname", "dave", "eve", "frank", "grace", "heidi", "ivan", "judy", "mallory", "oscar", "peggy", "trent", "victor", "walter", "日本語"}

func randomItems(rng *rand.Rand) []item {
	n := rng.IntN(len(names) + 1)
	perm := rng.Perm(len(names))
	out := make([]item, n)
	for i := range out {
		out[i] = item{names[perm[i]], fmt.Sprintf("last message %d", rng.IntN(100))}
	}
	return out
}

var listKeys = []string{"j", "k", "up", "down", "pgup", "pgdown", "left", "right", "g", "G", "home", "end", "/", "esc", "enter", "tab", "backspace", "a", "e", "o", "r", "x", "ctrl+u", "ctrl+w"}

func isBlink(c any) bool {
	name := goruntime.FuncForPC(reflect.ValueOf(c).Pointer()).Name()
	return strings.Contains(name, "cursor.(*Model).Blink") || strings.Contains(name, "textinput.Blink")
}

// runOld runs an old list command's filter result back into it.
func runOld(o old.Model, c tea.Cmd) old.Model {
	if c == nil || isBlink(c) {
		return o
	}
	switch msg := c().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			o = runOld(o, c)
		}
	case old.FilterMatchesMsg:
		o, _ = o.Update(msg)
	}
	return o
}

func runNew(n Model, c runtime.Cmd) Model {
	if c == nil || isBlink(c) {
		return n
	}
	switch msg := c().(type) {
	case runtime.BatchMsg:
		for _, c := range msg {
			n = runNew(n, c)
		}
	case FilterMatchesMsg:
		n, _ = n.Update(msg)
	}
	return n
}

// TestParityWithBubbles drives this list and the Bubbles one it replaces
// side by side, set up as the chat list: cursor, paging, filter state and
// every cell drawn must agree after each step.
func TestParityWithBubbles(t *testing.T) {
	panics, steps := 0, 0
	defer func() {
		if panics > steps/20 {
			t.Errorf("the old list panicked on %d of %d steps", panics, steps)
		}
	}()
	for seed := range uint64(300) {
		rng := rand.New(rand.NewPCG(seed, 3))
		items := randomItems(rng)
		oi, ni := make([]old.Item, len(items)), make([]Item, len(items))
		for i, it := range items {
			oi[i], ni[i] = it, it
		}
		od := old.NewDefaultDelegate()
		od.SetHeight(2)
		od.SetSpacing(0)
		w, h := 10+rng.IntN(30), 4+rng.IntN(20)
		// Made at no size and sized after, as the chat list is.
		o := old.New(oi, od, 0, 0)
		o.SetShowTitle(false)
		o.SetShowStatusBar(false)
		o.SetShowHelp(false)
		o.DisableQuitKeybindings()
		o.InfiniteScrolling = true
		n := New(ni, newDelegate(), 0, 0)
		n.InfiniteScrolling = true
		pag := rng.IntN(2) == 0
		o.SetShowPagination(pag)
		n.SetShowPagination(pag)
		o.SetSize(w, h)
		n.SetSize(w, h)

		var log []string
		check := func() {
			t.Helper()
			steps++
			ctx := fmt.Sprintf("seed %d (%dx%d, pagination %v) after %q", seed, w, h, pag, log)
			got := fmt.Sprint(n.Index(), n.GlobalIndex(), int(n.FilterState()), n.FilterValue(), n.Paginator.Page, n.Paginator.PerPage, n.Paginator.TotalPages, len(n.VisibleItems()), n.Cursor())
			want := fmt.Sprint(o.Index(), o.GlobalIndex(), int(o.FilterState()), o.FilterValue(), o.Paginator.Page, o.Paginator.PerPage, o.Paginator.TotalPages, len(o.VisibleItems()), o.Cursor())
			if got != want {
				t.Fatalf("%s: state %s, want %s", ctx, got, want)
			}
			gw, gh := w+4, h+4
			ov, ok := oldView(o)
			nv := n.View()
			if !ok {
				panics++
				return
			}
			if d := grid.Diff(grid.FromANSI(ov, gw, gh), grid.FromANSI(nv, gw, gh)); d != "" {
				t.Fatalf("%s:\n%s", ctx, d)
			}
		}
		check()
		for range 50 {
			switch r := rng.IntN(14); {
			case r == 0:
				items := randomItems(rng)
				oi, ni := make([]old.Item, len(items)), make([]Item, len(items))
				for i, it := range items {
					oi[i], ni[i] = it, it
				}
				log = append(log, fmt.Sprint("items:", len(items)))
				o = runOld(o, o.SetItems(oi))
				n = runNew(n, n.SetItems(ni))
			case r == 1:
				i := rng.IntN(max(1, len(o.VisibleItems())))
				log = append(log, fmt.Sprint("select:", i))
				o.Select(i)
				n.Select(i)
			case r == 2:
				w, h = 10+rng.IntN(30), 4+rng.IntN(20)
				log = append(log, fmt.Sprint("size:", w, h))
				o.SetSize(w, h)
				n.SetSize(w, h)
			case r == 3 && len(o.Items()) > 0:
				i := rng.IntN(len(o.Items()))
				it := item{names[rng.IntN(len(names))], "edited"}
				log = append(log, fmt.Sprint("setitem:", i))
				o = runOld(o, o.SetItem(i, it))
				n = runNew(n, n.SetItem(i, it))
			default:
				name := listKeys[rng.IntN(len(listKeys))]
				k, ok := keyname.Parse(name)
				if !ok || len([]rune(name)) == 1 {
					k = keyname.Key{Code: []rune(name)[0], Text: name}
				}
				log = append(log, name)
				var oc tea.Cmd
				var nc runtime.Cmd
				o, oc = o.Update(teaconv.Key(k))
				n, nc = n.Update(k)
				o, n = runOld(o, oc), runNew(n, nc)
			}
			check()
		}
	}
}

// oldView is the old list's view; ok is false where it panics (a page left
// past the items by a filter's late matches).
func oldView(o old.Model) (v string, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return o.View(), true
}
