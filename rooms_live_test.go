//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	"mellium.im/sasl"
	"mellium.im/xmlstream"
	mxmpp "mellium.im/xmpp"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

// newRoomTestAccount is a throwaway account dialed into the devtest server
// with its event loop running, and the adapter its RPCs go through.
func newRoomTestAccount(ctx context.Context, t *testing.T, tlsConfig *tls.Config) (*adapter, *accountSession) {
	t.Helper()
	jid, pass := newThrowawayAccount(ctx, t, tlsConfig)
	client, err := xmpp.Dial(ctx, jid, pass, tlsConfig)
	if err != nil {
		t.Fatalf("dial %s: %v", jid, err)
	}
	t.Cleanup(func() { client.Close() })
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "rooms.db"))
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	s := &accountSession{account: config.Account{JID: jid, Password: pass}, db: q, tlsConfig: tlsConfig}
	s.client.Store(client)
	s.roster.Store(&map[string]rosterEntry{})
	srv := ipc.NewServer()
	t.Cleanup(srv.Close)
	listenCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	go listen(listenCtx, srv, 0, s)
	return &adapter{sessions: []*accountSession{s}, srv: srv}, s
}

// eventually polls cond until it holds or d passes.
func eventually(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestGroupChatLive runs a room end to end on a real server: creating it
// by joining, a second account joining, a message and a reaction each way,
// the bookmark, and leaving.
func TestGroupChatLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)

	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"

	// A room that doesn't exist yet is created by joining it.
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}
	bookmarks, err := alice.client.Load().Bookmarks(ctx)
	if err != nil {
		t.Fatalf("fetching alice's bookmarks: %v", err)
	}
	if !slices.ContainsFunc(bookmarks, func(b xmpp.Bookmark) bool { return b.Room == room && b.Autojoin && b.Nick == "alice" }) {
		t.Errorf("alice's bookmarks = %+v", bookmarks)
	}

	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	eventually(t, 5*time.Second, "alice seeing bob in the room", func() bool {
		st, _ := alice.room(room)
		_, in := st.occupants["bob"]
		return in
	})
	if st, _ := alice.room(room); !st.info.OccupantID || st.occupantID == "" {
		t.Errorf("no occupant-id from the room: %+v", st.info)
	}
	if st, _ := alice.room(room); st.occupants["bob"].JID != bob.account.JID {
		t.Errorf("bob's address as alice, the owner, sees it: %q", st.occupants["bob"].JID)
	}

	id, err := aliceA.Send(0, room, "hello room", ui.SendOptions{})
	if err != nil {
		t.Fatalf("alice sending: %v", err)
	}
	eventually(t, 5*time.Second, "bob getting alice's message", func() bool {
		hist := loadHistory(ctx, bob, room, room)
		return len(hist) == 1 && hist[0].Author == "alice" && hist[0].Content == "hello room" && !hist[0].IsMe
	})
	eventually(t, 5*time.Second, "alice's echo", func() bool {
		hist := loadHistory(ctx, alice, room, room)
		return len(hist) == 1 && hist[0].Delivered && hist[0].IsMe
	})

	// Bob reacts by the room's stanza-id, which alice learned from her echo.
	bobsCopy := loadHistory(ctx, bob, room, room)[0].ID
	if _, err := bobA.Send(0, room, "", ui.SendOptions{ReactionTargetID: bobsCopy, Reactions: []string{"👍"}}); err != nil {
		t.Fatalf("bob reacting: %v", err)
	}
	eventually(t, 5*time.Second, "alice seeing bob's reaction", func() bool {
		r := loadReactionsForMessage(ctx, alice, room, id)
		return len(r) == 1 && r[0].Emoji == "👍" && r[0].Count == 1 && !r[0].Mine
	})

	// Bob replies to it, quoting it once (XEP-0461 §3.1).
	if _, err := bobA.Send(0, room, "hi alice", ui.SendOptions{ReplyToID: bobsCopy, QuotedAuthor: "alice", QuotedBody: "hello room"}); err != nil {
		t.Fatalf("bob sending: %v", err)
	}
	eventually(t, 5*time.Second, "alice getting bob's reply", func() bool {
		hist := loadHistory(ctx, alice, room, room)
		return len(hist) == 2 && hist[1].Author == "bob" && hist[1].ReplyToID == id
	})
	// As another client reads it: kage would hide a second quote anyway.
	page, err := alice.client.Load().FetchRoomArchive(ctx, room, "", 10)
	if err != nil {
		t.Fatalf("fetching the room's archive: %v", err)
	}
	if n := len(page.Items); n == 0 || page.Items[n-1].Body != "hi alice" {
		t.Errorf("bob's reply in the room's archive: %+v", page.Items)
	}

	// Privately, to bob alone: his chat with alice in the room, not the
	// room's.
	if err := aliceA.StartChat(0, room+"/bob"); err != nil {
		t.Fatalf("alice starting a private chat: %v", err)
	}
	if _, err := aliceA.Send(0, room+"/bob", "just for you", ui.SendOptions{}); err != nil {
		t.Fatalf("alice sending privately: %v", err)
	}
	eventually(t, 5*time.Second, "bob getting alice's private message", func() bool {
		hist := loadHistory(ctx, bob, room+"/alice", "alice")
		return len(hist) == 1 && hist[0].Content == "just for you" && hist[0].Author == "alice"
	})
	if hist := loadHistory(ctx, bob, room, room); len(hist) != 2 {
		t.Errorf("bob's room chat after the private message: %+v", hist)
	}
	if _, err := bobA.Send(0, room+"/alice", "thanks", ui.SendOptions{}); err != nil {
		t.Fatalf("bob answering privately: %v", err)
	}
	eventually(t, 5*time.Second, "alice getting bob's private answer", func() bool {
		hist := loadHistory(ctx, alice, room+"/bob", "bob")
		return len(hist) == 2 && hist[1].Content == "thanks" && hist[1].Author == "bob"
	})

	// A new nick for alice, which bob can't then take; her status follows.
	if err := aliceA.SetRoomNick(0, room, "alicia"); err != nil {
		t.Fatalf("alice changing nick: %v", err)
	}
	eventually(t, 5*time.Second, "bob seeing alice as alicia", func() bool {
		st, _ := bob.room(room)
		_, old := st.occupants["alice"]
		_, renamed := st.occupants["alicia"]
		return renamed && !old
	})
	if err := bobA.SetRoomNick(0, room, "alicia"); err == nil || err.Error() != "that nick is taken in the room" {
		t.Errorf("bob taking alice's nick: %v", err)
	}
	if st, _ := bob.room(room); st.nick != "bob" || !st.joined {
		t.Errorf("bob after the refused nick change: nick %q joined %v", st.nick, st.joined)
	}
	alice.presenceToRooms(ctx, alice.client.Load(), "away")
	eventually(t, 5*time.Second, "bob seeing alicia away", func() bool {
		st, _ := bob.room(room)
		return st.occupants["alicia"].Presence == ui.PresenceAway
	})

	if err := bobA.LeaveRoom(0, room); err != nil {
		t.Fatalf("bob leaving: %v", err)
	}
	if bob.isRoom(room) {
		t.Error("bob still has the room after leaving")
	}
	eventually(t, 5*time.Second, "alice seeing bob leave", func() bool {
		st, _ := alice.room(room)
		_, in := st.occupants["bob"]
		return !in
	})
	bookmarks, err = bob.client.Load().Bookmarks(ctx)
	if err != nil {
		t.Fatalf("fetching bob's bookmarks: %v", err)
	}
	if len(bookmarks) != 0 {
		t.Errorf("bob's bookmarks after leaving = %+v", bookmarks)
	}
}

