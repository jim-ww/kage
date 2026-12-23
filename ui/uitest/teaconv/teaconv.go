// Package teaconv converts the UI's events to Bubble Tea's, for the tests
// that run the widgets kage replaced side by side with kage's own.
package teaconv

import (
	tea "charm.land/bubbletea/v2"

	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
)

// Key is k as a Bubble Tea key press.
func Key(k keyname.Key) tea.KeyPressMsg {
	return tea.KeyPressMsg{Text: k.Text, Mod: tea.KeyMod(k.Mod), Code: k.Code, ShiftedCode: k.ShiftedCode, BaseCode: k.BaseCode, IsRepeat: k.IsRepeat}
}

// FromKey is a Bubble Tea key press as a keyname.Key.
func FromKey(msg tea.KeyMsg) keyname.Key {
	k := msg.Key()
	return keyname.Key{Text: k.Text, Mod: keyname.Mod(k.Mod), Code: k.Code, ShiftedCode: k.ShiftedCode, BaseCode: k.BaseCode, IsRepeat: k.IsRepeat}
}

// Paste is p as a Bubble Tea paste.
func Paste(p event.Paste) tea.PasteMsg { return tea.PasteMsg{Content: p.Content} }
