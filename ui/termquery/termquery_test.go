package termquery

import (
	"image/color"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Info
		done bool
	}{
		{"\x1b]11;rgb:1a1a/1b1b/2626\x07\x1b[6;20;10t\x1b[?62;4;22c", Info{Background: color.RGBA{0x1a, 0x1b, 0x26, 0xff}, CellWidth: 10, CellHeight: 20, Sixel: true}, true},
		{"\x1b]11;rgb:ff/80/00\x1b\\\x1b[?1;2c", Info{Background: color.RGBA{0xff, 0x80, 0x00, 0xff}}, true},
		{"\x1b]11;rgb:f/8/0\x07\x1b[?6c", Info{Background: color.RGBA{0x0f, 0x08, 0x00, 0xff}}, true},
		{"\x1b]11;rgb:8080/ffff/0101\x07\x1b[?6c", Info{Background: color.RGBA{0x80, 0xff, 0x01, 0xff}}, true},
		{"\x1b]11;#102030\x07\x1b[?6c", Info{Background: color.RGBA{0x10, 0x20, 0x30, 0xff}}, true},
		{"\x1b[?62;22c", Info{}, true},
		{"\x1b[?64;14;4c", Info{Sixel: true}, true},
		{"\x1b[?44c", Info{}, true},                      // attribute 44, not 4
		{"\x1b[6;0;0t\x1b[?4c", Info{Sixel: true}, true}, // a zero cell size is none
		{"\x1b[8;24;80t\x1b[?4c", Info{Sixel: true}, true},
		{"\x1b]11;rgb:1a1a/1b1b", Info{}, false},
		{"\x1b[6;20;10t", Info{CellWidth: 10, CellHeight: 20}, false},
		{"\x1b[2;1R\x1b]11;rgb:0000/0000/0000\x07\x1b[?6c", Info{Background: color.RGBA{0, 0, 0, 0xff}}, true},
	} {
		got, done := parse(tc.in)
		if done != tc.done || got != tc.want {
			t.Errorf("parse(%q) = %+v, %v; want %+v, %v", tc.in, got, done, tc.want, tc.done)
		}
	}
}

func TestTmuxFeaturesSixel(t *testing.T) {
	for in, want := range map[string]bool{
		"256,bpaste,clipboard,RGB,sixel,sync,title\n": true,
		"256,bpaste,clipboard,RGB,sync,title\n":       false,
		"sixel":                                       true,
		"nosixel":                                     false,
		"":                                            false,
	} {
		if got := tmuxFeaturesSixel(in); got != want {
			t.Errorf("tmuxFeaturesSixel(%q) = %v, want %v", in, got, want)
		}
	}
}
