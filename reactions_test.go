package main

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
)

// reactionSession is a session over a fresh store, with bob's message
// "his" in it.
func reactionSession(t *testing.T) (*accountSession, *ipc.Server) {
	t.Helper()
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := &accountSession{account: config.Account{JID: "me@example.com"}, db: q}
	srv := ipc.NewServer()
	handleIncomingMessage(context.Background(), srv, 0, s, xmpp.MessageEvent{
		ID: "his", From: "bob@example.com/pc", Body: "what bob said", SentAt: time.Now(),
	})
	return s, srv
}

// TestStartPreviewsReaction: a chat read from storage previews the reaction to
// its newest message, as it did when that came.
func TestStartPreviewsReaction(t *testing.T) {
	s, _ := reactionSession(t)
	if err := s.db.InsertReaction(t.Context(), storage.InsertReactionParams{
		AccountJid: s.account.JID, RosterJid: "bob@example.com", IDAttr: "his", FromJid: s.account.JID, Emoji: "👍",
	}); err != nil {
		t.Fatal(err)
	}
	if chat, _, _ := s.newChat(t.Context(), "bob@example.com", "", nil); chat.LastMessage != "reacted 👍" {
		t.Errorf("the preview is %q, want reacted 👍", chat.LastMessage)
	}
}

// TestOwnReactionFromAnotherDevice checks our reaction sent from another
// of our devices, live or from the archive, is taken as ours, not the
// contact's (XEP-0444 §4.1).
func TestOwnReactionFromAnotherDevice(t *testing.T) {
	ctx := context.Background()
	t.Run("carbon", func(t *testing.T) {
		s, srv := reactionSession(t)
		handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{
			ID: "r1", From: "me@example.com/phone", To: "bob@example.com", Outgoing: true,
			ReactionTargetID: "his", Reactions: []string{"👍"}, SentAt: time.Now(),
		})
		if got := loadReactionsForMessage(ctx, s, "bob@example.com", "his"); len(got) != 1 || !got[0].Mine {
			t.Errorf("reactions = %+v, want our 👍", got)
		}
	})
	t.Run("archive", func(t *testing.T) {
		s, srv := reactionSession(t)
		s.processMAMItem(ctx, srv, 0, "bob@example.com", "me@example.com", "bob", xmpp.ArchivedMessage{
			ArchiveID: "a1", ID: "r1", From: "me@example.com/phone", To: "bob@example.com",
			ReactionTargetID: "his", Reactions: []string{"👍"}, SentAt: time.Now(),
		}, &mamWalk{healed: map[omemolib.Device]bool{}})
		if got := loadReactionsForMessage(ctx, s, "bob@example.com", "his"); len(got) != 1 || !got[0].Mine {
			t.Errorf("reactions = %+v, want our 👍", got)
		}
	})
}

// TestReactionToCorrection checks a reaction naming a correction is taken
// as one to the message it corrected (XEP-0444 §4).
func TestReactionToCorrection(t *testing.T) {
	ctx := context.Background()
	s, srv := reactionSession(t)
	for _, ev := range []xmpp.MessageEvent{
		{ID: "c1", ReplaceID: "his", Body: "what bob meant"},
		{ID: "r1", ReactionTargetID: "c1", Reactions: []string{"👍"}},
	} {
		ev.From, ev.SentAt = "bob@example.com/pc", time.Now()
		handleIncomingMessage(ctx, srv, 0, s, ev)
	}
	if got := loadReactionsForMessage(ctx, s, "bob@example.com", "his"); len(got) != 1 || got[0].Emoji != "👍" {
		t.Errorf("reactions on the original = %+v, want bob's 👍", got)
	}
}

// TestDelayedReactionOlderThanTaken checks a reaction sent before the one
// already taken from the same sender is ignored, live or from the archive
// (XEP-0444 §4.1).
func TestDelayedReactionOlderThanTaken(t *testing.T) {
	ctx := context.Background()
	s, srv := reactionSession(t)
	now := time.Now()
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{
		ID: "r2", From: "bob@example.com/pc", ReactionTargetID: "his", Reactions: []string{"🎉"}, SentAt: now,
	})
	handleIncomingMessage(ctx, srv, 0, s, xmpp.MessageEvent{
		ID: "r1", From: "bob@example.com/pc", ReactionTargetID: "his", Reactions: []string{"👍"}, SentAt: now.Add(-time.Minute),
	})
	s.processMAMItem(ctx, srv, 0, "bob@example.com", "me@example.com", "bob", xmpp.ArchivedMessage{
		ArchiveID: "a0", ID: "r0", From: "bob@example.com/pc", To: "me@example.com",
		ReactionTargetID: "his", SentAt: now.Add(-time.Hour),
	}, &mamWalk{healed: map[omemolib.Device]bool{}})
	if got := loadReactionsForMessage(ctx, s, "bob@example.com", "his"); len(got) != 1 || got[0].Emoji != "🎉" {
		t.Errorf("reactions = %+v, want bob's latest, 🎉", got)
	}
}

