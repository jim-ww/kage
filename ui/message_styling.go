package ui

import (
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
)

var (
	// Bold(true) alone renders inconsistently across terminals - some just
	// tint the existing color instead of using a heavier glyph - so bold
	// text also gets a color to stay visually distinct everywhere. Matches
	// the terminal palette's red, which the default theme's PopupDanger is
	// too (theme.go), rather than a one-off.
	boldStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("1"))
	italicStyle = lipgloss.NewStyle().Italic(true)
	strikeStyle = lipgloss.NewStyle().Strikethrough(true)
	// urlStyle is a fixed ANSI blue rather than a theme color - links should
	// read the same regardless of which theme is active, the way a browser's
	// link color doesn't follow the page's palette.
	urlStyle = lipgloss.NewStyle().Underline(true).Foreground(lipgloss.Color("12"))
	// quoteStyle is the bar setting a block quote's lines apart.
	quoteStyle = lipgloss.NewStyle().Faint(true)
)

// FormatMessageBody renders XEP-0393 message styling markup (fenced code
// blocks, inline code, bold, emphasis, strikethrough) as ANSI-styled text for
// display in the chat view. Used only where the terminal renders styled
// content directly - never for previews (see StripMessageStyling).
func FormatMessageBody(content string) string {
	formatted.mu.Lock()
	out, ok := formatted.m[content]
	formatted.mu.Unlock()
	if ok {
		return out
	}
	out = formatMessageBody(content)
	formatted.mu.Lock()
	if len(formatted.m) >= formattedMax {
		clear(formatted.m)
	}
	formatted.m[content] = out
	formatted.mu.Unlock()
	return out
}

// formatted memoizes FormatMessageBody: a full chat refresh formats every
// loaded message again, and highlighting code costs milliseconds.
var formatted = struct {
	mu sync.Mutex
	m  map[string]string
}{m: map[string]string{}}

// formattedMax bounds formatted, a few history windows' worth.
const formattedMax = 2048

func formatMessageBody(content string) string {
	content = termText(content)
	return styleBody(content, styler{
		text: styleText,
		// A span's directives are shown, styled as its text (§8).
		span: func(dir byte, inner string) string {
			d := string(dir)
			switch dir {
			case '*':
				return boldStyle.Render(d + inner + d)
			case '_':
				return italicStyle.Render(d + inner + d)
			case '~':
				return strikeStyle.Render(d + inner + d)
			}
			// No language tag on an inline span (unlike a block): let
			// highlightCode guess from content.
			if h, err := highlightCode("", inner); err == nil {
				return d + h + d
			}
			return d + inner + d
		},
		pre: func(lang, code string) string {
			if h, err := highlightCode(lang, code); err == nil {
				return h
			}
			return code
		},
		quote: func(s string) string {
			bar := quoteStyle.Render("│") + " "
			return bar + strings.ReplaceAll(s, "\n", "\n"+bar)
		},
	})
}

// formatContent is FormatMessageBody for text of msg, unless its sender
// asked for it not to be styled (XEP-0393 §7).
func formatContent(msg Message, text string) string {
	if msg.Unstyled {
		return styleText(termText(text))
	}
	return FormatMessageBody(text)
}

// stripContent is StripMessageStyling for text of msg, unless it isn't
// styled.
func stripContent(msg Message, text string) string {
	if msg.Unstyled {
		return text
	}
	return StripMessageStyling(text)
}

// styleText marks the links in plain text s.
func styleText(s string) string {
	return urlPattern.ReplaceAllStringFunc(s, func(url string) string { return urlStyle.Render(url) })
}

// StripMessageStyling removes XEP-0393 markup, leaving plain text - for
// anywhere a message is shown as an unstyled single line: the chat list's
// last-message preview, reply/delete-confirmation hints (both via
// MessagePreviewContent), and desktop notifications (notifyPreview).
func StripMessageStyling(content string) string {
	return styleBody(content, styler{
		text:  func(s string) string { return s },
		span:  func(_ byte, inner string) string { return inner },
		pre:   func(_, code string) string { return code },
		quote: quotePrefix,
	})
}

// quotePrefix marks every line of a rendered block quote with "> ".
func quotePrefix(s string) string {
	return "> " + strings.ReplaceAll(s, "\n", "\n> ")
}

