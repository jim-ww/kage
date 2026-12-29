// Package rowlist is the chat list's list: items drawn by a delegate a
// page at a time, a cursor, and a fuzzy filter typed above them.
//
// Its behaviour is that of Bubbles' list (MIT, Copyright (c) 2020-2025
// Charmbracelet, Inc), which it replaced, as kage set it up: no title,
// status bar, spinner or help; pagination dots optional.
package rowlist

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"

	"github.com/sahilm/fuzzy"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/key"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/runtime"
	"github.com/jim-ww/kage/ui/textinput"
)

// Item is one entry: FilterValue is what the filter matches.
type Item interface {
	FilterValue() string
}

// Delegate draws items and may act on messages.
type Delegate interface {
	// Render writes item, at index among the visible items, as text.
	Render(w io.Writer, m *Model, index int, item Item)
	// Height is the rows an item takes; Spacing the rows between items.
	Height() int
	Spacing() int
	Update(msg runtime.Msg, m *Model) runtime.Cmd
}

type filteredItem struct {
	index   int // in the unfiltered items
	item    Item
	matches []int // matched rune indices
}

type filteredItems []filteredItem

func (f filteredItems) items() []Item {
	out := make([]Item, len(f))
	for i, v := range f {
		out[i] = v.item
	}
	return out
}

// FilterFunc ranks targets against term.
type FilterFunc func(term string, targets []string) []Rank

// Rank is a target a filter matched: its index and matched runes.
type Rank struct {
	Index          int
	MatchedIndexes []int
}

// DefaultFilter is a fuzzy match, best first.
func DefaultFilter(term string, targets []string) []Rank {
	ranks := fuzzy.Find(term, targets)
	sort.Stable(ranks)
	out := make([]Rank, len(ranks))
	for i, r := range ranks {
		out[i] = Rank{Index: r.Index, MatchedIndexes: runeIndexes(targets[r.Index], r.MatchedIndexes)}
	}
	return out
}

// runeIndexes turns byte offsets into target into rune indices.
func runeIndexes(target string, byteIndexes []int) []int {
	if len(byteIndexes) == 0 {
		return byteIndexes
	}
	out := make([]int, len(byteIndexes))
	next, runeIndex := 0, 0
	for byteIndex := range target {
		for next < len(byteIndexes) && byteIndexes[next] == byteIndex {
			out[next] = runeIndex
			next++
		}
		runeIndex++
	}
	for next < len(byteIndexes) {
		out[next] = runeIndex
		next++
	}
	return out
}

// FilterState is whether, and how, the list is filtered.
type FilterState int

const (
	// Unfiltered: no filter.
	Unfiltered FilterState = iota
	// Filtering: the filter is being typed.
	Filtering
	// FilterApplied: a filter is set, not being typed.
	FilterApplied
)

func (f FilterState) String() string {
	return [...]string{"unfiltered", "filtering", "filter applied"}[f]
}

// KeyMap is the list's keys.
type KeyMap struct {
	CursorUp             key.Binding
	CursorDown           key.Binding
	NextPage             key.Binding
	PrevPage             key.Binding
	GoToStart            key.Binding
	GoToEnd              key.Binding
	Filter               key.Binding
	ClearFilter          key.Binding
	CancelWhileFiltering key.Binding
	AcceptWhileFiltering key.Binding
}

// DefaultKeyMap is vim-like browsing keys and "/" to filter.
func DefaultKeyMap() KeyMap {
	b := func(help, desc string, keys ...string) key.Binding {
		return key.NewBinding(key.WithKeys(keys...), key.WithHelp(help, desc))
	}
	return KeyMap{
		CursorUp:             b("↑/k", "up", "up", "k"),
		CursorDown:           b("↓/j", "down", "down", "j"),
		PrevPage:             b("←/h/pgup", "prev page", "left", "h", "pgup", "b", "u"),
		NextPage:             b("→/l/pgdn", "next page", "right", "l", "pgdown", "f", "d"),
		GoToStart:            b("g/home", "go to start", "home", "g"),
		GoToEnd:              b("G/end", "go to end", "end", "G"),
		Filter:               b("/", "filter", "/"),
		ClearFilter:          b("esc", "clear filter", "esc"),
		CancelWhileFiltering: b("esc", "cancel", "esc"),
		AcceptWhileFiltering: b("enter", "apply filter", "enter", "tab", "shift+tab", "ctrl+k", "up", "ctrl+j", "down"),
	}
}

