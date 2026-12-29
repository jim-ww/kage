package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

const testRoom = "room@muc.example.com"

// roomSession is an account in testRoom as "me".
func roomSession(t *testing.T) *accountSession {
	t.Helper()
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}
	s := &accountSession{account: config.Account{JID: "me@example.com"}, db: q}
	s.putRoom(testRoom, "Room", "me", "", true)
	s.persistRoom(context.Background(), testRoom)
	return s
}

// assignsStanzaIDs has testRoom say it assigns stanza-ids (XEP-0359).
func assignsStanzaIDs(s *accountSession) {
	s.updateRoom(testRoom, func(st *roomState) { st.info.StanzaIDs = true })
}

func roomHistory(t *testing.T, s *accountSession) []ui.Message {
	t.Helper()
	return loadHistory(context.Background(), s, testRoom, "Room")
}

// TestRoomMessageAuthors checks a room's messages are each by their nick,
// ours being "me", live and from storage alike.
func TestRoomMessageAuthors(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)

	for _, ev := range []xmpp.MessageEvent{
		{ID: "a", From: testRoom + "/bob", Body: "hi", Groupchat: true, SentAt: time.Unix(100, 0)},
		{ID: "b", From: testRoom + "/me", Body: "from my phone", Groupchat: true, SentAt: time.Unix(101, 0)},
	} {
		handleIncomingMessage(ctx, srv, 0, s, ev)
	}
	hist := roomHistory(t, s)
	want := []struct {
		author string
		me     bool
	}{{"bob", false}, {"me", true}}
	if len(hist) != len(want) {
		t.Fatalf("history = %+v", hist)
	}
	for i, w := range want {
		if hist[i].Author != w.author || hist[i].IsMe != w.me {
			t.Errorf("message %d: author %q me %v, want %q %v", i, hist[i].Author, hist[i].IsMe, w.author, w.me)
		}
	}
}

// TestPrivateMessageHasItsOwnChat checks a message an occupant sends us
// privately, and our answer from another device, go to a chat of their
// own, never into the room's for everyone to see.
func TestPrivateMessageHasItsOwnChat(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	carol := testRoom + "/carol"
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "p1", From: carol, Body: "psst", MUCPrivate: true, SentAt: time.Unix(100, 0)})
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "p2", From: s.account.JID + "/phone", To: carol, Outgoing: true, Body: "yes?", MUCPrivate: true, SentAt: time.Unix(101, 0)})

	if hist := roomHistory(t, s); len(hist) != 0 {
		t.Fatalf("private messages in the room's chat: %+v", hist)
	}
	if !s.isRoomPrivate(carol) || !s.hasChat(carol) {
		t.Fatal("no private chat with carol")
	}
	hist := loadHistory(ctx, s, carol, "carol")
	if len(hist) != 2 || hist[0].Author != "carol" || hist[0].IsMe || hist[1].Author != "me" || !hist[1].IsMe {
		t.Fatalf("private history = %+v", hist)
	}
	if mode := resolveEncryptionMode(ctx, s, carol); mode != "none" {
		t.Errorf("private chat encryption = %q", mode)
	}

	_, acct, err := connectAccountLocal(ctx, s.account, s.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, item := range acct.Chats {
		if c := item; c.Address == carol {
			found = c.PrivateRoom == testRoom && !c.Room
		}
	}
	if !found {
		t.Errorf("private chat not listed on load: %+v", acct.Chats)
	}

	s.forgetRoom(ctx, srv, 0, testRoom)
	if s.hasChat(carol) {
		t.Error("private chat kept after leaving its room")
	}
}

// TestPrivateMessageNotThroughUnknownRoom checks a private message through
// a room we're not in is dropped, not made a contact's chat.
func TestPrivateMessageNotThroughUnknownRoom(t *testing.T) {
	srv, _ := attachedClient(t)
	s := roomSession(t)
	handleIncomingMessage(context.Background(), srv, 0, s, xmpp.MessageEvent{ID: "p", From: "other@muc.example.com/bob", Body: "hi", MUCPrivate: true})
	if s.hasChat("other@muc.example.com") || s.hasChat("other@muc.example.com/bob") {
		t.Error("a chat was made for it")
	}
}

// TestRoomMessageNotFromUnknownRoom checks a groupchat message from a room
// we're not in is dropped, not made a chat.
func TestRoomMessageNotFromUnknownRoom(t *testing.T) {
	srv, _ := attachedClient(t)
	s := roomSession(t)
	handleIncomingMessage(context.Background(), srv, 0, s, xmpp.MessageEvent{
		ID: "x", From: "other@muc.example.com/bob", Body: "hi", Groupchat: true,
	})
	if s.inRoster("other@muc.example.com") {
		t.Error("a chat was made for a room we're not in")
	}
}

// TestRoomEchoDedupes checks our own message coming back from the room is
// not stored twice, but marks ours delivered and learns its stanza-id.
func TestRoomEchoDedupes(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	assignsStanzaIDs(s)
	if _, err := s.db.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: s.account.JID, Sent: true, IDAttr: nullString("mine"), Body: nullString("hello"),
		StanzaType: "groupchat", RosterJid: nullString(testRoom), Delay: 100,
	}); err != nil {
		t.Fatal(err)
	}
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{
		ID: "mine", From: testRoom + "/me", Body: "hello", Groupchat: true, RoomStanzaID: "s1",
	})
	hist := roomHistory(t, s)
	if len(hist) != 1 || !hist[0].Delivered {
		t.Fatalf("history = %+v", hist)
	}
	if ref := s.roomStanzaRef(ctx, testRoom, "mine"); ref != "s1" {
		t.Errorf("stanza ref = %q, want s1", ref)
	}
	if ref := s.roomStanzaID(ctx, testRoom, "unechoed"); ref != "" {
		t.Errorf("stanza-id of a message the room gave none = %q", ref)
	}
	if id := s.roomTargetID(ctx, testRoom, "s1"); id != "mine" {
		t.Errorf("target of s1 = %q, want mine", id)
	}
	if ref := s.retractRef(ctx, testRoom, "mine"); ref != "s1" {
		t.Errorf("retraction names %q, want the room's s1", ref)
	}
	if ref := s.retractRef(ctx, testRoom+"/bob", "mine"); ref != "mine" {
		t.Errorf("private retraction names %q, want our own id", ref)
	}
}

