// Package termquery asks the terminal what it is, before the UI takes it
// over: its background colour (OSC 11), its cell size in pixels (CSI 16 t)
// and whether it draws sixel graphics (device attributes).
package termquery

import (
	"context"
	"errors"
	"image/color"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// timeout is how long the terminal gets to answer.
const timeout = 2 * time.Second

// query asks for the background colour and the cell size, then the
// primary device attributes, which every terminal answers: that answer
// ends the wait for the others.
const query = "\x1b]11;?\x07\x1b[16t\x1b[c"

// errNoAnswer is a terminal that didn't answer.
var errNoAnswer = errors.New("termquery: no device attributes reported")

// Info is what the terminal said about itself.
type Info struct {
	// Background is its background colour; nil if it didn't say.
	Background color.Color
	// CellWidth and CellHeight are a cell's size in pixels; 0 if it didn't
	// say.
	CellWidth, CellHeight int
	// Sixel reports sixel graphics among its device attributes.
	Sixel bool
}

// parse reads a terminal's replies into info; done reports the device
// attributes reply, after which nothing more is coming.
func parse(replies string) (info Info, done bool) {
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
				return info, false
			}
			if rest, ok := strings.CutPrefix(replies[2:end], "11;"); ok {
				if c, ok := xParseColor(rest); ok {
					info.Background = c
				}
			}
			replies = replies[end+n:]
		case strings.HasPrefix(replies, "\x1b["):
			j := 2
			for j < len(replies) && (replies[j] < 0x40 || replies[j] > 0x7e) {
				j++
			}
			if j >= len(replies) {
				return info, false
			}
			params := replies[2:j]
			switch replies[j] {
			case 'c':
				if attrs, ok := strings.CutPrefix(params, "?"); ok {
					for _, a := range strings.Split(attrs, ";") {
						if a == "4" {
							info.Sixel = true
						}
					}
					return info, true
				}
			case 't':
				// CSI 6 ; height ; width t
				if f := strings.Split(params, ";"); len(f) == 3 && f[0] == "6" {
					h, herr := strconv.Atoi(f[1])
					w, werr := strconv.Atoi(f[2])
					if herr == nil && werr == nil && w > 0 && h > 0 {
						info.CellWidth, info.CellHeight = w, h
					}
				}
			}
			replies = replies[j+1:]
		default:
			replies = replies[1:]
		}
	}
	return info, false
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

// InTmux reports running inside tmux.
func InTmux() bool { return os.Getenv("TMUX") != "" }

// TmuxSixel asks tmux whether the terminal its client is attached from
// shows sixel graphics: tmux reports sixel among its own device
// attributes whenever it's built with it, and only passes pictures on to
// a terminal it knows shows them. known is false if tmux didn't say.
func TmuxSixel() (sixel, known bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", "display-message", "-p", "#{client_termfeatures}").Output()
	if err != nil {
		return false, false
	}
	return tmuxFeaturesSixel(string(out)), true
}

// tmuxFeaturesSixel reports whether tmux's client_termfeatures list sixel.
func tmuxFeaturesSixel(features string) bool {
	return slices.Contains(strings.Split(strings.TrimSpace(features), ","), "sixel")
}
