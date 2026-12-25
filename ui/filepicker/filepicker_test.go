package filepicker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/keyname"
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