// TestRoomCorrectionOnlyBySender checks only a message's own sender can
// correct or retract it in a room, where everyone else's message is just
// as "received" as theirs.
func TestRoomCorrectionOnlyBySender(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: testRoom + "/bob", Body: "hi", Groupchat: true})

	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "c1", From: testRoom + "/mallory", Body: "bob is wrong", ReplaceID: "a", Groupchat: true})
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "r1", From: testRoom + "/mallory", RetractID: "a", Groupchat: true})
	if hist := roomHistory(t, s); hist[0].Content != "hi" || hist[0].Edited || hist[0].Retracted {
		t.Fatalf("someone else changed bob's message: %+v", hist[0])
	}

	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "c2", From: testRoom + "/bob", Body: "hello", ReplaceID: "a", Groupchat: true})
	if hist := roomHistory(t, s); hist[0].Content != "hello" || !hist[0].Edited {
		t.Errorf("bob's own correction not applied: %+v", hist[0])
	}
}

// TestRoomReactionsByOccupant checks reactions in a room count per occupant
// and find their message by the room's stanza-id.
func TestRoomReactionsByOccupant(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	assignsStanzaIDs(s)
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: testRoom + "/bob", Body: "hi", Groupchat: true, RoomStanzaID: "s1"})
	for _, from := range []string{"carol", "dave"} {
		handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{
			From: testRoom + "/" + from, ReactionTargetID: "s1", Reactions: []string{"👍"}, Groupchat: true,
		})
	}
	r := loadReactionsForMessage(ctx, s, testRoom, "a")
	if len(r) != 1 || r[0].Count != 2 || r[0].Mine {
		t.Errorf("reactions = %+v", r)
	}
}

func TestRoomPresence(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	answer := make(chan error, 1)
	s.updateRoom(testRoom, func(st *roomState) { st.waiters = append(st.waiters, answer) })

	s.handleRoomPresence(ctx, srv, 0, xmpp.RoomPresenceEvent{Room: testRoom, Nick: "bob", RealJID: "bob@example.com", Role: "participant", Available: true})
	s.handleRoomPresence(ctx, srv, 0, xmpp.RoomPresenceEvent{Room: testRoom, Nick: "me2", Role: "participant", Available: true, StatusCodes: []int{xmpp.MUCStatusSelf, xmpp.MUCStatusNickByRoom}})
	if err := <-answer; err != nil {
		t.Fatalf("join answered %v", err)
	}
	st, _ := s.room(testRoom)
	if !st.joined || st.nick != "me2" || len(st.occupants) != 2 || st.occupants["bob"].JID != "bob@example.com" {
		t.Fatalf("room = %+v", st)
	}

	s.handleRoomPresence(ctx, srv, 0, xmpp.RoomPresenceEvent{Room: testRoom, Nick: "bob"})
	s.handleRoomPresence(ctx, srv, 0, xmpp.RoomPresenceEvent{Room: testRoom, Nick: "me2", StatusCodes: []int{xmpp.MUCStatusSelf, xmpp.MUCStatusKicked}})
	st, _ = s.room(testRoom)
	if st.joined || st.joinErr != "kicked from the room" || len(st.occupants) != 0 {
		t.Errorf("after the kick: %+v", st)
	}
}

// TestRemovalReason checks why a room removed us reads right, a removal
// for a technical problem not as a kick (XEP-0045 §8.2, §10.9, §11.1).
func TestRemovalReason(t *testing.T) {
	for _, tc := range []struct {
		ev   xmpp.RoomPresenceEvent
		want string
	}{
		{xmpp.RoomPresenceEvent{}, ""},
		{xmpp.RoomPresenceEvent{StatusCodes: []int{xmpp.MUCStatusKicked}, Reason: "spam"}, "kicked from the room: spam"},
		{xmpp.RoomPresenceEvent{StatusCodes: []int{xmpp.MUCStatusBanned}}, "banned from the room"},
		{xmpp.RoomPresenceEvent{StatusCodes: []int{xmpp.MUCStatusKicked, xmpp.MUCStatusError}}, "disconnected from the room"},
		{xmpp.RoomPresenceEvent{Destroyed: true, Reason: "moved"}, "the room was destroyed: moved"},
	} {
		if got := removalReason(tc.ev); got != tc.want {
			t.Errorf("removalReason(%+v) = %q, want %q", tc.ev, got, tc.want)
		}
	}
}

// TestRoomRejoinOnError checks a room that removed us for a technical
// problem is rejoined, but not again right after (XEP-0045 §11.1).
func TestRoomRejoinOnError(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	s.updateRoom(testRoom, func(st *roomState) { st.joined = true })
	gone := xmpp.RoomPresenceEvent{Room: testRoom, Nick: "me", StatusCodes: []int{xmpp.MUCStatusSelf, xmpp.MUCStatusError}}
	s.handleRoomPresence(ctx, srv, 0, gone)
	st, _ := s.room(testRoom)
	first := st.rejoinedAt
	if first.IsZero() {
		t.Fatal("not rejoined")
	}
	s.handleRoomPresence(ctx, srv, 0, gone)
	if st, _ = s.room(testRoom); !st.rejoinedAt.Equal(first) {
		t.Error("rejoined again right after")
	}
}

// TestRoomJoinRefused checks a room's error presence answers the join.
func TestRoomJoinRefused(t *testing.T) {
	srv, _ := attachedClient(t)
	s := roomSession(t)
	answer := make(chan error, 1)
	s.updateRoom(testRoom, func(st *roomState) { st.waiters = append(st.waiters, answer) })
	if !s.handlePresenceError(srv, 0, xmpp.PresenceErrorEvent{From: testRoom + "/me", Condition: "conflict"}) {
		t.Fatal("not taken as the room's")
	}
	if err := <-answer; err == nil || err.Error() != "that nick is taken in the room" {
		t.Errorf("join answered %v", err)
	}
	if s.handlePresenceError(srv, 0, xmpp.PresenceErrorEvent{From: "bob@example.com/pc"}) {
		t.Error("a contact's error presence taken as a room's")
	}
}

