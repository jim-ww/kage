package sty

import (
	"strings"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Wrap word-wraps s to width columns (breaking words longer than that, and
// at breakpoints), closing the style and link open at each line's end and
// opening them again on the next.
func Wrap(s string, width int, breakpoints string) string {
	s = ansi.Wrap(s, width, breakpoints)
	var (
		out   strings.Builder
		style uv.Style
		link  uv.Link
	)
	out.Grow(len(s) + len(s)/8)
	p := ansi.GetParser()
	defer ansi.PutParser(p)
	p.SetHandler(ansi.Handler{
		HandleCsi: func(cmd ansi.Cmd, params ansi.Params) {
			if cmd == 'm' {
				uv.ReadStyle(params, &style)
			}
		},
		HandleOsc: func(cmd int, data []byte) {
			if cmd == 8 {
				uv.ReadLink(data, &link)
			}
		},
	})
	start := 0
	for i := 0; i < len(s); i++ {
		b := s[i]
		p.Advance(b)
		if b != '\n' {
			continue
		}
		out.WriteString(s[start:i])
		if !style.IsZero() {
			out.WriteString(ansi.ResetStyle)
		}
		if !link.IsZero() {
			out.WriteString(ansi.ResetHyperlink())
		}
		out.WriteByte('\n')
		start = i + 1
		if !link.IsZero() {
			out.WriteString(ansi.SetHyperlink(link.URL, link.Params))
		}
		if !style.IsZero() {
			out.WriteString(style.String())
		}
	}
	out.WriteString(s[start:])
	if !style.IsZero() {
		out.WriteString(ansi.ResetStyle)
	}
	if !link.IsZero() {
		out.WriteString(ansi.ResetHyperlink())
	}
	return out.String()
}
