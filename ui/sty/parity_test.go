package sty

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/jim-ww/kage/ui/uitest/grid"
)

var texts = []string{
	"", "hello", "hello world, this wraps around", "two\nlines", "tab\there",
	"日本語のテキスト", "emoji 🙂 and 👍🏽 here", "  spaced  ", "a\n\nb",
	"\x1b[1mbold\x1b[m then plain", "\x1b[38;2;255;0;0mred text that is long enough to wrap\x1b[m",
	"https://example.com/a/very/long/link/that/wraps",
}

var colors = []string{"#ff0000", "#0f0", "12", "200", "#7dcfff", "bad"}

// pair is the same style built twice.
type pair struct {
	o lipgloss.Style
	n Style
}

func randomStyle(rng *rand.Rand) (pair, []string) {
	var p pair
	var log []string
	for range rng.IntN(7) {
		switch rng.IntN(20) {
		case 0:
			c := colors[rng.IntN(len(colors))]
			p.o, p.n = p.o.Foreground(lipgloss.Color(c)), p.n.Foreground(Color(c))
			log = append(log, "fg "+c)
		case 1:
			c := colors[rng.IntN(len(colors))]
			p.o, p.n = p.o.Background(lipgloss.Color(c)), p.n.Background(Color(c))
			log = append(log, "bg "+c)
		case 2:
			p.o, p.n = p.o.Bold(true), p.n.Bold(true)
			log = append(log, "bold")
		case 3:
			p.o, p.n = p.o.Faint(true), p.n.Faint(true)
			log = append(log, "faint")
		case 4:
			p.o, p.n = p.o.Italic(true), p.n.Italic(true)
			log = append(log, "italic")
		case 5:
			p.o, p.n = p.o.Underline(true), p.n.Underline(true)
			log = append(log, "underline")
		case 6:
			p.o, p.n = p.o.Reverse(true), p.n.Reverse(true)
			log = append(log, "reverse")
		case 7:
			p.o, p.n = p.o.Strikethrough(true), p.n.Strikethrough(true)
			log = append(log, "strike")
		case 8:
			v := []int{rng.IntN(3), rng.IntN(3), rng.IntN(3), rng.IntN(3)}[:1+rng.IntN(4)]
			p.o, p.n = p.o.Padding(v...), p.n.Padding(v...)
			log = append(log, fmt.Sprint("padding ", v))
		case 9:
			n := rng.IntN(4)
			p.o, p.n = p.o.PaddingLeft(n), p.n.PaddingLeft(n)
			log = append(log, fmt.Sprint("padleft ", n))
		case 10:
			w := rng.IntN(30)
			p.o, p.n = p.o.Width(w), p.n.Width(w)
			log = append(log, fmt.Sprint("width ", w))
		case 11:
			h := rng.IntN(6)
			p.o, p.n = p.o.Height(h), p.n.Height(h)
			log = append(log, fmt.Sprint("height ", h))
		case 12:
			a := []Position{Left, Center, Right}[rng.IntN(3)]
			p.o, p.n = p.o.Align(lipgloss.Position(a)), p.n.Align(a)
			log = append(log, fmt.Sprint("align ", a))
		case 13:
			sides := []bool{rng.IntN(2) == 0, rng.IntN(2) == 0, rng.IntN(2) == 0, rng.IntN(2) == 0}[:rng.IntN(5)]
			if rng.IntN(2) == 0 {
				p.o, p.n = p.o.Border(lipgloss.NormalBorder(), sides...), p.n.Border(NormalBorder(), sides...)
			} else {
				p.o, p.n = p.o.Border(lipgloss.RoundedBorder(), sides...), p.n.Border(RoundedBorder(), sides...)
			}
			log = append(log, fmt.Sprint("border ", sides))
		case 14:
			c := colors[rng.IntN(len(colors))]
			p.o, p.n = p.o.BorderForeground(lipgloss.Color(c)), p.n.BorderForeground(Color(c))
			log = append(log, "borderfg "+c)
		case 15:
			p.o, p.n = p.o.Inline(true), p.n.Inline(true)
			log = append(log, "inline")
		case 16:
			w := rng.IntN(20)
			p.o, p.n = p.o.MaxWidth(w), p.n.MaxWidth(w)
			log = append(log, fmt.Sprint("maxwidth ", w))
		case 17:
			h := rng.IntN(5)
			p.o, p.n = p.o.MaxHeight(h), p.n.MaxHeight(h)
			log = append(log, fmt.Sprint("maxheight ", h))
		case 18:
			p.o, p.n = p.o.UnsetBackground(), p.n.UnsetBackground()
			log = append(log, "unsetbg")
		case 19:
			n := rng.IntN(3)
			p.o, p.n = p.o.PaddingRight(n), p.n.PaddingRight(n)
			log = append(log, fmt.Sprint("padright ", n))
		}
	}
	return p, log
}

