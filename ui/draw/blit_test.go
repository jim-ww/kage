package draw

import (
	"math/rand/v2"
	"strings"
	"testing"
)

var blitBits = []string{
	"a", "hello", " ", "日本", "😀", "👍🏽", "🇺🇦", "é", "👩‍💻", "́", "‍", "\n", "\t",
	"\x1b[1m", "\x1b[38;2;1;2;3m", "\x1b[m", "\x1b[4:3;48;5;7m", "\x1b]8;;https://x.y/z\x07", "\x1b]8;;\x07",
	"\x1b_zone\x1b\\", "\x07", "\x1b[?25l", "abcdefghijklmnop", "日本語のテキストです", "│", "─╮", "▀▀▀", "█▄", "│\u0301", "▀\ufe0f",
}

// TestBlitStreamsAsBuffered: drawing text straight onto the grid gives
// what laying it out on its own grid first does.
func TestBlitStreamsAsBuffered(t *testing.T) {
	for seed := range uint64(20000) {
		rng := rand.New(rand.NewPCG(seed, 12))
		var b strings.Builder
		for range rng.IntN(14) {
			b.WriteString(blitBits[rng.IntN(len(blitBits))])
		}
		s := b.String()
		w, h := 1+rng.IntN(14), 1+rng.IntN(4)
		got, want := NewGrid(w+2, h+1), NewGrid(w+2, h+1)
		for _, g := range []*Grid{got, want} {
			g.Region().Print(0, 0, strings.Repeat("x", w+2), Style{Attrs: Bold})
		}
		Blit(got.Region().Sub(Rect{X: 1, W: w, H: h}), s)
		blitBuffered(want.Region().Sub(Rect{X: 1, W: w, H: h}), s, w, h)
		for i := range got.Cells {
			if got.Cells[i] != want.Cells[i] {
				t.Fatalf("seed %d %q at %dx%d, cell %d: %+v, want %+v", seed, s, w, h, i, got.Cells[i], want.Cells[i])
			}
		}
	}
}
