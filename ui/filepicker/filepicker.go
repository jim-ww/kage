// Package filepicker is a file picker. It began as a fork of Bubbles'
// filepicker (MIT, Charmbracelet, Inc), for sorting by creation or
// modification time (ascending or descending), toggled with a key.
package filepicker

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/ui/runtime"

	"github.com/dustin/go-humanize"
	"github.com/jim-ww/kage/textsafe"
	"github.com/jim-ww/kage/ui/ansi"
	"github.com/jim-ww/kage/ui/key"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/sty"
)

// Now is the time file dates are shown relative to, swapped for a fixed
// clock by tests that compare rendered frames.
var Now = time.Now

var lastID int64

func nextID() int {
	return int(atomic.AddInt64(&lastID, 1))
}

// New returns a new filepicker model with default styling and key bindings.
func New() Model {
	return Model{
		id:               nextID(),
		CurrentDirectory: ".",
		Cursor:           ">",
		AllowedTypes:     []string{},
		selected:         0,
		ShowPermissions:  true,
		ShowSize:         true,
		ShowHidden:       false,
		DirAllowed:       false,
		FileAllowed:      true,
		AutoHeight:       true,
		height:           0,
		maxIdx:           0,
		minIdx:           0,
		selectedStack:    newStack(),
		minStack:         newStack(),
		KeyMap:           DefaultKeyMap(),
		Styles:           DefaultStyles(),
		SortField:        SortByUpdated,
		SortAscending:    false,
		DirsFirst:        true,
		ShowDate:         true,
	}
}

// readDirMsg answers picker id's read'th read of a directory.
type readDirMsg struct {
	id, read int
	entries  []entry
	err      error
}

// entry is a directory entry with everything View, sorting and Open need
// stat'ed once at read time, rather than lstat'ing (os.DirEntry.Info) and
// resolving symlinks again on every render, comparison and keypress.
type entry struct {
	name string
	// info is nil when the entry vanished or couldn't be stat'ed between
	// listing the directory and reading it.
	info      os.FileInfo
	isDir     bool
	isSymlink bool
	// symlinkPath is a symlink's resolved target ("" if unresolvable), and
	// symlinkDir whether that target is a directory.
	symlinkPath string
	symlinkDir  bool
	// nameDisplay is the name, plus " → target" for symlinks, and
	// nameWidth its rendered width.
	nameDisplay string
	nameWidth   int
	hidden      bool
	group       int
	size        string
	modTime     time.Time
	ctime       time.Time
}

func newEntry(dir string, d os.DirEntry) entry {
	e := statEntry(dir, d)
	// A file name can hold control characters (one saved from a message,
	// say); only its shown form drops them.
	e.nameDisplay = textsafe.Clean(e.name)
	if e.isSymlink {
		e.nameDisplay += " → " + textsafe.Clean(e.symlinkPath)
	}
	e.nameWidth = sty.Width(e.nameDisplay)
	return e
}

func statEntry(dir string, d os.DirEntry) entry {
	e := entry{name: d.Name(), isDir: d.IsDir()}
	e.hidden, _ = IsHidden(e.name)
	e.group = entryGroup(e.isDir, e.hidden)
	info, err := d.Info()
	if err != nil {
		return e
	}
	e.info = info
	e.size = strings.Replace(humanize.Bytes(uint64(info.Size())), " ", "", 1) //nolint:gosec
	e.modTime = info.ModTime()
	e.ctime = entryTime(SortByCreated, info)
	if info.Mode()&os.ModeSymlink != 0 {
		e.isSymlink = true
		e.symlinkPath, _ = filepath.EvalSymlinks(filepath.Join(dir, e.name))
		if e.symlinkPath != "" {
			if target, err := os.Stat(e.symlinkPath); err == nil {
				e.symlinkDir = target.IsDir()
			}
		}
	}
	return e
}

// time returns the timestamp entries are sorted by and display under field.
func (e entry) time(field SortField) time.Time {
	if field == SortByCreated {
		return e.ctime
	}
	return e.modTime
}

