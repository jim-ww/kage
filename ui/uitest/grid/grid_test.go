package grid

import (
	"regexp"
	"strings"
	"testing"
)

func TestFromANSI(t *testing.T) {
	s := "\x1b[1;31mab\x1b[m 世\x1b[38;2;1;2;3;48;5;200mx\x1b[m\n" +
		"\x1b]8;;https://e.x\x1b\\ln\x1b]8;;\x1b\\\x1b[4:3;3mk\x1b[m"
	g := FromANSI(s, 8, 3)
	if got := g.Text(); got != "ab 世x\nlnk\n" {
		t.Fatalf("text = %q", got)
	}
	if c := g.At(0, 0); c.Fg != "p1" || c.Attrs != Bold {
		t.Errorf("a = %+v", c)
	}
	if c := g.At(3, 0); c.Text != "世" || c.Width != 2 {
		t.Errorf("wide = %+v", c)
	}
	if c := g.At(4, 0); c.Width != 0 || c.Text != "" {
		t.Errorf("placeholder = %+v", c)
	}
	if c := g.At(5, 0); c.Fg != "#010203" || c.Bg != "p200" {
		t.Errorf("x = %+v", c)
	}
	if c := g.At(0, 1); c.URL != "https://e.x" {
		t.Errorf("link = %+v", c)
	}
	if c := g.At(2, 1); c.Underline != UnderlineCurly || c.Attrs != Italic || c.URL != "" {
		t.Errorf("k = %+v", c)
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	s := "\x1b[1;31mab\x1b[m 世界\x1b[38;2;1;2;3;48;5;200mx\x1b[m 🇺🇦e\u0301\n" +
		"\x1b]8;;https://e.x\x1b\\ln\x1b]8;;\x1b\\\x1b[4:3;3;58;5;9mk\x1b[m |bar|\n" +
		"\x1b[7m  \x1b[m"
	g := FromANSI(s, 16, 4)
	enc := Encode(g)
	back, err := Decode(enc)
	if err != nil {
		t.Fatalf("decode: %v\n%s", err, enc)
	}
	if d := Diff(g, back); d != "" {
		t.Fatalf("round trip differs:\n%s\n%s", d, enc)
	}
	if Encode(back) != enc {
		t.Fatalf("re-encode differs")
	}
}

func TestDiffAndMasks(t *testing.T) {
	a := FromANSI("call 00:12 x", 12, 1)
	b := FromANSI("call 00:13 \x1b[1mx\x1b[m", 12, 1)
	d := Diff(a, b)
	if !strings.Contains(d, "2 cells differ") || !strings.Contains(d, "(9,0)") || !strings.Contains(d, "attrs [] → [bold]") {
		t.Fatalf("diff = %s", d)
	}
	if d := Diff(a, b, Mask{Patterns: []*regexp.Regexp{regexp.MustCompile(`\d\d:\d\d`)}}, Mask{Rects: []Rect{{X: 11, W: 1, H: 1}}}); d != "" {
		t.Fatalf("masked diff = %s", d)
	}
	if d := Diff(a, FromANSI("", 11, 1)); !strings.HasPrefix(d, "size") {
		t.Fatalf("size diff = %s", d)
	}
}

func TestDiffIgnoresInvisible(t *testing.T) {
	a := FromANSI("x  \x1b[7m \x1b[m", 4, 1)
	b := FromANSI("x\x1b[31;1m  \x1b[m\x1b[7m \x1b[m", 4, 1)
	if d := Diff(a, b); d != "" {
		t.Fatalf("styled blanks differ: %s", d)
	}
	c := FromANSI("x \x1b[4m \x1b[m ", 4, 1)
	if d := Diff(a, c); d == "" {
		t.Fatal("an underlined blank shows, yet no diff")
	}
	e := FromANSI("x   ", 4, 1)
	if d := Diff(a, e); d == "" {
		t.Fatal("a reverse blank shows, yet no diff")
	}
}

func TestBlinkMask(t *testing.T) {
	on := FromANSI("› \x1b[7;36mm\x1b[m\x1b[90message\x1b[m", 12, 1)
	off := FromANSI("› \x1b[90mmessage\x1b[m", 12, 1)
	if d := Diff(on, off, BlinkMask(on, off)); d != "" {
		t.Fatalf("blink phases differ: %s", d)
	}
	three := FromANSI("› \x1b[7mm\x1b[m\x1b[90m\x1b[7me\x1b[ms\x1b[7ms\x1b[m", 12, 1)
	if d := Diff(three, off, BlinkMask(three, off)); d == "" {
		t.Fatal("three reverse cells masked as cursors")
	}
}