// TestGroupChatNickTaken checks a join as a nick someone has is refused,
// and the room isn't kept.
func TestGroupChatNickTaken(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, _ := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)

	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "same", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}
	err := bobA.JoinRoom(0, room, "same", "")
	if err == nil || err.Error() != "that nick is taken in the room" {
		t.Fatalf("bob joining as alice's nick: %v", err)
	}
	if bob.isRoom(room) {
		t.Error("a refused room kept")
	}
}

// TestBookmarkedElsewhereJoined checks a room bookmarked by another client
// of the account is joined on connect.
func TestBookmarkedElsewhereJoined(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)

	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("creating the room: %v", err)
	}

	// Another device: the same account, nothing stored.
	client, err := xmpp.Dial(ctx, alice.account.JID, alice.account.Password, tlsConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "other.db"))
	if err != nil {
		t.Fatal(err)
	}
	other := &accountSession{account: alice.account, db: q}
	other.client.Store(client)
	other.roster.Store(&map[string]rosterEntry{})
	srv := ipc.NewServer()
	t.Cleanup(srv.Close)
	listenCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	go listen(listenCtx, srv, 0, other)

	enterRooms(ctx, srv, 0, other)
	eventually(t, 5*time.Second, "the other device joining the bookmarked room", func() bool {
		st, ok := other.room(room)
		return ok && st.joined && st.bookmarked
	})
}

