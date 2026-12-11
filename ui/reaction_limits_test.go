package ui

import (
	"slices"
	"testing"

	"github.com/jim-ww/kage/ui/emojipicker"
)

// TestFitReactions checks our reactions are sent as a room takes them:
// only allowed emoji, at most as many as allowed, the newest kept
// (XEP-0444 §2.2). A chat that's no room takes any.
func TestFitReactions(t *testing.T) {
	room := Chat{Room: true, MaxReactions: 1, AllowedReactions: []string{"❤️", "💜"}}
	for _, tc := range []struct {
		name          string
		chat          Chat
		oldMine, mine []string
		want          []string
	}{
		{"allowed", room, nil, []string{"❤️"}, []string{"❤️"}},
		{"not allowed", room, nil, []string{"👍"}, nil},
		{"over the limit", room, []string{"❤️"}, []string{"❤️", "💜"}, []string{"💜"}},
		{"no room", Chat{MaxReactions: 1, AllowedReactions: []string{"❤️"}}, nil, []string{"👍", "🎉"}, []string{"👍", "🎉"}},
		{"unrestricted room", Chat{Room: true}, nil, []string{"👍", "🎉"}, []string{"👍", "🎉"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.chat.fitReactions(tc.oldMine, tc.mine); !slices.Equal(got, tc.want) {
				t.Errorf("fitReactions = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestPickerRestrictions checks the picker offers only a room's allowed
// emoji, and a pick past its limit replaces the earliest.
func TestPickerRestrictions(t *testing.T) {
	p := emojipicker.New([]string{"👍"})
	p.SetPicked([]string{"❤️"})
	p.SetRestrictions(1, []string{"❤️", "💜"})
	cells := p.VisibleCells()
	if len(cells) != 2 {
		t.Fatalf("%d cells offered, want the 2 allowed", len(cells))
	}
	if got := p.ClickConfirm(1); !slices.Equal(got, []string{"💜"}) {
		t.Errorf("picking 💜 confirms %q, want it alone", got)
	}
}