// opensAsDir reports whether Open descends into e: a directory, or a
// symlink to one.
func (e entry) opensAsDir() bool {
	return e.isDir || e.symlinkDir
}

const (
	marginBottom = 5
	// permissionWidth is the rendered width of a Go os.FileMode.String(),
	// e.g. "-rw-r--r--" — always exactly 10 characters.
	permissionWidth = 10
	fileSizeWidth   = 7
	// dateWidth fits the longest humanize.Time output in common use, e.g.
	// "23 minutes ago" (15 chars).
	dateWidth   = 15
	paddingLeft = 2
	// minNameWidth is the narrowest name column MaxWidth squeezes names into
	// before dropping the size/date columns to make room instead.
	minNameWidth = 12
)

// SortField selects which timestamp file entries are sorted by.
type SortField int

const (
	// SortByUpdated sorts by modification time (mtime).
	SortByUpdated SortField = iota
	// SortByCreated sorts by creation time (ctime on Linux; the closest
	// approximation available without platform-specific birth-time APIs).
	SortByCreated
)

// String returns a short label for the sort field, e.g. for status lines.
func (f SortField) String() string {
	switch f {
	case SortByCreated:
		return "created"
	default:
		return "updated"
	}
}

// ParseSortField is String's inverse, for restoring a persisted sort field
// from config. Anything other than "created" (including "", "updated", or
// an unrecognized value) resolves to SortByUpdated.
func ParseSortField(s string) SortField {
	if s == "created" {
		return SortByCreated
	}
	return SortByUpdated
}

// KeyMap defines key bindings for each user action. Sort cycling isn't
// bound here — the host app owns that keybinding (config-overridable, and
// matched by key code rather than the layout-dependent typed character) and
// drives it through CycleSort instead.
type KeyMap struct {
	GoToTop      key.Binding
	GoToLast     key.Binding
	Down         key.Binding
	Up           key.Binding
	HalfPageUp   key.Binding
	HalfPageDown key.Binding
	PageUp       key.Binding
	PageDown     key.Binding
	Back         key.Binding
	Open         key.Binding
	Select       key.Binding
}

// DefaultKeyMap defines the default keybindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		GoToTop:      key.NewBinding(key.WithKeys("g"), key.WithHelp("g", "first")),
		GoToLast:     key.NewBinding(key.WithKeys("G"), key.WithHelp("G", "last")),
		Down:         key.NewBinding(key.WithKeys("j", "down", "ctrl+n"), key.WithHelp("j", "down")),
		Up:           key.NewBinding(key.WithKeys("k", "up", "ctrl+p"), key.WithHelp("k", "up")),
		HalfPageUp:   key.NewBinding(key.WithKeys("ctrl+u"), key.WithHelp("ctrl+u", "half page up")),
		HalfPageDown: key.NewBinding(key.WithKeys("ctrl+d"), key.WithHelp("ctrl+d", "half page down")),
		PageUp:       key.NewBinding(key.WithKeys("K", "pgup"), key.WithHelp("pgup", "page up")),
		PageDown:     key.NewBinding(key.WithKeys("J", "pgdown"), key.WithHelp("pgdown", "page down")),
		Back:         key.NewBinding(key.WithKeys("h", "backspace", "left", "esc"), key.WithHelp("h", "back")),
		Open:         key.NewBinding(key.WithKeys("l", "right", "enter"), key.WithHelp("l", "open")),
		Select:       key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "select")),
	}
}

// Styles defines the possible customizations for styles in the file picker.
type Styles struct {
	DisabledCursor   sty.Style
	Cursor           sty.Style
	Symlink          sty.Style
	Directory        sty.Style
	File             sty.Style
	DisabledFile     sty.Style
	Permission       sty.Style
	Selected         sty.Style
	DisabledSelected sty.Style
	FileSize         sty.Style
	Date             sty.Style
	EmptyDirectory   sty.Style
}

