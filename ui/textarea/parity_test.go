package textarea

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/jim-ww/kage/ui/uitest/teaconv"

	old "charm.land/bubbles/v2/textarea"

	"charm.land/lipgloss/v2"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/uitest/grid"
)

var parityKeys = []string{
	"right", "ctrl+f", "left", "ctrl+b", "alt+right", "ctrl+right", "alt+f",
	"alt+left", "ctrl+left", "alt+b", "down", "ctrl+n", "up", "ctrl+p",
	"alt+backspace", "ctrl+w", "alt+delete", "alt+d", "ctrl+k", "ctrl+u",
	"enter", "backspace", "ctrl+h", "delete", "ctrl+d", "home", "ctrl+a",
	"end", "ctrl+e", "pgup", "pgdown", "alt+<", "alt+>", "ctrl+home",
	"ctrl+end", "alt+c", "alt+l", "alt+u", "ctrl+t", "shift+right",
	"shift+left", "alt+shift+right", "alt+shift+left", "shift+up",
	"shift+down", "ctrl+g",
}

var parityText = []string{"a", "b", " ", "z", "é", "日", "😀", "👍🏽", "🇺🇦", "e\u0301", "word", "ok "}

var parityPastes = []string{
	"hello world", "two\nlines", "tab\there", "  ", "日本語 text wraps around here",
	"🙂🙃 ok", "a very long line of text that will certainly wrap several times in a narrow box",
	"one\ntwo\nthree\nfour\nfive\nsix\nseven", "crlf\r\nline",
}

// TestParityWithBubbles runs random edits on this editor and on the
// Bubbles one it replaces, set up as the compose box is: the text, the
// cursor, the height, the scroll and every cell drawn must agree after
// each.
func TestParityWithBubbles(t *testing.T) {
	for seed := range uint64(400) {
		rng := rand.New(rand.NewPCG(seed, 11))
		width := 4 + rng.IntN(30)
		placeholder := []string{"", "message...", "a placeholder long enough to wrap in a narrow box"}[rng.IntN(3)]
		dynamic := rng.IntN(4) != 0
		minH, maxH := 1+rng.IntN(2), 2+rng.IntN(6)
		maxContent := []int{0, 0, 5, 12}[rng.IntN(4)]
		limit := []int{0, 0, 0, 30}[rng.IntN(4)]
		promptFunc := rng.IntN(2) == 0

		o, n := old.New(), New()
		o.ShowLineNumbers = false
		for _, f := range []func(){
			func() { o.Placeholder, n.Placeholder = placeholder, placeholder },
			func() { o.DynamicHeight, n.DynamicHeight = dynamic, dynamic },
			func() { o.MinHeight, n.MinHeight = minH, minH },
			func() { o.MaxHeight, n.MaxHeight = maxH, maxH },
			func() { o.MaxContentHeight, n.MaxContentHeight = maxContent, maxContent },
			func() { o.CharLimit, n.CharLimit = limit, limit },
		} {
			f()
		}
		if promptFunc {
			o.SetPromptFunc(2, func(p old.PromptInfo) string {
				if p.LineNumber == 0 {
					return "› "
				}
				return ""
			})
			n.SetPromptFunc(2, func(p PromptInfo) string {
				if p.LineNumber == 0 {
					return "› "
				}
				return ""
			})
		}
		if rng.IntN(2) == 0 {
			themed(&o, &n)
		}
		o.SetWidth(width)
		n.SetWidth(width)
		if !dynamic {
			h := 1 + rng.IntN(5)
			o.SetHeight(h)
			n.SetHeight(h)
		}
		if rng.IntN(5) != 0 {
			o.Focus()
			n.Focus()
		}
		var log []string
		check := func() {
			t.Helper()
			ctx := func() string {
				return fmt.Sprintf("seed %d (width %d, dyn %v %d-%d, content %d) after %q", seed, width, dynamic, minH, maxH, maxContent, log)
			}
			if o.Value() != n.Value() {
				t.Fatalf("%s: value %q, want %q", ctx(), n.Value(), o.Value())
			}
			if o.Line() != n.Line() || o.Column() != n.Column() {
				t.Fatalf("%s: cursor %d:%d, want %d:%d", ctx(), n.Line(), n.Column(), o.Line(), o.Column())
			}
			if ol, nl := o.LineInfo(), n.LineInfo(); ol != old.LineInfo(nl) {
				t.Fatalf("%s: line info %+v, want %+v", ctx(), nl, ol)
			}
			if o.Height() != n.Height() || o.ScrollYOffset() != n.ScrollYOffset() {
				t.Fatalf("%s: height %d scroll %d, want %d %d", ctx(), n.Height(), n.ScrollYOffset(), o.Height(), o.ScrollYOffset())
			}
			ov, nv := o.View(), n.View()
			w, h := width+10, max(o.Height(), n.Height())+2
			if d := grid.Diff(grid.FromANSI(ov, w, h), grid.FromANSI(nv, w, h)); d != "" {
				t.Fatalf("%s:\n%s", ctx(), d)
			}
			if o.ScrollYOffset() != n.ScrollYOffset() {
				t.Fatalf("%s: scroll after view %d, want %d", ctx(), n.ScrollYOffset(), o.ScrollYOffset())
			}
		}
		check()
		for range 60 {
			switch r := rng.IntN(20); {
			case r == 0:
				p := parityPastes[rng.IntN(len(parityPastes))]
				log = append(log, "paste:"+p)
				o, _ = o.Update(teaconv.Paste(event.Paste{Content: p}))
				n, _ = n.Update(event.Paste{Content: p})
			case r == 1:
				p := parityPastes[rng.IntN(len(parityPastes))]
				log = append(log, "set:"+p)
				o.SetValue(p)
				n.SetValue(p)
			case r == 2:
				col := rng.IntN(12)
				log = append(log, fmt.Sprint("col:", col))
				o.SetCursorColumn(col)
				n.SetCursorColumn(col)
			case r == 3:
				log = append(log, "begin")
				o.MoveToBegin()
				n.MoveToBegin()
			case r == 4:
				log = append(log, "cursordown")
				o.CursorDown()
				n.CursorDown()
			case r == 5:
				log = append(log, "cursorup")
				o.CursorUp()
				n.CursorUp()
			case r == 6:
				s := parityText[rng.IntN(len(parityText))]
				log = append(log, "insert:"+s)
				o.InsertString(s)
				n.InsertString(s)
			case r < 12:
				s := parityText[rng.IntN(len(parityText))]
				log = append(log, s)
				k := keyname.Key{Code: []rune(s)[0], Text: s}
				o, _ = o.Update(teaconv.Key(k))
				n, _ = n.Update(k)
			default:
				name := parityKeys[rng.IntN(len(parityKeys))]
				k, ok := keyname.Parse(name)
				if !ok {
					t.Fatalf("can't parse %q", name)
				}
				log = append(log, name)
				o, _ = o.Update(teaconv.Key(k))
				n, _ = n.Update(k)
			}
			check()
		}
	}
}