// TestRoomEncryption checks a room is encrypted by default only when
// private, can be turned off there, and a private chat in one never is.
func TestRoomEncryption(t *testing.T) {
	ctx := context.Background()
	s := roomSession(t)
	if mode := resolveEncryptionMode(ctx, s, testRoom); mode != "none" {
		t.Errorf("open room's encryption = %q", mode)
	}
	s.updateRoom(testRoom, func(st *roomState) { st.info.MembersOnly, st.info.NonAnonymous = true, true })
	if mode := resolveEncryptionMode(ctx, s, testRoom); mode != "omemo-v1" {
		t.Errorf("private room's encryption = %q", mode)
	}
	if err := s.db.SetChatEncryptionMode(ctx, storage.SetChatEncryptionModeParams{AccountJid: s.account.JID, RosterJid: testRoom, Mode: "none"}); err != nil {
		t.Fatal(err)
	}
	if mode := resolveEncryptionMode(ctx, s, testRoom); mode != "none" {
		t.Errorf("private room turned off = %q", mode)
	}
	s.updateRoom(testRoom, func(st *roomState) { st.privates["bob"] = true })
	if mode := resolveEncryptionMode(ctx, s, testRoom+"/bob"); mode != "none" {
		t.Errorf("private chat's encryption = %q", mode)
	}
}

// TestRoomEncryptionNotTurnedOffByRoom: once a room was private, neither it
// saying otherwise nor not knowing sends anything unencrypted; the user
// choosing none does.
func TestRoomEncryptionNotTurnedOffByRoom(t *testing.T) {
	ctx := context.Background()
	s := roomSession(t)
	check := func(when, wantMode string, wantSend bool) {
		t.Helper()
		mode := resolveEncryptionMode(ctx, s, testRoom)
		if mode != wantMode {
			t.Errorf("%s: mode = %q, want %q", when, mode, wantMode)
		}
		if err := s.checkRoomEncryption(ctx, testRoom, mode); (err == nil) != wantSend {
			t.Errorf("%s: err = %v, want sending = %v", when, err, wantSend)
		}
	}
	check("nothing known", "none", false)
	s.setRoomInfo(ctx, testRoom, xmpp.RoomInfo{})
	check("an open room", "none", true)
	s.setRoomInfo(ctx, testRoom, xmpp.RoomInfo{MembersOnly: true, NonAnonymous: true})
	check("private", "omemo-v1", true)
	s.setRoomInfo(ctx, testRoom, xmpp.RoomInfo{MembersOnly: true})
	check("private no more", "omemo-v1", false)

	// After a restart, before the room has answered.
	s.updateRoom(testRoom, func(st *roomState) { st.info, st.infoKnown, st.infoCurrent = xmpp.RoomInfo{}, false, false })
	check("restarted", "omemo-v1", false)

	if err := s.db.SetChatEncryptionMode(ctx, storage.SetChatEncryptionModeParams{AccountJid: s.account.JID, RosterJid: testRoom, Mode: "none"}); err != nil {
		t.Fatal(err)
	}
	check("turned off", "none", true)
	s.setRoomInfo(ctx, testRoom, xmpp.RoomInfo{MembersOnly: true, NonAnonymous: true})
	check("turned off, private again", "none", true)
}

// TestRoomRecipients checks a room's message is encrypted for its members
// and everyone in it, once each, and not for us.
func TestRoomRecipients(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	s.updateRoom(testRoom, func(st *roomState) { st.members["carol@example.com"] = true })
	for _, ev := range []xmpp.RoomPresenceEvent{
		{Room: testRoom, Nick: "bob", RealJID: "bob@example.com", Affiliation: "member", Available: true},
		{Room: testRoom, Nick: "dave", RealJID: "dave@example.com", Affiliation: "none", Available: true},
		{Room: testRoom, Nick: "me", RealJID: "me@example.com", Affiliation: "owner", Available: true, StatusCodes: []int{xmpp.MUCStatusSelf}},
	} {
		s.handleRoomPresence(ctx, srv, 0, ev)
	}
	want := []string{"bob@example.com", "carol@example.com", "dave@example.com"}
	if got := s.roomRecipients(testRoom); !slices.Equal(got, want) {
		t.Errorf("recipients = %v, want %v", got, want)
	}
	// Bob left and was made a non-member: no longer one.
	s.handleRoomPresence(ctx, srv, 0, xmpp.RoomPresenceEvent{Room: testRoom, Nick: "bob", RealJID: "bob@example.com", Affiliation: "none"})
	if got := s.roomRecipients(testRoom); slices.Contains(got, "bob@example.com") {
		t.Errorf("recipients after bob's removal = %v", got)
	}
	if st, _ := s.room(testRoom); st.realJIDs["bob"] != "bob@example.com" {
		t.Error("bob's address forgotten: his earlier messages couldn't be decrypted")
	}
}

// TestRoomsLoadedAsChats checks stored rooms come back as room chats.
func TestRoomsLoadedAsChats(t *testing.T) {
	ctx := context.Background()
	s := roomSession(t)
	_, acct, err := connectAccountLocal(ctx, s.account, s.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(acct.Chats) != 1 {
		t.Fatalf("chats = %+v", acct.Chats)
	}
	chat := acct.Chats[0]
	if !chat.Room || chat.Address != testRoom || chat.Name != "Room" || chat.Nick != "me" || chat.EncryptionMode != "none" {
		t.Errorf("chat = %+v", chat)
	}
}

// TestRoomOccupantIDOutlivesNick checks that in a room stamping
// occupant-ids, a message is its sender's across a nick change, and not
// whoever takes their old nick.
func TestRoomOccupantIDOutlivesNick(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	s.updateRoom(testRoom, func(st *roomState) { st.info.OccupantID = true })
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: testRoom + "/bob", OccupantID: "occ-bob", Body: "hi", Groupchat: true})

	// Bob is now "robert"; mallory took "bob".
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "c1", From: testRoom + "/bob", OccupantID: "occ-mallory", Body: "forged", ReplaceID: "a", Groupchat: true})
	if hist := roomHistory(t, s); hist[0].Content != "hi" {
		t.Fatalf("bob's old nick corrected his message: %+v", hist[0])
	}
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "c2", From: testRoom + "/robert", OccupantID: "occ-bob", Body: "hello", ReplaceID: "a", Groupchat: true})
	if hist := roomHistory(t, s); hist[0].Content != "hello" {
		t.Errorf("bob's correction under his new nick not applied: %+v", hist[0])
	}

	// One reaction set per person, whatever their nick.
	for _, from := range []string{"bob", "robert"} {
		handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{From: testRoom + "/" + from, OccupantID: "occ-bob", ReactionTargetID: "a", Reactions: []string{"👍"}, Groupchat: true})
	}
	if r := loadReactionsForMessage(ctx, s, testRoom, "a"); len(r) != 1 || r[0].Count != 1 {
		t.Errorf("reactions = %+v", r)
	}
}

