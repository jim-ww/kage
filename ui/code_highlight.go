package ui

import (
	"bytes"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/formatters"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
)

// highlightCode renders code as ANSI-colored text using chroma, guessing the
// language from lang (a fenced-block tag) or, failing that, from the code
// content itself.
func highlightCode(lang, code string) (string, error) {
	var lexer chroma.Lexer
	if lang != "" {
		// Get("") glob-matches every lexer's filename patterns.
		lexer = lexers.Get(lang)
	}
	if lexer == nil {
		lexer = lexers.Analyse(code)
	}
	if lexer == nil {
		lexer = lexers.Fallback
	}
	lexer = chroma.Coalesce(lexer)

	style := styles.Get("monokai")
	if style == nil {
		style = styles.Fallback
	}

	iterator, err := lexer.Tokenise(nil, code)
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	// Truecolor, which the renderer brings down to what the terminal
	// shows: TTY256 matches every style entry to the palette again on each
	// call, 17x the time for a one-word span.
	if err := formatters.TTY16m.Format(&buf, style, iterator); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}
