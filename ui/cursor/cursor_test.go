package cursor

import (
	"testing"

	"github.com/jim-ww/kage/ui/draw"
)

func TestBlink(t *testing.T) {
	m := New()
	m.Style = draw.Style{Fg: draw.Basic(6)}
	if !m.Hidden {
		t.Fatal("an unfocused cursor shows")
	}
	if m.Focus() == nil || m.Hidden {
		t.Fatal("focusing doesn't show the cursor and start its blink")
	}
	if got := m.CellStyle(); got.Attrs&draw.Reverse == 0 || got.Fg != draw.Basic(6) {
		t.Errorf("shown cursor style %+v", got)
	}
	stale := BlinkMsg{id: m.id, tag: m.tag}
	m.BlinkCmd()
	if m, _ = m.Update(stale); m.Hidden {
		t.Error("a superseded blink turned the cursor over")
	}
	m, next := m.Update(BlinkMsg{id: m.id, tag: m.tag})
	if !m.Hidden || next == nil {
		t.Error("a blink didn't hide the cursor and schedule the next")
	}
	if m, _ = m.Update(BlinkMsg{id: m.id + 1, tag: m.tag}); !m.Hidden {
		t.Error("another cursor's blink turned this one over")
	}
	m.Blur()
	if m, _ = m.Update(BlinkMsg{id: m.id, tag: m.tag}); !m.Hidden {
		t.Error("a blurred cursor blinked")
	}
}