// TestRoomOwnByOccupantID checks our own message is known as ours by
// occupant-id, whatever nick it came under.
func TestRoomOwnByOccupantID(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	s.updateRoom(testRoom, func(st *roomState) { st.info.OccupantID, st.occupantID = true, "occ-me" })
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: testRoom + "/me-old", OccupantID: "occ-me", Body: "from my phone", Groupchat: true})
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "b", From: testRoom + "/me", OccupantID: "occ-other", Body: "not me", Groupchat: true})
	hist := roomHistory(t, s)
	if !hist[0].IsMe || hist[1].IsMe {
		t.Errorf("history = %+v", hist)
	}
}

// TestRoomSelfPingRejoins checks a room that no longer has us is joined
// again, and one that does, or can't tell, is left alone. Only silent
// rooms are asked, and none we asked for a new nick.
func TestRoomSelfPingRejoins(t *testing.T) {
	s := roomSession(t)
	for _, room := range []string{"quiet@muc.example.com", "gone@muc.example.com", "busy@muc.example.com", "renaming@muc.example.com"} {
		s.putRoom(room, "", "me", "", true)
	}
	for _, room := range s.roomAddrs() {
		s.updateRoom(room, func(st *roomState) { st.joined = true })
	}
	s.updateRoom("busy@muc.example.com", func(st *roomState) { st.heardAt = time.Now().Add(-time.Minute) })
	s.updateRoom("renaming@muc.example.com", func(st *roomState) { st.pendingNick = "new" })
	answers := map[string]xmpp.SelfPingResult{
		testRoom:                xmpp.StillJoined,
		"quiet@muc.example.com": xmpp.PingUnknown,
	}
	var pinged, rejoined []string
	s.checkRooms(context.Background(), func(_ context.Context, room, nick string) xmpp.SelfPingResult {
		pinged = append(pinged, room)
		if a, ok := answers[room]; ok {
			return a
		}
		return xmpp.NotJoined
	}, func(room string) { rejoined = append(rejoined, room) })
	slices.Sort(pinged)
	if want := []string{"gone@muc.example.com", "quiet@muc.example.com", testRoom}; !slices.Equal(pinged, want) {
		t.Errorf("pinged %v, want %v", pinged, want)
	}
	if len(rejoined) != 1 || rejoined[0] != "gone@muc.example.com" {
		t.Errorf("rejoined %v", rejoined)
	}
}

// TestRoomArchiveItems checks an item of a room's archive is stored as the
// live message would be, known by the room's id when it has none of its
// own, and only once.
func TestRoomArchiveItems(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	am := xmpp.ArchivedMessage{ArchiveID: "s1", From: testRoom + "/bob", Body: "earlier", SentAt: time.Unix(100, 0), OccupantID: "occ-bob"}
	msg, ok := roomMessage(ctx, srv, 0, s, roomArchiveEvent(am), true)
	if !ok || msg == nil || msg.ID != "s1" || msg.Author != "bob" {
		t.Fatalf("archived message = %+v", msg)
	}
	if again, _ := roomMessage(ctx, srv, 0, s, roomArchiveEvent(am), true); again != nil {
		t.Errorf("stored twice: %+v", again)
	}
	if ref, err := s.db.GetLatestRoomStanzaID(ctx, storage.GetLatestRoomStanzaIDParams{AccountJid: s.account.JID, RosterJid: nullString(testRoom)}); err != nil || ref.RoomStanzaID.String != "s1" || ref.Delay != 100 {
		t.Errorf("archive cursor = %+v, %v", ref, err)
	}
}

// TestPurgedRoomMessageStaysGone: a room's message erased here isn't stored
// again when the room gives it again, from its archive or as the history it
// sends on joining.
func TestPurgedRoomMessageStaysGone(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	a := &adapter{srv: srv, sessions: []*accountSession{s}}
	event := func(id string) xmpp.MessageEvent {
		return roomArchiveEvent(xmpp.ArchivedMessage{ID: id, ArchiveID: "of-" + id, From: testRoom + "/bob", Body: "regret", SentAt: time.Unix(100, 0)})
	}
	if msg, _ := roomMessage(ctx, srv, 0, s, event("m1"), true); msg == nil {
		t.Fatal("not stored at first")
	}
	if err := a.PurgeMessage(0, testRoom, "m1"); err != nil {
		t.Fatal(err)
	}
	for _, archived := range []bool{true, false} {
		if msg, _ := roomMessage(ctx, srv, 0, s, event("m1"), archived); msg != nil {
			t.Errorf("archived = %v: stored again", archived)
		}
	}
	if msg, _ := roomMessage(ctx, srv, 0, s, event("m2"), true); msg == nil {
		t.Error("another message isn't stored")
	}
}

func TestRoomRepliesToOwn(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: testRoom + "/bob", Body: "hi", Groupchat: true})
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "b", From: testRoom + "/me", Body: "mine", Groupchat: true})
	for id, want := range map[string]bool{"a": false, "b": true, "": false, "gone": false} {
		if got := s.repliesToOwn(ctx, testRoom, id); got != want {
			t.Errorf("repliesToOwn(%q) = %v, want %v", id, got, want)
		}
	}
}

// TestRoomTypingBroadcast checks an occupant's typing in a room reaches
// the TUI by nick, and our own, echoed back, doesn't.
func TestRoomTypingBroadcast(t *testing.T) {
	srv, events := attachedClient(t)
	s := roomSession(t)
	s.roomTyping(srv, 0, xmpp.ChatStateEvent{From: testRoom + "/me", State: xmpp.ChatStateComposing, Groupchat: true})
	s.roomTyping(srv, 0, xmpp.ChatStateEvent{From: testRoom + "/bob", State: xmpp.ChatStateComposing, Groupchat: true})
	select {
	case ev := <-events:
		if got, ok := ev.(ui.TypingMsg); !ok || got.From != testRoom || got.Nick != "bob" || !got.Typing {
			t.Fatalf("event = %#v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no typing broadcast")
	}
	select {
	case ev := <-events:
		t.Errorf("another event: %#v", ev)
	case <-time.After(100 * time.Millisecond):
	}
}

// TestRoomUnreadOnlyForUs checks a room's unread count grows only with
// what names us or replies to us.
func TestRoomUnreadOnlyForUs(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	resetUnreadBadge(t)
	unread := func() int {
		t.Helper()
		rows, err := s.db.ListChatUnread(ctx, s.account.JID)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.Rosterjid == testRoom {
				return int(r.Count)
			}
		}
		return 0
	}
	for _, ev := range []xmpp.MessageEvent{
		{ID: "a", From: testRoom + "/bob", Body: "chatter", Groupchat: true},
		{ID: "b", From: testRoom + "/me", Body: "mine", Groupchat: true},
		{ID: "c", From: testRoom + "/bob", Body: "me: look", Groupchat: true},
		{ID: "d", From: testRoom + "/bob", Body: "agreed", ReplyToID: "b", Groupchat: true},
	} {
		handleIncomingMessage(ctx, srv, 0, s, ev)
	}
	if got := unread(); got != 2 {
		t.Errorf("unread = %d, want 2", got)
	}
}