// Styles is the list's own text: the empty list's note and the
// pagination.
type Styles struct {
	NoItems          draw.Style
	ArabicPagination draw.Style
	ActiveDot        draw.Style
	InactiveDot      draw.Style
}

// DefaultStyles are styles for a dark terminal.
func DefaultStyles() Styles {
	return Styles{
		NoItems:          draw.Style{Fg: draw.RGB(0x62, 0x62, 0x62)},
		ArabicPagination: draw.Style{Fg: draw.RGB(0x5c, 0x5c, 0x5c)},
		ActiveDot:        draw.Style{Fg: draw.RGB(0x97, 0x97, 0x97)},
		InactiveDot:      draw.Style{Fg: draw.RGB(0x3c, 0x3c, 0x3c)},
	}
}

const (
	bullet = "•"
	// filterPromptWidth is the filter prompt's width as the title styled
	// it (a column each side), and the idle spinner's column after it:
	// what the filter field's width leaves out.
	filterPromptWidth = len("Filter: ") + 2 + 1
)

// Paginator is the list's pages.
type Paginator struct {
	Page, PerPage, TotalPages int
}

// SetTotalPages sets the pages items fill.
func (p *Paginator) SetTotalPages(items int) int {
	if items < 1 || p.PerPage < 1 {
		return p.TotalPages
	}
	n := items / p.PerPage
	if items%p.PerPage > 0 {
		n++
	}
	p.TotalPages = n
	return n
}

// ItemsOnPage is the items on the current page.
func (p Paginator) ItemsOnPage(total int) int {
	if total < 1 {
		return 0
	}
	start, end := p.GetSliceBounds(total)
	return end - start
}

// GetSliceBounds is the current page's items' range.
func (p Paginator) GetSliceBounds(length int) (start, end int) {
	start = p.Page * p.PerPage
	return start, min(start+p.PerPage, length)
}

// PrevPage goes a page back.
func (p *Paginator) PrevPage() {
	if p.Page > 0 {
		p.Page--
	}
}

// NextPage goes a page on.
func (p *Paginator) NextPage() {
	if !p.OnLastPage() {
		p.Page++
	}
}

// OnLastPage reports whether this is the last page.
func (p Paginator) OnLastPage() bool { return p.Page == p.TotalPages-1 }

// OnFirstPage reports whether this is the first page.
func (p Paginator) OnFirstPage() bool { return p.Page == 0 }

// Model is the list.
type Model struct {
	// InfiniteScrolling wraps the cursor around the ends.
	InfiniteScrolling bool
	KeyMap            KeyMap
	Filter            FilterFunc
	Styles            Styles
	Paginator         Paginator
	FilterInput       textinput.Model

	showPagination bool
	width, height  int
	cursor         int
	filterState    FilterState
	held           int // the item selected while a filter is typed
	items          []Item
	filteredItems  filteredItems
	delegate       Delegate
}

// New is a list of items drawn by delegate, width by height.
func New(items []Item, delegate Delegate, width, height int) Model {
	fi := textinput.New()
	fi.Prompt = "Filter: "
	fi.CharLimit = 64
	fi.Focus()
	m := Model{
		KeyMap:      DefaultKeyMap(),
		Filter:      DefaultFilter,
		Styles:      DefaultStyles(),
		FilterInput: fi,
		Paginator:   Paginator{PerPage: 1, TotalPages: 1},
		// Shown until SetShowPagination says otherwise.
		showPagination: true,
		width:          width,
		height:         height,
		delegate:       delegate,
		items:          items,
	}
	m.updatePagination()
	m.updateKeybindings()
	return m
}