// DefaultStyles defines the default styling for the file picker.
func DefaultStyles() Styles {
	return Styles{
		DisabledCursor:   sty.NewStyle().Foreground(sty.Color("247")),
		Cursor:           sty.NewStyle().Foreground(sty.Color("212")),
		Symlink:          sty.NewStyle().Foreground(sty.Color("36")),
		Directory:        sty.NewStyle().Foreground(sty.Color("99")),
		File:             sty.NewStyle(),
		DisabledFile:     sty.NewStyle().Foreground(sty.Color("243")),
		DisabledSelected: sty.NewStyle().Foreground(sty.Color("247")),
		Permission:       sty.NewStyle().Foreground(sty.Color("244")),
		Selected:         sty.NewStyle().Foreground(sty.Color("212")).Bold(true),
		FileSize:         sty.NewStyle().Foreground(sty.Color("240")),
		Date:             sty.NewStyle().Foreground(sty.Color("240")),
		EmptyDirectory:   sty.NewStyle().Foreground(sty.Color("240")).PaddingLeft(paddingLeft).SetString("Bummer. No Files Found."),
	}
}

// Model represents a file picker.
type Model struct {
	id int

	// Path is the path which the user has selected with the file picker.
	Path string

	// CurrentDirectory is the directory that the user is currently in.
	CurrentDirectory string

	// AllowedTypes specifies which file types the user may select.
	// If empty the user may select any file.
	AllowedTypes []string

	KeyMap KeyMap
	// files are CurrentDirectory's, nil until they're read, and readErr why
	// they couldn't be. reads counts the reads asked for: only the last
	// one's answer counts.
	files           []entry
	readErr         error
	reads           int
	ShowPermissions bool
	ShowSize        bool
	ShowHidden      bool
	DirAllowed      bool
	FileAllowed     bool

	// SortField selects whether entries are ordered by creation or
	// modification time. Toggled via CycleSort.
	SortField SortField
	// SortAscending selects sort direction. Toggled via CycleSort.
	SortAscending bool
	// DirsFirst groups directories before files regardless of sort order,
	// each group internally sorted by SortField/SortAscending. When false,
	// directories and files are interleaved purely by SortField.
	DirsFirst bool
	// ShowDate renders the timestamp matching the active SortField (created
	// or updated, whichever is currently sorted on) alongside each entry.
	ShowDate bool

	// Width, when > 0, is the minimum rendered width of each row: the name
	// column is padded to fill it (beyond whatever the longest visible name
	// already needs), so the size/date columns land flush against the same
	// right edge on every row regardless of name length, instead of
	// trailing right after the shortest name in view. 0 falls back to
	// padding names only to the widest name currently on screen.
	Width int

	// MaxWidth, when > 0, caps every row's rendered width so a host can fit
	// rows into a box without them wrapping: names too long for the name
	// column are truncated with "…", and if not even minNameWidth columns
	// are left for names, the date and then the size column are dropped.
	// Takes precedence over Width.
	MaxWidth int

	FileSelected  string
	selected      int
	selectedStack stack

	minIdx   int
	maxIdx   int
	minStack stack

	height     int
	AutoHeight bool

	Cursor string
	Styles Styles

	// forwardStack holds directories left via Back, most-recently-left last,
	// so GoForward can redescend into them (browser-style forward button).
	// Cleared whenever Open descends into a directory that isn't a forward
	// replay, since that's a fresh navigation branch.
	forwardStack []navFrame
}

// navFrame captures a previously-visited directory and the cursor position
// within it, letting Back/GoForward restore it exactly rather than just
// remembering which path it was.
type navFrame struct {
	dir      string
	selected int
	minIdx   int
}

type stack struct {
	Push   func(int)
	Pop    func() int
	Length func() int
}

func newStack() stack {
	slice := make([]int, 0)
	return stack{
		Push: func(i int) {
			slice = append(slice, i)
		},
		Pop: func() int {
			res := slice[len(slice)-1]
			slice = slice[:len(slice)-1]
			return res
		},
		Length: func() int {
			return len(slice)
		},
	}
}

