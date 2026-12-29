package ui

import (
	"strings"
	"testing"
)

// typingToBen is peopleWorld with a message to ben half written, and a file
// attached.
func typingToBen(t *testing.T) *driver {
	t.Helper()
	d := startPeople(t)
	d.key("enter")
	d.typ("for ben")
	d.m.pendingAttachments = []pendingAttachment{{name: "f.png", path: "/tmp/f.png"}}
	return d
}

// TestRemovedAccountLeft: the account in use removed, its chats are gone,
// with what was being written, and the next account's are shown.
func TestRemovedAccountLeft(t *testing.T) {
	d := typingToBen(t)
	d.send(AccountRemovedMsg{Index: 0})
	if d.m.currentAccount != 1 || d.m.selectedView != viewChats {
		t.Errorf("account %d, view %v; want 1 and its chats", d.m.currentAccount, d.m.selectedView)
	}
	wantShown(t, d, "dan")
	if screen := plainText(d.m.View()); strings.Contains(screen, "ben") {
		t.Errorf("ben is still shown:\n%s", screen)
	}
	d.key("enter")
	if d.m.composeValue() != "" || len(d.m.pendingAttachments) > 0 {
		t.Errorf("dan's chat opens with %q and %d files", d.m.composeValue(), len(d.m.pendingAttachments))
	}
	d.do(func(m *Model) Cmd { return m.switchAccount(0) })
	if d.m.currentAccount != 1 {
		t.Error("the removed account is back in use")
	}
}

// TestOtherAccountRemoved: what's written stays with the account in use when
// another is removed.
func TestOtherAccountRemoved(t *testing.T) {
	d := typingToBen(t)
	d.send(AccountRemovedMsg{Index: 1})
	wantShown(t, d, "ben")
	if d.m.selectedView != viewChat || d.m.composeValue() != "for ben" || len(d.m.pendingAttachments) != 1 {
		t.Errorf("view %v, %q and %d files left", d.m.selectedView, d.m.composeValue(), len(d.m.pendingAttachments))
	}
}

// TestLastAccountRemoved: with no account left there's no chat to write to,
// until one is added, the same one included.
func TestLastAccountRemoved(t *testing.T) {
	for name, added := range map[string]func(Account) Msg{
		"added here":      func(a Account) Msg { return AccountAddedMsg{Account: a} },
		"added elsewhere": func(a Account) Msg { return AccountAppearedMsg{Index: 2, Account: a} },
	} {
		t.Run(name, func(t *testing.T) {
			d := typingToBen(t)
			d.send(AccountRemovedMsg{Index: 1})
			d.send(AccountRemovedMsg{Index: 0})
			if _, ok := d.m.currentChat(); ok || len(d.m.chats.Items()) > 0 || d.m.selectedView == viewChat {
				t.Errorf("%d chats listed, %q selected, view %v", len(d.m.chats.Items()), d.m.selectedAddress(), d.m.selectedView)
			}
			d.key("enter")
			d.typ("j")
			if screen := plainText(d.m.View()); strings.Contains(screen, "said by") {
				t.Errorf("a chat is still shown:\n%s", screen)
			}

			d.send(added(peopleWorld().accounts[0]))
			if d.m.currentAccount != 2 {
				t.Errorf("account %d is in use, want the one added", d.m.currentAccount)
			}
			wantShown(t, d, "ann")
		})
	}
}
