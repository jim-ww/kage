package ui

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/uitest/grid"
)

// What terminals send, and the events the UI gets for it: the table the
// tcell event translation (TCELL_PLAN.md, phase 5) must reproduce. The
// events were decoded by Bubble Tea's input reader (ultraviolet) and are
// golden: written only with KAGE_GOLDEN_FROM_OLD=1.

// inputSequences are the bytes of key presses, mouse reports and focus
// reports in the encodings kage meets: legacy (xterm, tmux), xterm's
// modifyOtherKeys, tmux's extended keys (CSI u) and the Kitty protocol
// with alternate keys and associated text.
var inputSequences = func() []string {
	var seqs []string
	// Printable, including non-Latin and wide.
	for _, s := range []string{"a", "A", "j", "G", "/", "?", " ", "1", "й", "Й", "日", "é", "😀"} {
		seqs = append(seqs, s)
	}
	// C0 controls: ctrl+letters and the rest.
	for b := 0; b < 0x20; b++ {
		seqs = append(seqs, string(rune(b)))
	}
	seqs = append(seqs, "\x7f")
	// Alt as an ESC prefix.
	for _, s := range []string{"a", "A", "j", "\r", "\x7f", "\x1b", "b", "f", ">", "/"} {
		seqs = append(seqs, "\x1b"+s)
	}
	// Cursor and editing keys, plain and modified (xterm style).
	for _, final := range []string{"A", "B", "C", "D", "H", "F"} {
		seqs = append(seqs, "\x1b["+final, "\x1bO"+final)
		for _, mod := range []string{"2", "3", "5", "6", "7", "8"} {
			seqs = append(seqs, "\x1b[1;"+mod+final)
		}
	}
	for _, n := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "11", "12", "13", "14", "15", "17", "18", "19", "20", "21", "23", "24"} {
		seqs = append(seqs, "\x1b["+n+"~", "\x1b["+n+";5~", "\x1b["+n+";2~")
	}
	seqs = append(seqs, "\x1bOP", "\x1bOQ", "\x1bOR", "\x1bOS", "\x1b[Z", "\x1b[1;5P")
	// xterm modifyOtherKeys.
	seqs = append(seqs, "\x1b[27;5;105~", "\x1b[27;5;109~", "\x1b[27;2;13~", "\x1b[27;6;69~", "\x1b[27;5;47~")
	// CSI u: tmux's extended-keys-format csi-u, and Kitty's basic form.
	for _, s := range []string{
		"13;2", "13;3", "13;5", "9;2", "9;5", "127;5", "127;3", "27", "27;5",
		"96;5", "101;5", "101;6", "47;5", "47;6", "92;5", "92;6", "122;5", "122;6",
		"106;5", "107;5", "97;5", "116;5", "116;6", "104;5", "105;5", "109;5", "121;6",
		"1081;5", "1081;1", "32;5", "32;2", "63;5", "59;5",
	} {
		seqs = append(seqs, "\x1b["+s+"u")
	}
	// Kitty with alternate keys, associated text, event types and lock keys.
	for _, s := range []string{
		"1081::113;5u", "1081::113;1;1081u", "1049:1081:113;2;1049u", "1094::119;5u",
		"113;1;113u", "113;2;81u", "113:81;2;81u", "113;65;81u", "113;65:1;81u", "113;1:2;113u",
		"113;1:3u", "47:63:47;6u", "46::47;5u", "1102::46;5u", "13;1:3u",
		"57399u", "57441;2u", "57361u",
	} {
		seqs = append(seqs, "\x1b["+s)
	}
	// Focus, and SGR mouse: press, release, motion, drag, wheel, modifiers.
	seqs = append(seqs, "\x1b[I", "\x1b[O")
	for _, s := range []string{
		"0;10;5M", "0;10;5m", "2;10;5M", "2;10;5m", "1;10;5M", "35;12;6M", "32;12;6M",
		"64;3;4M", "65;3;4M", "66;3;4M", "67;3;4M", "4;10;5M", "8;10;5M", "16;10;5M", "0;1;1M", "0;200;60M",
	} {
		seqs = append(seqs, "\x1b[<"+s)
	}
	return seqs
}()

// decodeInput is what Bubble Tea's reader makes of seq: each event as text.
func decodeInput(t *testing.T, seq string) string {
	t.Helper()
	pr, pw := io.Pipe()
	r := uv.NewTerminalReader(pr, "xterm-256color")
	events := make(chan uv.Event, 16)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		_ = r.StreamEvents(ctx, events)
		close(done)
	}()
	if _, err := pw.Write([]byte(seq)); err != nil {
		t.Error(err)
		return ""
	}
	var out []string
	timeout := time.After(150 * time.Millisecond)
loop:
	for {
		select {
		case ev := <-events:
			out = append(out, describeEvent(ev))
		case <-timeout:
			break loop
		}
	}
	pw.Close()
	cancel()
	<-done
	if len(out) == 0 {
		return "(nothing)"
	}
	return strings.Join(out, " ; ")
}

func describeEvent(ev uv.Event) string {
	switch e := ev.(type) {
	case uv.KeyPressEvent:
		k := keyname.FromTea(tea.KeyPressMsg(e))
		return fmt.Sprintf("key %q name=%q code=%q text=%q mod=%d shifted=%q base=%q repeat=%t",
			k.String(), keyname.Name(k), k.Code, k.Text, k.Mod, k.ShiftedCode, k.BaseCode, k.IsRepeat)
	case uv.KeyReleaseEvent:
		return fmt.Sprintf("key-release %q", uv.Key(e).String())
	case uv.MouseClickEvent:
		return "mouse-press " + describeMouse(uv.Mouse(e))
	case uv.MouseReleaseEvent:
		return "mouse-release " + describeMouse(uv.Mouse(e))
	case uv.MouseMotionEvent:
		return "mouse-motion " + describeMouse(uv.Mouse(e))
	case uv.MouseWheelEvent:
		return "mouse-wheel " + describeMouse(uv.Mouse(e))
	case uv.FocusEvent:
		return "focus"
	case uv.BlurEvent:
		return "blur"
	}
	return fmt.Sprintf("other %T", ev)
}

func describeMouse(m uv.Mouse) string {
	return fmt.Sprintf("x=%d y=%d button=%s mod=%d", m.X, m.Y, m.Button, m.Mod)
}

func TestInputSequences(t *testing.T) {
	// Every layout, as with no keyboard_layouts and none found.
	keyname.SetLayouts(nil)
	// Each decode waits out the reader's escape timeout; together they'd
	// take long one after another.
	decoded := make([]string, len(inputSequences))
	var wg sync.WaitGroup
	for i, seq := range inputSequences {
		wg.Go(func() { decoded[i] = decodeInput(t, seq) })
	}
	wg.Wait()
	var sb strings.Builder
	for i, seq := range inputSequences {
		fmt.Fprintf(&sb, "%q\t%s\n", seq, decoded[i])
	}
	path := filepath.Join("testdata", "input_sequences.txt")
	if os.Getenv(grid.FromOldEnv) == "1" {
		if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := sb.String(); got != string(want) {
		t.Errorf("decoded input differs:\n%s", lineDiff(string(want), got))
	}
}
