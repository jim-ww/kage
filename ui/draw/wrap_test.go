package draw

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// pieces are what random texts are made of: words, spaces of every kind,
// hyphens, newlines and graphemes of every width.
var pieces = []string{
	"a", "word", "longerword", "x", " ", "  ", "\t", "\n", "-", "--", " ", "日本", "語",
	"🇺🇦", "👩‍💻", "é", "ｶﾀ", "😀", ".", ",", "https://example.org/page", " ", "a-b",
}

func randomText(r *rand.Rand) string {
	var sb strings.Builder
	for range r.IntN(14) {
		sb.WriteString(pieces[r.IntN(len(pieces))])
	}
	return sb.String()
}

func TestWrapMatchesXAnsi(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 200000 {
		s, limit := randomText(r), 1+r.IntN(14)
		if got, want := Wrap(s, limit), ansi.Wrap(s, limit, ""); got != want {
			t.Fatalf("Wrap(%q, %d) = %q, x/ansi %q", s, limit, got, want)
		}
	}
}

func TestTruncateMatchesXAnsi(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 200000 {
		s, width := randomText(r), r.IntN(16)
		tail := []string{"", "…", "..."}[r.IntN(3)]
		if got, want := Truncate(s, width, tail), ansi.Truncate(s, width, tail); got != want {
			t.Fatalf("Truncate(%q, %d, %q) = %q, x/ansi %q", s, width, tail, got, want)
		}
	}
}
