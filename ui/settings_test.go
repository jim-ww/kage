package ui

import (
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/draw"
)

// settingsRowIndex is label's index among the rows tab's page can pick,
// or -1.
func settingsRowIndex(m *Model, tab int, label string) int {
	var sections []settingsSection
	switch tab {
	case settingsTabAccount:
		sections = m.accountSettings(m.currentAccount)
	case settingsTabApp:
		sections = m.appSettings()
	}
	i := 0
	for _, s := range sections {
		for _, r := range s.rows {
			if r.run == nil {
				continue
			}
			if r.label == label {
				return i
			}
			i++
		}
	}
	return -1
}

// settingsOf is the open settings screen, or nil.
func settingsOf(m Model) *settingsBody {
	if md := m.modals.Find(settingsModalID); md != nil {
		return md.Body.(*settingsBody)
	}
	return nil
}

// pickSetting opens the settings screen, goes to tab and picks label, all
// by keyboard.
func pickSetting(t *testing.T, m Model, tab int, label string) Model {
	t.Helper()
	m = press(t, m, evKey("ctrl+a"))
	for range tab {
		m = press(t, m, evKey("tab"))
	}
	i := settingsRowIndex(&m, tab, label)
	if i < 0 {
		t.Fatalf("no %q on settings tab %d", label, tab)
	}
	for range i {
		m = press(t, m, evKey("down"))
	}
	return press(t, m, evKey("enter"))
}

func settingsModel(t *testing.T) Model {
	t.Helper()
	m := newTestModelWithSender(&fakeAvatarPublisher{}, nil)
	m.accounts = []Account{{Name: "me@example.org", Status: PresenceOnline}, {Name: "work@corp.example", Alias: "Work"}}
	m.currentAccount = 0
	m.width, m.height, m.termHeight = 120, 40, 40
	m.updateSizes()
	return m
}

// The settings are reachable from anywhere, by key and by the account
// bar's gear.
func TestSettingsOpenFromAnyViewAndTheGear(t *testing.T) {
	for _, view := range []selectedView{viewChat, viewChats, viewAccounts} {
		m := settingsModel(t)
		m.selectedView = view
		if next := press(t, m, evKey("ctrl+a")); settingsOf(next) == nil {
			t.Errorf("view %v: ctrl+a didn't open the settings", view)
		}
	}
	m := settingsModel(t)
	m.icons = true
	next, _ := clickZone(t, m, zoneSettingsButton)
	if settingsOf(next) == nil {
		t.Fatal("the gear didn't open the settings")
	}
	if !strings.Contains(plainText(next.View()), "⚙") {
		t.Error("no gear on the account bar")
	}
}

// Every account action the old account menu had is on the screen, in its
// tab.
func TestSettingsListEveryAccountAction(t *testing.T) {
	m := settingsModel(t)
	want := map[int][]string{
		settingsTabAccount: {"Status", "Avatar", "Profile", "Contacts", "Open first at start", "This account's devices", "Verify your other devices", "Copy your address with your keys", "Change password", "Remove from kage, keeping history", "Delete account from server"},
		settingsTabApp:     {"Add an account", "Storage password", "Lock kage", "Wipe password", "Rotate storage key", "Microphone and speaker", "Key bindings"},
	}
	for tab, labels := range want {
		for _, label := range labels {
			if settingsRowIndex(&m, tab, label) < 0 {
				t.Errorf("tab %d has no %q", tab, label)
			}
		}
	}
}

// What a row opens goes on top of the screen, which is back, up to date,
// once that closes.
func TestSettingsStayUnderWhatTheyOpen(t *testing.T) {
	m := pickSetting(t, settingsModel(t), settingsTabAccount, "Status")
	if menuTitle(m) != "Status" {
		t.Fatalf("top modal %q, want the status menu", modalTitle(m))
	}
	m = press(t, m, evKey("esc"))
	if settingsOf(m) == nil || m.modals.Top().ID != settingsModalID {
		t.Fatalf("esc from the status menu left %q, want the settings", modalTitle(m))
	}

	m.accounts[0].Status = PresenceAway
	m = updated(t, m, noticeClearMsg{})
	if !strings.Contains(plainText(m.modals.View()), "away") {
		t.Errorf("the screen doesn't show the new status:\n%s", plainText(m.modals.View()))
	}
}