// TestRoomArchiveCatchUp checks joining a room with an archive reads what
// was said before from it, once, and again only what came after.
func TestRoomArchiveCatchUp(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, _ := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)

	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("creating the room: %v", err)
	}
	for _, body := range []string{"one", "two", "three"} {
		if _, err := aliceA.Send(0, room, body, ui.SendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(300 * time.Millisecond) // archived

	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	if st, _ := bob.room(room); !st.info.MAM {
		t.Fatalf("room has no archive: %+v", st.info)
	}
	eventually(t, 5*time.Second, "bob reading the room's archive", func() bool {
		hist := loadHistory(ctx, bob, room, room)
		return len(hist) == 3 && hist[0].Content == "one" && hist[2].Content == "three" && hist[0].Author == "alice"
	})

	// Rejoining reads only what's new.
	client := bob.client.Load()
	if err := client.LeaveRoom(ctx, room, "bob"); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "bob out", func() bool { st, _ := bob.room(room); return !st.joined })
	if _, err := aliceA.Send(0, room, "four", ui.SendOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	// Something newer comes in before the archive is read: what's before it
	// is missed all the same.
	bob.adapter.Store(bobA)
	if _, err := bobA.send(ctx, 0, room, "five", ui.SendOptions{}); !errors.Is(err, ui.ErrQueued) {
		t.Fatalf("sending while out of the room: %v, want it queued", err)
	}
	bob.sendJoin(ctx, bobA.srv, 0, client, room, false)
	eventually(t, 5*time.Second, "bob catching up", func() bool {
		hist := loadHistory(ctx, bob, room, room)
		return slices.ContainsFunc(hist, func(m ui.Message) bool { return m.Content == "four" }) &&
			slices.ContainsFunc(hist, func(m ui.Message) bool { return m.Content == "five" })
	})
	time.Sleep(300 * time.Millisecond)
	if hist := loadHistory(ctx, bob, room, room); len(hist) != 5 {
		t.Errorf("history after catching up = %d messages", len(hist))
	}
}

// TestGoneRoomNotRecreated checks a bookmarked room that no longer exists
// isn't made again, empty, by rejoining it.
func TestGoneRoomNotRecreated(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)

	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	bob.putRoom(room, "Gone", "bob", "", true)
	client := bob.client.Load()
	bob.sendJoin(ctx, bobA.srv, 0, client, room, false)

	if st, _ := bob.room(room); st.joined || st.joinErr != errRoomGone.Error() {
		t.Errorf("room state = joined %v, joinErr %q", st.joined, st.joinErr)
	}
	time.Sleep(300 * time.Millisecond)
	_, err := client.RoomInfo(ctx, room)
	if se := (stanza.Error{}); !errors.As(err, &se) || se.Condition != stanza.ItemNotFound {
		t.Errorf("asking the room after rejoining: %v, want item-not-found", err)
	}
}

// newOmemoRoomTestAccount is newRoomTestAccount with OMEMO set up.
func newOmemoRoomTestAccount(ctx context.Context, t *testing.T, tlsConfig *tls.Config) (*adapter, *accountSession) {
	t.Helper()
	a, s := newRoomTestAccount(ctx, t, tlsConfig)
	setupOmemo(ctx, s)
	if s.omemoV1() == nil {
		t.Fatalf("setupOmemo(%s): no legacy OMEMO", s.account.JID)
	}
	return a, s
}

// TestEncryptedRoomLive checks a private room (members-only, showing real
// JIDs) is encrypted for every member by default, both ways, corrections
// too, and that our own echo doesn't undo what we sent.
func TestEncryptedRoomLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newOmemoRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newOmemoRoomTestAccount(ctx, t, tlsConfig)

	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("creating the room: %v", err)
	}
	client := alice.client.Load()
	if err := client.SetRoomConfig(ctx, room, map[string]string{
		"muc#roomconfig_membersonly": "1",
		"muc#roomconfig_whois":       "anyone",
	}); err != nil {
		t.Fatalf("making the room private: %v", err)
	}
	if err := client.SetAffiliation(ctx, room, bob.account.JID, "member"); err != nil {
		t.Fatalf("making bob a member: %v", err)
	}
	alice.refreshRoomInfo(ctx, client, room)
	if mode := resolveEncryptionMode(ctx, alice, room); mode != "omemo-v1" {
		t.Fatalf("private room's encryption = %q", mode)
	}

	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	if mode := resolveEncryptionMode(ctx, bob, room); mode != "omemo-v1" {
		t.Fatalf("bob's view of the room's encryption = %q", mode)
	}
	eventually(t, 5*time.Second, "alice seeing bob", func() bool { return slices.Contains(alice.roomRecipients(room), bob.account.JID) })

	id, err := aliceA.Send(0, room, "secret plan", ui.SendOptions{})
	if err != nil {
		t.Fatalf("alice sending: %v", err)
	}
	eventually(t, 5*time.Second, "bob reading alice's encrypted message", func() bool {
		hist := loadHistory(ctx, bob, room, room)
		return len(hist) == 1 && hist[0].Content == "secret plan" && hist[0].Encrypted && hist[0].EncMethod == "omemo-v1"
	})

	if _, err := bobA.Send(0, room, "got it", ui.SendOptions{}); err != nil {
		t.Fatalf("bob sending: %v", err)
	}
	eventually(t, 5*time.Second, "alice reading bob's encrypted message", func() bool {
		hist := loadHistory(ctx, alice, room, room)
		return len(hist) == 2 && hist[1].Content == "got it" && hist[1].Encrypted
	})

	if _, err := aliceA.Send(0, room, "secret plan B", ui.SendOptions{ReplaceID: id}); err != nil {
		t.Fatalf("alice correcting: %v", err)
	}
	eventually(t, 5*time.Second, "bob seeing the correction", func() bool {
		hist := loadHistory(ctx, bob, room, room)
		return len(hist) == 2 && hist[0].Content == "secret plan B" && hist[0].Edited
	})
	time.Sleep(500 * time.Millisecond) // alice's own echoes
	if hist := loadHistory(ctx, alice, room, room); hist[0].Content != "secret plan B" || !hist[0].Delivered {
		t.Errorf("alice's own message after its echoes: %+v", hist[0])
	}
}

