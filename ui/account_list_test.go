package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// manyAccounts adds accounts to a world, 14 in all, and a removed one among
// them.
func manyAccounts(w *goldenWorld) {
	for i := range 13 {
		w.accounts = append(w.accounts, Account{Name: fmt.Sprintf("a%02d@x.test", i+2), Removed: i == 6, Status: PresenceOnline})
	}
}

// accountsOnScreen is the accounts the switcher shows, checking its Add
// account row and the settings' are shown too.
func accountsOnScreen(t *testing.T, d *driver) []int {
	t.Helper()
	screen := plainText(d.m.View())
	for _, row := range []string{"+ Add account", "Settings"} {
		if !strings.Contains(screen, row) {
			t.Fatalf("%q isn't shown:\n%s", row, screen)
		}
	}
	add := d.m.zone.Get(zoneAddAccountRow)
	if settings := d.m.zone.Get(zoneSettingsButton); add.EndY >= settings.StartY {
		t.Fatalf("Add account is on row %d, under Settings' %d", add.EndY, settings.StartY)
	}
	var shown []int
	for i := range d.m.accounts {
		if z := d.m.zone.Get(zoneAccountRow(i)); !z.IsZero() && z.EndY < add.StartY {
			shown = append(shown, i)
		}
	}
	return shown
}

// TestWheelOverAccounts: over the account list the wheel moves its
// highlight, down to Add account and back, with the row it's on always
// shown, and switches neither the account nor the chat.
func TestWheelOverAccounts(t *testing.T) {
	for _, size := range goldenSizes {
		t.Run(goldenSizeName(size), func(t *testing.T) {
			d := with(defaultWorld, manyAccounts)().start(t, size[0], size[1])
			chat := d.m.selectedAddress()
			d.do(func(m *Model) Cmd { m.setSelectedView(viewAccounts); return nil })
			rows := append(d.m.activeAccounts(), len(d.m.accounts))
			x, y := d.zoneAt(zonePaneSidebar)

			step := func(down bool, want int) {
				t.Helper()
				d.wheel(down, x+2, y+4)
				shown := accountsOnScreen(t, d)
				if d.m.accountCursor != want {
					t.Fatalf("row %d is highlighted, want %d", d.m.accountCursor, want)
				}
				if on := min(want, len(d.m.accounts)-1); !slices.Contains(shown, on) {
					t.Fatalf("with row %d highlighted, accounts %v are shown", want, shown)
				}
			}
			for _, want := range append(rows[1:], len(d.m.accounts)) {
				step(true, want)
			}
			up := slices.Clone(rows[:len(rows)-1])
			slices.Reverse(up)
			for _, want := range append(up, 0) {
				step(false, want)
			}
			if d.m.currentAccount != 0 || d.m.selectedAddress() != chat {
				t.Errorf("switched to account %d, chat %q; want 0 and %q", d.m.currentAccount, d.m.selectedAddress(), chat)
			}
		})
	}
}

// TestAccountPagePicked: an account past the first page is picked by a click
// on its row, and by enter, and the switcher opens on its page.
func TestAccountPagePicked(t *testing.T) {
	for how, pick := range map[string]func(d *driver){
		"click": func(d *driver) { d.clickZone(zoneAccountRow(13)) },
		"enter": func(d *driver) { d.key("enter") },
	} {
		t.Run(how, func(t *testing.T) {
			d := with(defaultWorld, manyAccounts)().start(t, 80, 24)
			d.key("tab")
			if shown := accountsOnScreen(t, d); slices.Contains(shown, 13) {
				t.Fatalf("test setup: all accounts fit: %v", shown)
			}
			for d.m.accountCursor < 13 {
				before := d.m.accountCursor
				d.key("down")
				if d.m.accountCursor == before {
					t.Fatalf("the highlight stays on %d", before)
				}
			}
			pick(d)
			if d.m.currentAccount != 13 || d.m.selectedView != viewChats {
				t.Fatalf("account %d, view %v; want 13 and its chats", d.m.currentAccount, d.m.selectedView)
			}
			d.key("tab")
			if shown := accountsOnScreen(t, d); !slices.Contains(shown, 13) {
				t.Errorf("the switcher opened on accounts %v, without 13", shown)
			}
		})
	}
}

// TestAccountPageAvatars: the avatars drawn are the shown page's.
func TestAccountPageAvatars(t *testing.T) {
	t.Cleanup(func() { setSixelPreviews(false, 0, 0) })
	d := with(defaultWorld, manyAccounts, func(w *goldenWorld) {
		w.before = func(t testing.TB) {
			avatarFile(t, "alice@example.test", goldenImage(64, 64))
			avatarFile(t, "a14@x.test", goldenImage(64, 64))
		}
		w.display.SixelPreviews = true
		w.display.SixelCellWidth, w.display.SixelCellHeight = 10, 20
	})().start(t, 80, 24)
	d.key("tab")
	wantDrawn := func(who string, want bool) {
		t.Helper()
		if _, ok := imageKeyed(frameImagesOf(d), "avatar-row:"+who); ok != want {
			t.Errorf("%s's avatar is drawn: %v, want %v", who, ok, want)
		}
	}
	wantDrawn("alice@example.test", true)
	wantDrawn("a14@x.test", false)
	x, y := d.zoneAt(zonePaneSidebar)
	for range len(d.m.accounts) {
		d.wheel(true, x+2, y+4)
	}
	wantDrawn("alice@example.test", false)
	wantDrawn("a14@x.test", true)
}