// themed styles both editors as kage's theme does the compose box.
func themed(o *old.Model, n *Model) {
	cyan, fg, muted, dim, edge := "#7dcfff", "#c0caf5", "#565f89", "#3b4261", "#29a4bd"
	os := o.Styles()
	os.Focused.Prompt = os.Focused.Prompt.Foreground(lipgloss.Color(cyan))
	os.Focused.Text = os.Focused.Text.Foreground(lipgloss.Color(fg))
	os.Focused.Placeholder = os.Focused.Placeholder.Foreground(lipgloss.Color(dim))
	os.Focused.CursorLine = os.Focused.CursorLine.UnsetBackground().Foreground(lipgloss.Color(fg))
	os.Blurred.Prompt = os.Blurred.Prompt.Foreground(lipgloss.Color(edge))
	os.Blurred.Text = os.Blurred.Text.Foreground(lipgloss.Color(muted))
	os.Blurred.Placeholder = os.Blurred.Placeholder.Foreground(lipgloss.Color(dim))
	os.Blurred.CursorLine = os.Blurred.CursorLine.UnsetBackground().Foreground(lipgloss.Color(muted))
	os.Cursor.Color = lipgloss.Color(cyan)
	o.SetStyles(os)

	c := func(hex string) draw.Color { return draw.FromColor(lipgloss.Color(hex)) }
	ns := n.Styles()
	ns.Focused.Prompt = ns.Focused.Prompt.Foreground(c(cyan))
	ns.Focused.Text = ns.Focused.Text.Foreground(c(fg))
	ns.Focused.Placeholder = ns.Focused.Placeholder.Foreground(c(dim))
	ns.Focused.CursorLine = draw.Style{Fg: c(fg)}
	ns.Blurred.Prompt = ns.Blurred.Prompt.Foreground(c(edge))
	ns.Blurred.Text = ns.Blurred.Text.Foreground(c(muted))
	ns.Blurred.Placeholder = ns.Blurred.Placeholder.Foreground(c(dim))
	ns.Blurred.CursorLine = draw.Style{Fg: c(muted)}
	ns.CursorColor = c(cyan)
	n.SetStyles(ns)
}
