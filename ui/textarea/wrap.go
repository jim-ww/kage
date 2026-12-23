package textarea

import (
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/graphemes"

	"github.com/jim-ww/kage/ui/draw"
)

// wrapKey is a line and the width it's wrapped to.
type wrapKey struct {
	line  string
	width int
}

// wrapCache keeps lines' wraps: every cursor move and frame wraps every
// line again.
type wrapCache map[wrapKey][][]rune

// wrapCacheSize bounds the cache; it's emptied when full.
const wrapCacheSize = 4096

func (m Model) wrapped(runes []rune) [][]rune {
	k := wrapKey{string(runes), m.width}
	if v, ok := m.cache[k]; ok {
		return v
	}
	v := wrap(runes, m.width)
	if m.cache != nil {
		if len(m.cache) >= wrapCacheSize {
			clear(m.cache)
		}
		m.cache[k] = v
	}
	return v
}

// wrap soft-wraps a line to width columns at spaces, breaking a word
// wider than that. Each row keeps the spaces after its last word, and the
// last row gets one more, for the cursor at the end.
func wrap(runes []rune, width int) [][]rune {
	var (
		lines  = [][]rune{{}}
		word   = []rune{}
		row    int
		spaces int
	)
	g := graphemes.FromString(string(runes))
	for g.Next() {
		cluster := g.Value()
		if r := []rune(cluster); len(r) == 1 && unicode.IsSpace(r[0]) {
			spaces++
		} else {
			word = append(word, r...)
		}
		if spaces > 0 {
			if draw.Width(string(lines[row]))+draw.Width(string(word))+spaces > width {
				row++
				lines = append(lines, []rune{})
			}
			lines[row] = append(lines[row], word...)
			lines[row] = append(lines[row], repeatSpaces(spaces)...)
			spaces = 0
			word = nil
		} else if draw.Width(string(word))+draw.Width(cluster) > width {
			if len(lines[row]) > 0 {
				row++
				lines = append(lines, []rune{})
			}
			lines[row] = append(lines[row], word...)
			word = nil
		}
	}
	lineWidth := draw.Width(string(lines[row])) + draw.Width(string(word)) + spaces
	if lineWidth > width {
		lines = append(lines, []rune{})
		lines[row+1] = append(lines[row+1], word...)
		spaces++
		lines[row+1] = append(lines[row+1], repeatSpaces(spaces)...)
	} else {
		lines[row] = append(lines[row], word...)
		if lineWidth == width {
			row++
			lines = append(lines, []rune{})
		}
		spaces++
		lines[row] = append(lines[row], repeatSpaces(spaces)...)
	}
	return lines
}

func repeatSpaces(n int) []rune {
	out := make([]rune, n)
	for i := range out {
		out[i] = ' '
	}
	return out
}

// graphemeAt is the rune range of the grapheme covering rune col.
func graphemeAt(runes []rune, col int) (int, int) {
	if col < 0 || col >= len(runes) {
		return col, col
	}
	byteCol := 0
	for _, r := range runes[:col] {
		byteCol += utf8.RuneLen(r)
	}
	runeOffset, byteEnd := 0, 0
	g := graphemes.FromString(string(runes))
	for g.Next() {
		cluster := g.Value()
		byteEnd += len(cluster)
		n := utf8.RuneCountInString(cluster)
		if byteCol < byteEnd {
			return runeOffset, runeOffset + n
		}
		runeOffset += n
	}
	return col, col + 1
}

// deletesWhole reports whether backspace takes the whole grapheme
// cluster: an emoji sequence or a flag, not a letter with its marks.
func deletesWhole(cluster []rune) bool {
	for i, r := range cluster {
		switch {
		case r == '‍' && i < len(cluster)-1 && !unicode.IsLetter(cluster[i+1]),
			r >= 0xFE00 && r <= 0xFE0F,
			r >= 0xE0100 && r <= 0xE01EF,
			r >= 0x1F1E6 && r <= 0x1F1FF,
			r >= 0x1F3FB && r <= 0x1F3FF,
			r >= 0xE0020 && r <= 0xE007F:
			return true
		}
	}
	return false
}
