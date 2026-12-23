// Command compare diffs two directories of devtest/tui captures cell by
// cell: every NAME.ansi (and NAME.cursor) in WANT against the one of the
// same name in GOT.
//
//	compare WANT GOT
//
// Exits non-zero on any difference or capture missing from either side.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/jim-ww/kage/ui/ansi"

	"github.com/jim-ww/kage/ui/uitest/grid"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: compare WANT GOT")
		os.Exit(2)
	}
	failed, err := compareDirs(os.Args[1], os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, "compare:", err)
		os.Exit(2)
	}
	if failed {
		os.Exit(1)
	}
}

func compareDirs(want, got string) (bool, error) {
	names := map[string]bool{}
	for _, dir := range []string{want, got} {
		matches, err := filepath.Glob(filepath.Join(dir, "*.ansi"))
		if err != nil {
			return false, err
		}
		for _, m := range matches {
			names[strings.TrimSuffix(filepath.Base(m), ".ansi")] = true
		}
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	failed := false
	for _, n := range sorted {
		if msg := compareOne(want, got, n); msg != "" {
			failed = true
			fmt.Printf("── %s\n%s\n", n, msg)
		}
	}
	return failed, nil
}

func compareOne(wantDir, gotDir, name string) string {
	w, err := load(filepath.Join(wantDir, name+".ansi"))
	if err != nil {
		return err.Error()
	}
	g, err := load(filepath.Join(gotDir, name+".ansi"))
	if err != nil {
		return err.Error()
	}
	// The compose box's virtual cursor blinks: either capture may have
	// caught it off.
	msg := grid.Diff(w, g, append(masks(wantDir), grid.BlinkMask(w, g))...)
	if msg != "" {
		msg += "want:\n" + w.Text() + "\ngot:\n" + g.Text() + "\n"
	}
	wc, _ := os.ReadFile(filepath.Join(wantDir, name+".cursor"))
	gc, _ := os.ReadFile(filepath.Join(gotDir, name+".cursor"))
	if want, got := cursorShown(string(wc)), cursorShown(string(gc)); want != got {
		msg += fmt.Sprintf("cursor (x y, or hidden): want %s, got %s\n", want, got)
	}
	return msg
}

// cursorShown is a .cursor file's "x y shown" as where the cursor shows,
// or "hidden": where a hidden cursor sits doesn't show.
func cursorShown(f string) string {
	var x, y, shown int
	if _, err := fmt.Sscan(f, &x, &y, &shown); err != nil || shown == 0 {
		return "hidden"
	}
	return fmt.Sprintf("%d %d", x, y)
}

// masks are the scenario's mask lines (run.sh writes them to masks).
func masks(dir string) []grid.Mask {
	data, err := os.ReadFile(filepath.Join(dir, "masks"))
	if err != nil {
		return nil
	}
	var m grid.Mask
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line != "" {
			m.Patterns = append(m.Patterns, regexp.MustCompile(line))
		}
	}
	return []grid.Mask{m}
}

// expandTabs replaces line's tabs with spaces to the next tab stop, as the
// terminal moved the cursor: tmux keeps the hard tabs a renderer moved
// over blank cells with. A tab never moves past the last of width columns.
func expandTabs(line string, width int) string {
	if !strings.Contains(line, "\t") {
		return line
	}
	var b strings.Builder
	col := 0
	for i, piece := range strings.Split(line, "\t") {
		if i > 0 {
			n := max(0, min(8-col%8, width-1-col))
			b.WriteString(strings.Repeat(" ", n))
			col += n
		}
		b.WriteString(piece)
		col += ansi.StringWidth(piece)
	}
	return b.String()
}

// load parses a capture-pane -p -e -N capture, one line per row, at the
// pane size saved beside it (NAME.size).
func load(path string) (grid.Grid, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return grid.Grid{}, err
	}
	size, err := os.ReadFile(strings.TrimSuffix(path, ".ansi") + ".size")
	if err != nil {
		return grid.Grid{}, err
	}
	var w, h int
	if _, err := fmt.Sscanf(string(size), "%d %d", &w, &h); err != nil {
		return grid.Grid{}, fmt.Errorf("%s.size: %w", path, err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	for i, l := range lines {
		lines[i] = expandTabs(l, w)
	}
	return grid.FromANSI(strings.Join(lines, "\n"), w, h), nil
}
