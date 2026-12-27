package filepicker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/runtime"
	"github.com/jim-ww/kage/ui/sty"
)

func TestOpenFollowsSymlinkToDir(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "inner.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	m := New()
	m.CurrentDirectory = dir
	m.DirsFirst = false
	m.SetHeight(10)
	m.Update(m.Init()())
	for m.HighlightedPath() != filepath.Join(dir, "link") {
		before := m.HighlightedPath()
		m.Update(keyname.Key{Code: keyname.KeyDown})
		if m.HighlightedPath() == before {
			t.Fatal("symlink not listed")
		}
	}
	if !strings.Contains(m.View(), "link → "+target) {
		t.Errorf("view doesn't show symlink target:\n%s", m.View())
	}

	cmd := m.Update(keyname.Key{Code: keyname.KeyEnter})
	if cmd == nil {
		t.Fatal("enter on symlink to dir didn't descend")
	}
	m.Update(cmd())
	if got, want := m.HighlightedPath(), filepath.Join(dir, "link", "inner.txt"); got != want {
		t.Fatalf("highlighted %q, want %q", got, want)
	}
}

func TestHiddenEntriesFiltered(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{".hidden", "shown"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := New()
	m.CurrentDirectory = dir
	m.SetHeight(10)
	m.Update(m.Init()())
	if len(m.files) != 1 || m.files[0].name != "shown" {
		t.Fatalf("files = %+v, want only shown", m.files)
	}
	cmd := m.ToggleHidden()
	m.Update(cmd())
	if len(m.files) != 2 {
		t.Fatalf("with hidden shown got %d files, want 2", len(m.files))
	}
}

func TestPainterMatchesRender(t *testing.T) {
	d := DefaultStyles()
	styles := map[string]sty.Style{
		"cursor":   d.Cursor,
		"selected": d.Selected,
		"file":     d.File,
		"empty":    d.EmptyDirectory,
		"width":    sty.NewStyle().Width(30).Foreground(sty.Color("1")),
		"border":   sty.NewStyle().Border(sty.NormalBorder()),
		"under":    sty.NewStyle().Underline(true),
	}
	texts := []string{"", " ", ">", " -rw-r--r-- report.pdf      12kB   3 minutes ago", "日本語 → /tmp/x"}
	for name, style := range styles {
		p := newPainter(style)
		for _, text := range texts {
			if got, want := p.render(text), style.Render(text); got != want {
				t.Errorf("%s: render(%q) = %q, want %q", name, text, got, want)
			}
		}
	}
	if !newPainter(d.Selected).wraps {
		t.Error("color/bold style fell back to Render")
	}
}

// TestEntryNameShownWithoutControls: a file name holding control
// characters (one saved from a message, say) is shown without them, and
// still opened by its real name.
func TestEntryNameShownWithoutControls(t *testing.T) {
	dir := t.TempDir()
	name := "a\x1b[31mred.txt"
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) != 1 {
		t.Fatalf("ReadDir = %v, %v", ents, err)
	}
	e := newEntry(dir, ents[0])
	if e.nameDisplay != "a[31mred.txt" || e.name != name {
		t.Fatalf("entry name %q shown as %q", e.name, e.nameDisplay)
	}
}

// pickerIn is a picker rows high showing dir, already read.
func pickerIn(t *testing.T, dir string, rows int) *Model {
	t.Helper()
	m := New()
	m.CurrentDirectory = dir
	m.SetHeight(rows)
	m.Update(m.Init()())
	return &m
}

// makeFiles makes the named files in dir; one ending in / is a directory.
func makeFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		path := filepath.Join(dir, name)
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func press(m *Model, code rune) runtime.Cmd { return m.Update(keyname.Key{Code: code}) }

// highlight moves the cursor down to dir's name.
func highlight(t *testing.T, m *Model, name string) {
	t.Helper()
	for range len(m.files) {
		if filepath.Base(m.HighlightedPath()) == name {
			return
		}
		press(m, keyname.KeyDown)
	}
	if filepath.Base(m.HighlightedPath()) != name {
		t.Fatalf("%s isn't listed", name)
	}
}

// TestBackToShorterListing: the cursor put back in a directory that lists
// less than when it was left is on an entry still.
func TestBackToShorterListing(t *testing.T) {
	dir := t.TempDir()
	makeFiles(t, dir, ".a/", ".b/", ".c/", ".z/", "shown/")
	m := pickerIn(t, dir, 10)
	m.Update(m.ToggleHidden()())
	highlight(t, m, ".z")
	m.Update(press(m, keyname.KeyEnter)())
	m.Update(m.ToggleHidden()())
	m.Update(press(m, keyname.KeyBackspace)())

	if got, want := m.HighlightedPath(), filepath.Join(dir, "shown"); got != want {
		t.Fatalf("highlighted %q, want %q", got, want)
	}
	if cmd := press(m, keyname.KeyEnter); cmd == nil {
		t.Fatal("enter didn't open the directory")
	}
}

