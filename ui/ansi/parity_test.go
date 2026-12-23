package ansi

import (
	"image/color"
	"math/rand/v2"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	xansi "github.com/charmbracelet/x/ansi"
)

var bits = []string{
	"a", "b", "hello", " ", "  ", "\t", "\n", "-", "/", "日本", "😀", "👍🏽", "🇺🇦", "é", "👩‍💻", "ｶﾀ", "‍",
	"\x1b[1m", "\x1b[38;2;1;2;3m", "\x1b[m", "\x1b[4:3m", "\x1b]8;;https://x.y/z\x07", "\x1b]8;;\x07", "\x1b]8;id=1;u\x1b\\",
	"\x1b[?25l", "\x1b7", "\x1bP>|x\x1b\\", "\x1b_G\x1b\\", "\x07", "\x08", "\x7f", "\x9b1m", "\x85", "\xff", "\xe6\x97",
	"\x1b", "\x1b[", "\x1b]8;", "\x18", "word-break", "a b", "x\r\ny",
}

func randomText(rng *rand.Rand) string {
	var b strings.Builder
	for range rng.IntN(10) {
		b.WriteString(bits[rng.IntN(len(bits))])
	}
	return b.String()
}

func TestTextParityWithXAnsi(t *testing.T) {
	for seed := range uint64(30000) {
		rng := rand.New(rand.NewPCG(seed, 4))
		s := randomText(rng)
		n := rng.IntN(12)
		tail := []string{"", "…", ".."}[rng.IntN(3)]
		bp := []string{"", " ", "-", " -/"}[rng.IntN(4)]
		check := func(what string, got, want any) {
			t.Helper()
			if got != want {
				t.Fatalf("seed %d %s(%q, %d, %q, %q): %q, want %q", seed, what, s, n, tail, bp, got, want)
			}
		}
		check("StringWidth", StringWidth(s), xansi.StringWidth(s))
		check("Strip", Strip(s), xansi.Strip(s))
		check("Truncate", Truncate(s, n, tail), xansi.Truncate(s, n, tail))
		check("TruncateLeft", TruncateLeft(s, n, tail), xansi.TruncateLeft(s, n, tail))
		check("Wrap", Wrap(s, n, bp), xansi.Wrap(s, n, bp))
		check("Wordwrap", Wordwrap(s, n, bp), xansi.Wordwrap(s, n, bp))
		check("Hardwrap", Hardwrap(s, n, n%2 == 0), xansi.Hardwrap(s, n, n%2 == 0))
		var state, xstate byte
		for rest, xrest := s, s; len(rest) > 0 || len(xrest) > 0; {
			seq, w, k, st := DecodeSequence(rest, state)
			xseq, xw, xk, xst := xansi.DecodeSequence(xrest, xstate, nil)
			if seq != xseq || w != xw || k != xk || st != xst {
				t.Fatalf("seed %d DecodeSequence(%q): %q %d %d %d, want %q %d %d %d", seed, rest, seq, w, k, st, xseq, xw, xk, xst)
			}
			if k == 0 {
				break
			}
			rest, xrest, state, xstate = rest[k:], xrest[k:], st, xst
		}
	}
}

func TestStyleParityWithXAnsi(t *testing.T) {
	colors := []struct {
		c  color.Color
		xc color.Color
	}{
		{nil, nil}, {BasicColor(3), xansi.BasicColor(3)}, {BasicColor(12), xansi.BasicColor(12)}, {BasicColor(20), xansi.BasicColor(20)},
		{IndexedColor(200), xansi.IndexedColor(200)}, {color.RGBA{1, 2, 3, 255}, color.RGBA{1, 2, 3, 255}},
	}
	for seed := range uint64(5000) {
		rng := rand.New(rand.NewPCG(seed, 8))
		var s Style
		var xs xansi.Style
		for range rng.IntN(6) {
			c := colors[rng.IntN(len(colors))]
			v := rng.IntN(2) == 0
			switch rng.IntN(11) {
			case 0:
				s, xs = s.Bold(), xs.Bold()
			case 1:
				s, xs = s.Faint(), xs.Faint()
			case 2:
				s, xs = s.Italic(v), xs.Italic(v)
			case 3:
				s, xs = s.Underline(v), xs.Underline(v)
			case 4:
				s, xs = s.Blink(v), xs.Blink(v)
			case 5:
				s, xs = s.Reverse(v), xs.Reverse(v)
			case 6:
				s, xs = s.Strikethrough(v), xs.Strikethrough(v)
			case 7:
				u := byte(rng.IntN(7))
				s, xs = s.UnderlineStyle(u), xs.UnderlineStyle(u)
			case 8:
				s, xs = s.ForegroundColor(c.c), xs.ForegroundColor(c.xc)
			case 9:
				s, xs = s.BackgroundColor(c.c), xs.BackgroundColor(c.xc)
			case 10:
				s, xs = s.UnderlineColor(c.c), xs.UnderlineColor(c.xc)
			}
		}
		if got, want := s.Styled("x"), xs.Styled("x"); got != want {
			t.Fatalf("seed %d: %q, want %q", seed, got, want)
		}
	}
	for i := range 256 {
		if c, xc := IndexedColor(i), xansi.IndexedColor(i); c != IndexedColor(xc) || rgba(c) != rgba(xc) {
			t.Fatalf("colour %d: %v, want %v", i, rgba(c), rgba(xc))
		}
	}
	if SetHyperlink("u", "id=1") != xansi.SetHyperlink("u", "id=1") || ResetHyperlink() != xansi.ResetHyperlink() {
		t.Fatal("hyperlinks differ")
	}
}