// SetShowPagination shows the pagination dots under the items.
func (m *Model) SetShowPagination(v bool) {
	m.showPagination = v
	m.updatePagination()
}

// Items is every item, filtered or not.
func (m Model) Items() []Item { return m.items }

// SetItems replaces the items, the cursor staying at the same item index, or
// on the first shown if a filter in place, run again, leaves it out: the
// caller selects the item it's about with SelectItem.
func (m *Model) SetItems(items []Item) runtime.Cmd {
	selected := m.GlobalIndex()
	m.items = items
	m.refilter()
	if m.filterState == FilterApplied {
		m.Select(max(0, m.visibleIndex(selected)))
	}
	m.updateKeybindings()
	return nil
}

// refilter runs a filter in place again.
func (m *Model) refilter() {
	if m.filterState != Unfiltered {
		m.filteredItems = m.filterMatches()
	}
	m.updatePagination()
}

// visibleIndex is where the filter shows item index, -1 if it doesn't.
func (m Model) visibleIndex(index int) int {
	return slices.IndexFunc(m.filteredItems, func(f filteredItem) bool { return f.index == index })
}

// SelectItem selects item index, counted among all of them. A set filter that
// leaves it out is dropped, rather than another item selected for it.
func (m *Model) SelectItem(index int) {
	switch {
	case index < 0:
		m.GoToStart()
	case m.filterState == Filtering:
		m.held = index
	case m.filterState == FilterApplied:
		visible := m.visibleIndex(index)
		if visible < 0 {
			m.ClearFilter()
			visible = index
		}
		m.Select(visible)
	default:
		m.Select(index)
	}
}

// Select puts the cursor on visible item index, selecting it.
func (m *Model) Select(index int) {
	m.Paginator.Page = index / m.Paginator.PerPage
	m.cursor = index % m.Paginator.PerPage
	if m.filterState == Filtering {
		m.held = m.ItemIndex(index)
	}
}

// SetItem replaces item index; a filter in place is run again, unless it
// would leave out the item selected (see SelectItem).
func (m *Model) SetItem(index int, item Item) runtime.Cmd {
	selected := m.GlobalIndex()
	m.items[index] = item
	m.refilter()
	if m.filterState != Unfiltered {
		m.SelectItem(selected)
	}
	return nil
}

// VisibleItems is the items shown: the filter's matches, or all.
func (m Model) VisibleItems() []Item {
	if m.filterState != Unfiltered {
		return m.filteredItems.items()
	}
	return m.items
}

// SelectedItem is the item under the cursor, nil if none.
func (m Model) SelectedItem() Item {
	i := m.Index()
	items := m.VisibleItems()
	if i < 0 || len(items) <= i {
		return nil
	}
	return items[i]
}

// MatchesForItem is the runes the filter matched in visible item index.
func (m Model) MatchesForItem(index int) []int {
	if m.filteredItems == nil || index >= len(m.filteredItems) {
		return nil
	}
	return m.filteredItems[index].matches
}

// Filtered reports whether visible item index has filter matches to show.
func (m Model) Filtered(index int) bool {
	return (m.filterState == Filtering || m.filterState == FilterApplied) && index < len(m.filteredItems)
}

// Index is the cursor's index among the visible items.
func (m Model) Index() int { return m.Paginator.Page*m.Paginator.PerPage + m.cursor }

// GlobalIndex is the selected item's index among all items: the cursor's, or
// while a filter is typed the one from before, until enter picks a match.
func (m Model) GlobalIndex() int {
	switch m.filterState {
	case Unfiltered:
		return m.Index()
	case Filtering:
		return m.held
	}
	return m.ItemIndex(m.Index())
}

// ItemIndex is visible item index's index among all items, -1 if there's no
// such visible item.
func (m Model) ItemIndex(visible int) int {
	switch {
	case visible < 0 || visible >= len(m.VisibleItems()):
		return -1
	case m.filterState == Unfiltered:
		return visible
	}
	return m.filteredItems[visible].index
}

// Cursor is the cursor's row on its page.
func (m Model) Cursor() int { return m.cursor }