func sameCells(t *testing.T, ctx, want, got string) {
	t.Helper()
	w, h := 80, 30
	if d := grid.Diff(grid.FromANSI(want, w, h), grid.FromANSI(got, w, h)); d != "" {
		t.Fatalf("%s:\nwant %q\ngot  %q\n%s", ctx, want, got, d)
	}
}

func TestRenderParityWithLipgloss(t *testing.T) {
	for seed := range uint64(3000) {
		rng := rand.New(rand.NewPCG(seed, 5))
		p, log := randomStyle(rng)
		text := texts[rng.IntN(len(texts))]
		if rng.IntN(4) == 0 {
			inner, ilog := randomStyle(rng)
			p.o, p.n = p.o.Inherit(inner.o), p.n.Inherit(inner.n)
			log = append(log, fmt.Sprint("inherit ", ilog))
		}
		ctx := fmt.Sprintf("seed %d %q on %q", seed, log, text)
		sameCells(t, ctx, p.o.Render(text), p.n.Render(text))
		if p.o.GetPaddingLeft() != p.n.GetPaddingLeft() || p.o.GetBold() != p.n.GetBold() || p.o.GetUnderline() != p.n.GetUnderline() {
			t.Fatalf("%s: getters differ", ctx)
		}
		if rng.IntN(3) == 0 {
			// Nested: a styled string inside another style.
			outer, olog := randomStyle(rng)
			sameCells(t, ctx+fmt.Sprintf(" inside %q", olog), outer.o.Render(p.o.Render(text)), outer.n.Render(p.n.Render(text)))
		}
	}
}

func TestHelpersParityWithLipgloss(t *testing.T) {
	for seed := range uint64(1000) {
		rng := rand.New(rand.NewPCG(seed, 9))
		var blocks []string
		for range 1 + rng.IntN(3) {
			text := texts[rng.IntN(len(texts))]
			if rng.IntN(3) == 0 {
				blocks = append(blocks, text+"\r\n\tx")
				continue
			}
			p, _ := randomStyle(rng)
			blocks = append(blocks, p.o.Render(text))
		}
		pos := []Position{Top, Center, Bottom, 0.3}[rng.IntN(4)]
		ctx := fmt.Sprintf("seed %d pos %v %q", seed, pos, blocks)
		sameCells(t, ctx+" joinh", lipgloss.JoinHorizontal(lipgloss.Position(pos), blocks...), JoinHorizontal(pos, blocks...))
		sameCells(t, ctx+" joinv", lipgloss.JoinVertical(lipgloss.Position(pos), blocks...), JoinVertical(pos, blocks...))
		w, h := rng.IntN(40), rng.IntN(12)
		sameCells(t, ctx+" place", lipgloss.Place(w, h, lipgloss.Position(pos), lipgloss.Center, blocks[0]), Place(w, h, pos, Center, blocks[0]))
		sameCells(t, ctx+" placeh", lipgloss.PlaceHorizontal(w, lipgloss.Position(pos), blocks[0]), PlaceHorizontal(w, pos, blocks[0]))
		if Width(blocks[0]) != lipgloss.Width(blocks[0]) || Height(blocks[0]) != lipgloss.Height(blocks[0]) {
			t.Fatalf("%s: size differs", ctx)
		}
		ww := 1 + rng.IntN(20)
		sameCells(t, ctx+fmt.Sprint(" wrap ", ww), lipgloss.Wrap(blocks[0], ww, ""), Wrap(blocks[0], ww, ""))
		text := texts[rng.IntN(len(texts))]
		var idx []int
		for i := range len([]rune(text)) {
			if rng.IntN(2) == 0 {
				idx = append(idx, i)
			}
		}
		m, u := randomStyle(rng)
		_ = u
		un, _ := randomStyle(rng)
		sameCells(t, ctx+" runes", lipgloss.StyleRunes(text, idx, m.o, un.o), StyleRunes(text, idx, m.n, un.n))
	}
}

func TestSetString(t *testing.T) {
	o := lipgloss.NewStyle().Foreground(lipgloss.Color("#979797")).SetString("•")
	n := NewStyle().Foreground(Color("#979797")).SetString("•")
	if !strings.Contains(n.String(), "•") {
		t.Fatal("no text")
	}
	sameCells(t, "setstring", o.String(), n.String())
	sameCells(t, "setstring render", o.Render("x"), n.Render("x"))
}
