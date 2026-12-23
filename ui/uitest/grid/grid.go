// Package grid is a terminal cell snapshot for tests: what every cell of a
// frame shows (grapheme, width, colours, attributes, link), parsed from a
// rendered frame or drawn directly, with a text golden format and a cell
// diff.
package grid

import (
	"fmt"
	"image/color"
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Color is a normalised cell colour: "" for the terminal default, "p<n>"
// for palette entry n (the 16 basic colours and the 256-colour palette
// share one index space), or "#rrggbb".
type Color string

// Attribute bits.
const (
	Bold uint16 = 1 << iota
	Faint
	Italic
	Blink
	RapidBlink
	Reverse
	Conceal
	Strike
)

var attrNames = []string{"bold", "faint", "italic", "blink", "rapidblink", "reverse", "conceal", "strike"}

// Underline styles.
const (
	UnderlineNone uint8 = iota
	UnderlineSingle
	UnderlineDouble
	UnderlineCurly
	UnderlineDotted
	UnderlineDashed
)

var underlineNames = []string{"none", "single", "double", "curly", "dotted", "dashed"}

// Style is everything about a cell but its text.
type Style struct {
	Fg, Bg, UL Color
	Attrs      uint16
	Underline  uint8
	URL        string
}

// Cell is one terminal cell. A wide grapheme sits in its first cell with
// its Width; the cells it covers after that have Width 0 and no Text.
type Cell struct {
	Text  string
	Width int
	Style
}

// Grid is a W×H frame, row-major.
type Grid struct {
	W, H  int
	Cells []Cell
}

// New returns a blank w×h grid.
func New(w, h int) Grid {
	g := Grid{W: w, H: h, Cells: make([]Cell, w*h)}
	for i := range g.Cells {
		g.Cells[i] = Cell{Text: " ", Width: 1}
	}
	return g
}

// At returns the cell at x, y.
func (g Grid) At(x, y int) Cell { return g.Cells[y*g.W+x] }

// Row returns row y's text, wide graphemes written once.
func (g Grid) Row(y int) string {
	var sb strings.Builder
	for x := 0; x < g.W; x++ {
		if c := g.At(x, y); c.Width > 0 {
			sb.WriteString(c.Text)
		}
	}
	return sb.String()
}

// Text returns every row's text, trailing spaces trimmed, joined by "\n".
func (g Grid) Text() string {
	rows := make([]string, g.H)
	for y := range rows {
		rows[y] = strings.TrimRight(g.Row(y), " ")
	}
	return strings.Join(rows, "\n")
}

// FromANSI lays a rendered frame (lines of text with SGR and OSC 8
// sequences) out on a w×h grid the way a terminal would, measuring
// graphemes as lipgloss does. Lines and columns past the grid are dropped.
func FromANSI(s string, w, h int) Grid {
	buf := uv.NewScreenBuffer(w, h)
	buf.Method = ansi.GraphemeWidth
	uv.NewStyledString(s).Draw(buf, uv.Rect(0, 0, w, h))
	g := Grid{W: w, H: h, Cells: make([]Cell, w*h)}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			g.Cells[y*w+x] = fromUV(buf.CellAt(x, y))
		}
	}
	return g
}

func fromUV(c *uv.Cell) Cell {
	if c == nil {
		return Cell{Text: " ", Width: 1}
	}
	out := Cell{
		Text:  c.Content,
		Width: c.Width,
		Style: Style{
			Fg:        normColor(c.Style.Fg),
			Bg:        normColor(c.Style.Bg),
			UL:        normColor(c.Style.UnderlineColor),
			Attrs:     uint16(c.Style.Attrs),
			Underline: uint8(c.Style.Underline),
			URL:       c.Link.URL,
		},
	}
	if out.Width > 0 && out.Text == "" {
		out.Text = " "
	}
	if out.Width == 0 {
		out.Text = ""
	}
	return out
}

func normColor(c color.Color) Color {
	switch c := c.(type) {
	case nil:
		return ""
	case ansi.BasicColor:
		return Color(fmt.Sprintf("p%d", uint8(c)))
	case ansi.IndexedColor:
		return Color(fmt.Sprintf("p%d", uint8(c)))
	}
	r, g, b, _ := c.RGBA()
	return Color(fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8))
}