// CursorUp moves the cursor an item up.
func (m *Model) CursorUp() {
	m.cursor--
	if m.cursor < 0 && m.Paginator.OnFirstPage() {
		if m.InfiniteScrolling {
			m.GoToEnd()
			return
		}
		m.cursor = 0
		return
	}
	if m.cursor >= 0 {
		return
	}
	m.Paginator.PrevPage()
	m.cursor = m.maxCursorIndex()
}

// CursorDown moves the cursor an item down.
func (m *Model) CursorDown() {
	maxCursor := m.maxCursorIndex()
	m.cursor++
	if m.cursor <= maxCursor {
		return
	}
	if !m.Paginator.OnLastPage() {
		m.Paginator.NextPage()
		m.cursor = 0
		return
	}
	m.cursor = max(0, maxCursor)
	if m.InfiniteScrolling {
		m.GoToStart()
	}
}

// GoToStart moves the cursor to the first item.
func (m *Model) GoToStart() {
	m.Paginator.Page = 0
	m.cursor = 0
}

// GoToEnd moves the cursor to the last item.
func (m *Model) GoToEnd() {
	m.Paginator.Page = max(0, m.Paginator.TotalPages-1)
	m.cursor = m.maxCursorIndex()
}

func (m *Model) maxCursorIndex() int {
	return max(0, m.Paginator.ItemsOnPage(len(m.VisibleItems()))-1)
}

// FilterState is whether, and how, the list is filtered.
func (m Model) FilterState() FilterState { return m.filterState }

// FilterValue is the filter typed.
func (m Model) FilterValue() string { return m.FilterInput.Value() }

// Width is the list's width.
func (m Model) Width() int { return m.width }

// Height is the list's height.
func (m Model) Height() int { return m.height }

// SetWidth sets the list's width.
func (m *Model) SetWidth(v int) { m.SetSize(v, m.height) }

// SetHeight sets the list's height.
func (m *Model) SetHeight(v int) { m.SetSize(m.width, v) }

// SetSize sets the list's size.
func (m *Model) SetSize(width, height int) {
	m.width, m.height = width, height
	m.FilterInput.SetWidth(width - filterPromptWidth)
	m.updatePagination()
	m.updateKeybindings()
}

// ClearFilter shows every item again, the one selected still selected.
func (m *Model) ClearFilter() {
	if m.filterState == Unfiltered {
		return
	}
	selected := m.GlobalIndex()
	m.filterState = Unfiltered
	m.FilterInput.Reset()
	m.filteredItems = nil
	m.updatePagination()
	m.updateKeybindings()
	m.SelectItem(selected)
}

func (m Model) itemsAsFilterItems() filteredItems {
	fi := make([]filteredItem, len(m.items))
	for i, item := range m.items {
		fi[i] = filteredItem{index: i, item: item}
	}
	return fi
}

func (m *Model) updateKeybindings() {
	km := &m.KeyMap
	if m.filterState == Filtering {
		for _, b := range []*key.Binding{&km.CursorUp, &km.CursorDown, &km.NextPage, &km.PrevPage, &km.GoToStart, &km.GoToEnd, &km.Filter, &km.ClearFilter} {
			b.SetEnabled(false)
		}
		km.CancelWhileFiltering.SetEnabled(true)
		km.AcceptWhileFiltering.SetEnabled(m.FilterInput.Value() != "")
		return
	}
	hasItems := len(m.items) != 0
	km.CursorUp.SetEnabled(hasItems)
	km.CursorDown.SetEnabled(hasItems)
	hasPages := m.Paginator.TotalPages > 1
	km.NextPage.SetEnabled(hasPages)
	km.PrevPage.SetEnabled(hasPages)
	km.GoToStart.SetEnabled(hasItems)
	km.GoToEnd.SetEnabled(hasItems)
	km.Filter.SetEnabled(hasItems)
	km.ClearFilter.SetEnabled(m.filterState == FilterApplied)
	km.CancelWhileFiltering.SetEnabled(false)
	km.AcceptWhileFiltering.SetEnabled(false)
}