// The Account tab opens on the account in use and picks another itself,
// leaving the chats on the one in use; each setting then acts on it.
func TestSettingsPickTheirAccount(t *testing.T) {
	m := settingsModel(t)
	m = pickSetting(t, m, settingsTabAccount, "Account")
	if menuTitle(m) != "Account" {
		t.Fatalf("the Account row opened %q, want the account picker", modalTitle(m))
	}
	if labels := menuLabels(menuOf(m)); !strings.Contains(labels, "✓ me@example.org") || !strings.Contains(labels, "Work · work@corp.example") || !strings.Contains(labels, "+ Add account") {
		t.Errorf("picker %q", labels)
	}
	m = press(t, m, evKey("down"))
	m = press(t, m, evKey("enter"))
	if m.currentAccount != 0 {
		t.Errorf("picking in the settings switched the chats to account %d", m.currentAccount)
	}
	if got := settingsOf(m).accountIdx; got != 1 {
		t.Fatalf("settings about account %d, want 1", got)
	}
	if view := plainText(m.modals.View()); !strings.Contains(view, "Work · work@corp.example ▾") {
		t.Errorf("the tab doesn't show the picked account:\n%s", view)
	}
	run := func(label string) func(*Model) Cmd {
		for _, sec := range m.accountSettings(1) {
			for _, r := range sec.rows {
				if r.label == label {
					return r.run
				}
			}
		}
		t.Fatalf("no %q", label)
		return nil
	}
	run("Contacts")(&m)
	if body := m.contactsOpen(); body == nil || body.accountIdx != 1 {
		t.Errorf("Contacts opened for %+v, want account 1", body)
	}
}

// With one account there's nothing to pick: it's named as a heading.
func TestSettingsOneAccount(t *testing.T) {
	m := settingsModel(t)
	m.accounts = m.accounts[:1]
	if settingsRowIndex(&m, settingsTabAccount, "Account") >= 0 {
		t.Error("an account picker with one account")
	}
	m = press(t, m, evKey("ctrl+a"))
	if view := plainText(m.modals.View()); !strings.Contains(view, "me@example.org") {
		t.Errorf("the account isn't named:\n%s", view)
	}
}

// "›" ends a row that opens something, and only such a row.
func TestSettingsArrowsMeanOpens(t *testing.T) {
	m := settingsModel(t)
	m = press(t, m, evKey("ctrl+a"))
	for _, line := range strings.Split(plainText(m.modals.View()), "\n") {
		arrow := strings.Contains(line, "›")
		for label, opens := range map[string]bool{"Avatar": true, "Open first at start": false, "Delete account from server": false} {
			if strings.Contains(line, label) && arrow != opens {
				t.Errorf("%q: arrow %v, want %v", line, arrow, opens)
			}
		}
	}
}

// Whether the account opens first at start shows, and setting it says so.
func TestSettingsOpenFirstAtStart(t *testing.T) {
	m := settingsModel(t)
	m.defaultAccount = 1
	m = pickSetting(t, m, settingsTabAccount, "Open first at start")
	if m.defaultAccount != 0 {
		t.Fatalf("default account %d, want 0", m.defaultAccount)
	}
	if view := plainText(m.modals.View()); !strings.Contains(view, "yes") {
		t.Errorf("the row doesn't show it's set:\n%s", view)
	}
	if m = press(t, m, evKey("enter")); m.defaultAccount != -1 {
		t.Fatalf("picked again: default account %d, want none", m.defaultAccount)
	}
	if view := plainText(m.modals.View()); strings.Contains(view, "yes") {
		t.Errorf("the row still shows it's set:\n%s", view)
	}
}

