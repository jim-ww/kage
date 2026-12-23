package runtime

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
)

// pieces are what random input is made of: whole sequences of every kind,
// cut-short ones, and bytes on their own.
var pieces = []string{
	"a", "Z", "1", " ", "й", "日", "😀", "👍🏽", "é", "\x00", "\x01", "\x08", "\t", "\n", "\r", "\x1b", "\x1c", "\x7f",
	"\x1ba", "\x1bA", "\x1b\r", "\x1b\x1b", "\x1b[", "\x1bO", "\x1b]", "\x1bP", "\x1b_", "\x1b^", "\x1bX",
	"\x1b[A", "\x1bOA", "\x1b[1;5C", "\x1b[3~", "\x1b[3;2~", "\x1b[15^", "\x1b[15@", "\x1b[3$", "\x1b[Z", "\x1b[a",
	"\x1bOa", "\x1bO5P", "\x1bOM", "\x1bOq", "\x1b[1;5P", "\x1b[27;5;105~", "\x1b[27;2;13~", "\x1b[27;6;69~",
	"\x1b[13;2u", "\x1b[1081::113;5u", "\x1b[1049:1081:113;2;1049u", "\x1b[113;1:3u", "\x1b[113;1:2;113u",
	"\x1b[57399u", "\x1b[57441;2u", "\x1b[1;1:3A", "\x1b[1;2:2B", "\x1b[3;1:3~", "\x1b[I", "\x1b[O",
	"\x1b[<0;10;5M", "\x1b[<0;10;5m", "\x1b[<35;12;6M", "\x1b[<64;3;4M", "\x1b[<130;3;4M", "\x1b[<0;1M",
	"\x1b[M #!", "\x1b[M", "\x1b[200~", "\x1b[201~", "\x1b[?62;22c", "\x1b[>1;2c", "\x1b[?1u", "\x1b[?2004;1$y",
	"\x1b[12;40R", "\x1b[1;5R", "\x1b[>4;2m", "\x1b[8;24;80t", "\x1b[?997;1n", "\x1b[=1u",
	"\x1b]11;rgb:1a1a/1b1b/2626\x07", "\x1b]11;rgb:00/00/00\x1b\\", "\x1b]52;c;aGk=\x07", "\x1b]1;x\x18",
	"\x1b]\x1b", "\x1bP>|kitty\x1b\\", "\x1bP1+r544e\x1b\\", "\x1b_Gi=1;OK\x1b\\", "\x1b^pm\x1b\\",
	"\x9b" + "A", "\x8fP", "\x9dx\x07", "\x85", "\xff", "\xe6\x97", "\xc3",
}

// describeUV is an ultraviolet event as describeOwn says ours.
func describeUV(ev uv.Event) string {
	switch e := ev.(type) {
	case uv.KeyPressEvent:
		return fmt.Sprintf("key %+v", keyname.Key{Text: e.Text, Mod: keyname.Mod(e.Mod), Code: e.Code, ShiftedCode: e.ShiftedCode, BaseCode: e.BaseCode, IsRepeat: e.IsRepeat})
	case uv.KeyReleaseEvent:
		return fmt.Sprintf("release %+v", keyname.Key{Text: e.Text, Mod: keyname.Mod(e.Mod), Code: e.Code, ShiftedCode: e.ShiftedCode, BaseCode: e.BaseCode, IsRepeat: e.IsRepeat})
	case uv.MouseClickEvent:
		return "click " + mouseFields(uv.Mouse(e))
	case uv.MouseReleaseEvent:
		return "mrelease " + mouseFields(uv.Mouse(e))
	case uv.MouseMotionEvent:
		return "motion " + mouseFields(uv.Mouse(e))
	case uv.MouseWheelEvent:
		return "wheel " + mouseFields(uv.Mouse(e))
	case uv.FocusEvent:
		return "focus"
	case uv.BlurEvent:
		return "blur"
	case uv.PasteStartEvent:
		return "pastestart"
	case uv.PasteEndEvent:
		return "pasteend"
	case uv.UnknownEvent:
		return "unknown"
	case uv.MultiEvent:
		var parts []string
		for _, e := range e {
			parts = append(parts, describeUV(e))
		}
		return strings.Join(parts, "+")
	case nil:
		return "nil"
	}
	if strings.Contains(fmt.Sprintf("%T", ev), "ignoredEvent") {
		return "ignored"
	}
	return "reply"
}