func (m *Model) pushView(selected, minimum int) {
	m.selectedStack.Push(selected)
	m.minStack.Push(minimum)
}

func (m *Model) popView() (selected, minimum int) {
	return m.selectedStack.Pop(), m.minStack.Pop()
}

// entryTime returns the timestamp used for sorting/displaying a directory
// entry, according to field. Creation time falls back to mtime on
// platforms/filesystems where ctime isn't available (see entryCtime).
func entryTime(field SortField, info os.FileInfo) time.Time {
	if field == SortByUpdated {
		return info.ModTime()
	}
	if t, ok := entryCtime(info); ok {
		return t
	}
	return info.ModTime()
}

// entryGroup ranks an entry into one of four buckets so DirsFirst sorting
// (see sortEntries) lists dirs before hidden dirs before files before hidden
// files, rather than lumping hidden entries in wherever their name/time
// happens to land within the dir/file split.
func entryGroup(isDir, isHidden bool) int {
	switch {
	case isDir && !isHidden:
		return 0
	case isDir && isHidden:
		return 1
	case !isHidden:
		return 2
	default:
		return 3
	}
}

func sortEntries(entries []entry, field SortField, ascending, dirsFirst bool) {
	sort.Slice(entries, func(i, j int) bool {
		ei, ej := &entries[i], &entries[j]
		if dirsFirst && ei.group != ej.group {
			return ei.group < ej.group
		}
		if ei.info == nil || ej.info == nil {
			return ei.name < ej.name
		}
		ti, tj := ei.time(field), ej.time(field)
		if ti.Equal(tj) {
			return ei.name < ej.name
		}
		if ascending {
			return ti.Before(tj)
		}
		return ti.After(tj)
	})
}

// goTo makes dir the current directory, with the cursor and the first row
// where they're given once it's read. Until then it has no rows: the ones
// shown so far are another directory's.
func (m *Model) goTo(dir string, selected, minIdx int) runtime.Cmd {
	m.CurrentDirectory = dir
	m.selected, m.minIdx, m.maxIdx = selected, minIdx, minIdx+m.Height()-1
	m.files, m.readErr = nil, nil
	return m.readDir(dir, m.ShowHidden)
}

// move moves the cursor and the window by so many entries, as far as there
// are any. While they're being read, the cursor stays where goTo put it.
func (m *Model) move(cursor, window int) {
	if len(m.files) == 0 {
		return
	}
	m.selected += cursor
	m.minIdx += window
	m.fit()
}

// fit keeps the cursor on an entry and in the window, and the window on the
// entries.
func (m *Model) fit() {
	height := max(1, m.Height())
	m.selected = max(0, min(m.selected, len(m.files)-1))
	m.minIdx = max(0, min(m.minIdx, len(m.files)-height))
	m.minIdx = min(max(m.minIdx, m.selected-height+1), m.selected)
	m.maxIdx = m.minIdx + height - 1
}

func (m *Model) readDir(path string, showHidden bool) runtime.Cmd {
	m.reads++
	id, read, sortField, sortAscending, dirsFirst := m.id, m.reads, m.SortField, m.SortAscending, m.DirsFirst
	return func() runtime.Msg {
		dirEntries, err := os.ReadDir(path)
		if err != nil {
			return readDirMsg{id: id, read: read, entries: []entry{}, err: err}
		}

		entries := make([]entry, 0, len(dirEntries))
		for _, d := range dirEntries {
			if !showHidden {
				if hidden, _ := IsHidden(d.Name()); hidden {
					continue
				}
			}
			entries = append(entries, newEntry(path, d))
		}
		sortEntries(entries, sortField, sortAscending, dirsFirst)
		return readDirMsg{id: id, read: read, entries: entries}
	}
}

// SetHeight sets the height of the file picker, resizing the visible
// window from its current top row and scrolling it just enough to keep the
// cursor in view.
func (m *Model) SetHeight(h int) {
	m.height = h
	m.maxIdx = m.minIdx + h - 1
	if m.selected > m.maxIdx {
		m.maxIdx = m.selected
		m.minIdx = max(0, m.selected-h+1)
	}
}

