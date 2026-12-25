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
}