// TestBouncedReactionReverted checks our reaction an error answers is put
// back as it was, unless we changed it since (XEP-0444 §3.3).
func TestBouncedReactionReverted(t *testing.T) {
	ctx := context.Background()
	s, srv := reactionSession(t)
	react := func(id string, emojis ...string) {
		prev := ownReactions(ctx, s, "bob@example.com", "his")
		if _, err := replaceReactions(ctx, s, "bob@example.com", "his", meReactorJID, emojis, time.Now()); err != nil {
			t.Fatal(err)
		}
		s.noteSentReaction(id, sentReaction{chat: "bob@example.com", target: "his", prev: prev, sent: emojis})
	}
	bounce := func(id string) {
		s.handleBounce(ctx, srv, 0, xmpp.MessageBouncedEvent{ID: id, From: "bob@example.com", Reason: "not-acceptable"})
	}
	react("r1", "👍")
	react("r2", "👍", "❤️")
	bounce("r2")
	if got := ownReactions(ctx, s, "bob@example.com", "his"); !sameReactions(got, []string{"👍"}) {
		t.Errorf("after the bounce: %v, want 👍 back alone", got)
	}
	react("r3", "🎉")
	bounce("r1")
	if got := ownReactions(ctx, s, "bob@example.com", "his"); !sameReactions(got, []string{"🎉"}) {
		t.Errorf("after an earlier one's bounce: %v, want 🎉 kept", got)
	}
}

// TestRoomReactionsByRealJID checks a room's reactions are each by the
// person who sent them, where the room says who: the next holder of a nick
// doesn't take over the reactions of the one before (XEP-0444 §4.1).
func TestRoomReactionsByRealJID(t *testing.T) {
	ctx := context.Background()
	s := roomSession(t)
	srv := ipc.NewServer()
	holds := func(nick, real string) {
		s.updateRoom(testRoom, func(st *roomState) {
			st.occupants[nick] = ui.Occupant{Nick: nick}
			st.realJIDs[nick] = real
		})
	}
	react := func(id, emoji string) {
		roomMessage(ctx, srv, 0, s, xmpp.MessageEvent{
			ID: id, From: testRoom + "/bob", Groupchat: true, ReactionTargetID: "m", Reactions: []string{emoji}, SentAt: time.Now(),
		}, false)
	}
	holds("bob", "bob@example.com")
	react("r1", "👍")
	holds("bob", "carol@example.com")
	react("r2", "🎉")
	if got := loadReactionsForMessage(ctx, s, testRoom, "m"); len(got) != 2 {
		t.Errorf("reactions = %+v, want bob's 👍 and carol's 🎉", got)
	}
}

// TestRoomReactionsAcrossNickHandover checks that in a room saying nothing
// but nicks, a nick's next holder doesn't take over the reactions of the
// one before, nor its present holder lose theirs (XEP-0444 §4.1).
func TestRoomReactionsAcrossNickHandover(t *testing.T) {
	ctx := context.Background()
	s := roomSession(t)
	srv := ipc.NewServer()
	react := func(id string, at time.Time, emojis ...string) {
		roomMessage(ctx, srv, 0, s, xmpp.MessageEvent{
			ID: id, From: testRoom + "/bob", Groupchat: true, ReactionTargetID: "m", Reactions: emojis, SentAt: at,
		}, false)
	}
	start := time.Now().Add(-time.Hour)
	react("r1", start, "👍")
	react("r2", start.Add(time.Minute), "👍", "❤️") // the same holder's update
	s.updateRoom(testRoom, func(st *roomState) { st.left["bob"] = start.Add(2 * time.Minute) })
	react("r3", start.Add(3*time.Minute), "🎉")
	react("r4", start.Add(4*time.Minute), "🎉", "👀") // the next holder's update
	got := map[string]int{}
	for _, r := range loadReactionsForMessage(ctx, s, testRoom, "m") {
		got[r.Emoji] = r.Count
	}
	if want := map[string]int{"👍": 1, "❤️": 1, "🎉": 1, "👀": 1}; !maps.Equal(got, want) {
		t.Errorf("reactions = %v, want %v", got, want)
	}
}

// TestRoomChatCarriesReactionLimits checks a room's chat says which
// reactions the room takes, for the TUI to offer only those.
func TestRoomChatCarriesReactionLimits(t *testing.T) {
	s := roomSession(t)
	s.updateRoom(testRoom, func(st *roomState) {
		st.info.MaxReactions, st.info.AllowedReactions = 1, []string{"❤️", "💜"}
	})
	chat, _, _ := s.newRoomChat(context.Background(), testRoom)
	if chat.MaxReactions != 1 || !slices.Equal(chat.AllowedReactions, []string{"❤️", "💜"}) {
		t.Errorf("MaxReactions %d, AllowedReactions %q; want the room's", chat.MaxReactions, chat.AllowedReactions)
	}
}

// TestAWindowsReactionsLoadAsEachMessages: a history window's reactions,
// loaded together, are each message's own, past one batch of IDs too.
func TestAWindowsReactionsLoadAsEachMessages(t *testing.T) {
	ctx := context.Background()
	s, _ := reactionSession(t)
	const chat = "bob@example.com"
	n := reactionsBatch + 20
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("m%04d", i)
		if i%7 == 0 {
			continue // none
		}
		for j, who := range []string{"bob@example.com", meReactorJID, "eve@example.com"}[:1+i%3] {
			for _, e := range []string{"👍", "🎉"}[:1+(i+j)%2] {
				if err := s.db.InsertReaction(ctx, storage.InsertReactionParams{AccountJid: s.account.JID, RosterJid: chat, IDAttr: ids[i], FromJid: who, Emoji: e}); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	got := loadReactionsForMessages(ctx, s, chat, ids)
	for _, id := range ids {
		if want := loadReactionsForMessage(ctx, s, chat, id); !slices.Equal(got[id], want) {
			t.Fatalf("%s: batched %+v, alone %+v", id, got[id], want)
		}
	}
}