// SetMaxWidth sets the maximum rendered row width; see the MaxWidth field
// doc.
func (m *Model) SetMaxWidth(w int) {
	m.MaxWidth = w
}

// SetWidth sets the minimum rendered row width; see the Width field doc.
func (m *Model) SetWidth(w int) {
	m.Width = w
}

// Height returns the height of the file picker.
func (m *Model) Height() int {
	return m.height
}

// Init initializes the file picker model.
func (m *Model) Init() runtime.Cmd {
	return m.readDir(m.CurrentDirectory, m.ShowHidden)
}

// Update handles user interactions within the file picker model.
func (m *Model) Update(msg runtime.Msg) runtime.Cmd {
	switch msg := msg.(type) {
	case readDirMsg:
		if msg.id != m.id || msg.read != m.reads {
			break
		}
		m.files, m.readErr = msg.entries, msg.err
		m.fit()
	case runtime.WindowSizeMsg:
		if m.AutoHeight {
			m.SetHeight(msg.Height - marginBottom)
		}
		m.maxIdx = m.Height() - 1
	case keyname.Key:
		switch {
		case keyname.Matches(msg, m.KeyMap.GoToTop):
			m.move(-len(m.files), -len(m.files))
		case keyname.Matches(msg, m.KeyMap.GoToLast):
			m.move(len(m.files), len(m.files))
		case keyname.Matches(msg, m.KeyMap.Down):
			m.move(1, 0)
		case keyname.Matches(msg, m.KeyMap.Up):
			m.move(-1, 0)
		case keyname.Matches(msg, m.KeyMap.HalfPageDown):
			half := max(1, m.Height()/2)
			m.move(half, half)
		case keyname.Matches(msg, m.KeyMap.HalfPageUp):
			half := max(1, m.Height()/2)
			m.move(-half, -half)
		case keyname.Matches(msg, m.KeyMap.PageDown):
			m.move(m.Height(), m.Height())
		case keyname.Matches(msg, m.KeyMap.PageUp):
			m.move(-m.Height(), -m.Height())
		case keyname.Matches(msg, m.KeyMap.Back):
			m.forwardStack = append(m.forwardStack, navFrame{
				dir: m.CurrentDirectory, selected: m.selected, minIdx: m.minIdx,
			})
			selected, minIdx := 0, 0
			if m.selectedStack.Length() > 0 {
				selected, minIdx = m.popView()
			}
			return m.goTo(filepath.Dir(m.CurrentDirectory), selected, minIdx)
		case keyname.Matches(msg, m.KeyMap.Open):
			if len(m.files) == 0 {
				break
			}

			f := m.files[m.selected]
			if f.info == nil || (f.isSymlink && f.symlinkPath == "") {
				break
			}
			isDir := f.opensAsDir()

			if (!isDir && m.FileAllowed) || (isDir && m.DirAllowed) {
				if keyname.Matches(msg, m.KeyMap.Select) {
					// Select the current path as the selection
					m.Path = filepath.Join(m.CurrentDirectory, f.name)
				}
			}

			if !isDir {
				break
			}

			m.pushView(m.selected, m.minIdx)
			// A fresh descent, as opposed to GoForward retracing one just
			// left via Back, invalidates whatever forward history existed —
			// same convention as a browser: navigating anywhere new after
			// going back drops the forward stack.
			m.forwardStack = nil
			return m.goTo(filepath.Join(m.CurrentDirectory, f.name), 0, 0)
		}
	}
	return nil
}

// CycleSort advances to the next of four sort states in a fixed order:
// updated-desc (default) → updated-asc → created-desc → created-asc → back,
// and returns a command to re-read the current directory under it. The host
// app calls this from its own keybinding rather than the picker owning one
// itself, so the binding stays config-overridable and matched by key code.
func (m *Model) CycleSort() runtime.Cmd {
	switch {
	case m.SortField == SortByUpdated && !m.SortAscending:
		m.SortField, m.SortAscending = SortByUpdated, true
	case m.SortField == SortByUpdated && m.SortAscending:
		m.SortField, m.SortAscending = SortByCreated, false
	case m.SortField == SortByCreated && !m.SortAscending:
		m.SortField, m.SortAscending = SortByCreated, true
	default:
		m.SortField, m.SortAscending = SortByUpdated, false
	}
	m.selected = 0
	m.minIdx = 0
	m.maxIdx = m.Height() - 1
	return m.readDir(m.CurrentDirectory, m.ShowHidden)
}