// TestRoomSubjectLive checks the owner's new subject reaches everyone,
// and one from someone the room doesn't let is refused, not waited on.
func TestRoomSubjectLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, _ := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)
	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}
	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	if err := aliceA.SetRoomSubject(0, room, "today: tests"); err != nil {
		t.Fatalf("alice setting the subject: %v", err)
	}
	eventually(t, 5*time.Second, "bob seeing the subject", func() bool {
		st, _ := bob.room(room)
		return st.subject == "today: tests"
	})
	start := time.Now()
	err := bobA.SetRoomSubject(0, room, "bob was here")
	if err == nil {
		t.Fatal("bob, a plain participant, changed the subject")
	}
	if time.Since(start) >= roomNickTimeout {
		t.Errorf("bob's refusal timed out instead of bouncing: %v", err)
	}
	if st, _ := bob.room(room); st.subject != "today: tests" {
		t.Errorf("subject = %q", st.subject)
	}
}

// TestInviteToMembersOnlyRoom checks inviting someone to a members-only
// room we own lets them in, where they were turned away before.
func TestInviteToMembersOnlyRoom(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)
	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}
	client := alice.client.Load()
	if err := client.SetRoomConfig(ctx, room, map[string]string{"muc#roomconfig_membersonly": "1"}); err != nil {
		t.Fatalf("making the room members-only: %v", err)
	}
	alice.refreshRoomInfo(ctx, client, room)
	if err := bobA.JoinRoom(0, room, "bob", ""); err == nil {
		t.Fatal("bob got into a members-only room uninvited")
	}
	if err := aliceA.InviteToRoom(0, room, bob.account.JID); err != nil {
		t.Fatalf("inviting bob: %v", err)
	}
	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining once invited: %v", err)
	}
}

// TestModerateOccupantLive runs the owner's moderation on a real room:
// voice, moderator, kick, then a ban that keeps them out.
func TestModerateOccupantLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)
	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}
	join := func() {
		t.Helper()
		if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
			t.Fatalf("bob joining: %v", err)
		}
		eventually(t, 5*time.Second, "alice seeing bob", func() bool {
			st, _ := alice.room(room)
			_, in := st.occupants["bob"]
			return in
		})
	}
	role := func(want string) {
		t.Helper()
		eventually(t, 5*time.Second, "bob's role "+want, func() bool {
			st, _ := alice.room(room)
			return st.occupants["bob"].Role == want
		})
	}
	join()
	for _, step := range []struct{ action, role string }{
		{ui.ModRevokeVoice, "visitor"},
		{ui.ModVoice, "participant"},
		{ui.ModModerator, "moderator"},
		{ui.ModUnmoderator, "participant"},
	} {
		if err := aliceA.ModerateOccupant(0, room, "bob", step.action); err != nil {
			t.Fatalf("%s: %v", step.action, err)
		}
		role(step.role)
	}
	if err := bobA.ModerateOccupant(0, room, "alice", ui.ModKick); err == nil {
		t.Error("bob, a participant, kicked the owner")
	}
	if err := aliceA.ModerateOccupant(0, room, "bob", ui.ModKick); err != nil {
		t.Fatalf("kicking bob: %v", err)
	}
	eventually(t, 5*time.Second, "bob out of the room", func() bool {
		st, _ := bob.room(room)
		return !st.joined && st.joinErr != ""
	})
	join()
	if err := aliceA.ModerateOccupant(0, room, "bob", ui.ModBan); err != nil {
		t.Fatalf("banning bob: %v", err)
	}
	eventually(t, 5*time.Second, "bob banned", func() bool {
		st, _ := bob.room(room)
		return !st.joined
	})
	if err := bobA.JoinRoom(0, room, "bob", ""); err == nil {
		t.Error("bob got back in after the ban")
	}
}

