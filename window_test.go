package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/ui/ansi"
)

// window is the TUI attached to an account's daemon over its socket.
type window struct {
	m      ui.Model
	events chan any
}

// openWindow attaches a window to o's daemon, before o starts.
func (o *onlineAccount) openWindow(t *testing.T) *window {
	t.Helper()
	srv := ipc.NewServer()
	o.a.srv, o.a.queries, o.a.cfgAccounts = srv, o.db, []config.Account{o.account}
	sock := filepath.Join(t.TempDir(), "kage.sock")
	ln, err := ipc.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go srv.Accept(ln, (&daemonServer{a: o.a, srv: srv}).serve)

	client, events := newCapturingIPCClient(t)
	client.conn, err = ipc.Dial(sock, client.handleEvent)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.conn.Close() })
	accounts, err := client.listAccounts()
	if err != nil {
		t.Fatal(err)
	}
	w := &window{events: events}
	w.m = ui.New(nil, 0, ui.DefaultKeyMap, ui.DefaultTheme(), client, true, 0, false, "", 0, nil, ui.DisplayOptions{}, nil)
	w.update(ui.WindowSizeMsg{Width: 120, Height: 40})
	w.update(ui.AccountsSnapshotMsg{Accounts: accounts})
	return w
}

func (w *window) update(msg any) {
	next, _ := w.m.Update(msg)
	w.m = next.(ui.Model)
}

func (w *window) screen() string { return ansi.Strip(w.m.View()) }

// await has the window take what the daemon says until it shows what's
// wanted.
func (w *window) await(t *testing.T, what string, shown func(screen string) bool) {
	t.Helper()
	timeout := time.After(comeOnlineWait)
	for !shown(w.screen()) {
		select {
		case ev := <-w.events:
			w.update(ev)
		case <-timeout:
			t.Fatalf("%s isn't shown:\n%s", what, w.screen())
		}
	}
}

// TestWindowSaysWhyOffline: an account its server can't make invisible says
// so in the chat list's room, until another status brings it online.
func TestWindowSaysWhyOffline(t *testing.T) {
	o := newOnlineAccount(t)
	o.refuseInvisible(t, func() {})
	o.account.Status = presenceNames[ui.PresenceInvisible]
	w := o.openWindow(t)
	o.start(t)
	w.await(t, "why it's offline", func(s string) bool { return strings.Contains(s, "offline: invisible refused") })
	o.choose(t, ui.PresenceAway)
	w.await(t, "the account online", func(s string) bool { return !strings.Contains(s, "offline") && !strings.Contains(s, "connecting") })
}

// TestWindowListsNewContacts: contacts the first connection finds are listed
// with their own last messages, but for one hidden.
func TestWindowListsNewContacts(t *testing.T) {
	const erin, fred = "erin@" + fakeDomain, "fred@" + fakeDomain
	hiddenChats.flag(fakeUser, erin, true)
	t.Cleanup(func() { hiddenChats.flag(fakeUser, erin, false) })
	o := newOnlineAccount(t)
	o.srv.roster += `<item jid='` + erin + `' subscription='both'/><item jid='` + fred + `' subscription='both'/>`
	o.storeKnown(t)
	o.storeSent(t, erin, "to erin")
	o.storeSent(t, fred, "to fred")
	w := o.openWindow(t)
	if s := w.screen(); !strings.Contains(s, "to dave") || strings.Contains(s, "to carol") {
		t.Fatalf("before connecting, want dave's chat alone:\n%s", s)
	}
	o.start(t)
	w.await(t, "carol's chat", func(s string) bool { return strings.Contains(s, "carol@") })
	lines := strings.Split(w.screen(), "\n")
	for _, name := range []string{"dave", "carol", "fred"} {
		shown := false
		for i, line := range lines[:len(lines)-1] {
			shown = shown || strings.Contains(line, name+"@") && strings.Contains(lines[i+1], "to "+name)
		}
		if !shown {
			t.Errorf("%s isn't listed with their last message", name)
		}
	}
	if s := w.screen(); t.Failed() || strings.Contains(s, "erin") {
		t.Errorf("want dave, carol and fred, without erin:\n%s", s)
	}
}
