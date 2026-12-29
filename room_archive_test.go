package main

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jim-ww/kage/storage"
)

// archiveMinute is when a roomArchive's messages were sent, "1" in its first
// second and so on.
const archiveMinute = "2026-01-01T00:00:"

// roomArchive is teaRoom's archive on a fakeServer: messages "1", "2" and so
// on, given out two at a time whatever is asked for.
type roomArchive struct {
	srv *fakeServer

	mu   sync.Mutex
	size int
	// fail answers the query after the message failAfter instead, once.
	failAfter string
	fail      func()
	// The messages up to forgotten have ids it no longer knows: a query
	// after one is answered by unknown.
	forgotten int
	unknown   func(iq fakeStanza) string
	unstable  bool     // its pages may still change, it says
	after     []string // what each query asked for what's after, or since
}

func (a *roomArchive) settle(settled bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.unstable = !settled
}

func (a *roomArchive) forget(upTo int, unknown func(iq fakeStanza) string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.forgotten, a.unknown = upTo, unknown
}

func (a *roomArchive) failNext(after string, fail func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failAfter, a.fail = after, fail
}

func (a *roomArchive) grow(size int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.size = size
}

func (a *roomArchive) asked() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.after)
}

func archivedInRoom(n int) string {
	return fmt.Sprintf(`<message xmlns='jabber:client' from='%s/carol' type='groupchat' id='m%d'><body>%d</body>`+
		`<stanza-id xmlns='urn:xmpp:sid:0' by='%s' id='a%d'/></message>`, teaRoom, n, n, teaRoom, n)
}

func (a *roomArchive) answer(iq fakeStanza) (string, bool) {
	if iq.To != teaRoom {
		return "", false
	}
	if strings.Contains(iq.Inner, "disco#info") {
		return iq.result(`<query xmlns='http://jabber.org/protocol/disco#info'><identity category='conference' type='text'/>` +
			`<feature var='http://jabber.org/protocol/muc'/><feature var='urn:xmpp:mam:2'/><feature var='urn:xmpp:sid:0'/></query>`), true
	}
	if !strings.Contains(iq.Inner, "urn:xmpp:mam:2") {
		return "", false
	}
	_, after, _ := strings.Cut(iq.Inner, "<after")
	_, after, _ = strings.Cut(after, ">")
	after, _, _ = strings.Cut(after, "<")
	_, since, bySince := strings.Cut(iq.Inner, archiveMinute)
	if bySince {
		since, _, _ = strings.Cut(since, "Z")
		after = "since " + since
	}
	var afterID int
	_, _ = fmt.Sscanf(after, "a%d", &afterID)

	a.mu.Lock()
	a.after = append(a.after, after)
	size, fail := a.size, a.fail
	forgotten, unknown, stable := a.forgotten, a.unknown, !a.unstable
	if fail != nil && after == a.failAfter {
		a.fail = nil
	} else {
		fail = nil
	}
	a.mu.Unlock()
	if fail != nil {
		fail()
		return "", true
	}

	first := max(size-1, 1) // the latest page
	switch {
	case afterID > 0 && afterID <= forgotten:
		return unknown(iq), true
	case afterID > 0:
		first = afterID + 1
	case bySince:
		_, _ = fmt.Sscanf(since, "%d", &first)
	}
	_, queryID, _ := strings.Cut(iq.Inner, "queryid=")
	queryID = strings.FieldsFunc(queryID, func(r rune) bool { return r == '"' || r == '\'' })[0]
	last := min(first+1, size)
	for n := first; n <= last; n++ {
		a.srv.push(fmt.Sprintf(`<message from='%s' to='%s'><result xmlns='urn:xmpp:mam:2' queryid='%s' id='a%d'><forwarded xmlns='urn:xmpp:forward:0'>`+
			`<delay xmlns='urn:xmpp:delay' stamp='`+archiveMinute+`%02dZ'/>%s</forwarded></result></message>`, teaRoom, fakeUser, queryID, n, n, archivedInRoom(n)))
	}
	return iq.result(fmt.Sprintf(`<fin xmlns='urn:xmpp:mam:2' complete='%v' stable='%v'><set xmlns='http://jabber.org/protocol/rsm'><last>a%d</last></set></fin>`, last == size, stable, last)), true
}

