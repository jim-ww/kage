// Package termbg asks the terminal for its background colour (OSC 11),
// before the UI takes the terminal over.
package termbg

import (
	"errors"
	"image/color"
	"strconv"
	"strings"
	"time"
)

// timeout is how long the terminal gets to answer.
const timeout = 2 * time.Second

// query asks for the background colour, then the primary device
// attributes, which every terminal answers: the second answer ends the
// wait when the first never comes.
const query = "\x1b]11;?\x07\x1b[c"

// errNoAnswer is a terminal that didn't say.
var errNoAnswer = errors.New("termbg: no background colour reported")

// parse finds the background colour in a terminal's replies; done reports
// the device attributes reply, after which nothing more is coming.
func parse(replies string) (c color.Color, done bool) {
	for len(replies) > 0 {
		i := strings.IndexByte(replies, 0x1b)
		if i < 0 {
			break
		}
		replies = replies[i:]
		switch {
		case strings.HasPrefix(replies, "\x1b]"):
			end, n := oscEnd(replies)
			if end < 0 {
				return c, false
			}
			body := replies[2:end]
			if rest, ok := strings.CutPrefix(body, "11;"); ok {
				if col, ok := xParseColor(rest); ok {
					c = col
				}
			}
			replies = replies[end+n:]
		case strings.HasPrefix(replies, "\x1b["):
			j := 2
			for j < len(replies) && (replies[j] < 0x40 || replies[j] > 0x7e) {
				j++
			}
			if j >= len(replies) {
				return c, false
			}
			if replies[j] == 'c' && strings.HasPrefix(replies[2:], "?") {
				return c, true
			}
			replies = replies[j+1:]
		default:
			replies = replies[1:]
		}
	}
	return c, false
}

// oscEnd is where an OSC sequence's body ends and its terminator's length:
// BEL or ST.
func oscEnd(s string) (int, int) {
	for i := 2; i < len(s); i++ {
		switch {
		case s[i] == 0x07:
			return i, 1
		case s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\':
			return i, 2
		}
	}
	return -1, 0
}

// xParseColor reads an X11 colour spec as terminals report one:
// "rgb:R/G/B" (a channel over two hex digits taken by its high byte), or
// "#RRGGBB".
func xParseColor(s string) (color.Color, bool) {
	if rest, ok := strings.CutPrefix(s, "rgb:"); ok {
		parts := strings.Split(rest, "/")
		if len(parts) != 3 {
			return nil, false
		}
		var ch [3]uint8
		for i, p := range parts {
			if len(p) < 1 || len(p) > 4 {
				return nil, false
			}
			v, err := strconv.ParseUint(p, 16, 16)
			if err != nil {
				return nil, false
			}
			if v > 0xff {
				v >>= 8
			}
			ch[i] = uint8(v)
		}
		return color.RGBA{ch[0], ch[1], ch[2], 0xff}, true
	}
	if strings.HasPrefix(s, "#") && len(s) == 7 {
		v, err := strconv.ParseUint(s[1:], 16, 32)
		if err != nil {
			return nil, false
		}
		return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xff}, true
	}
	return nil, false
}