// TestRoomSettingsLive reads and changes a room's settings as its owner:
// renamed, it's renamed for us; made private, it's encrypted. A member
// isn't let read them.
func TestRoomSettingsLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, _ := newRoomTestAccount(ctx, t, tlsConfig)
	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}
	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	if _, err := bobA.RoomSettings(0, room); err == nil {
		t.Error("bob, not an owner, read the settings")
	}
	settings, err := aliceA.RoomSettings(0, room)
	if err != nil {
		t.Fatalf("reading the settings: %v", err)
	}
	have := map[string]ui.RoomSetting{}
	for _, s := range settings {
		have[s.Var] = s
	}
	t.Logf("settings: %v", slices.Sorted(maps.Keys(have)))
	for _, v := range []string{"muc#roomconfig_roomname", "muc#roomconfig_membersonly", "muc#roomconfig_whois"} {
		if _, ok := have[v]; !ok {
			t.Fatalf("no %s in %+v", v, settings)
		}
	}
	if resolveEncryptionMode(ctx, alice, room) != "none" {
		t.Fatal("an open room is encrypted")
	}
	if err := aliceA.SaveRoomSettings(0, room, map[string]string{
		"muc#roomconfig_roomname":    "Tea house",
		"muc#roomconfig_membersonly": "1",
		"muc#roomconfig_whois":       "anyone",
	}); err != nil {
		t.Fatalf("saving: %v", err)
	}
	if st, _ := alice.room(room); st.name != "Tea house" || !st.info.Private() {
		t.Errorf("after saving: name %q, info %+v", st.name, st.info)
	}
	if mode := resolveEncryptionMode(ctx, alice, room); mode != "omemo-v1" {
		t.Errorf("private room's encryption = %q", mode)
	}
	settings, _ = aliceA.RoomSettings(0, room)
	for _, s := range settings {
		if s.Var == "muc#roomconfig_membersonly" && s.Value != "1" {
			t.Errorf("members only read back as %q", s.Value)
		}
	}
}

// TestCreateRoomLive creates a private group inviting bob, who can then
// get in, and a public channel by its name's address.
func TestCreateRoomLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)

	room, err := aliceA.CreateRoom(0, "Secret plans", "", false, []string{bob.account.JID})
	if err != nil {
		t.Fatalf("creating the group: %v", err)
	}
	st, _ := alice.room(room)
	if !strings.HasSuffix(room, "@conference.localhost") || st.name != "Secret plans" || !st.info.Private() || !st.bookmarked {
		t.Fatalf("group %s: %+v", room, st)
	}
	if mode := resolveEncryptionMode(ctx, alice, room); mode != "omemo-v1" {
		t.Errorf("group's encryption = %q", mode)
	}
	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Errorf("bob, invited, joining: %v", err)
	}

	var b [4]byte
	_, _ = rand.Read(b[:])
	name := "Kage test " + hex.EncodeToString(b[:])
	channel, err := aliceA.CreateRoom(0, name, "", true, nil)
	if err != nil {
		t.Fatalf("creating the channel: %v", err)
	}
	if want := "kage-test-" + hex.EncodeToString(b[:]) + "@conference.localhost"; channel != want {
		t.Errorf("channel at %s, want %s", channel, want)
	}
	if st, _ := alice.room(channel); st.info.Private() || st.info.MembersOnly {
		t.Errorf("channel info %+v", st.info)
	}
	if _, err := aliceA.CreateRoom(0, name, "", true, nil); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("creating it again: %v", err)
	}
}

// TestPrivateGroupInviteAndLeave checks an invitation to a private group
// only asks - nothing is joined or bookmarked until it's accepted - and a
// plain member leaving is out of it for good.
func TestPrivateGroupInviteAndLeave(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)

	room, err := aliceA.CreateRoom(0, "Plans", "", false, []string{bob.account.JID})
	if err != nil {
		t.Fatalf("creating the group: %v", err)
	}
	time.Sleep(2 * time.Second)
	if bob.hasChat(room) {
		t.Fatal("bob has the group without accepting the invitation")
	}
	if bookmarks, _ := bob.client.Load().Bookmarks(ctx); len(bookmarks) != 0 {
		t.Fatalf("bob's bookmarks before accepting = %+v", bookmarks)
	}

	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	eventually(t, 5*time.Second, "alice seeing bob in the group", func() bool {
		st, _ := alice.room(room)
		_, in := st.occupants["bob"]
		return in
	})
	if err := bobA.LeaveRoom(0, room); err != nil {
		t.Fatalf("bob leaving: %v", err)
	}
	eventually(t, 5*time.Second, "alice seeing bob leave", func() bool {
		st, _ := alice.room(room)
		_, in := st.occupants["bob"]
		return !in
	})
	time.Sleep(2 * time.Second)
	bob.syncBookmarks(ctx, bobA.srv, 0, bob.client.Load())
	if bob.hasChat(room) {
		t.Error("bob has the group again after leaving")
	}
	if bookmarks, _ := bob.client.Load().Bookmarks(ctx); len(bookmarks) != 0 {
		t.Errorf("bob's bookmarks after leaving = %+v", bookmarks)
	}
}

