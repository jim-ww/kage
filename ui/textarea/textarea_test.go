package textarea

import (
	"testing"

	"github.com/jim-ww/kage/ui/keyname"
)

// TestWordLeftOverLeadingSpace: word-left with only spaces before the
// cursor on the first line stops at its start.
func TestWordLeftOverLeadingSpace(t *testing.T) {
	for _, v := range []string{" ", "   ", " \t"} {
		m := New()
		m.Focus()
		m.SetValue(v)
		k, _ := keyname.Parse("alt+left")
		m, _ = m.Update(k)
		if m.Line() != 0 || m.Column() != 0 {
			t.Errorf("%q: cursor at %d:%d, want 0:0", v, m.Line(), m.Column())
		}
	}
}
