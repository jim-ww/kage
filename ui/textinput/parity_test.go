package textinput

import (
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/uitest/teaconv"

	old "charm.land/bubbles/v2/textinput"

	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/uitest/grid"
)

// parityKeys are the keys random edits press: every binding, and text.
var parityKeys = []string{
	"right", "ctrl+f", "left", "ctrl+b", "alt+right", "ctrl+right", "alt+f",
	"alt+left", "ctrl+left", "alt+b", "alt+backspace", "ctrl+w",
	"alt+delete", "alt+d", "ctrl+k", "ctrl+u", "backspace", "ctrl+h",
	"delete", "ctrl+d", "home", "ctrl+a", "end", "ctrl+e",
	"a", "b", " ", "z", "é", "日", "😀", "tab", "enter",
}

var parityPastes = []string{"hello world", "two\nlines", "tab\there", "  ", "日本語 text", "🙂🙃 ok"}

// TestParityWithBubbles runs random edits on this field and on the Bubbles
// one it replaces, side by side: the text, the cursor and every cell drawn
// must agree after each.
func TestParityWithBubbles(t *testing.T) {
	for seed := range uint64(300) {
		rng := rand.New(rand.NewPCG(seed, 7))
		width := rng.IntN(14)
		echo := EchoMode(rng.IntN(3))
		placeholder := []string{"", "type here", "x", "a long placeholder text"}[rng.IntN(4)]
		limit := []int{0, 0, 0, 5}[rng.IntN(4)]

		o := old.New()
		n := New()
		o.Placeholder, n.Placeholder = placeholder, placeholder
		o.SetWidth(width)
		n.SetWidth(width)
		o.EchoMode, n.EchoMode = old.EchoMode(echo), echo
		o.CharLimit, n.CharLimit = limit, limit
		initial := []string{"", "some text here", "word"}[rng.IntN(3)]
		o.SetValue(initial)
		n.SetValue(initial)
		focused := rng.IntN(5) != 0
		if focused {
			o.Focus()
			n.Focus()
		}
		var log []string
		check := func() {
			t.Helper()
			if o.Value() != n.Value() || o.Position() != n.Position() {
				t.Fatalf("seed %d after %q: value %q@%d, want %q@%d", seed, log, n.Value(), n.Position(), o.Value(), o.Position())
			}
			w := width + 30
			want, got := grid.FromANSI(o.View(), w, 1), grid.FromANSI(n.View(), w, 1)
			if d := grid.Diff(want, got); d != "" {
				t.Fatalf("seed %d after %q (width %d, echo %d):\n%s", seed, log, width, echo, d)
			}
		}
		check()
		for range 40 {
			switch rng.IntN(8) {
			case 0:
				p := parityPastes[rng.IntN(len(parityPastes))]
				log = append(log, "paste:"+p)
				o, _ = o.Update(teaconv.Paste(event.Paste{Content: p}))
				n, _ = n.Update(event.Paste{Content: p})
			case 1:
				pos := rng.IntN(len([]rune(o.Value())) + 2)
				log = append(log, "setcursor")
				o.SetCursor(pos)
				n.SetCursor(pos)
			default:
				name := parityKeys[rng.IntN(len(parityKeys))]
				k, ok := keyname.Parse(name)
				if !ok {
					k = keyname.Key{Code: []rune(name)[0], Text: name}
				}
				if len([]rune(name)) == 1 || name == " " {
					k = keyname.Key{Code: []rune(name)[0], Text: name}
				}
				log = append(log, name)
				o, _ = o.Update(teaconv.Key(k))
				n, _ = n.Update(k)
			}
			check()
		}
	}
}

func TestPlaceholderShowsFirstRuneAtZeroWidth(t *testing.T) {
	m := New()
	m.Placeholder = "hello"
	if got := grid.FromANSI(m.View(), 20, 1).Text(); !strings.HasPrefix(got, "> hello") {
		t.Errorf("view %q", got)
	}
}