func TestRoomSlug(t *testing.T) {
	for name, want := range map[string]string{
		"Tea House":      "tea-house",
		"  Go, Rust & C": "go-rust-c",
		"Чай":            "",
	} {
		if got := roomSlug(name); got != want {
			t.Errorf("roomSlug(%q) = %q, want %q", name, got, want)
		}
	}
	if a, b := randomRoomLocalpart(), randomRoomLocalpart(); len(a) != 12 || a == b {
		t.Errorf("random localparts %q, %q", a, b)
	}
}

// TestRoomEncryptedFileIsAnAttachment checks an aesgcm:// link, all an
// encrypted file is, comes in as an attachment, in the room and in a
// private chat in it.
func TestRoomEncryptedFileIsAnAttachment(t *testing.T) {
	ctx := context.Background()
	srv, events := attachedClient(t)
	s := roomSession(t)
	const link = "aesgcm://upload.example.com/f/pic.png#00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff00112233"
	msg, _ := roomMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: testRoom + "/bob", Body: link, Groupchat: true}, true)
	if msg == nil || !slices.Equal(msg.Attachments, []string{link}) {
		t.Fatalf("room message = %+v", msg)
	}
	handlePrivateMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "b", From: testRoom + "/bob", Body: link, MUCPrivate: true})
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-events:
			if in, ok := ev.(ui.IncomingMessageMsg); ok {
				if !slices.Equal(in.Message.Attachments, []string{link}) {
					t.Fatalf("private message = %+v", in.Message)
				}
				return
			}
		case <-deadline:
			t.Fatal("no private message broadcast")
		}
	}
}

// TestRoomStanzaIDNotTrustedFromRoomWithout checks a stanza-id from a room
// that doesn't say it assigns them isn't taken as the room's: a sender
// could have made it up (XEP-0359 §6).
func TestRoomStanzaIDNotTrustedFromRoomWithout(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: testRoom + "/bob", Body: "hi", Groupchat: true, RoomStanzaID: "forged"})
	if id := s.roomTargetID(ctx, testRoom, "forged"); id == "a" {
		t.Error("took a stanza-id from a room that doesn't assign them")
	}
}

// TestRoomReceiptsByOccupant checks a delivery receipt from an occupant
// marks only the private message we sent them, never our room messages.
func TestRoomReceiptsByOccupant(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	carol := testRoom + "/carol"
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "r", From: testRoom + "/me", Body: "to all", Groupchat: true, SentAt: time.Unix(100, 0)})
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "p", From: s.account.JID + "/phone", To: carol, Outgoing: true, Body: "to carol", MUCPrivate: true, SentAt: time.Unix(101, 0)})

	dispatchEvent(ctx, srv, 0, s, xmpp.MessageDeliveredEvent{ID: "r", From: testRoom + "/bob"})
	dispatchEvent(ctx, srv, 0, s, xmpp.MessageDeliveredEvent{ID: "p", From: carol})

	if hist := roomHistory(t, s); len(hist) != 1 || hist[0].Delivered {
		t.Errorf("room history = %+v, want our message not delivered", hist)
	}
	if hist := loadHistory(ctx, s, carol, "carol"); len(hist) != 1 || !hist[0].Delivered {
		t.Errorf("private history = %+v, want our message delivered", hist)
	}
}

// TestCorrectionNotAcrossRejoin checks a nick that left and came back
// can't correct what was said under it before, in the room or privately:
// it may be someone else's now (XEP-0308 §7).
func TestCorrectionNotAcrossRejoin(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	bob := testRoom + "/bob"
	before, after := time.Now().Add(-time.Hour), time.Now().Add(time.Minute)
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: bob, Body: "hi", Groupchat: true, SentAt: before})
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "p", From: bob, Body: "psst", MUCPrivate: true, SentAt: before})

	s.handleRoomPresence(ctx, srv, 0, xmpp.RoomPresenceEvent{Room: testRoom, Nick: "bob", Role: "participant", Available: true})
	s.handleRoomPresence(ctx, srv, 0, xmpp.RoomPresenceEvent{Room: testRoom, Nick: "bob"})
	s.handleRoomPresence(ctx, srv, 0, xmpp.RoomPresenceEvent{Room: testRoom, Nick: "bob", Role: "participant", Available: true})
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "b", From: bob, Body: "back", Groupchat: true, SentAt: after})

	for _, ev := range []xmpp.MessageEvent{
		{ID: "c1", From: bob, Body: "not bob", ReplaceID: "a", Groupchat: true},
		{ID: "c2", From: bob, Body: "not bob", ReplaceID: "p", MUCPrivate: true},
		{ID: "c3", From: bob, Body: "back again", ReplaceID: "b", Groupchat: true},
		{ID: "r1", From: bob, RetractID: "p", MUCPrivate: true},
	} {
		handleIncomingMessage(ctx, srv, 0, s, ev)
	}
	hist := roomHistory(t, s)
	if len(hist) != 2 || hist[0].Edited || !hist[1].Edited {
		t.Errorf("room history = %+v, want only the message since the rejoin corrected", hist)
	}
	if priv := loadHistory(ctx, s, bob, "bob"); len(priv) != 1 || priv[0].Edited || priv[0].Retracted {
		t.Errorf("private history = %+v, want it untouched", priv)
	}
}

// TestRoomRetractionOfCorrection checks a retraction naming a correction
// by the room's stanza-id retracts the message it corrected (XEP-0424 §6).
func TestRoomRetractionOfCorrection(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	s.updateRoom(testRoom, func(st *roomState) { st.info.StanzaIDs, st.info.OccupantID = true, true })
	bob := testRoom + "/bob"
	for _, ev := range []xmpp.MessageEvent{
		{ID: "a", Body: "hi", RoomStanzaID: "sa"},
		{ID: "c", Body: "hello", ReplaceID: "a", RoomStanzaID: "sc"},
		{ID: "r", RetractID: "sc", RoomStanzaID: "sr"},
	} {
		ev.From, ev.OccupantID, ev.Groupchat, ev.SentAt = bob, "o-bob", true, time.Now()
		handleIncomingMessage(ctx, srv, 0, s, ev)
	}
	if hist := roomHistory(t, s); len(hist) != 1 || !hist[0].Retracted {
		t.Errorf("history = %+v, want bob's message retracted", hist)
	}
}