// styler renders what styleBody finds in a message: plain text, a span's
// already rendered inside (a preformatted span's literal text), a
// preformatted block's code with the language its opening line names, and
// a block quote's rendered child blocks.
type styler struct {
	text  func(string) string
	span  func(dir byte, inner string) string
	pre   func(lang, code string) string
	quote func(string) string
}

// styleBody renders body's XEP-0393 (Message Styling) blocks and spans
// with st.
func styleBody(body string, st styler) string {
	if !strings.ContainsAny(body, styleDirectives+">") {
		return st.text(body)
	}
	return styleBlocks(strings.Split(body, "\n"), st)
}

// styleBlocks renders lines as blocks (§6.1): a quotation is the lines
// starting with '>', its child blocks parsed from them with the '>' and
// one whitespace character after it trimmed; a preformatted block runs
// from a line starting with "```" to a line of only "```" or the end of
// the parent block; every other line is a plain block of spans.
func styleBlocks(lines []string, st styler) string {
	var out []string
	for i := 0; i < len(lines); {
		switch line := lines[i]; {
		case strings.HasPrefix(line, ">"):
			var child []string
			for ; i < len(lines) && strings.HasPrefix(lines[i], ">"); i++ {
				l := lines[i][1:]
				if r, size := utf8.DecodeRuneInString(l); unicode.IsSpace(r) {
					l = l[size:]
				}
				child = append(child, l)
			}
			out = append(out, st.quote(styleBlocks(child, st)))
		case strings.HasPrefix(line, "```"):
			// The opening line names the language; text after that is
			// the first line of code, as chat input is often typed
			// without a newline after "```lang".
			info := line[3:]
			lang := fenceLang.FindString(info)
			var code []string
			if first := strings.TrimSpace(info[len(lang):]); first != "" {
				code = append(code, first)
			}
			for i++; i < len(lines) && strings.TrimRight(lines[i], " \t\r") != "```"; i++ {
				code = append(code, lines[i])
			}
			i++
			out = append(out, st.pre(lang, strings.Join(code, "\n")))
		default:
			out = append(out, styleSpans(line, 0, st))
			i++
		}
	}
	return strings.Join(out, "\n")
}

// fenceLang is the language a preformatted block's opening line starts
// with.
var fenceLang = regexp.MustCompile(`^[a-zA-Z0-9_+-]*`)

// styleDirectives open and close spans (§6.2): strong, emphasis, strike
// through and preformatted.
const styleDirectives = "*_~`"

// styleSpans renders the spans in s, a plain block or the inside of a span
// opened by parent (0 for a block), as st does (§6.2). Spans match lazily
// and can't cross lines; a preformatted span's inside is left as it is.
func styleSpans(s string, parent byte, st styler) string {
	var b strings.Builder
	plain := 0
	for i := 0; i < len(s); i++ {
		dir := s[i]
		if strings.IndexByte(styleDirectives, dir) < 0 || !spanOpens(s, i, parent) {
			continue
		}
		j := spanClose(s, i)
		if j < 0 {
			continue
		}
		b.WriteString(st.text(s[plain:i]))
		inner := s[i+1 : j]
		if dir != '`' {
			inner = styleSpans(inner, dir, st)
		}
		b.WriteString(st.span(dir, inner))
		i, plain = j, j+1
	}
	b.WriteString(st.text(s[plain:]))
	return b.String()
}

// spanOpens reports whether the directive at s[i] can open a span: at the
// start of its parent block, after whitespace or after a different opening
// directive, and not followed by whitespace.
func spanOpens(s string, i int, parent byte) bool {
	if i+1 >= len(s) {
		return false
	}
	if next, _ := utf8.DecodeRuneInString(s[i+1:]); unicode.IsSpace(next) {
		return false
	}
	if i == 0 {
		return parent != s[i]
	}
	prev, _ := utf8.DecodeLastRuneInString(s[:i])
	return unicode.IsSpace(prev)
}

// spanClose is where the span opened at s[i] closes: the first same
// directive not after whitespace with text other than it between, or -1.
func spanClose(s string, i int) int {
	dir := s[i]
	for j := i + 2; j < len(s); j++ {
		if s[j] != dir {
			continue
		}
		if prev, _ := utf8.DecodeLastRuneInString(s[:j]); unicode.IsSpace(prev) {
			continue
		}
		if strings.Trim(s[i+1:j], string(dir)) != "" {
			return j
		}
	}
	return -1
}
