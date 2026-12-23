package draw

import (
	"image/color"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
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
	buf := uv.NewScreenBuffer(w, h)
	buf.Method = ansi.GraphemeWidth
	uv.NewStyledString(s).Draw(buf, uv.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := buf.CellAt(x, y)
			if c == nil || c.Width == 0 {
				continue
			}
			text := c.Content
			if text == "" {
				text = " "
			}
			r.Set(x, y, text, c.Width, fromUV(c.Style, c.Link))
		}
	}
}

func fromUV(st uv.Style, link uv.Link) Style {
	return Style{
		Fg:        fromUVColor(st.Fg),
		Bg:        fromUVColor(st.Bg),
		UL:        fromUVColor(st.UnderlineColor),
		Attrs:     Attr(st.Attrs),
		Underline: Underline(st.Underline),
		URL:       link.URL,
	}
}

func fromUVColor(c color.Color) Color { return FromColor(c) }

// PrintANSI is Print for s carrying its own SGR sequences (a pre-styled
// glyph inside text): they apply on top of base, and a reset in s drops
// base too, as when lipgloss nests one rendered string in another.
func (r Region) PrintANSI(x, y int, s string, base Style) int {
	w, _ := r.Size()
	cols := min(Width(s), max(0, w-x))
	if cols <= 0 {
		return 0
	}
	Blit(r.Sub(Rect{X: x, Y: y, W: cols, H: 1}), sgr(base)+s)
	return cols
}
