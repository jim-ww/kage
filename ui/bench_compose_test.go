package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// benchComposeTyping types into a compose box already holding text, Update
// and View per key, as the program does.
func benchComposeTyping(b *testing.B, text string) {
	m := newMouseSweepBenchModel(30, 200)
	m.setComposeValue(text)
	m.updateSizes()
	_ = m.View()
	key := tea.KeyPressMsg{Code: 'x', Text: "x"}
	b.ResetTimer()
	for b.Loop() {
		next, _ := m.Update(key)
		m = next.(Model)
		_ = m.View()
	}
}

// BenchmarkComposeTypingShort is typing into a one-line draft.
func BenchmarkComposeTypingShort(b *testing.B) { benchComposeTyping(b, "hello") }

// BenchmarkComposeTypingLong is typing into a long, many-line draft, as
// one being edited or pasted can be.
func BenchmarkComposeTypingLong(b *testing.B) {
	benchComposeTyping(b, strings.Repeat("lorem ipsum dolor sit amet, consectetur adipiscing elit\n", 200))
}

func BenchmarkComposeTypingHuge(b *testing.B) {
	benchComposeTyping(b, strings.Repeat("lorem ipsum dolor sit amet, consectetur adipiscing elit\n", 1000))
}
