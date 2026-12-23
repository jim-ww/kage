// Package draw is the UI's drawing surface: a grid of terminal cells, each
// a grapheme with its colours and attributes, written through clipped
// regions. Panes draw into it; the terminal shows it.
package draw

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Color is a cell colour: the terminal's default, one of its 16 basic
// colours, an entry of its 256-colour palette, or a true colour.
type Color struct {
	kind uint8
	v    uint32
}

const (
	colorDefault uint8 = iota
	colorBasic
	colorIndexed
	colorRGB
)

// Default is the terminal's own foreground or background.
var Default = Color{}

// Basic is the terminal's basic colour n (0-15).
func Basic(n uint8) Color { return Color{kind: colorBasic, v: uint32(n)} }

// Indexed is entry n of the terminal's 256-colour palette.
func Indexed(n uint8) Color { return Color{kind: colorIndexed, v: uint32(n)} }

// RGB is a true colour.
func RGB(r, g, b uint8) Color {
	return Color{kind: colorRGB, v: uint32(r)<<16 | uint32(g)<<8 | uint32(b)}
}

// Palette is c's palette entry, -1 for the default and true colours.
func (c Color) Palette() int {
	if c.kind == colorBasic || c.kind == colorIndexed {
		return int(c.v)
	}
	return -1
}

// IsDefault reports whether c is the terminal's default.
func (c Color) IsDefault() bool { return c.kind == colorDefault }

// FromColor is a color.Color (a theme's, lipgloss's) as a Color: nil and
// colours with no alpha are the default.
func FromColor(c color.Color) Color {
	switch c := c.(type) {
	case nil:
		return Default
	case ansi.BasicColor:
		return Basic(uint8(c))
	case ansi.IndexedColor:
		return Indexed(uint8(c))
	case Color:
		return c
	case lipgloss.NoColor:
		return Default
	}
	r, g, b, a := c.RGBA()
	if a == 0 {
		return Default
	}
	return RGB(uint8(r>>8), uint8(g>>8), uint8(b>>8))
}

// RGBA implements color.Color, for the palette colours as xterm's.
func (c Color) RGBA() (r, g, b, a uint32) {
	switch c.kind {
	case colorBasic:
		return ansi.BasicColor(c.v).RGBA()
	case colorIndexed:
		return ansi.IndexedColor(c.v).RGBA()
	case colorRGB:
		r, g, b = c.v>>16&0xff, c.v>>8&0xff, c.v&0xff
		return r * 0x101, g * 0x101, b * 0x101, 0xffff
	}
	return 0, 0, 0, 0
}

func (c Color) String() string {
	switch c.kind {
	case colorBasic:
		return "basic(" + strconv.Itoa(int(c.v)) + ")"
	case colorIndexed:
		return "indexed(" + strconv.Itoa(int(c.v)) + ")"
	case colorRGB:
		return fmt.Sprintf("#%06x", c.v)
	}
	return "default"
}

// Attr is a set of text attributes.
type Attr uint16

// Text attributes.
const (
	Bold Attr = 1 << iota
	Faint
	Italic
	Blink
	RapidBlink
	Reverse
	Conceal
	Strike
)

// Underline is an underline's shape.
type Underline uint8

// Underline shapes.
const (
	UnderlineNone Underline = iota
	UnderlineSingle
	UnderlineDouble
	UnderlineCurly
	UnderlineDotted
	UnderlineDashed
)

// Style is how a cell looks.
type Style struct {
	Fg, Bg Color
	// UL is the underline's colour, Default for the foreground.
	UL        Color
	Attrs     Attr
	Underline Underline
	// URL makes the cell part of a hyperlink (OSC 8).
	URL string
}

// Foreground is s with its foreground c.
func (s Style) Foreground(c Color) Style { s.Fg = c; return s }

// Background is s with its background c.
func (s Style) Background(c Color) Style { s.Bg = c; return s }

// With is s with attributes a added.
func (s Style) With(a Attr) Style { s.Attrs |= a; return s }

// FromLipgloss is a lipgloss style's colours and attributes as a Style,
// for drawing with styles still defined as lipgloss ones.
func FromLipgloss(st lipgloss.Style) Style {
	out := Style{Fg: FromColor(st.GetForeground()), Bg: FromColor(st.GetBackground())}
	flags := []struct {
		on bool
		a  Attr
	}{{st.GetBold(), Bold}, {st.GetFaint(), Faint}, {st.GetItalic(), Italic}, {st.GetBlink(), Blink},
		{st.GetReverse(), Reverse}, {st.GetStrikethrough(), Strike}}
	for _, f := range flags {
		if f.on {
			out.Attrs |= f.a
		}
	}
	if st.GetUnderline() {
		out.Underline = Underline(st.GetUnderlineStyle())
		if out.Underline == UnderlineNone {
			out.Underline = UnderlineSingle
		}
		out.UL = FromColor(st.GetUnderlineColor())
	}
	return out
}

// PrintLipgloss prints s at x, y in r as st.Render would style it: an
// underlined or struck-through style draws spaces with only its colours
// and the underline/strike, as lipgloss does. It returns the width printed.
func (r Region) PrintLipgloss(x, y int, s string, st lipgloss.Style) int {
	full := FromLipgloss(st)
	if !st.GetUnderline() && !st.GetStrikethrough() || !strings.Contains(s, " ") {
		return r.Print(x, y, s, full)
	}
	space := Style{Fg: full.Fg, Bg: full.Bg, Underline: full.Underline, UL: full.UL}
	if st.GetStrikethrough() {
		space.Attrs |= Strike
	}
	w := 0
	for s != "" {
		i := strings.IndexByte(s, ' ')
		switch {
		case i == 0:
			w += r.Print(x+w, y, " ", space)
			s = s[1:]
			continue
		case i < 0:
			i = len(s)
		}
		w += r.Print(x+w, y, s[:i], full)
		s = s[i:]
	}
	return w
}