// An invited member left alone in a group by the owner who made it can
// still leave it, for good.
func TestLeaveGroupTheOwnerLeftFirst(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)

	room, err := aliceA.CreateRoom(0, "Plans", "", false, []string{bob.account.JID})
	if err != nil {
		t.Fatalf("creating the group: %v", err)
	}
	if err := bobA.JoinRoom(0, room, "", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	bobNick := func() string { st, _ := bob.room(room); return st.nick }()
	eventually(t, 5*time.Second, "alice seeing bob in the group", func() bool {
		st, _ := alice.room(room)
		_, in := st.occupants[bobNick]
		return in
	})

	if err := aliceA.LeaveRoom(0, room); err != nil {
		t.Fatalf("alice leaving: %v", err)
	}
	eventually(t, 5*time.Second, "bob seeing alice leave", func() bool {
		st, _ := bob.room(room)
		return len(st.occupants) == 1
	})

	if err := bobA.LeaveRoom(0, room); err != nil {
		t.Fatalf("bob leaving: %v", err)
	}
	if bob.hasChat(room) {
		t.Fatal("bob still has the group right after leaving")
	}
	time.Sleep(2 * time.Second)
	if bob.hasChat(room) {
		t.Fatal("the group came back to bob after he left")
	}
	bob.syncBookmarks(ctx, bobA.srv, 0, bob.client.Load())
	enterRooms(ctx, bobA.srv, 0, bob)
	if bob.hasChat(room) {
		t.Error("the group came back to bob from his bookmarks")
	}
}

// TestLeaveARoomOnTheRoster checks leaving a room whose address is on the
// roster, as a release without group chats left some, takes it off the
// roster too, so it doesn't come back as a contact's chat.
func TestLeaveARoomOnTheRoster(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, _ := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)

	room, err := aliceA.CreateRoom(0, "Plans", "", false, []string{bob.account.JID})
	if err != nil {
		t.Fatalf("creating the group: %v", err)
	}
	if err := bobA.JoinRoom(0, room, "", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	// Roster pushes only go to a session that asked for the roster.
	if _, err := bob.client.Load().FetchRoster(ctx, ""); err != nil {
		t.Fatalf("fetching bob's roster: %v", err)
	}
	if err := bob.client.Load().SetRosterName(ctx, room, "Plans"); err != nil {
		t.Fatalf("putting the room on bob's roster: %v", err)
	}
	eventually(t, 5*time.Second, "the room on bob's roster", func() bool { return bob.inRoster(room) })

	if err := bobA.LeaveRoom(0, room); err != nil {
		t.Fatalf("bob leaving: %v", err)
	}
	if bob.inRoster(room) {
		t.Error("the room is still on bob's roster after he left")
	}
	roster, err := bob.client.Load().FetchRoster(ctx, "")
	if err != nil {
		t.Fatalf("fetching bob's roster: %v", err)
	}
	for _, c := range roster.Contacts {
		if c.JID == room {
			t.Errorf("bob's server roster still has the room: %+v", c)
		}
	}
	time.Sleep(time.Second)
	if bob.hasChat(room) {
		t.Error("bob has the room's chat again")
	}
}