// newRoomArchive has the account in teaRoom, whose archive has two messages.
func newRoomArchive(t *testing.T, o *onlineAccount) *roomArchive {
	t.Helper()
	a := &roomArchive{srv: o.srv, size: 2}
	o.srv.answer = a.answer
	if err := o.db.UpsertRoom(context.Background(), storage.UpsertRoomParams{AccountJid: fakeUser, Jid: teaRoom, Nick: "me"}); err != nil {
		t.Fatal(err)
	}
	return a
}

func (o *onlineAccount) roomBodies(t *testing.T) []string {
	t.Helper()
	var bodies []string
	for _, m := range loadHistory(context.Background(), o.accountSession, teaRoom, teaRoom) {
		bodies = append(bodies, m.Content)
	}
	slices.Sort(bodies)
	return bodies
}

func (o *onlineAccount) awaitRoom(t *testing.T, size int) {
	t.Helper()
	var want []string
	for n := 1; n <= size; n++ {
		want = append(want, fmt.Sprint(n))
	}
	slices.Sort(want)
	deadline := time.Now().Add(comeOnlineWait)
	for got := o.roomBodies(t); !slices.Equal(got, want); got = o.roomBodies(t) {
		if time.Now().After(deadline) {
			t.Fatalf("the room's history is %q, want %q", got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// awaitArchiveRead waits until nothing of teaRoom's archive is left to read.
func (o *onlineAccount) awaitArchiveRead(t *testing.T) {
	t.Helper()
	eventually(t, comeOnlineWait, "the archive is read", func() bool {
		rows, err := o.db.ListRooms(context.Background(), fakeUser)
		return err == nil && len(rows) == 1 && rows[0].ArchiveFrom == (sql.NullString{})
	})
}

// TestRoomArchiveReadOnAfterRestart: kage stopped while catching up with a
// room, which goes on meanwhile, reads the rest at the next start rather
// than from the newest message on.
func TestRoomArchiveReadOnAfterRestart(t *testing.T) {
	for name, tc := range map[string]struct{ before, size int }{
		"first page":  {before: 0, size: 2},
		"catching up": {before: 2, size: 7},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			a := newRoomArchive(t, o)
			if tc.before > 0 {
				t.Run("up to date", func(t *testing.T) {
					o.start(t)
					o.awaitRoom(t, tc.before)
					o.awaitArchiveRead(t)
				})
			}
			t.Run("interrupted", func(t *testing.T) {
				a.grow(tc.size - 1)
				failAfter := ""
				if tc.before > 0 {
					failAfter = fmt.Sprintf("a%d", tc.before+2)
				}
				unanswered := make(chan struct{})
				a.failNext(failAfter, func() { close(unanswered) })
				o.start(t)
				select {
				case <-unanswered:
				case <-time.After(comeOnlineWait):
					t.Fatalf("no query after %q, only %q", failAfter, a.asked())
				}
				a.grow(tc.size)
				o.srv.push(archivedInRoom(tc.size))
				eventually(t, comeOnlineWait, "what's said now is stored", func() bool {
					return slices.Contains(o.roomBodies(t), fmt.Sprint(tc.size))
				})
			})
			o.start(t)
			o.awaitRoom(t, tc.size)
			o.awaitArchiveRead(t)
		})
	}
}

// TestRoomArchiveReadOnAfterDrop: a stream that breaks while catching up
// with a room has the rest read on the next, new or resumed.
func TestRoomArchiveReadOnAfterDrop(t *testing.T) {
	for name, managed := range map[string]bool{"new stream": false, "resumed stream": true} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			o.srv.managed = managed
			a := newRoomArchive(t, o)
			t.Run("up to date", func(t *testing.T) {
				o.start(t)
				o.awaitRoom(t, 2)
				o.awaitArchiveRead(t)
			})
			a.grow(8)
			a.failNext("a4", o.srv.drop)
			o.start(t)
			o.awaitRoom(t, 8)
			o.awaitArchiveRead(t)
			s, _ := o.a.session(0)
			if resumed := s.client.Load().Resumed(); resumed != managed {
				t.Errorf("resumed = %v, want %v", resumed, managed)
			}
			if asked := a.asked(); !slices.Equal(asked, []string{"", "a2", "a4", "a4", "a6"}) {
				t.Errorf("queries were after %q", asked)
			}
		})
	}
}

