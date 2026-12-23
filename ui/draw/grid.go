package draw

import (
	"strings"

	"github.com/clipperhouse/uax29/v2/graphemes"
	"github.com/jim-ww/kage/ui/ansi"
)

// Cell is one terminal cell. A wide grapheme sits in its first cell with
// its Width; the cells it covers after that have Width 0 and no Text.
type Cell struct {
	Text  string
	Width int
	Style Style
}

// blank is an empty cell.
var blank = Cell{Text: " ", Width: 1}

// Rect is a cell rectangle: columns X..X+W-1, rows Y..Y+H-1.
type Rect struct{ X, Y, W, H int }

func (r Rect) intersect(o Rect) Rect {
	x0, y0 := max(r.X, o.X), max(r.Y, o.Y)
	x1, y1 := min(r.X+r.W, o.X+o.W), min(r.Y+r.H, o.Y+o.H)
	if x1 <= x0 || y1 <= y0 {
		return Rect{X: x0, Y: y0}
	}
	return Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// Contains reports whether (x, y) is in r.
func (r Rect) Contains(x, y int) bool {
	return x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H
}

// Grid is a W×H frame of cells, row-major.
type Grid struct {
	W, H  int
	Cells []Cell
}

// NewGrid is a blank w×h grid.
func NewGrid(w, h int) *Grid {
	g := &Grid{W: max(w, 0), H: max(h, 0)}
	g.Cells = make([]Cell, g.W*g.H)
	for i := range g.Cells {
		g.Cells[i] = blank
	}
	return g
}

// Reset makes g a blank w×h grid, reusing its cells where they fit.
func (g *Grid) Reset(w, h int) {
	g.W, g.H = max(w, 0), max(h, 0)
	if n := g.W * g.H; cap(g.Cells) >= n {
		g.Cells = g.Cells[:n]
	} else {
		g.Cells = make([]Cell, n)
	}
	for i := range g.Cells {
		g.Cells[i] = blank
	}
}

// At is the cell at (x, y).
func (g *Grid) At(x, y int) Cell { return g.Cells[y*g.W+x] }

// Region is all of g.
func (g *Grid) Region() Region { return Region{g: g, r: Rect{W: g.W, H: g.H}} }

// set writes c at (x, y), clearing what a wide grapheme it overwrites, or
// whose tail it overwrites, leaves behind: the rest of such a grapheme
// becomes blanks in its style.
func (g *Grid) set(x, y int, c Cell) {
	row := g.Cells[y*g.W : (y+1)*g.W]
	// Overwriting the tail of a wide grapheme: blank its head and tail.
	if row[x].Width == 0 {
		for hx := x - 1; hx >= 0; hx-- {
			if row[hx].Width > 1 {
				clearWide(row, hx)
				break
			}
			if row[hx].Width == 1 {
				break
			}
		}
	}
	if row[x].Width > 1 {
		clearWide(row, x)
	}
	row[x] = c
	for i := 1; i < c.Width && x+i < len(row); i++ {
		if row[x+i].Width > 1 {
			clearWide(row, x+i)
		}
		row[x+i] = Cell{Style: c.Style}
	}
}

func clearWide(row []Cell, x int) {
	w, st := row[x].Width, row[x].Style
	for i := 0; i < w && x+i < len(row); i++ {
		row[x+i] = Cell{Text: " ", Width: 1, Style: st}
	}
}

// Region is a clipped, translated window onto a Grid: drawing at (0, 0)
// draws at its corner, and nothing lands outside it.
type Region struct {
	g *Grid
	r Rect // in grid coordinates, clipped to the grid
}

// Size is r's width and height.
func (r Region) Size() (w, h int) { return r.r.W, r.r.H }

// Bounds is r in grid coordinates.
func (r Region) Bounds() Rect { return r.r }

// Sub is the part of r at rect (in r's coordinates), clipped to r.
func (r Region) Sub(rect Rect) Region {
	rect.X += r.r.X
	rect.Y += r.r.Y
	return Region{g: r.g, r: rect.intersect(r.r)}
}

// Set writes the grapheme text, width columns wide, at (x, y). A wide
// grapheme that doesn't fit before r's right edge isn't drawn.
func (r Region) Set(x, y int, text string, width int, st Style) {
	if x < 0 || y < 0 || y >= r.r.H || x >= r.r.W {
		return
	}
	if x+width > r.r.W {
		return
	}
	r.g.set(r.r.X+x, r.r.Y+y, Cell{Text: text, Width: width, Style: st})
}

// Fill paints every cell of r blank in st.
func (r Region) Fill(st Style) {
	for y := 0; y < r.r.H; y++ {
		for x := 0; x < r.r.W; x++ {
			r.g.set(r.r.X+x, r.r.Y+y, Cell{Text: " ", Width: 1, Style: st})
		}
	}
}

// Print writes s from (x, y) in st, grapheme by grapheme, stopping at r's
// right edge; it returns the columns written. s has no escape sequences;
// newlines and other controls aren't drawn.
func (r Region) Print(x, y int, s string, st Style) int {
	start := x
	g := graphemes.FromString(s)
	for g.Next() {
		cluster := g.Value()
		w := Width(cluster)
		if w == 0 {
			continue
		}
		if x+w > r.r.W {
			break
		}
		r.Set(x, y, cluster, w, st)
		x += w
	}
	return x - start
}

// Width is the columns s takes: the sum of its graphemes' widths, escape
// sequences not counted.
func Width(s string) int {
	if s == "" {
		return 0
	}
	return ansi.StringWidth(s)
}

// ANSI is g as lines of text with SGR and OSC 8 sequences, each line
// ending reset, for a renderer that takes strings.
func (g *Grid) ANSI() string {
	var sb strings.Builder
	sb.Grow(g.W * g.H * 2)
	for y := 0; y < g.H; y++ {
		if y > 0 {
			sb.WriteByte('\n')
		}
		var cur Style
		for x := 0; x < g.W; x++ {
			c := g.Cells[y*g.W+x]
			if c.Width == 0 {
				continue
			}
			if c.Style != cur {
				writeStyleChange(&sb, cur, c.Style)
				cur = c.Style
			}
			sb.WriteString(c.Text)
		}
		if cur != (Style{}) {
			writeStyleChange(&sb, cur, Style{})
		}
	}
	return sb.String()
}

// writeStyleChange writes what takes the terminal from style from to to.
func writeStyleChange(sb *strings.Builder, from, to Style) {
	if from.URL != to.URL {
		if to.URL == "" {
			sb.WriteString(ansi.ResetHyperlink())
		} else {
			sb.WriteString(ansi.SetHyperlink(to.URL))
		}
	}
	from.URL, to.URL = "", ""
	if from == to {
		return
	}
	sb.WriteString(sgr(to))
}

// SGR is the full SGR sequence for st, from a reset.
func SGR(st Style) string { return sgr(st) }

// sgr is the full SGR sequence for st, from a reset.
func sgr(st Style) string {
	params := []string{"0"}
	attrs := []struct {
		a Attr
		p string
	}{{Bold, "1"}, {Faint, "2"}, {Italic, "3"}, {Blink, "5"}, {RapidBlink, "6"}, {Reverse, "7"}, {Conceal, "8"}, {Strike, "9"}}
	for _, a := range attrs {
		if st.Attrs&a.a != 0 {
			params = append(params, a.p)
		}
	}
	switch st.Underline {
	case UnderlineNone:
	case UnderlineSingle:
		params = append(params, "4")
	default:
		params = append(params, "4:"+itoa(int(st.Underline)))
	}
	params = colorParams(params, st.Fg, 30, 90, 38)
	params = colorParams(params, st.Bg, 40, 100, 48)
	if !st.UL.IsDefault() {
		params = colorParams(params, st.UL, -1, -1, 58)
	}
	return "\x1b[" + strings.Join(params, ";") + "m"
}

func colorParams(params []string, c Color, basic, bright, extended int) []string {
	switch c.kind {
	case colorBasic:
		if basic < 0 {
			return append(params, itoa(extended), "5", itoa(int(c.v)))
		}
		if c.v < 8 {
			return append(params, itoa(basic+int(c.v)))
		}
		return append(params, itoa(bright+int(c.v)-8))
	case colorIndexed:
		return append(params, itoa(extended), "5", itoa(int(c.v)))
	case colorRGB:
		return append(params, itoa(extended), "2", itoa(int(c.v>>16&0xff)), itoa(int(c.v>>8&0xff)), itoa(int(c.v&0xff)))
	}
	return params
}

func itoa(n int) string {
	if n >= 0 && n < 10 {
		return string(rune('0' + n))
	}
	var buf [8]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