// TestNoEntriesWhileReading: until a directory is read there's nothing to
// open or pick in it, the last one's entries least of all, and the cursor
// it was left with is kept.
func TestNoEntriesWhileReading(t *testing.T) {
	dir := t.TempDir()
	makeFiles(t, dir, "a/", "b/", "c/", "c/only.txt")
	m := pickerIn(t, dir, 10)
	highlight(t, m, "c")
	m.Update(press(m, keyname.KeyEnter)())

	back := press(m, keyname.KeyBackspace)
	for _, code := range []rune{keyname.KeyEnter, keyname.KeyDown} {
		if cmd := press(m, code); cmd != nil {
			t.Error("opened an entry of a directory not read yet")
		}
		if ok, path := m.DidSelectFile(keyname.Key{Code: code}); ok {
			t.Errorf("picked %q from a directory not read yet", path)
		}
	}
	if view := m.View(); strings.Contains(view, "only.txt") || strings.Contains(view, "No Files") {
		t.Errorf("while reading, shown:\n%s", view)
	}
	m.Update(back())
	if got, want := m.HighlightedPath(), filepath.Join(dir, "c"); got != want {
		t.Errorf("highlighted %q, want %q", got, want)
	}
}

// TestLateReadIgnored: a directory read slowly doesn't show in one gone to
// since.
func TestLateReadIgnored(t *testing.T) {
	dir := t.TempDir()
	makeFiles(t, dir, "slow/", "slow/inner.txt")
	m := pickerIn(t, dir, 10)
	slow := press(m, keyname.KeyEnter)
	back := press(m, keyname.KeyBackspace)
	m.Update(back())
	m.Update(slow())
	if got, want := m.HighlightedPath(), filepath.Join(dir, "slow"); got != want {
		t.Fatalf("highlighted %q, want %q", got, want)
	}
}

// TestUnreadableDirectory: one that can't be read says so, has nothing to
// pick, and can be left.
func TestUnreadableDirectory(t *testing.T) {
	dir := t.TempDir()
	makeFiles(t, dir, "gone/", "x.txt")
	m := pickerIn(t, dir, 10)
	m.SetMaxWidth(60)
	highlight(t, m, "gone")
	if err := os.Remove(filepath.Join(dir, "gone")); err != nil {
		t.Fatal(err)
	}
	m.Update(press(m, keyname.KeyEnter)())
	if got := m.HighlightedPath(); got != "" {
		t.Errorf("highlighted %q in a directory that can't be read", got)
	}
	if view := m.View(); !strings.Contains(view, "no such file") || strings.Contains(view, "x.txt") {
		t.Errorf("shown:\n%s", view)
	}
	if lines := strings.Count(m.View(), "\n") + 1; lines != 10 {
		t.Errorf("%d lines, want 10", lines)
	}
	m.Update(press(m, keyname.KeyBackspace)())
	if got, want := m.HighlightedPath(), filepath.Join(dir, "x.txt"); got != want {
		t.Errorf("back out: highlighted %q, want %q", got, want)
	}
}

// TestCursorStaysOnEntries: whatever is pressed in a directory of any size,
// the cursor is on an entry in view, the rows fit, and a click on the first
// one selects it.
func TestCursorStaysOnEntries(t *testing.T) {
	const rows = 4
	moves := []keyname.Key{
		{Text: "g", Code: 'g'}, {Text: "G", Code: 'g', Mod: keyname.ModShift},
		{Code: keyname.KeyDown}, {Code: keyname.KeyUp},
		{Code: 'd', Mod: keyname.ModCtrl}, {Code: 'u', Mod: keyname.ModCtrl},
		{Code: keyname.KeyPgDown}, {Code: keyname.KeyPgUp},
	}
	for _, n := range []int{0, 1, 3, 4, 5, 11} {
		dir := t.TempDir()
		for i := range n {
			makeFiles(t, dir, fmt.Sprintf("f%02d.txt", i))
		}
		m := pickerIn(t, dir, rows)
		// The octal digits of 0 to 511: every three moves in a row.
		for step := range 3 * 512 {
			m.Update(moves[step/3>>(3*(step%3))&7])
			if n == 0 {
				if m.selected != 0 {
					t.Fatalf("cursor at %d of no entries", m.selected)
				}
				continue
			}
			if m.selected < m.minIdx || m.selected > m.maxIdx || m.HighlightedPath() == "" {
				t.Fatalf("%d entries, step %d: cursor %d outside of %d-%d", n, step, m.selected, m.minIdx, m.maxIdx)
			}
			if got, _ := m.visibleRows(); len(got) != min(n, rows) {
				t.Fatalf("%d entries, step %d: %d rows shown", n, step, len(got))
			}
			at := m.selected
			m.SelectRow(0)
			if m.selected != m.minIdx || m.HighlightedPath() == "" {
				t.Fatalf("%d entries, step %d: a click on the first row selects %d", n, step, m.selected)
			}
			m.selected = at
		}
	}
}
