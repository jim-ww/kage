package ui

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
)

type fakeTypingDaemon struct {
	fakeSuccessSender
	got []Typing
}

func (f *fakeTypingDaemon) SetTyping(_ int, _ string, typing Typing) error {
	f.got = append(f.got, typing)
	return nil
}

// TestTypingStates: typing is composing, a draft left alone paused, typing
// again composing, an emptied box stopped, and a sent message needs no
// stop of its own (XEP-0085 §5.2, §5.3).
func TestTypingStates(t *testing.T) {
	d := &fakeTypingDaemon{}
	m := newTestModelWithMessages(nil, d)
	m.input.Focus()
	m = run(t, m, keyText("h"))
	m = run(t, m, keyText("i"))
	m = run(t, m, typingPauseMsg{addr: "bob@example.test", gen: m.typingGen})
	m = run(t, m, keyText("!"))
	for range 3 {
		m = run(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	m = run(t, m, keyText("x"))
	m = run(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.composeValue() != "" {
		t.Fatalf("enter left %q unsent", m.composeValue())
	}
	want := []Typing{TypingComposing, TypingPaused, TypingComposing, TypingStopped, TypingComposing}
	if !slices.Equal(d.got, want) {
		t.Fatalf("SetTyping got %v, want %v", d.got, want)
	}
}
