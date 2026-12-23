package draw

import (
	"github.com/jim-ww/kage/ui/ansi"
)

// Blit draws s, lines of text with SGR and OSC 8 sequences as the UI's
// string renderers produce, into r from its corner, as a terminal would lay
// it out; what falls outside r is dropped. For panes not drawn natively
// yet.
func Blit(r Region, s string) {
	w, h := r.Size()
	if w <= 0 || h <= 0 {
		return
	}
	cells := ansi.Render(s, w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := cells[y*w+x]
			if c.Width == 0 {
				continue
			}
			text := c.Text
			if text == "" {
				text = " "
			}
			r.Set(x, y, text, c.Width, fromPen(c.Pen, c.URL))
		}
	}
}

func fromPen(p ansi.Pen, url string) Style {
	return Style{
		Fg:        FromColor(p.Fg),
		Bg:        FromColor(p.Bg),
		UL:        FromColor(p.UL),
		Attrs:     Attr(p.Attrs),
		Underline: Underline(p.Underline),
		URL:       url,
	}
}

// PrintANSI is Print for s carrying its own SGR sequences (a pre-styled
// glyph inside text): they apply on top of base, and a reset in s drops
// base too, as when one rendered string is nested in another.
func (r Region) PrintANSI(x, y int, s string, base Style) int {
	w, _ := r.Size()
	cols := min(Width(s), max(0, w-x))
	if cols <= 0 {
		return 0
	}
	Blit(r.Sub(Rect{X: x, Y: y, W: cols, H: 1}), sgr(base)+s)
	return cols
}