// TestRoomRetractionByOccupantID checks a retraction in a room that hides
// real JIDs is taken only by occupant-id, never by nick alone; in one that
// shows them, the nick will do (XEP-0424 §6).
func TestRoomRetractionByOccupantID(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		nonAnonymous, occupantID bool
		want                     bool
	}{
		{"semi-anonymous, by nick", false, false, false},
		{"semi-anonymous, by occupant-id", false, true, true},
		{"non-anonymous, by nick", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			srv, _ := attachedClient(t)
			s := roomSession(t)
			s.updateRoom(testRoom, func(st *roomState) { st.info.NonAnonymous, st.info.OccupantID = tc.nonAnonymous, tc.occupantID })
			for _, ev := range []xmpp.MessageEvent{{ID: "a", Body: "hi"}, {ID: "r", RetractID: "a"}} {
				ev.From, ev.OccupantID, ev.Groupchat, ev.SentAt = testRoom+"/bob", "o-bob", true, time.Now()
				handleIncomingMessage(ctx, srv, 0, s, ev)
			}
			if hist := roomHistory(t, s); len(hist) != 1 || hist[0].Retracted != tc.want {
				t.Errorf("history = %+v, want retracted %v", hist, tc.want)
			}
		})
	}
}

// TestRetractionWithinRoomLimit checks our message older than the room
// takes retractions of is told apart, in the room and privately through
// it (XEP-0424 §6.2).
func TestRetractionWithinRoomLimit(t *testing.T) {
	ctx := context.Background()
	s := roomSession(t)
	s.updateRoom(testRoom, func(st *roomState) { st.info.RetractMaxAge = time.Hour })
	for _, m := range []struct {
		id, chat string
		age      time.Duration
	}{
		{"fresh", testRoom, time.Minute},
		{"old", testRoom, 2 * time.Hour},
		{"old-private", testRoom + "/bob", 2 * time.Hour},
	} {
		if _, err := s.db.InsertMessage(ctx, storage.InsertMessageParams{
			AccountJid: s.account.JID, Sent: true, IDAttr: nullString(m.id), Body: nullString("hi"),
			StanzaType: "groupchat", RosterJid: nullString(m.chat), Delay: time.Now().Add(-m.age).Unix(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		chat, id string
		want     bool
	}{
		{testRoom, "fresh", false},
		{testRoom, "old", true},
		{testRoom + "/bob", "old-private", true},
		{"bob@example.com", "old", false},
	} {
		if limit, old := s.tooOldToRetract(ctx, tc.chat, tc.id); old != tc.want || (old && limit != time.Hour) {
			t.Errorf("%s in %s: too old %v (limit %v), want %v", tc.id, tc.chat, old, limit, tc.want)
		}
	}
}

// TestReplyAuthor checks a reply names who sent what it replies to, us
// included (XEP-0461 §3).
func TestReplyAuthor(t *testing.T) {
	ctx := context.Background()
	s := roomSession(t)
	s.updateRoom(testRoom, func(st *roomState) { st.privates["bob"] = true })
	for _, m := range []struct {
		chat, id, from string
		sent           bool
	}{
		{"bob@example.com", "his", "bob@example.com/phone", false},
		{"bob@example.com", "ours", "", true},
		{testRoom, "his", testRoom + "/bob", false},
		{testRoom, "ours", "", true},
		{testRoom + "/bob", "his", testRoom + "/bob", false},
		{testRoom + "/bob", "ours", "", true},
	} {
		if _, err := s.db.InsertMessage(ctx, storage.InsertMessageParams{
			AccountJid: s.account.JID, Sent: m.sent, IDAttr: nullString(m.id), FromAttr: nullString(m.from),
			Body: nullString("hi"), StanzaType: "chat", RosterJid: nullString(m.chat), Delay: 100,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ chat, id, want string }{
		{"bob@example.com", "his", "bob@example.com"},
		{"bob@example.com", "ours", "me@example.com"},
		{testRoom, "his", testRoom + "/bob"},
		{testRoom, "ours", testRoom + "/me"},
		{testRoom + "/bob", "his", testRoom + "/bob"},
		{testRoom + "/bob", "ours", testRoom + "/me"},
		{"bob@example.com", "unknown", ""},
	} {
		if got := s.replyAuthor(ctx, tc.chat, tc.id); got != tc.want {
			t.Errorf("replyAuthor(%s, %s) = %q, want %q", tc.chat, tc.id, got, tc.want)
		}
	}
}

// TestFormValues checks a new room is configured only with fields its form
// has (XEP-0045 §10.1.3).
func TestFormValues(t *testing.T) {
	form := []xmpp.FormField{{Var: "FORM_TYPE"}, {Var: "muc#roomconfig_roomname"}, {Var: "muc#roomconfig_membersonly"}}
	got := formValues(form, map[string]string{"muc#roomconfig_roomname": "Plans", "muc#roomconfig_whois": "anyone"})
	if len(got) != 1 || got["muc#roomconfig_roomname"] != "Plans" {
		t.Errorf("formValues = %v", got)
	}
}

// TestNickChangeLocked checks a room refusing a nick change as it takes
// only our reserved nick says so (XEP-0045 §7.6).
func TestNickChangeLocked(t *testing.T) {
	srv, _ := attachedClient(t)
	s := roomSession(t)
	answer := make(chan error, 1)
	s.updateRoom(testRoom, func(st *roomState) { st.joined, st.pendingNick, st.nickWaiter = true, "new", answer })
	s.handlePresenceError(srv, 0, xmpp.PresenceErrorEvent{From: testRoom + "/new", Condition: "not-acceptable"})
	if err := <-answer; !errors.Is(err, errNickLocked) {
		t.Errorf("nick change answered %v", err)
	}
}

// TestNewInvite checks an invitation is shown once, not for a room we're
// in (XEP-0249 §5), and only so many from strangers.
func TestNewInvite(t *testing.T) {
	s := &accountSession{}
	s.mutateRoster(func(entries map[string]rosterEntry) { entries["friend@example.com"] = rosterEntry{} })
	s.rooms.rooms = map[string]*roomState{"in@muc.example.com": {}}
	now := time.Now()
	invite := func(room, from string) xmpp.RoomInviteEvent {
		return xmpp.RoomInviteEvent{Room: room, From: from, Sender: from + "/phone"}
	}
	check := func(ev xmpp.RoomInviteEvent, at time.Time, want bool) {
		t.Helper()
		if got := s.newInvite(ev, at); got != want {
			t.Errorf("newInvite(%s from %s, +%v) = %v, want %v", ev.Room, ev.From, at.Sub(now), got, want)
		}
	}
	check(invite("in@muc.example.com", "a@example.com"), now, false)
	check(invite("new@muc.example.com", "a@example.com"), now, true)
	check(invite("new@muc.example.com", "a@example.com"), now.Add(time.Second), false)
	check(invite("new@muc.example.com", "b@example.com"), now.Add(time.Second), false)
	for i := range roomInviteLimit - 1 {
		check(invite(fmt.Sprintf("spam%d@muc.example.com", i), "a@example.com"), now.Add(time.Second), true)
	}
	check(invite("onemore@muc.example.com", "a@example.com"), now.Add(time.Second), false)
	check(invite("onemore@muc.example.com", "friend@example.com"), now.Add(time.Second), true)
	later := now.Add(roomInviteRepeat + time.Second)
	check(invite("new@muc.example.com", "a@example.com"), later, true)
	if len(s.rooms.invited) != 1 {
		t.Errorf("%d invitations remembered, want the last", len(s.rooms.invited))
	}
}

func TestRoomSettingsFieldTypes(t *testing.T) {
	fields := []xmpp.FormField{
		{Var: "FORM_TYPE", Type: "hidden", Values: []string{"http://jabber.org/protocol/muc#roomconfig"}},
		{Var: "untyped", Values: []string{"a"}},
		{Var: "future", Type: "text-fancy", Values: []string{"b"}},
		{Var: "admins", Type: "jid-multi"},
		{Var: "on", Type: "boolean", Values: []string{"true"}},
		{Var: "name", Type: "text-single", Desc: " Shown to everyone\n", Required: &struct{}{}},
	}
	var got []string
	for _, s := range roomSettings(fields) {
		got = append(got, fmt.Sprintf("%s=%s:%s %q %v", s.Var, s.Kind, s.Value, s.Desc, s.Required))
	}
	want := []string{`untyped=text:a "" false`, `future=text:b "" false`, `on=bool:1 "" false`, `name=text: "Shown to everyone" true`}
	if !slices.Equal(got, want) {
		t.Errorf("roomSettings = %v, want %v", got, want)
	}
}

// TestARosterPushForARoomLeavesItsChat checks a room's address on the
// roster (put there by a release without group chats) stays the room's
// chat when a roster push changes or removes it: no contact chat is
// broadcast for it, and its unread count is kept.
func TestARosterPushForARoomLeavesItsChat(t *testing.T) {
	ctx := context.Background()
	srv, events := attachedClient(t)
	s := roomSession(t)
	if _, err := s.db.BumpChatUnread(ctx, storage.BumpChatUnreadParams{
		AccountJid: s.account.JID, RosterJid: testRoom, Delta: 2,
	}); err != nil {
		t.Fatal(err)
	}

	s.handleRosterPush(ctx, srv, 0, xmpp.RosterPushEvent{JID: testRoom, Subscription: "none"})
	if !s.inRoster(testRoom) {
		t.Error("the room's roster entry isn't cached")
	}
	s.handleRosterPush(ctx, srv, 0, xmpp.RosterPushEvent{JID: testRoom, Removed: true})
	if s.inRoster(testRoom) {
		t.Error("the room's removed roster entry is still cached")
	}

	sentinel := ui.ChatRemovedMsg{Address: "sentinel@example.com"}
	broadcast(srv, sentinel)
	select {
	case ev := <-events:
		if ev != sentinel {
			t.Errorf("roster pushes for a room broadcast %#v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event arrived")
	}
	if n, err := s.db.GetChatUnread(ctx, storage.GetChatUnreadParams{
		AccountJid: s.account.JID, RosterJid: testRoom,
	}); err != nil || n != 2 {
		t.Errorf("the room's unread count = %d, %v; want 2", n, err)
	}
}

// TestOnlyASubscribedContactIsNoRoom checks joinRoom's refusal: a room's
// address on the roster with no subscription (put there by a release without
// group chats) can be joined, a contact sharing presence can't.
func TestOnlyASubscribedContactIsNoRoom(t *testing.T) {
	s := &accountSession{account: config.Account{JID: "me@example.com"}}
	s.mutateRoster(func(entries map[string]rosterEntry) {
		entries["none@muc.example.com"] = rosterEntry{Subs: "none"}
		entries["local@example.com"] = rosterEntry{}
		entries["asked@example.com"] = rosterEntry{Subs: "none", Ask: true}
		entries["to@example.com"] = rosterEntry{Subs: "to"}
		entries["from@example.com"] = rosterEntry{Subs: "from"}
		entries["both@example.com"] = rosterEntry{Subs: "both"}
	})
	for addr, want := range map[string]bool{
		"none@muc.example.com": false,
		"local@example.com":    false,
		"absent@example.com":   false,
		"asked@example.com":    true,
		"to@example.com":       true,
		"from@example.com":     true,
		"both@example.com":     true,
	} {
		if got := s.subscribed(addr); got != want {
			t.Errorf("subscribed(%s) = %v, want %v", addr, got, want)
		}
	}
}

// TestRoomModeration checks a moderator's retraction (XEP-0425) is taken
// only from the room itself, of a message named by the stanza-id the room
// gave it, whoever sent it (§3.1, §5).
func TestRoomModeration(t *testing.T) {
	for _, tc := range []struct {
		name, from, ref string
		want            bool
	}{
		{"from the room", testRoom, "sa", true},
		{"from an occupant", testRoom + "/mallory", "sa", false},
		{"by the sender's own id", testRoom, "a", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			srv, _ := attachedClient(t)
			s := roomSession(t)
			s.updateRoom(testRoom, func(st *roomState) { st.info.StanzaIDs = true })
			handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: testRoom + "/bob", Body: "spam", RoomStanzaID: "sa", Groupchat: true, SentAt: time.Now()})
			handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "m", From: tc.from, RetractID: tc.ref, Moderated: true, RoomStanzaID: "sm", Groupchat: true, SentAt: time.Now()})
			if hist := roomHistory(t, s); len(hist) != 1 || hist[0].Retracted != tc.want {
				t.Errorf("history = %+v, want retracted %v", hist, tc.want)
			}
		})
	}
}

// TestRoomCallMessagesIgnored: an occupant's call message rings nobody, nor
// is it logged as a call missed from the room.
func TestRoomCallMessagesIgnored(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	s.handleJingleMessage(ctx, srv, 0, xmpp.JingleMessageEvent{
		From: testRoom + "/bob", SID: "s1", Action: xmpp.JMIPropose, Media: "audio",
		Delayed: true, SentAt: time.Now().Add(-ringTimeout - time.Minute),
	})
	if s.currentCall() != nil {
		t.Error("ringing for a room")
	}
	if hist := roomHistory(t, s); len(hist) != 0 {
		t.Errorf("logged in the room: %+v", hist)
	}
}

// TestRoomNickTakenIsNotUs: in a room without occupant-ids, someone with our
// nick while we were away can't correct or retract our messages, nor passes
// for us where the room says who they are.
func TestRoomNickTakenIsNotUs(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	s := roomSession(t)
	s.updateRoom(testRoom, func(st *roomState) { st.info.NonAnonymous = true })
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: testRoom + "/me", Body: "mine", Groupchat: true, SentAt: time.Now()})

	forged := xmpp.MessageEvent{From: testRoom + "/me", Groupchat: true, SentAt: time.Now()}
	correction, retraction, message := forged, forged, forged
	correction.ID, correction.Body, correction.ReplaceID = "c", "forged", "a"
	retraction.ID, retraction.RetractID = "r", "a"
	message.ID, message.Body, message.RealJID = "m", "as you", "mallory@example.com"
	for _, ev := range []xmpp.MessageEvent{correction, retraction} {
		roomMessage(ctx, srv, 0, s, ev, true)
	}
	roomMessage(ctx, srv, 0, s, message, true)

	hist := roomHistory(t, s)
	if len(hist) != 2 || hist[0].Content != "mine" || hist[0].Retracted {
		t.Fatalf("history = %+v, want our message untouched", hist)
	}
	if hist[1].IsMe {
		t.Error("mallory's message is ours")
	}

	// Live, the nick is ours: a correction from another client of ours.
	correction.ID, correction.Body = "c2", "corrected"
	handleIncomingMessage(ctx, srv, 0, s, correction)
	if hist := roomHistory(t, s); hist[0].Content != "corrected" {
		t.Errorf("our own correction not applied: %+v", hist[0])
	}
}