// TestLegacyBookmarkRetractedElsewhere checks a room an older client
// bookmarked, joined from there, isn't brought back from there once
// another client unbookmarks it.
func TestLegacyBookmarkRetractedElsewhere(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, _ := newRoomTestAccount(ctx, t, tlsConfig)
	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	// Someone made it: a bookmarked room that's gone isn't made again.
	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob creating the room: %v", err)
	}

	// The older client.
	j := jid.MustParse(alice.account.JID)
	session, err := mxmpp.DialClientSession(ctx, j, mxmpp.BindResource(), mxmpp.StartTLS(tlsConfig), mxmpp.SASL("", alice.account.Password, sasl.Plain))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	go func() { _ = session.Serve(nil) }()
	stored := `<storage xmlns='storage:bookmarks'><conference jid='` + room + `' autojoin='true'/></storage>`
	query := xmlstream.Wrap(xml.NewDecoder(strings.NewReader(stored)), xml.StartElement{Name: xml.Name{Space: "jabber:iq:private", Local: "query"}})
	if err := session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ}, nil); err != nil {
		t.Fatalf("storing legacy bookmarks: %v", err)
	}

	enterRooms(ctx, aliceA.srv, 0, alice)
	eventually(t, 5*time.Second, "joining the legacy bookmarked room", func() bool {
		st, ok := alice.room(room)
		return ok && st.joined && st.bookmarked
	})

	other, err := xmpp.Dial(ctx, alice.account.JID, alice.account.Password, tlsConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	if err := other.RemoveBookmark(ctx, room); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "leaving the room unbookmarked elsewhere", func() bool {
		_, ok := alice.room(room)
		return !ok
	})
	if legacy, err := other.LegacyBookmarks(ctx); err != nil || len(legacy) != 0 {
		t.Errorf("legacy bookmarks = %+v, %v", legacy, err)
	}
	enterRooms(ctx, aliceA.srv, 0, alice)
	if _, ok := alice.room(room); ok {
		t.Error("room brought back from the legacy bookmarks")
	}
}

// TestDeclineRoomInviteLive checks declining an invitation the room relayed
// reaches whoever sent it.
func TestDeclineRoomInviteLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)
	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}

	sockPath := filepath.Join(t.TempDir(), "kage.sock")
	ln, err := ipc.Listen(sockPath)
	if err != nil {
		t.Fatalf("listening on socket: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go aliceA.srv.Accept(ln, func(ipc.ClientID, any) (any, error) { return nil, nil })
	declined := make(chan ui.RoomInviteDeclinedMsg, 1)
	conn, err := ipc.Dial(sockPath, func(ev any) {
		if m, ok := ev.(ui.RoomInviteDeclinedMsg); ok {
			declined <- m
		}
	})
	if err != nil {
		t.Fatalf("dialing socket: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	waitForClients(t, aliceA.srv, 1)

	if err := alice.client.Load().InviteThroughRoom(ctx, room, bob.account.JID, ""); err != nil {
		t.Fatalf("inviting bob: %v", err)
	}
	if err := bobA.DeclineRoomInvite(0, room, alice.account.JID); err != nil {
		t.Fatalf("bob declining: %v", err)
	}
	select {
	case m := <-declined:
		if m.Room != room || m.From != bob.account.JID {
			t.Errorf("declined = %+v, want bob declining %s", m, room)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("alice never heard bob declined")
	}
}

// TestVoiceRequestLive runs a voice request in a moderated room: a visitor
// asks, the moderator is asked, and approving it lets them speak.
func TestVoiceRequestLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)
	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}
	if err := alice.client.Load().SetRoomConfig(ctx, room, map[string]string{"muc#roomconfig_moderatedroom": "1"}); err != nil {
		t.Fatalf("making the room moderated: %v", err)
	}

	sockPath := filepath.Join(t.TempDir(), "kage.sock")
	ln, err := ipc.Listen(sockPath)
	if err != nil {
		t.Fatalf("listening on socket: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go aliceA.srv.Accept(ln, func(ipc.ClientID, any) (any, error) { return nil, nil })
	requests := make(chan ui.VoiceRequestMsg, 1)
	conn, err := ipc.Dial(sockPath, func(ev any) {
		if m, ok := ev.(ui.VoiceRequestMsg); ok {
			requests <- m
		}
	})
	if err != nil {
		t.Fatalf("dialing socket: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	waitForClients(t, aliceA.srv, 1)

	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	role := func() string {
		st, _ := bob.room(room)
		return st.occupants["bob"].Role
	}
	eventually(t, 5*time.Second, "bob in as a visitor", func() bool { return role() == "visitor" })
	if err := bobA.RequestVoice(0, room); err != nil {
		t.Fatalf("bob requesting voice: %v", err)
	}
	select {
	case m := <-requests:
		if m.Room != room || m.Nick != "bob" || m.JID != bob.account.JID {
			t.Fatalf("request = %+v, want bob in %s", m, room)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("alice was never asked")
	}
	if err := aliceA.ModerateOccupant(0, room, "bob", ui.ModVoice); err != nil {
		t.Fatalf("giving bob voice: %v", err)
	}
	eventually(t, 5*time.Second, "bob a participant", func() bool { return role() == "participant" })
}

// TestRegisterWithRoomLive registers with a room: its form asks for a nick,
// ours filled in, and registering makes us a member, after which the room
// says we're registered.
func TestRegisterWithRoomLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, _ := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)
	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}
	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	reg, err := bobA.RoomRegistration(0, room)
	if err != nil {
		t.Fatalf("asking the room: %v", err)
	}
	values := map[string]string{}
	for _, s := range reg.Settings {
		values[s.Var] = s.Value
	}
	if reg.Registered || values[roomNickField] != "bob" {
		t.Fatalf("registration = %+v, want a form with bob's nick", reg)
	}
	if err := bobA.RegisterWithRoom(0, room, values); err != nil {
		t.Fatalf("registering: %v", err)
	}
	eventually(t, 5*time.Second, "bob a member", func() bool {
		st, _ := bob.room(room)
		return st.occupants["bob"].Affiliation == "member"
	})
	if reg, err := bobA.RoomRegistration(0, room); err != nil || !reg.Registered {
		t.Errorf("asking again = %+v, %v; want registered", reg, err)
	}
}

// TestDestroyRoomLive checks only a room's owner may destroy it, and that it
// takes everyone out, the owner's bookmark and chat with it.
func TestDestroyRoomLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)
	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}
	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	if err := bobA.DestroyRoom(0, room); err == nil {
		t.Fatal("bob, a participant, destroyed the room")
	}
	if err := aliceA.DestroyRoom(0, room); err != nil {
		t.Fatalf("alice destroying the room: %v", err)
	}
	eventually(t, 5*time.Second, "bob out of the room", func() bool {
		st, _ := bob.room(room)
		return !st.joined && st.joinErr == "the room was destroyed"
	})
	if _, ok := alice.room(room); ok {
		t.Error("alice still has the room")
	}
}