// chromeRows is the rows above and below the items: the filter's (always
// one, two while typing it) and the pagination's.
func (m Model) chromeRows() int {
	rows := lineCount(m.titleView())
	if m.showPagination {
		rows += lineCount(m.paginationView())
	}
	return rows
}

func (m *Model) updatePagination() {
	index := m.Index()
	avail := m.height - m.chromeRows()
	m.Paginator.PerPage = max(1, avail/(m.delegate.Height()+m.delegate.Spacing()))
	if n := len(m.VisibleItems()); n < 1 {
		m.Paginator.SetTotalPages(1)
	} else {
		m.Paginator.SetTotalPages(n)
	}
	m.Paginator.Page = index / m.Paginator.PerPage
	m.cursor = index % m.Paginator.PerPage
	if m.Paginator.Page >= m.Paginator.TotalPages-1 {
		m.Paginator.Page = max(0, m.Paginator.TotalPages-1)
	}
}

// Update browses or filters on a key press.
func (m Model) Update(msg runtime.Msg) (Model, runtime.Cmd) {
	if m.filterState == Filtering {
		return m, m.handleFiltering(msg)
	}
	return m, m.handleBrowsing(msg)
}

func (m *Model) handleBrowsing(msg runtime.Msg) runtime.Cmd {
	if k, ok := msg.(keyname.Key); ok {
		km := m.KeyMap
		switch {
		case key.Matches(k, km.ClearFilter):
			m.ClearFilter()
		case key.Matches(k, km.CursorUp):
			m.CursorUp()
		case key.Matches(k, km.CursorDown):
			m.CursorDown()
		case key.Matches(k, km.PrevPage):
			m.Paginator.PrevPage()
		case key.Matches(k, km.NextPage):
			m.Paginator.NextPage()
		case key.Matches(k, km.GoToStart):
			m.GoToStart()
		case key.Matches(k, km.GoToEnd):
			m.GoToEnd()
		case key.Matches(k, km.Filter):
			if m.FilterInput.Value() == "" {
				m.filteredItems = m.itemsAsFilterItems()
			}
			m.held = m.GlobalIndex()
			m.GoToStart()
			m.filterState = Filtering
			m.FilterInput.CursorEnd()
			m.FilterInput.Focus()
			m.updateKeybindings()
			return textinput.Blink
		}
	}
	cmd := m.delegate.Update(msg, m)
	m.cursor = min(max(m.cursor, 0), m.maxCursorIndex())
	return cmd
}

func (m *Model) handleFiltering(msg runtime.Msg) runtime.Cmd {
	var cmds []runtime.Cmd
	if k, ok := msg.(keyname.Key); ok {
		switch {
		case key.Matches(k, m.KeyMap.CancelWhileFiltering):
			m.ClearFilter()
			m.KeyMap.Filter.SetEnabled(true)
			m.KeyMap.ClearFilter.SetEnabled(false)
		case key.Matches(k, m.KeyMap.AcceptWhileFiltering):
			if len(m.items) == 0 {
				break
			}
			if len(m.VisibleItems()) == 0 {
				m.ClearFilter()
				break
			}
			m.FilterInput.Blur()
			m.filterState = FilterApplied
			m.updateKeybindings()
			if m.FilterInput.Value() == "" {
				m.ClearFilter()
			}
		}
	}
	next, cmd := m.FilterInput.Update(msg)
	changed := m.FilterInput.Value() != next.Value()
	m.FilterInput = next
	cmds = append(cmds, cmd)
	if changed {
		m.filteredItems = m.filterMatches()
		m.GoToStart()
		m.KeyMap.AcceptWhileFiltering.SetEnabled(m.FilterInput.Value() != "")
	}
	m.updatePagination()
	return runtime.Batch(cmds...)
}

func lineCount(s string) int { return strings.Count(s, "\n") + 1 }

func styled(s string, st draw.Style) string {
	if s == "" || st == (draw.Style{}) {
		return s
	}
	return draw.SGR(st) + s + "\x1b[m"
}