// TestRoomNickAfterDisconnect: whoever has bob's nick once we're back can't
// correct what bob said before we were disconnected, or before kage started.
func TestRoomNickAfterDisconnect(t *testing.T) {
	ctx := context.Background()
	srv, _ := attachedClient(t)
	for name, away := range map[string]func(s *accountSession){
		"disconnected": func(s *accountSession) { s.roomsOffline(srv, 0) },
		"restarted": func(s *accountSession) {
			s.updateRoom(testRoom, func(st *roomState) {
				st.since = time.Now()
				clear(st.occupants)
			})
		},
		"there all along": func(*accountSession) {},
	} {
		t.Run(name, func(t *testing.T) {
			s := roomSession(t)
			bob := xmpp.RoomPresenceEvent{Room: testRoom, Nick: "bob", Affiliation: "none", Available: true}
			s.handleRoomPresence(ctx, srv, 0, bob)
			s.updateRoom(testRoom, func(st *roomState) { st.since = time.Now().Add(-time.Hour) })
			handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "a", From: testRoom + "/bob", Body: "hi", Groupchat: true, SentAt: time.Now().Add(-time.Minute)})
			away(s)
			s.handleRoomPresence(ctx, srv, 0, bob)
			handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{ID: "c", From: testRoom + "/bob", Body: "changed", ReplaceID: "a", Groupchat: true, SentAt: time.Now()})
			want := "hi"
			if name == "there all along" {
				want = "changed"
			}
			if hist := roomHistory(t, s); hist[0].Content != want {
				t.Errorf("message = %q, want %q", hist[0].Content, want)
			}
		})
	}
}

