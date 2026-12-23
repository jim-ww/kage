package sty

import (
	"strings"

	"github.com/jim-ww/kage/ui/ansi"
)

// Wrap word-wraps s to width columns (breaking words longer than that, and
// at breakpoints), closing the style and link open at each line's end and
// opening them again on the next.
func Wrap(s string, width int, breakpoints string) string {
	s = ansi.Wrap(s, width, breakpoints)
	var (
		out   strings.Builder
		t     ansi.Tracker
		state byte
	)
	out.Grow(len(s) + len(s)/8)
	for len(s) > 0 {
		seq, _, n, newState := ansi.DecodeSequence(s, state)
		if n == 0 {
			break
		}
		if seq == "\n" {
			if !t.Pen.IsZero() {
				out.WriteString(ansi.ResetStyle)
			}
			if t.URL != "" {
				out.WriteString(ansi.ResetHyperlink())
			}
			out.WriteByte('\n')
			if t.URL != "" {
				out.WriteString(ansi.SetHyperlink(t.URL))
			}
			if !t.Pen.IsZero() {
				out.WriteString(t.Pen.SGR())
			}
		} else {
			t.Feed(seq)
			out.WriteString(seq)
		}
		state = newState
		s = s[n:]
	}
	if !t.Pen.IsZero() {
		out.WriteString(ansi.ResetStyle)
	}
	if t.URL != "" {
		out.WriteString(ansi.ResetHyperlink())
	}
	return out.String()
}