// TestRoomAffiliationsLive checks an owner edits and reads a room's lists,
// an admin can't touch an owner, and the last owner can't step down.
func TestRoomAffiliationsLive(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)
	bobA, bob := newRoomTestAccount(ctx, t, tlsConfig)
	aliceJID, bobJID := bareJID(alice.account.JID), bareJID(bob.account.JID)
	var b [6]byte
	_, _ = rand.Read(b[:])
	room := "kagetest-" + hex.EncodeToString(b[:]) + "@conference.localhost"
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("alice creating the room: %v", err)
	}
	if err := bobA.JoinRoom(0, room, "bob", ""); err != nil {
		t.Fatalf("bob joining: %v", err)
	}
	if _, err := bobA.RoomAffiliations(0, room); err == nil {
		t.Error("bob, a participant, read the room's lists")
	}
	if err := aliceA.SetRoomAffiliation(0, room, bobJID, "admin"); err != nil {
		t.Fatalf("making bob an admin: %v", err)
	}
	if err := aliceA.SetRoomAffiliation(0, room, "spammer@localhost", "outcast"); err != nil {
		t.Fatalf("banning: %v", err)
	}
	eventually(t, 5*time.Second, "bob an admin", func() bool {
		st, _ := bob.room(room)
		return st.occupants["bob"].Affiliation == "admin"
	})
	list, err := aliceA.RoomAffiliations(0, room)
	if err != nil {
		t.Fatalf("alice reading the lists: %v", err)
	}
	got := map[string]string{}
	for _, a := range list {
		got[a.Address] = a.Affiliation
	}
	if got[aliceJID] != "owner" || got[bobJID] != "admin" || got["spammer@localhost"] != "outcast" {
		t.Errorf("lists = %v", got)
	}
	if err := bobA.SetRoomAffiliation(0, room, aliceJID, "member"); err == nil {
		t.Error("bob, an admin, made the owner a member")
	}
	if err := aliceA.SetRoomAffiliation(0, room, aliceJID, "none"); err == nil || err.Error() != "the room needs another owner first" {
		t.Errorf("the last owner stepping down = %v", err)
	}
}

// TestBookmarkNameKeptOnJoin checks joining a room again keeps the name
// its bookmark was given rather than the room's own (XEP-0402).
func TestBookmarkNameKeptOnJoin(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	aliceA, alice := newRoomTestAccount(ctx, t, tlsConfig)

	room, err := aliceA.CreateRoom(0, "Secret plans", "", false, nil)
	if err != nil {
		t.Fatalf("creating the group: %v", err)
	}
	client := alice.client.Load()
	if err := client.PublishBookmark(ctx, xmpp.Bookmark{Room: room, Name: "Ours", Nick: "alice", Autojoin: true}); err != nil {
		t.Fatal(err)
	}
	alice.syncBookmarks(ctx, aliceA.srv, 0, client)
	alice.updateRoom(room, func(st *roomState) { st.joined = false })
	if err := aliceA.JoinRoom(0, room, "alice", ""); err != nil {
		t.Fatalf("joining again: %v", err)
	}
	if st, _ := alice.room(room); st.name != "Ours" {
		t.Errorf("room named %q", st.name)
	}
	bookmarks, err := client.Bookmarks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bookmarks {
		if b.Room == room && b.Name != "Ours" {
			t.Errorf("bookmark named %q", b.Name)
		}
	}
}