// The account's menu says which way its d goes.
func TestAccountMenuOpenAtStart(t *testing.T) {
	m := accountMenuModel(t)
	for _, step := range []struct {
		label string
		after int
	}{{"Open at start", 0}, {"Don't open at start", -1}} {
		m.openAccountMenu()
		if labels := menuLabels(menuOf(m)); !strings.Contains(labels, ", "+step.label+",") {
			t.Errorf("menu %q, want %q in it", labels, step.label)
		}
		if m = press(t, m, evText("d")); m.defaultAccount != step.after {
			t.Errorf("%s: default account %d, want %d", step.label, m.defaultAccount, step.after)
		}
	}
}

// The chat list ends with how a chat is started; n does the same.
func TestNewChat(t *testing.T) {
	m := settingsModel(t)
	m.selectedView = viewChats
	next, _ := clickZone(t, m, zoneNewChatRow)
	if menuTitle(next) != "New chat" {
		t.Fatalf("the New chat row opened %q", modalTitle(next))
	}
	if labels := menuLabels(menuOf(next)); labels != "Add a contact, Join a group chat, Create a group chat" {
		t.Errorf("menu %q", labels)
	}
	if next = press(t, m, evText("n")); menuTitle(next) != "New chat" {
		t.Errorf("n opened %q", modalTitle(next))
	}
}

// Without an account there's nothing for the account tabs: the screen
// opens on the app's, where one is added.
func TestSettingsWithoutAccount(t *testing.T) {
	m := newTestModelWithSender(&fakeAvatarPublisher{}, nil)
	m.accounts = nil
	m.currentAccount = 0
	m = press(t, m, evKey("ctrl+a"))
	body := settingsOf(m)
	if body == nil {
		t.Fatal("no settings without an account")
	}
	if body.Active() != settingsTabApp {
		t.Errorf("opened on tab %d, want the app's", body.Active())
	}
}

// The account bar counts the unread messages of the other accounts, muted
// chats aside, and the switcher each account's.
func TestOtherAccountsUnread(t *testing.T) {
	m := settingsModel(t)
	m.accounts[0].Chats = []Chat{{Name: "a", Address: "a@x", Unread: 2}}
	m.accounts[1].Chats = []Chat{{Name: "b", Address: "b@x", Unread: 3}, {Name: "c", Address: "c@x", Unread: 5, Muted: true}}
	if got := m.otherAccountsUnread(); got != 3 {
		t.Errorf("otherAccountsUnread = %d, want 3", got)
	}
	first := strings.Split(plainText(m.View()), "\n")[0]
	if !strings.Contains(first, "3▾") {
		t.Errorf("account bar %q doesn't show the other account's 3", first)
	}
	if list := plainText(m.renderAccountsList(40)); !strings.Contains(list, "(2) online") || !strings.Contains(list, "(3) offline") {
		t.Errorf("switcher doesn't count each account's:\n%s", list)
	}
}

// The switcher works as a dropdown: picking an account, by click, shows
// its chats; esc closes it; its last row adds an account.
func TestAccountSwitcher(t *testing.T) {
	m := settingsModel(t)
	m.selectedView = viewAccounts
	next, _ := clickZone(t, m, zoneAccountRow(1))
	if next.currentAccount != 1 || next.selectedView != viewChats {
		t.Errorf("click: account %d, view %v; want 1 and the chats", next.currentAccount, next.selectedView)
	}
	m.selectedView = viewAccounts
	if next := press(t, m, evKey("esc")); next.selectedView != viewChats {
		t.Errorf("esc left view %v, want the chats", next.selectedView)
	}
	next, _ = clickZone(t, m, zoneAddAccountRow)
	if modalTitle(next) == "" {
		t.Error("the add account row opened nothing")
	}
}

