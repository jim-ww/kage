package ui

import (
		"strings"
	"testing"
)

// openAccountMenu opens the current account's row menu, as right-clicking
// its row in the switcher does.
func (m *Model) openAccountMenu() {
	m.openContextMenu(m.accounts[m.currentAccount].NameWithJID(), m.accountRowContextMenuItems(m.currentAccount))
}

func accountMenuModel(t *testing.T) Model {
	t.Helper()
	m := newTestModelWithSender(&fakeAvatarPublisher{}, nil)
	m.accounts = []Account{{Name: "me"}}
	m.currentAccount = 0
	return m
}

// The menu used to be mouse-only, which is fine for actions that all have
// their own keybinding and useless for a menu that is itself the binding.
func TestContextMenuKeyboardNavigation(t *testing.T) {
	m := accountMenuModel(t)
	m.openAccountMenu()
	n := len(menuOf(m).items)
	if n < 3 {
		t.Fatalf("menu has %d items, too few to test navigation", n)
	}

	next := updated(t, m, evKey("down"))
	if menuOf(next).Cursor() != 1 {
		t.Errorf("cursor = %d after one down, want 1", menuOf(next).Cursor())
	}
	next = updated(t, next, evKey("up"))
	if menuOf(next).Cursor() != 0 {
		t.Errorf("cursor = %d after down then up, want 0", menuOf(next).Cursor())
	}
	// Wraps rather than sticking at the ends.
	next = updated(t, next, evKey("up"))
	if menuOf(next).Cursor() != n-1 {
		t.Errorf("cursor = %d after up from the top, want %d", menuOf(next).Cursor(), n-1)
	}
	next = updated(t, next, evKey("down"))
	if menuOf(next).Cursor() != 0 {
		t.Errorf("cursor = %d after down from the bottom, want 0", menuOf(next).Cursor())
	}

	if closed := updated(t, next, evKey("esc")); menuOf(closed) != nil {
		t.Error("esc did not close the menu")
	}
}

// Enter on "Status" must land in the status menu — and the context menu
// must not close that popup back down on its way out.
func TestContextMenuEnterRunsTheItem(t *testing.T) {
	m := accountMenuModel(t)
	m.openAccountMenu()
	idx := -1
	for i, item := range menuOf(m).items {
		if item.label == "Status" {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("no Status item")
	}
	menuOf(m).SetCursor(idx)

	next := updated(t, m, evKey("enter"))
	if menuOf(next) == nil {
		t.Fatal("enter on Status closed the menus instead of opening the status one")
	}
	if menuTitle(next) != "Status" {
		t.Errorf("menu title = %q, want the status menu to have replaced the account one", menuTitle(next))
	}
}

// The keyboard cursor row renders highlighted, or the keybinding gives you
// a menu with no visible selection.
func TestContextMenuRendersCursor(t *testing.T) {
	m := accountMenuModel(t)
	m.width, m.height, m.termHeight = 120, 40, 40
	m.updateSizes()
	m.openAccountMenu()
	menuOf(m).SetCursor(1)

	first := m.modals.View()
	menuOf(m).SetCursor(2)
	second := m.modals.View()
	if plainText(first) != plainText(second) {
		t.Fatalf("stripped rendering changed with the cursor; highlight must be color only")
	}
	if first == second {
		t.Error("moving the cursor did not change the rendering at all")
	}
}

// menuOf is the open menu, or nil.
func menuOf(m Model) *contextMenuBody {
	if md := m.modals.Find(menuModalID); md != nil {
		return md.Body.(*contextMenuBody)
	}
	return nil
}

// menuTitle is the open menu's title, or "" if none is open.
func menuTitle(m Model) string {
	if md := m.modals.Find(menuModalID); md != nil {
		return md.Title
	}
	return ""
}

func menuLabels(menu *contextMenuBody) string {
	labels := make([]string, 0, len(menu.items))
	for _, item := range menu.items {
		labels = append(labels, item.label)
	}
	return strings.Join(labels, ", ")
}

// A menu opened from a keybinding or a toolbar button — rather than by
// right-clicking the thing itself — has to say what it is about to act on.
func TestAccountMenuIsTitledWithTheAccount(t *testing.T) {
	m := accountMenuModel(t)
	m.accounts = []Account{{Name: "me@movim.eu"}}
	m.width, m.height, m.termHeight = 120, 40, 40
	m.updateSizes()
	m.openAccountMenu()

	want := m.accounts[0].DisplayName()
	if menuTitle(m) != want {
		t.Errorf("menu title = %q, want %q", menuTitle(m), want)
	}
	rendered := plainText(m.modals.View())
	if !strings.Contains(rendered, want) {
		t.Errorf("rendered menu does not show %q:\n%s", want, rendered)
	}
	if strings.Contains(rendered, contextMenuDefaultTitle) {
		t.Errorf("rendered menu still shows the generic title %q", contextMenuDefaultTitle)
	}
}

// A menu with nothing specific to name still gets a heading rather than a
// blank line where one used to be.
func TestContextMenuFallsBackToGenericTitle(t *testing.T) {
	m := accountMenuModel(t)
	m.width, m.height, m.termHeight = 120, 40, 40
	m.updateSizes()
	m.openContextMenu("", []contextMenuItem{{label: "Something"}})

	if !strings.Contains(plainText(m.modals.View()), contextMenuDefaultTitle) {
		t.Errorf("untitled menu lost its heading")
	}
}

// TestAliasedAccountShowsJID checks an alias doesn't hide which account it
// is everywhere: the account menu's title and the accounts list carry the
// JID too.
func TestAliasedAccountShowsJID(t *testing.T) {
	m := newTestModel(nil)
	m.accounts = []Account{{Name: "me@example.org", Alias: "Work"}}
	m.currentAccount = 0
	m.openAccountMenu()
	if menuOf(m) == nil || menuTitle(m) != "Work · me@example.org" {
		t.Fatalf("account menu title: %+v", menuOf(m))
	}
	if list := m.renderAccountsList(80); !strings.Contains(list, "Work · me@example.org") {
		t.Fatalf("accounts list doesn't show the JID: %q", list)
	}
	if got := (Account{Name: "me@example.org"}).NameWithJID(); got != "me@example.org" {
		t.Fatalf("unaliased: %q", got)
	}
}