// padBlock pads every line of s to the widest one's width, as sty
// lays out a block.
func padBlock(lines []string) []string {
	w := 0
	for _, l := range lines {
		w = max(w, draw.Width(l))
	}
	for i, l := range lines {
		if pad := w - draw.Width(l); pad > 0 {
			lines[i] = l + strings.Repeat(" ", pad)
		}
	}
	return lines
}

// View is the list as text: the filter's row (blank unless it's being
// typed), the page of items, and the pagination if shown.
func (m Model) View() string {
	title := m.titleView()
	avail := m.height - lineCount(title)
	var pagination string
	if m.showPagination {
		pagination = m.paginationView()
		avail -= lineCount(pagination)
	}
	content := strings.Split(m.populatedView(), "\n")
	for len(content) < avail {
		content = append(content, "")
	}
	lines := append(strings.Split(title, "\n"), padBlock(content)...)
	if m.showPagination {
		lines = append(lines, strings.Split(pagination, "\n")...)
	}
	return strings.Join(padBlock(lines), "\n")
}

// titleView is the filter field while it's typed, after two columns, with
// a blank row under it; else empty.
func (m Model) titleView() string {
	if m.filterState != Filtering {
		return ""
	}
	view := "  " + m.FilterInput.View()
	return view + "\n" + strings.Repeat(" ", draw.Width(view))
}

// paginationView is the pages as dots (or "page/pages" when the dots
// don't fit) after a blank row and two columns; empty for one page.
func (m Model) paginationView() string {
	if m.Paginator.TotalPages < 2 {
		return ""
	}
	var s strings.Builder
	for i := range m.Paginator.TotalPages {
		st := m.Styles.InactiveDot
		if i == m.Paginator.Page {
			st = m.Styles.ActiveDot
		}
		s.WriteString(styled(bullet, st))
	}
	dots := s.String()
	if draw.Width(dots) > m.width {
		dots = styled(fmt.Sprintf("%d/%d", m.Paginator.Page+1, m.Paginator.TotalPages), m.Styles.ArabicPagination)
	}
	row := "  " + dots
	return strings.Repeat(" ", draw.Width(row)) + "\n" + row
}

// PageItems are the items on the page shown, the index of the first, and
// the row of View it starts at; each takes the delegate's height and
// spacing after it.
func (m Model) PageItems() (items []Item, first, top int) {
	all := m.VisibleItems()
	start, end := m.Paginator.GetSliceBounds(len(all))
	start = min(start, end)
	return all[start:end], start, lineCount(m.titleView())
}

func (m Model) populatedView() string {
	items := m.VisibleItems()
	if len(items) == 0 {
		if m.filterState == Filtering {
			return ""
		}
		return styled("No items.", m.Styles.NoItems)
	}
	var b strings.Builder
	start, end := m.Paginator.GetSliceBounds(len(items))
	// A filter's late matches can leave the page past the items.
	start = min(start, end)
	page := items[start:end]
	for i, item := range page {
		m.delegate.Render(&b, &m, i+start, item)
		if i != len(page)-1 {
			b.WriteString(strings.Repeat("\n", m.delegate.Spacing()+1))
		}
	}
	if onPage := m.Paginator.ItemsOnPage(len(items)); onPage < m.Paginator.PerPage {
		n := (m.Paginator.PerPage - onPage) * (m.delegate.Height() + m.delegate.Spacing())
		b.WriteString(strings.Repeat("\n", n))
	}
	return b.String()
}

// filterMatches is the items the filter typed matches, all if none is.
func (m Model) filterMatches() filteredItems {
	if m.FilterInput.Value() == "" {
		return m.itemsAsFilterItems()
	}
	targets := make([]string, len(m.items))
	for i, t := range m.items {
		targets[i] = t.FilterValue()
	}
	matches := filteredItems{}
	for _, r := range m.Filter(m.FilterInput.Value(), targets) {
		matches = append(matches, filteredItem{index: r.Index, item: m.items[r.Index], matches: r.MatchedIndexes})
	}
	return matches
}