// TestRoomArchiveReadOnByTime: a room that no longer knows the message its
// archive is read on from has it read on from that one's time, with nothing
// left out: the newest stored, or where the reading was cut short, when what
// was said since is newer.
func TestRoomArchiveReadOnByTime(t *testing.T) {
	for name, unknown := range map[string]func(iq fakeStanza) string{
		"item-not-found": func(iq fakeStanza) string { return iq.fail("item-not-found") },
		"empty page":     func(iq fakeStanza) string { return iq.result(`<fin xmlns='urn:xmpp:mam:2'/>`) },
	} {
		t.Run(name, func(t *testing.T) {
			o := newOnlineAccount(t)
			a := newRoomArchive(t, o)
			t.Run("up to date", func(t *testing.T) {
				o.start(t)
				o.awaitRoom(t, 2)
				o.awaitArchiveRead(t)
			})
			t.Run("newest forgotten, then cut short", func(t *testing.T) {
				a.grow(10)
				a.forget(2, unknown)
				unanswered := make(chan struct{})
				a.failNext("a5", func() { close(unanswered) })
				o.start(t)
				select {
				case <-unanswered:
				case <-time.After(comeOnlineWait):
					t.Fatalf("not read on: asked after %q", a.asked())
				}
				o.srv.push(archivedInRoom(10))
				eventually(t, comeOnlineWait, "what's said now is stored", func() bool {
					return slices.Contains(o.roomBodies(t), "10")
				})
			})
			a.forget(5, unknown)
			o.start(t)
			o.awaitRoom(t, 10)
			o.awaitArchiveRead(t)
			if asked, want := a.asked(), []string{"", "a2", "since 02", "a3", "a5", "a5", "since 05", "a6", "a8"}; !slices.Equal(asked, want) {
				t.Errorf("queries were after %q, want %q", asked, want)
			}
		})
	}
}

// TestUnstableRoomArchiveReadAgain: pages a room says may still change
// (XEP-0313 §4.3.2) are shown, and read again at the next start, from before
// the first of them.
func TestUnstableRoomArchiveReadAgain(t *testing.T) {
	o := newOnlineAccount(t)
	a := newRoomArchive(t, o)
	t.Run("up to date", func(t *testing.T) {
		o.start(t)
		o.awaitRoom(t, 2)
		o.awaitArchiveRead(t)
	})
	a.grow(6)
	a.settle(false)
	t.Run("may still change", func(t *testing.T) {
		o.start(t)
		o.awaitRoom(t, 6)
	})
	a.settle(true)
	o.start(t)
	o.awaitArchiveRead(t)
	o.awaitRoom(t, 6)
	if asked, want := a.asked(), []string{"", "a2", "a4", "a2", "a4"}; !slices.Equal(asked, want) {
		t.Errorf("queries were after %q, want %q", asked, want)
	}
}

// TestLongRoomArchiveReadWhole: however many pages were missed, they're all
// read in one go.
func TestLongRoomArchiveReadWhole(t *testing.T) {
	o := newOnlineAccount(t)
	a := newRoomArchive(t, o)
	t.Run("up to date", func(t *testing.T) {
		o.start(t)
		o.awaitRoom(t, 2)
		o.awaitArchiveRead(t)
	})
	a.grow(50)
	o.start(t)
	o.awaitRoom(t, 50)
	o.awaitArchiveRead(t)
}

// TestUnansweredRoomArchiveChecksStream: a query left unanswered has the
// connection checked at once; it's found dead, and the rest is read on the
// next one.
func TestUnansweredRoomArchiveChecksStream(t *testing.T) {
	timeout := archivePageTimeout
	t.Cleanup(func() { archivePageTimeout = timeout })
	archivePageTimeout = 300 * time.Millisecond

	o := newOnlineAccount(t)
	a := newRoomArchive(t, o)
	var mu sync.Mutex
	dead := false
	o.srv.answer = func(iq fakeStanza) (string, bool) {
		mu.Lock()
		pinged := dead && iq.To != teaRoom && strings.Contains(iq.Inner, "urn:xmpp:ping")
		dead = dead && !pinged
		mu.Unlock()
		if pinged {
			o.srv.drop()
			return "", true
		}
		return a.answer(iq)
	}
	a.failNext("", func() {
		mu.Lock()
		defer mu.Unlock()
		dead = true
	})
	o.start(t)
	o.awaitRoom(t, 2)
	o.awaitArchiveRead(t)
}
