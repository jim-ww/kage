package ui

import "testing"

// markStyler shows what styleBody found as tags.
var markStyler = styler{
	text:  func(s string) string { return s },
	span:  func(dir byte, inner string) string { return "<" + string(dir) + ">" + inner + "</" + string(dir) + ">" },
	pre:   func(lang, code string) string { return "<pre " + lang + ">" + code + "</pre>" },
	quote: func(s string) string { return "<q>" + s + "</q>" },
}

// TestStyleSpans checks XEP-0393 §6.2's examples.
func TestStyleSpans(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain span", "plain span"},
		{"*strong span*", "<*>strong span</*>"},
		{"plain _emphasis_ plain", "plain <_>emphasis</_> plain"},
		{"`pre` plain *strong*", "<`>pre</`> plain <*>strong</*>"},
		{"*strong*plain*", "<*>strong</*>plain*"},
		{"* plain *strong*", "* plain <*>strong</*>"},
		{"not strong*", "not strong*"},
		{"*not strong", "*not strong"},
		{"*not \n strong*", "*not \n strong*"},
		{"*not *strong", "*not *strong"},
		{"**", "**"},
		{"***", "***"},
		{"****", "****"},
		{"Everyone ~dis~likes cake.", "Everyone <~>dis</~>likes cake."},
		{"This is `*monospace*`", "This is <`>*monospace*</`>"},
		{"This is *`monospace and bold`*", "This is <*><`>monospace and bold</`></*>"},
		{"*_both_*", "<*><_>both</_></*>"},
		{"5 * 3 = 15, snake_case_name, a~b", "5 * 3 = 15, snake_case_name, a~b"},
	} {
		if got := styleBody(tc.in, markStyler); got != tc.want {
			t.Errorf("styleBody(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestStyleBlocks checks XEP-0393 §6.1's examples.
func TestStyleBlocks(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"there is no *formatting\nas spans* may not escape blocks.", "there is no *formatting\nas spans* may not escape blocks."},
		{"```ignored\n(println \"Hello, world!\")\n```\nThis should show up", "<pre ignored>(println \"Hello, world!\")</pre>\nThis should show up"},
		{"> ```\n> (println \"Hello, world!\")\nThe entire blockquote", "<q><pre >(println \"Hello, world!\")</pre></q>\nThe entire blockquote"},
		{"> That that is, is.\nSaid the old hermit of Prague.", "<q>That that is, is.</q>\nSaid the old hermit of Prague."},
		{">> That that is, is.\n> Said the old hermit of Prague.\nWho?", "<q><q>That that is, is.</q>\nSaid the old hermit of Prague.</q>\nWho?"},
		{"> *quoted*", "<q><*>quoted</*></q>"},
		{"```go x := 1\n```", "<pre go>x := 1</pre>"},
	} {
		if got := styleBody(tc.in, markStyler); got != tc.want {
			t.Errorf("styleBody(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestFormatMessageBodyQuote checks a block quote's every line is set
// apart (XEP-0393 §6.1.3), the text after it not.
func TestFormatMessageBodyQuote(t *testing.T) {
	bar := quoteStyle.Render("│") + " "
	got := FormatMessageBody(">> That that is, is.\n> Said the old hermit of Prague.\nWho?")
	want := bar + bar + "That that is, is.\n" + bar + "Said the old hermit of Prague.\nWho?"
	if got != want {
		t.Errorf("FormatMessageBody = %q, want %q", got, want)
	}
}

// TestFormatContentUnstyled checks a message whose sender asked for it not
// to be styled isn't (XEP-0393 §7).
func TestFormatContentUnstyled(t *testing.T) {
	const text = "> _ <\n*not bold*"
	if got := formatContent(Message{Unstyled: true}, text); got != text {
		t.Errorf("formatContent = %q, want %q", got, text)
	}
	if got := stripContent(Message{Unstyled: true}, text); got != text {
		t.Errorf("stripContent = %q, want %q", got, text)
	}
	if got := formatContent(Message{}, text); got == text {
		t.Errorf("formatContent of a styled message = %q, unstyled", got)
	}
}
