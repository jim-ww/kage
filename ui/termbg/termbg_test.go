package termbg

import (
	"image/color"
	"testing"
)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want color.Color
		done bool
	}{
		{"\x1b]11;rgb:1a1a/1b1b/2626\x07\x1b[?62;22c", color.RGBA{0x1a, 0x1b, 0x26, 0xff}, true},
		{"\x1b]11;rgb:ff/80/00\x1b\\\x1b[?1;2c", color.RGBA{0xff, 0x80, 0x00, 0xff}, true},
		{"\x1b]11;rgb:f/8/0\x07\x1b[?6c", color.RGBA{0x0f, 0x08, 0x00, 0xff}, true},
		{"\x1b]11;rgb:8080/ffff/0101\x07\x1b[?6c", color.RGBA{0x80, 0xff, 0x01, 0xff}, true},
		{"\x1b]11;#102030\x07\x1b[?6c", color.RGBA{0x10, 0x20, 0x30, 0xff}, true},
		{"\x1b[?62;22c", nil, true},
		{"\x1b]11;rgb:1a1a/1b1b", nil, false},
		{"\x1b]11;rgb:1a1a/1b1b/2626\x07", color.RGBA{0x1a, 0x1b, 0x26, 0xff}, false},
		{"\x1b[2;1R\x1b]11;rgb:0000/0000/0000\x07\x1b[?6c", color.RGBA{0, 0, 0, 0xff}, true},
	} {
		got, done := parse(tc.in)
		if done != tc.done || got != tc.want {
			t.Errorf("parse(%q) = %v, %v; want %v, %v", tc.in, got, done, tc.want, tc.done)
		}
	}
}
