package draw

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/graphemes"
)

const nbsp = ' '

// Wrap word-wraps plain text s to limit columns, breaking a word longer
// than that, and keeping s's newlines: lines as lipgloss's Width lays them
// out (x/ansi's Wrap with no extra breakpoints, whose rules this follows
// to the letter, hyphens and odd whitespace included).
func Wrap(s string, limit int) string {
	if limit < 1 {
		return s
	}
	var (
		buf        strings.Builder
		word       strings.Builder
		space      strings.Builder
		spaceWidth int
		curWidth   int
		wordLen    int
	)
	addSpace := func() {
		if spaceWidth == 0 && space.Len() == 0 {
			return
		}
		curWidth += spaceWidth
		buf.WriteString(space.String())
		space.Reset()
		spaceWidth = 0
	}
	addWord := func() {
		if word.Len() == 0 {
			return
		}
		addSpace()
		curWidth += wordLen
		buf.WriteString(word.String())
		word.Reset()
		wordLen = 0
	}
	addNewline := func() {
		buf.WriteByte('\n')
		curWidth = 0
		space.Reset()
		spaceWidth = 0
	}

	i := 0
	for i < len(s) {
		if s[i] >= utf8.RuneSelf {
			// A grapheme cluster, measured as a whole.
			cluster := firstGrapheme(s[i:])
			width := Width(cluster)
			i += len(cluster)
			r, _ := utf8.DecodeRuneInString(cluster)
			switch {
			case r != utf8.RuneError && unicode.IsSpace(r) && r != nbsp:
				addWord()
				space.WriteString(cluster)
				spaceWidth += width
			default:
				if wordLen+width > limit {
					addWord()
				}
				word.WriteString(cluster)
				wordLen += width
				if curWidth+wordLen+spaceWidth > limit {
					addNewline()
				}
				if wordLen == limit {
					addWord()
				}
			}
			continue
		}
		r := rune(s[i])
		switch {
		case r == '\n':
			if wordLen == 0 {
				if curWidth+spaceWidth > limit {
					curWidth = 0
				} else {
					buf.WriteString(space.String())
				}
				space.Reset()
				spaceWidth = 0
			}
			addWord()
			addNewline()
		case unicode.IsSpace(r):
			addWord()
			space.WriteRune(r)
			spaceWidth++
		case r == '-':
			addSpace()
			if curWidth+wordLen >= limit {
				word.WriteRune(r)
				wordLen++
			} else {
				addWord()
				buf.WriteRune(r)
				curWidth++
			}
		case r == 0x7f:
			// DEL takes no column.
			word.WriteByte(s[i])
		default: // other controls count a column, as in x/ansi
			if curWidth == limit {
				addNewline()
			}
			word.WriteRune(r)
			wordLen++
			if wordLen == limit {
				addWord()
			}
			if curWidth+wordLen+spaceWidth > limit {
				addNewline()
			}
		}
		i++
	}
	if wordLen == 0 {
		if curWidth+spaceWidth > limit {
			curWidth = 0
		} else {
			buf.WriteString(space.String())
		}
		space.Reset()
		spaceWidth = 0
	}
	addWord()
	return buf.String()
}

func firstGrapheme(s string) string {
	g := graphemes.FromString(s)
	g.Next()
	return g.Value()
}

// Truncate cuts plain text s to at most width columns, ending it with tail
// when anything was cut (tail counted in width), as x/ansi's Truncate.
func Truncate(s string, width int, tail string) string {
	if Width(s) <= width {
		return s
	}
	tailWidth := Width(tail)
	limit := width - tailWidth
	if limit < 0 {
		return ""
	}
	var sb strings.Builder
	cur := 0
	g := graphemes.FromString(s)
	for g.Next() {
		cluster := g.Value()
		w := Width(cluster)
		if cur+w > limit {
			break
		}
		sb.WriteString(cluster)
		cur += w
	}
	sb.WriteString(tail)
	return sb.String()
}