// Settings is offered in one place: a row at the foot of the sidebar,
// named, with its key, under New chat's - also in the account switcher.
// The footer names its key only while the sidebar is hidden.
func TestSettingsRowShowsItsKey(t *testing.T) {
	m := settingsModel(t)
	m.icons = true
	m.selectedView = viewChats
	lines := func() []string { return strings.Split(plainText(m.View()), "\n") }
	foot := func(back int) string { l := lines(); return l[len(l)-3-back] } // above the footer and its margin
	if got := foot(1); !strings.Contains(got, "+ New chat") || !strings.HasSuffix(strings.TrimRight(got[:strings.Index(got, "│")], " "), "n") {
		t.Errorf("new chat row %q, want its n at the end", got)
	}
	if got := foot(0); !strings.Contains(got, "⚙ Settings") || !strings.Contains(got, "^A") {
		t.Errorf("settings row %q, want the gear named, with ^A", got)
	}
	if footer := lines()[len(lines())-1]; strings.Contains(footer, "settings") || strings.Contains(footer, "new chat") {
		t.Errorf("footer %q repeats what the sidebar offers", footer)
	}
	m.setSelectedView(viewAccounts)
	if got := foot(0); !strings.Contains(got, "⚙ Settings") {
		t.Errorf("switcher: settings row %q", got)
	}
	m.setSelectedView(viewChat)
	m.sidebarHidden = true
	m.updateSizes()
	if footer := lines()[len(lines())-1]; !strings.Contains(footer, "^A settings") {
		t.Errorf("sidebar hidden: footer %q should name the settings' key", footer)
	}
	m.sidebarHidden = false
	m.setSelectedView(viewChats)
	next, _ := clickZone(t, m, zoneSettingsButton)
	if settingsOf(next) == nil {
		t.Errorf("the settings row opened %q", modalTitle(next))
	}
}

// Moving through the switcher only highlights: the account changes on
// enter, and esc leaves the one in use.
func TestAccountSwitcherIsADropdown(t *testing.T) {
	m := settingsModel(t)
	m = press(t, m, evKey("ctrl+a"))
	m.modals.Close()
	m.setSelectedView(viewAccounts)
	m = press(t, m, evKey("down"))
	if m.currentAccount != 0 || m.accountCursor != 1 {
		t.Fatalf("down: account %d, cursor %d; want 0 and 1", m.currentAccount, m.accountCursor)
	}
	if esc := press(t, m, evKey("esc")); esc.currentAccount != 0 || esc.selectedView != viewChats {
		t.Errorf("esc: account %d, view %v; want 0 and the chats", esc.currentAccount, esc.selectedView)
	}
	m = press(t, m, evKey("enter"))
	if m.currentAccount != 1 || m.selectedView != viewChats {
		t.Errorf("enter: account %d, view %v; want 1 and the chats", m.currentAccount, m.selectedView)
	}
	m.setSelectedView(viewAccounts)
	if m.accountCursor != 1 {
		t.Errorf("the switcher opened on %d, want the account in use", m.accountCursor)
	}
	m = press(t, m, evKey("down"))
	if m.accountCursor != len(m.accounts) {
		t.Errorf("cursor %d past the last account, want the add row", m.accountCursor)
	}
}

// The account bar is one row, and a second says what's wrong while the
// account isn't connected; the chat list makes room for it.
func TestAccountBarTroubleRow(t *testing.T) {
	m := settingsModel(t)
	if m.accountBarHeight() != 1 {
		t.Fatalf("connected: bar height %d, want 1", m.accountBarHeight())
	}
	m.accounts[0].ConnectError = "connection refused"
	m = updated(t, m, noticeClearMsg{})
	if m.accountBarHeight() != 2 || m.chats.Height() != m.height-2-actionRowsHeight {
		t.Fatalf("offline: bar %d, list %d of %d", m.accountBarHeight(), m.chats.Height(), m.height)
	}
	if lines := strings.Split(plainText(m.View()), "\n"); !strings.Contains(lines[1], "offline: connection") {
		t.Errorf("second row %q doesn't say why", lines[1])
	}
}

// The account bar's presence glyph keeps its own colour while the switcher
// is open, when the rest of the bar is reversed.
func TestAccountBarGlyphNotReversedWhenOpen(t *testing.T) {
	m := settingsModel(t)
	m.selectedView = viewChats
	want := m.drawFrame().At(1, 0)
	m.selectedView = viewAccounts
	g := m.drawFrame()
	if got := g.At(1, 0); got != want {
		t.Errorf("glyph %+v with the switcher open, want %+v", got, want)
	}
	if g.At(3, 0).Style.Attrs&draw.Reverse == 0 {
		t.Error("the open switcher's name isn't reversed")
	}
}