func rgba(c color.Color) [4]uint32 {
	r, g, b, a := c.RGBA()
	return [4]uint32{r, g, b, a}
}

var renderBits = append(append([]string(nil), bits...),
	"\x1b[0;1;4:3;38;5;200;48;2;1;2;3;58:2::9:8:7m", "\x1b[22;23;24;25;27;28;29;39;49;59m", "\x1b[3;9;7;5;6;8m",
	"\x1b[38:5:12m", "\x1b[48;5;7m", "\x1b[95;104m", "\x1b[;m", "\x1b[4;m", "\x1b[38;2;10;20m", "\x1b[38:2:1:2:3m",
	"\x1b[?1m", "\x1b[ m", "\x1b]8;id=x;https://k/a\x1b\\", "\x1b]8;;\x1b\\", "\x1b]8;oops\x07", "\x1b]1;title\x07",
	"\x1b_zone\x1b\\", "\x1bPx\x1b\\", "\r", "\r\n", "́", "‍", "日本語のテキスト", "abcdefghij",
	"│", "─╮", "▀▀▀", "█▄", "╭─ x", "│\u0301", "▀\ufe0f", "▀😀")

func TestRenderParityWithUltraviolet(t *testing.T) {
	for seed := range uint64(20000) {
		rng := rand.New(rand.NewPCG(seed, 6))
		var b strings.Builder
		for range rng.IntN(14) {
			b.WriteString(renderBits[rng.IntN(len(renderBits))])
		}
		s := b.String()
		w, h := 1+rng.IntN(12), 1+rng.IntN(4)
		got := Render(s, w, h)
		buf := uv.NewScreenBuffer(w, h)
		buf.Method = xansi.GraphemeWidth
		uv.NewStyledString(s).Draw(buf, uv.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				c := buf.CellAt(x, y)
				want := Cell{Text: c.Content, Width: c.Width, URL: c.Link.URL,
					Pen: Pen{Fg: c.Style.Fg, Bg: c.Style.Bg, UL: c.Style.UnderlineColor, Attrs: uint16(c.Style.Attrs), Underline: UnderlineStyle(c.Style.Underline)}}
				g := got[y*w+x]
				if g.Text != want.Text || g.Width != want.Width || g.URL != want.URL || g.Pen.Attrs != want.Pen.Attrs ||
					g.Pen.Underline != want.Pen.Underline || !sameColor(g.Pen.Fg, want.Pen.Fg) || !sameColor(g.Pen.Bg, want.Pen.Bg) || !sameColor(g.Pen.UL, want.Pen.UL) {
					t.Fatalf("seed %d %q at %dx%d, cell %d,%d: %+v, want %+v", seed, s, w, h, x, y, g, want)
				}
			}
		}
	}
}

// sameColor compares a colour of ours with one of x/ansi's or the
// standard library's.
func sameColor(a, b color.Color) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	switch b := b.(type) {
	case xansi.BasicColor:
		a, ok := a.(BasicColor)
		return ok && uint8(a) == uint8(b)
	case xansi.IndexedColor:
		a, ok := a.(IndexedColor)
		return ok && uint8(a) == uint8(b)
	}
	return rgba(a) == rgba(b)
}
