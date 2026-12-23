package grid

import (
	"fmt"
	"regexp"
	"strings"
)

// Rect is a cell rectangle: columns X..X+W-1, rows Y..Y+H-1.
type Rect struct{ X, Y, W, H int }

func (r Rect) contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// Mask is cells Diff ignores: only for cells that can't be held fixed
// (a running call timer, a blinking cursor), never to get a diff green.
type Mask struct {
	Rects []Rect
	// Patterns are matched against each row of the wanted grid; the
	// columns a match covers are ignored on that row.
	Patterns []*regexp.Regexp
}

func (m Mask) ignored(want Grid) []bool {
	out := make([]bool, want.W*want.H)
	for _, r := range m.Rects {
		for y := max(r.Y, 0); y < min(r.Y+r.H, want.H); y++ {
			for x := max(r.X, 0); x < min(r.X+r.W, want.W); x++ {
				out[y*want.W+x] = true
			}
		}
	}
	for _, p := range m.Patterns {
		for y := 0; y < want.H; y++ {
			row, cols := rowColumns(want, y)
			for _, loc := range p.FindAllStringIndex(row, -1) {
				for x := cols[loc[0]]; x < cols[loc[1]]; x++ {
					out[y*want.W+x] = true
				}
			}
		}
	}
	return out
}

// rowColumns returns row y's text and, for every byte offset in it (and
// its end), the column that byte's grapheme starts at.
func rowColumns(g Grid, y int) (string, []int) {
	var sb strings.Builder
	var cols []int
	for x := 0; x < g.W; x++ {
		c := g.At(x, y)
		if c.Width == 0 {
			continue
		}
		for range len(c.Text) {
			cols = append(cols, x)
		}
		sb.WriteString(c.Text)
	}
	cols = append(cols, g.W)
	return sb.String(), cols
}

// visible is c with what can't be seen dropped: on a blank cell with no
// reverse video, underline or strikethrough, the foreground colour and the
// text attributes don't show.
func visible(c Cell) Cell {
	if c.Text == " " && c.Attrs&(Reverse|Strike) == 0 && c.Underline == UnderlineNone {
		c.Fg, c.UL = "", ""
		c.Attrs &= Conceal
	}
	return c
}

// Same reports whether two cells look the same.
func Same(a, b Cell) bool { return visible(a) == visible(b) }

// maxDiffCells caps how many differing cells Diff describes.
const maxDiffCells = 40

// Diff describes how got differs from want, "" when they look the same
// (see Same) outside the masks.
func Diff(want, got Grid, masks ...Mask) string {
	if want.W != got.W || want.H != got.H {
		return fmt.Sprintf("size: want %dx%d, got %dx%d", want.W, want.H, got.W, got.H)
	}
	ignore := make([]bool, want.W*want.H)
	for _, m := range masks {
		for i, v := range m.ignored(want) {
			ignore[i] = ignore[i] || v
		}
	}
	var sb strings.Builder
	n := 0
	var rows []int
	for y := 0; y < want.H; y++ {
		rowDiffers := false
		for x := 0; x < want.W; x++ {
			i := y*want.W + x
			if ignore[i] {
				continue
			}
			w, g := want.Cells[i], got.Cells[i]
			if Same(w, g) {
				continue
			}
			rowDiffers = true
			n++
			if n <= maxDiffCells {
				fmt.Fprintf(&sb, "  (%d,%d): %s\n", x, y, cellDiff(w, g))
			}
		}
		if rowDiffers {
			rows = append(rows, y)
		}
	}
	if n == 0 {
		return ""
	}
	if n > maxDiffCells {
		fmt.Fprintf(&sb, "  ... %d more\n", n-maxDiffCells)
	}
	var head strings.Builder
	fmt.Fprintf(&head, "%d cells differ on %d rows\n", n, len(rows))
	for i, y := range rows {
		if i == 8 {
			fmt.Fprintf(&head, "  ... %d more rows\n", len(rows)-8)
			break
		}
		fmt.Fprintf(&head, "row %d\n  want |%s|\n  got  |%s|\n", y, want.Row(y), got.Row(y))
	}
	return head.String() + sb.String()
}

func cellDiff(w, g Cell) string {
	var parts []string
	if w.Text != g.Text || w.Width != g.Width {
		parts = append(parts, fmt.Sprintf("text %q/%d → %q/%d", w.Text, w.Width, g.Text, g.Width))
	}
	if w.Fg != g.Fg {
		parts = append(parts, fmt.Sprintf("fg %s → %s", show(w.Fg), show(g.Fg)))
	}
	if w.Bg != g.Bg {
		parts = append(parts, fmt.Sprintf("bg %s → %s", show(w.Bg), show(g.Bg)))
	}
	if w.UL != g.UL {
		parts = append(parts, fmt.Sprintf("ul %s → %s", show(w.UL), show(g.UL)))
	}
	if w.Attrs != g.Attrs {
		parts = append(parts, fmt.Sprintf("attrs [%s] → [%s]", attrString(w.Attrs), attrString(g.Attrs)))
	}
	if w.Underline != g.Underline {
		parts = append(parts, fmt.Sprintf("underline %d → %d", w.Underline, g.Underline))
	}
	if w.URL != g.URL {
		parts = append(parts, fmt.Sprintf("url %q → %q", w.URL, g.URL))
	}
	return strings.Join(parts, ", ")
}

func show(c Color) string {
	if c == "" {
		return "default"
	}
	return string(c)
}

// maxBlinking is how many virtual cursors can blink at once: the compose
// box's and a modal's text field's.
const maxBlinking = 2

// BlinkMask masks the cells of blinking virtual cursors caught in a
// different phase in a and b: those (at most maxBlinking, else none)
// showing the same text with reverse video on one side only.
func BlinkMask(a, b Grid) Mask {
	if a.W != b.W || a.H != b.H {
		return Mask{}
	}
	var found []Rect
	for i := range a.Cells {
		ca, cb := a.Cells[i], b.Cells[i]
		if ca.Text == cb.Text && (ca.Attrs^cb.Attrs)&Reverse != 0 {
			found = append(found, Rect{X: i % a.W, Y: i / a.W, W: 1, H: 1})
		}
	}
	if len(found) > maxBlinking {
		return Mask{}
	}
	return Mask{Rects: found}
}
