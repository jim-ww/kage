package ui

import (
	"strings"

	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/keywords"
	"github.com/jim-ww/kage/ui/modal"
	"github.com/jim-ww/kage/ui/sty"
)

// fingerprintStyle is how the screens of devices and keys show fingerprints,
// the same on each: in hex, as other clients do, or in words, to read aloud.
type fingerprintStyle struct{ words bool }

const wordsKey = 'w'

// wordsToggle is what such a screen acts with to change it.
type wordsToggle struct{}

func asksWords(msg Msg) bool {
	k, ok := msg.(keyname.Key)
	return ok && matchesLetter(k, wordsKey)
}

func (m *Model) toggleFingerprintWords() {
	m.prints.words = !m.prints.words
	// Their heights and widths differ.
	_, h := m.modalArea()
	m.modals.SetSize(m.chatAreaWidth(), h)
}

func (s *fingerprintStyle) label() string {
	if s.words {
		return "letters"
	}
	return "words"
}

func (s *fingerprintStyle) hint() modal.Hint {
	return modal.KeyHint(keyname.Key{Code: wordsKey, Text: string(wordsKey)}, s.label())
}

func (s *fingerprintStyle) menuItem() contextMenuItem {
	return contextMenuItem{label: "Show fingerprints in " + s.label(), key: wordsKey, run: func(m *Model) Cmd {
		m.toggleFingerprintWords()
		return nil
	}}
}

// wordsWidth fits two groups of the longest words, indented.
const wordsWidth = 2 + 2*(3*8+2) + 2

// width is how wide a screen wants to be that is wide without words.
func (s *fingerprintStyle) width(without int) int {
	if s.words {
		return max(without, wordsWidth)
	}
	return without
}

// lines is fingerprint over the lines it takes at most width wide: hex in
// two, words with two groups of three to a line, or one where that's too
// wide.
func (s *fingerprintStyle) lines(width int, fingerprint string) []string {
	const indent = "  "
	if fingerprint == "" {
		return []string{indent + "fingerprint unavailable"}
	}
	groups := keywords.Of(fingerprint)
	if !s.words || groups == nil {
		groups = strings.Fields(fingerprint)
		half := (len(groups) + 1) / 2
		return []string{indent + strings.Join(groups[:half], " "), indent + strings.Join(groups[half:], " ")}
	}
	column := 0
	for _, g := range groups {
		column = max(column, sty.Width(g))
	}
	if 2*column+2*len(indent) > width {
		for i := range groups {
			groups[i] = indent + groups[i]
		}
		return groups
	}
	var lines []string
	for i := 0; i < len(groups); i += 2 {
		line := indent + groups[i]
		if i+1 < len(groups) {
			line += strings.Repeat(" ", column-sty.Width(groups[i])) + indent + groups[i+1]
		}
		lines = append(lines, line)
	}
	return lines
}

// inQuestion is fingerprint in a question's detail.
func (m *Model) inQuestion(fingerprint string) string {
	return strings.Join(m.prints.lines(m.chatAreaWidth()-4, fingerprint), "\n")
}
