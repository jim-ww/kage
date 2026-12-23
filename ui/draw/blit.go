package draw

import (
	"strings"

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
	if strings.IndexByte(s, '\r') >= 0 {
		blitBuffered(r, s, w, h)
		return
	}
	r.Fill(Style{})
	blitOnBlank(r, s, w, h, nil)
}

// BlitMarked is Blit, calling mark with where each image marker
// (ansi.ImageMarker) lands in r. Text that overwrites itself reports none.
func BlitMarked(r Region, s string, mark func(x, y, id int)) {
	w, h := r.Size()
	if w <= 0 || h <= 0 {
		return
	}
	if strings.IndexByte(s, '\r') >= 0 {
		blitBuffered(r, s, w, h)
		return
	}
	r.Fill(Style{})
	blitOnBlank(r, s, w, h, mark)
}

// BlitOnBlank is Blit into a region known to be blank.
func BlitOnBlank(r Region, s string) {
	w, h := r.Size()
	if w <= 0 || h <= 0 {
		return
	}
	if strings.IndexByte(s, '\r') >= 0 {
		blitBuffered(r, s, w, h)
		return
	}
	blitOnBlank(r, s, w, h, nil)
}

func blitOnBlank(r Region, s string, w, h int, mark func(x, y, id int)) {
	ver := -1
	var (
		st    Style
		plain bool
	)
	ansi.RenderMarked(s, w, h, func(x, y int, c ansi.Cell, v int) {
		if v != ver {
			ver, st = v, fromPen(c.Pen, c.URL)
			plain = st == Style{}
		}
		if plain && c.Width == 1 && c.Text == " " {
			// Blank already.
			return
		}
		text := c.Text
		if text == "" {
			text = " "
		}
		r.Set(x, y, text, c.Width, st)
	}, mark)
}

// blitBuffered is Blit for text that overwrites itself: laid out on its
// own grid first.
func blitBuffered(r Region, s string, w, h int) {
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

// BlitCache keeps the cells the last few texts were laid out to, for
// texts drawn again unchanged frame after frame.
type BlitCache struct {
	entries [blitCacheSize]blitEntry
	next    int
}

const blitCacheSize = 4

type blitEntry struct {
	s     string
	w, h  int
	cells []Cell
}

// Blit is draw.Blit, laid out from the cache when s was drawn at this
// size before.
func (c *BlitCache) Blit(r Region, s string) {
	w, h := r.Size()
	if w <= 0 || h <= 0 {
		return
	}
	var cells []Cell
	for i := range c.entries {
		if e := &c.entries[i]; e.cells != nil && e.w == w && e.h == h && e.s == s {
			cells = e.cells
			break
		}
	}
	if cells == nil {
		laid := ansi.Render(s, w, h)
		cells = make([]Cell, len(laid))
		for i, lc := range laid {
			text := lc.Text
			if lc.Width > 0 && text == "" {
				text = " "
			}
			cells[i] = Cell{Text: text, Width: lc.Width, Style: fromPen(lc.Pen, lc.URL)}
		}
		c.entries[c.next] = blitEntry{s: s, w: w, h: h, cells: cells}
		c.next = (c.next + 1) % blitCacheSize
	}
	r.Fill(Style{})
	for y := range h {
		for x := range w {
			cell := cells[y*w+x]
			if cell.Width == 0 || cell == blank {
				continue
			}
			r.Set(x, y, cell.Text, cell.Width, cell.Style)
		}
	}
}