func describeOwn(ev any) string {
	switch e := ev.(type) {
	case keyname.Key:
		return fmt.Sprintf("key %+v", e)
	case KeyRelease:
		return fmt.Sprintf("release %+v", keyname.Key(e))
	case event.MouseClick:
		return "click " + mouseFields(uvMouse(event.Mouse(e)))
	case event.MouseRelease:
		return "mrelease " + mouseFields(uvMouse(event.Mouse(e)))
	case event.MouseMotion:
		return "motion " + mouseFields(uvMouse(event.Mouse(e)))
	case event.MouseWheel:
		return "wheel " + mouseFields(uvMouse(event.Mouse(e)))
	case FocusMsg:
		return "focus"
	case BlurMsg:
		return "blur"
	case pasteStart:
		return "pastestart"
	case pasteEnd:
		return "pasteend"
	case unknown:
		return "unknown"
	case ignored:
		return "ignored"
	case reply:
		return "reply"
	case multi:
		var parts []string
		for _, e := range e {
			parts = append(parts, describeOwn(e))
		}
		return strings.Join(parts, "+")
	case nil:
		return "nil"
	}
	return fmt.Sprintf("?%T", ev)
}

func uvMouse(m event.Mouse) uv.Mouse {
	return uv.Mouse{X: m.X, Y: m.Y, Button: uv.MouseButton(m.Button), Mod: uv.KeyMod(m.Mod)}
}

// TestDecodeParityWithUltraviolet decodes random input with ours and with
// the decoder Bubble Tea used, one sequence at a time: each must take the
// same bytes and give the same event.
func TestDecodeParityWithUltraviolet(t *testing.T) {
	var ud uv.EventDecoder
	d := newDecoder()
	for seed := range uint64(20000) {
		rng := rand.New(rand.NewPCG(seed, 1))
		var b strings.Builder
		for range 1 + rng.IntN(6) {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		buf := []byte(b.String())
		for len(buf) > 0 {
			un, uev := ud.Decode(buf)
			n, ev := d.decode(buf)
			if want, got := describeUV(uev), describeOwn(ev); un != n || want != got {
				t.Fatalf("seed %d at %q: took %d, %s; want %d, %s", seed, buf, n, got, un, want)
			}
			if n == 0 {
				break
			}
			buf = buf[n:]
		}
	}
}

func mouseFields(m uv.Mouse) string {
	return fmt.Sprintf("x=%d y=%d button=%d mod=%d", m.X, m.Y, int(m.Button), int(m.Mod))
}

// uvRead is what ultraviolet's reader makes of seq written at once, once
// it has waited out its escape timeout.
func uvRead(seq string) []string {
	pr, pw := io.Pipe()
	r := uv.NewTerminalReader(pr, "xterm-256color")
	events := make(chan uv.Event, 64)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = r.StreamEvents(ctx, events)
		close(done)
	}()
	go pw.Write([]byte(seq)) //nolint:errcheck
	var out []string
	timeout := time.After(200 * time.Millisecond)
loop:
	for {
		select {
		case ev := <-events:
			out = append(out, uvMsg(ev)...)
		case <-timeout:
			break loop
		}
	}
	pw.Close()
	cancel()
	<-done
	return out
}

// uvMsg is an ultraviolet event as the UI took it (via inputMsg).
func uvMsg(ev uv.Event) []string {
	switch e := ev.(type) {
	case uv.KeyPressEvent, uv.MouseClickEvent, uv.MouseReleaseEvent, uv.MouseMotionEvent, uv.MouseWheelEvent, uv.FocusEvent, uv.BlurEvent:
		return []string{describeUV(e)}
	case uv.PasteEvent:
		return []string{fmt.Sprintf("paste %q", e.Content)}
	case uv.MultiEvent:
		var out []string
		for _, e := range e {
			out = append(out, uvMsg(e)...)
		}
		return out
	}
	return nil
}

func ownRead(seq string) []string {
	var out []string
	for _, ev := range DecodeInput([]byte(seq)) {
		if msg := inputMsg(ev); msg != nil {
			if p, ok := msg.(event.Paste); ok {
				out = append(out, fmt.Sprintf("paste %q", p.Content))
				continue
			}
			out = append(out, describeOwn(msg))
		}
	}
	return out
}

// TestReadParityWithUltraviolet compares whole reads: a sequence alone
// (looked up in the key table), pastes with keys and sequences inside, and
// mixed input.
func TestReadParityWithUltraviolet(t *testing.T) {
	var cases []string
	for _, p := range pieces {
		cases = append(cases, p, "\x1b"+p, "\x1b[200~"+p+"x\r\n\x1b[201~")
	}
	for seed := range uint64(300) {
		rng := rand.New(rand.NewPCG(seed, 2))
		var b strings.Builder
		for range 1 + rng.IntN(5) {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		cases = append(cases, b.String())
	}
	want := make([][]string, len(cases))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 64)
	for i, c := range cases {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			want[i] = uvRead(c)
		})
	}
	wg.Wait()
	for i, c := range cases {
		if got := ownRead(c); !slices.Equal(got, want[i]) {
			t.Errorf("%q:\n got  %q\n want %q", c, got, want[i])
		}
	}
}
