package draw

import (
	"testing"

	"github.com/jim-ww/kage/ui/uitest/grid"
)

// toGrid is g as the test snapshot type.
func toGrid(g *Grid) grid.Grid {
	return grid.FromANSI(g.ANSI(), g.W, g.H)
}

func TestBlitThenANSIKeepsEveryCell(t *testing.T) {
	frame := "\x1b[1;31mab\x1b[m 世界\x1b[38;2;1;2;3;48;5;200mx\x1b[m 🇺🇦é\n" +
		"\x1b]8;;https://e.x\x1b\\ln\x1b]8;;\x1b\\\x1b[4:3;3;58;5;9mk\x1b[m |\x1b[7;36m \x1b[m\n" +
		"\x1b[90;48;2;26;27;38mmuted on bg\x1b[m"
	g := NewGrid(16, 4)
	Blit(g.Region(), frame)
	want := grid.FromANSI(frame, 16, 4)
	if d := grid.Diff(want, toGrid(g)); d != "" {
		t.Fatalf("blit then ANSI differs:\n%s", d)
	}
}

func TestRegionClipsAndTranslates(t *testing.T) {
	g := NewGrid(10, 3)
	r := g.Region().Sub(Rect{X: 2, Y: 1, W: 5, H: 1})
	n := r.Print(0, 0, "hello world", Style{Fg: Basic(2)})
	if n != 5 {
		t.Fatalf("printed %d columns, want 5", n)
	}
	r.Print(0, 1, "never", Style{})
	if got := toGrid(g).Text(); got != "\n  hello\n" {
		t.Fatalf("text = %q", got)
	}
	if c := g.At(2, 1); c.Style.Fg != Basic(2) {
		t.Fatalf("style = %+v", c.Style)
	}
}

func TestWideGraphemes(t *testing.T) {
	g := NewGrid(6, 1)
	r := g.Region()
	if n := r.Print(0, 0, "a世界", Style{}); n != 5 {
		t.Fatalf("printed %d columns, want 5", n)
	}
	// A wide grapheme that doesn't fit isn't drawn.
	if n := r.Sub(Rect{X: 5, W: 1, H: 1}).Print(0, 0, "日", Style{}); n != 0 {
		t.Fatalf("printed %d columns of a wide grapheme into 1", n)
	}
	// Overwriting half of one blanks the other half.
	r.Set(2, 0, "x", 1, Style{})
	if got := toGrid(g).Text(); got != "a x界" {
		t.Fatalf("text = %q", got)
	}
}

func TestWidthMatchesTheGoldensLayout(t *testing.T) {
	for _, s := range []string{"a", "世", "🇺🇦", "👩‍💻", "é", "ｶ", "❤️", "♥️", "😀", "‍", "Й", "📌"} {
		g := grid.FromANSI(s, 10, 1)
		cols := 0
		for x := 0; x < g.W; x++ {
			if c := g.At(x, 0); c.Width > 0 && c.Text != " " {
				cols += c.Width
			}
		}
		if got := Width(s); got != cols {
			t.Errorf("Width(%q) = %d, laid out as %d", s, got, cols)
		}
	}
}
