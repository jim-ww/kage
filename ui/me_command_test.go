package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// TestMeCommand checks a body starting with exactly "/me " is shown as
// "* sender action" in italics, and anything else as it is (XEP-0245).
func TestMeCommand(t *testing.T) {
	m := Model{styles: newUIStyles(TokyoNightTheme()), flashMsgIdx: -1, selectedMsg: -1}
	render := func(body string) string {
		msg := Message{Author: "bob@example.org", Content: body, SentAt: time.Now()}
		return m.renderMessage(msg, 0, 60, []Message{msg}, maxSenderNameWidth([]Message{msg}))
	}

	out := render("/me shrugs *a lot*")
	if !strings.Contains(ansi.Strip(out), "* bob shrugs *a lot*") {
		t.Errorf("/me message = %q, want \"* bob shrugs *a lot*\"", ansi.Strip(out))
	}
	if !strings.Contains(out, "\x1b[3m") {
		t.Errorf("/me message not in italics: %q", out)
	}
	if got := MessagePreviewContent(Message{Author: "bob@example.org", Content: "/me shrugs"}); got != "* bob shrugs" {
		t.Errorf("preview = %q, want \"* bob shrugs\"", got)
	}

	for _, body := range []string{"/me", "/meh, whatever", " /me shrugs", "/ME shrugs"} {
		if strings.Contains(ansi.Strip(render(body)), "* bob") {
			t.Errorf("%q shown as a /me message", body)
		}
	}
}