// TestRemovedMemberForgotten: someone no longer on the room's complete
// member list isn't encrypted for any more; one added while it was asked
// for, or left out of a partial one, still is.
func TestRemovedMemberForgotten(t *testing.T) {
	before := map[string]bool{"bob@example.com": true, "carol@example.com": true}
	st := &roomState{members: map[string]bool{"bob@example.com": true, "carol@example.com": true, "dave@example.com": true}}
	st.setMembers(before, []string{"bob@example.com"}, false)
	if !st.members["carol@example.com"] {
		t.Error("forgotten, though the list isn't complete")
	}
	st.setMembers(before, []string{"bob@example.com"}, true)
	if st.members["carol@example.com"] || !st.members["bob@example.com"] || !st.members["dave@example.com"] {
		t.Errorf("members = %v", st.members)
	}
}

// TestPrivateMessageWithoutMarker: a message from an occupant is theirs, not
// the room's, though it doesn't say it's private; so is its bounce.
func TestPrivateMessageWithoutMarker(t *testing.T) {
	ctx := context.Background()
	s := roomSession(t)
	handleIncomingMessage(ctx, nil, 0, s, xmpp.MessageEvent{ID: "p1", From: testRoom + "/bob", Body: "psst"})
	if h := roomHistory(t, s); len(h) != 0 {
		t.Errorf("in the room's chat: %+v", h)
	}
	private := testRoom + "/bob"
	if h := loadHistory(ctx, s, private, "bob"); len(h) != 1 || h[0].Content != "psst" {
		t.Fatalf("private chat = %+v", h)
	}
	if _, err := s.db.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: s.account.JID, Sent: true, ToAttr: nullString(private), IDAttr: nullString("mine"),
		StanzaType: "chat", RosterJid: nullString(private), Delay: 1, Body: nullString("hi"),
	}); err != nil {
		t.Fatal(err)
	}
	s.handleBounce(ctx, nil, 0, xmpp.MessageBouncedEvent{ID: "mine", From: private, Reason: "gone"})
	h := loadHistory(ctx, s, private, "bob")
	if i := slices.IndexFunc(h, func(m ui.Message) bool { return m.ID == "mine" }); i < 0 || !h[i].Failed {
		t.Errorf("bounced private message not marked: %+v", h)
	}
}