// CanGoBack reports whether Back (KeyMap.Back, or a host-driven equivalent
// like a mouse click) has a parent directory to return to — i.e. whether any
// directory has been descended into this session.
func (m *Model) CanGoBack() bool {
	return m.selectedStack.Length() > 0
}

// CanGoForward reports whether GoForward has a directory to redescend into.
func (m *Model) CanGoForward() bool {
	return len(m.forwardStack) > 0
}

// GoForward redescends into the directory most recently left via Back,
// restoring its cursor position, mirroring a browser's forward button. A
// no-op if CanGoForward is false. Driven by the host app (e.g. a mouse click
// on a forward button) rather than bound to a key here, same as CycleSort.
func (m *Model) GoForward() runtime.Cmd {
	if !m.CanGoForward() {
		return nil
	}
	frame := m.forwardStack[len(m.forwardStack)-1]
	m.forwardStack = m.forwardStack[:len(m.forwardStack)-1]
	m.pushView(m.selected, m.minIdx)
	return m.goTo(frame.dir, frame.selected, frame.minIdx)
}

// ToggleHidden flips ShowHidden and returns a command to re-read the current
// directory under it. Like CycleSort, the host app drives this from its own
// keybinding rather than the picker owning one itself.
func (m *Model) ToggleHidden() runtime.Cmd {
	m.ShowHidden = !m.ShowHidden
	m.selected = 0
	m.minIdx = 0
	m.maxIdx = m.Height() - 1
	return m.readDir(m.CurrentDirectory, m.ShowHidden)
}

// SortLabel returns a short human-readable description of the current sort,
// e.g. "updated desc", suitable for a status line.
func (m *Model) SortLabel() string {
	dir := "desc"
	if m.SortAscending {
		dir = "asc"
	}
	return m.SortField.String() + " " + dir
}

// fileRow holds everything View needs to render one visible entry, computed
// up front so the name column can be left-padded to a common width (letting
// size/date land in a straight column at the end of the line, not wrapped
// mid-value the way a sty Width-constrained style would).
type fileRow struct {
	idx      int
	entry    *entry
	disabled bool
	date     string
}

func (m *Model) visibleRows() ([]fileRow, int) {
	lo, hi := max(m.minIdx, 0), min(m.maxIdx+1, len(m.files))
	rows := make([]fileRow, 0, max(hi-lo, 0))
	maxNameWidth := 0
	for i := lo; i < hi; i++ {
		f := &m.files[i]
		if f.info == nil {
			continue
		}
		maxNameWidth = max(maxNameWidth, f.nameWidth)
		rows = append(rows, fileRow{
			idx:      i,
			entry:    f,
			disabled: !m.canSelect(f.name) && !f.isDir,
			date:     humanize.RelTime(f.time(m.SortField), Now(), "ago", "from now"),
		})
	}
	return rows, maxNameWidth
}

// rowSuffixWidth is the rendered width of everything in a row other than
// the name column: the cursor glyph, the optional permission string, the
// space separating each field, and the optional size/date columns.
func (m *Model) rowSuffixWidth(showSize, showDate bool) int {
	w := 1 + 1 // cursor + space before name
	if m.ShowPermissions {
		w += 1 + permissionWidth
	}
	if showSize {
		w += 1 + fileSizeWidth
	}
	if showDate {
		w += 1 + dateWidth
	}
	return w
}

