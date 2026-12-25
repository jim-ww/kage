package daemon

import (
	"slices"
	"testing"
)

// TestNotifyArgsEndOptions: a title or body starting with "-" (a message
// "-w" would make notify-send wait for the popup to close) comes after
// "--", never read as an option.
func TestNotifyArgsEndOptions(t *testing.T) {
	got := notifyArgs("-u critical", "-w")
	want := []string{"-a", "kage", "--", "-u critical", "-w"}
	if !slices.Equal(got, want) {
		t.Fatalf("notifyArgs = %q, want %q", got, want)
	}

	// The body's markup is someone else's: shown, not acted on.
	got = notifyArgs("Bob <b>", `<a href="x">hi</a> & <img src="/etc">`)
	want = []string{"-a", "kage", "--", "Bob <b>", `&lt;a href="x"&gt;hi&lt;/a&gt; &amp; &lt;img src="/etc"&gt;`}
	if !slices.Equal(got, want) {
		t.Fatalf("notifyArgs = %q, want %q", got, want)
	}
}