// painter renders text in a style by concatenating the style's ANSI
// prefix/suffix around it, which is what Style.Render produces for a
// colors/attributes-only style, without Render's per-call width measuring
// and line splitting. Styles that do more than that (padding, width,
// borders, ...) fall back to Render.
type painter struct {
	style          sty.Style
	prefix, suffix string
	wraps          bool
}

func newPainter(style sty.Style) *painter {
	p := &painter{style: style}
	const probe = " x "
	out := style.Render(probe)
	i := strings.Index(out, probe)
	if i < 0 {
		return p
	}
	p.prefix, p.suffix = out[:i], out[i+len(probe):]
	const check = "  ab é  "
	p.wraps = style.Render(check) == p.prefix+check+p.suffix
	return p
}

func (p *painter) render(s string) string {
	if p.wraps {
		return p.prefix + s + p.suffix
	}
	return p.style.Render(s)
}

// painters lazily builds one painter per style a View call actually uses.
type painters map[*sty.Style]*painter

func (ps painters) get(style *sty.Style) *painter {
	p, ok := ps[style]
	if !ok {
		p = newPainter(*style)
		ps[style] = p
	}
	return p
}

// emptyStyle holds what's shown for no files: why they couldn't be read, or
// nothing while they're being read.
func (m *Model) emptyStyle() sty.Style {
	if m.files == nil {
		return m.Styles.EmptyDirectory.SetString("")
	}
	if m.readErr == nil {
		return m.Styles.EmptyDirectory
	}
	reason := m.readErr
	var pathErr *os.PathError
	if errors.As(reason, &pathErr) {
		reason = pathErr.Err // the directory is shown above
	}
	text := textsafe.Clean("Can't open it: " + reason.Error())
	if m.MaxWidth > 0 {
		text = ansi.Truncate(text, max(1, m.MaxWidth-paddingLeft), "…")
	}
	return m.Styles.EmptyDirectory.SetString(text)
}

// View returns the view of the file picker.
func (m *Model) View() string {
	if len(m.files) == 0 {
		return m.emptyStyle().Height(m.Height()).MaxHeight(m.Height()).String()
	}
	var s strings.Builder

	rows, nameCol := m.visibleRows()
	showSize, showDate := m.ShowSize, m.ShowDate
	suffix := m.rowSuffixWidth(showSize, showDate)
	if m.MaxWidth > 0 {
		for m.MaxWidth-suffix < minNameWidth && (showDate || showSize) {
			if showDate {
				showDate = false
			} else {
				showSize = false
			}
			suffix = m.rowSuffixWidth(showSize, showDate)
		}
	}
	// When Width is set, widen the name column beyond the longest visible
	// name so every row reaches Width — otherwise size/date only line up
	// with the longest name currently on screen, not the picker's actual
	// right edge, and short names leave them stranded mid-line.
	nameCol = max(nameCol, m.Width-suffix)
	if m.MaxWidth > 0 {
		nameCol = max(1, min(nameCol, m.MaxWidth-suffix))
	}
	st := &m.Styles
	paint := painters{}
	sizeFmt := " %" + strconv.Itoa(fileSizeWidth) + "s"
	dateFmt := " %" + strconv.Itoa(dateWidth) + "s"
	for i, r := range rows {
		if i > 0 {
			s.WriteRune('\n')
		}
		name, nameWidth := r.entry.nameDisplay, r.entry.nameWidth
		if nameWidth > nameCol {
			name = ansi.Truncate(name, nameCol, "…")
			nameWidth = sty.Width(name)
		}
		pad := strings.Repeat(" ", nameCol-nameWidth)

		if m.selected == r.idx { //nolint:nestif
			selected := ""
			if m.ShowPermissions {
				selected += " " + r.entry.info.Mode().String()
			}
			selected += " " + name + pad
			if showSize {
				selected += fmt.Sprintf(sizeFmt, r.entry.size)
			}
			if showDate {
				selected += fmt.Sprintf(dateFmt, r.date)
			}
			if r.disabled {
				s.WriteString(paint.get(&st.DisabledCursor).render(m.Cursor) + paint.get(&st.DisabledSelected).render(selected))
			} else {
				s.WriteString(paint.get(&st.Cursor).render(m.Cursor) + paint.get(&st.Selected).render(selected))
			}
			continue
		}

		style := &st.File
		if r.entry.isDir {
			style = &st.Directory
		} else if r.entry.isSymlink {
			style = &st.Symlink
		} else if r.disabled {
			style = &st.DisabledFile
		}

		s.WriteString(paint.get(&st.Cursor).render(" "))
		if m.ShowPermissions {
			s.WriteString(" " + paint.get(&st.Permission).render(r.entry.info.Mode().String()))
		}
		s.WriteString(" " + paint.get(style).render(name) + pad)
		if showSize {
			s.WriteString(" " + paint.get(&st.FileSize).render(fmt.Sprintf(sizeFmt[1:], r.entry.size)))
		}
		if showDate {
			s.WriteString(" " + paint.get(&st.Date).render(fmt.Sprintf(dateFmt[1:], r.date)))
		}
	}

	// Pad to exactly Height() lines.
	for i := max(len(rows), 1); i < m.Height(); i++ {
		s.WriteRune('\n')
	}

	return s.String()
}

// IsDirRow reports whether the visible row at index row (as rendered by
// View, 0-based from the top of the current page) is a directory.
func (m *Model) IsDirRow(row int) bool {
	idx := m.minIdx + row
	if idx < 0 || idx >= len(m.files) {
		return false
	}
	return m.files[idx].isDir
}

// DidSelectFile returns whether a user has selected a file (on this msg).
func (m *Model) DidSelectFile(msg runtime.Msg) (bool, string) {
	didSelect, path := m.didSelectFile(msg)
	if didSelect && m.canSelect(path) {
		return true, path
	}
	return false, ""
}

// DidSelectDisabledFile returns whether a user tried to select a disabled file
// (on this msg). This is necessary only if you would like to warn the user that
// they tried to select a disabled file.
func (m *Model) DidSelectDisabledFile(msg runtime.Msg) (bool, string) {
	didSelect, path := m.didSelectFile(msg)
	if didSelect && !m.canSelect(path) {
		return true, path
	}
	return false, ""
}

func (m *Model) didSelectFile(msg runtime.Msg) (bool, string) {
	if len(m.files) == 0 {
		return false, ""
	}
	switch msg := msg.(type) {
	case keyname.Key:
		// If the msg does not match the Select keymap then this could not have been a selection.
		if !keyname.Matches(msg, m.KeyMap.Select) {
			return false, ""
		}

		// The key press was a selection, let's confirm whether the current file could
		// be selected or used for navigating deeper into the stack.
		f := m.files[m.selected]
		if f.info == nil || (f.isSymlink && f.symlinkPath == "") {
			return false, ""
		}
		isDir := f.opensAsDir()

		if (!isDir && m.FileAllowed) || (isDir && m.DirAllowed) && m.Path != "" {
			return true, m.Path
		}

		// If the msg was not a KeyPressMsg, then the file could not have been selected this iteration.
		// Only a KeyPressMsg can select a file.
	default:
		return false, ""
	}
	return false, ""
}

func (m *Model) canSelect(file string) bool {
	if len(m.AllowedTypes) <= 0 {
		return true
	}

	for _, ext := range m.AllowedTypes {
		if strings.HasSuffix(file, ext) {
			return true
		}
	}
	return false
}

// SelectRow moves the cursor to row within the visible page (0-based, matching
// the rows View renders), clamped to the entries actually on it. The page
// itself doesn't scroll.
func (m *Model) SelectRow(row int) {
	if len(m.files) == 0 {
		return
	}
	last := min(m.maxIdx, len(m.files)-1)
	m.selected = max(m.minIdx, min(m.minIdx+row, last))
}

// HighlightedPath returns the path of the currently highlighted file or directory.
func (m *Model) HighlightedPath() string {
	if len(m.files) == 0 || m.selected < 0 || m.selected >= len(m.files) {
		return ""
	}
	return filepath.Join(m.CurrentDirectory, m.files[m.selected].name)
}
