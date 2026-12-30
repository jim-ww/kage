package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jim-ww/kage/daemon"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

// roomState is one room (XEP-0045) the account is in, or trying to be.
type roomState struct {
	name, nick, password, subject string

	// bookmarked is set once the room was seen in our bookmarks
	// (XEP-0402): its bookmark gone, the room was left on another client.
	bookmarked bool

	// info is what the room said of itself, asked before each join.
	info xmpp.RoomInfo
	// occupantID is ours in the room (XEP-0421), "" if it stamps none.
	occupantID string

	joined    bool
	joinErr   string
	occupants map[string]ui.Occupant
	// left is when each nick was last seen leaving, or still there when
	// we left: whoever has it now may not be who had it before.
	left map[string]time.Time

	// infoKnown is set once the room has said what it is (info), infoCurrent
	// if it did when last asked.
	infoKnown, infoCurrent bool

	// privates are the nicks we have a private chat with (XEP-0045 §7.5).
	privates map[string]bool

	// since is when kage began following the room this run, enteredAt when
	// we last entered it: what was before, we didn't see.
	since, enteredAt time.Time

	// members are the room's owners, admins and members by bare JID, and
	// realJIDs every nick's bare JID seen this session, its occupant gone
	// or not: who an encrypted message is for, and from.
	members  map[string]bool
	realJIDs map[string]string

	// waiters are JoinRoom calls waiting for the room's answer.
	waiters []chan error

	// archiveFrom is where to read the room's archive on from, set before
	// joining: what comes in once we're in is newer than what was missed.
	// With no id it's its latest page; nil is nothing left to read.
	archiveFrom *mamCursor

	// pendingNick is the nick SetRoomNick asked the room for, nickWaiter
	// waiting for its answer.
	pendingNick string
	nickWaiter  chan error

	// creation is the configuration CreateRoom asked for the room it's
	// creating, until the room is created with it.
	creation *roomCreation

	// subjectID is the message SetRoomSubject sent, subjectWaiter waiting
	// for the room's answer: the new subject, or the message bounced.
	subjectID     string
	subjectWaiter chan error

	// rejoinedAt is when we last rejoined on being removed for a technical
	// problem, so a room doing that on every join isn't rejoined in a loop.
	rejoinedAt time.Time
	// heardAt is when the room last sent us something live: one that
	// isn't silent needs no self-ping.
	heardAt time.Time
}

// roomSet is an account's rooms by bare JID. Their chats sit beside the
// roster's, keyed the same way.
type roomSet struct {
	// persisting is held from reading a room to having stored it, so an
	// older state never overwrites a newer one.
	persisting sync.Mutex
	// archiveSyncs has each room's archive read by one syncRoomArchive at a
	// time.
	archiveSyncs chatLocks

	mu     sync.Mutex
	rooms  map[string]*roomState
	timers map[string]*time.Timer
	// invited is when each invitation to a room we're not in was last shown.
	invited map[string]time.Time
}

// roomInviteRepeat is how long a second invitation to a room goes
// unshown: a mediated and a direct one often both arrive (XEP-0249 §5).
const roomInviteRepeat = 10 * time.Minute

// roomInviteLimit is how many invitations not from a contact are shown per
// roomInviteRepeat: who sends them chooses the rooms and names in them.
const roomInviteLimit = 5

// newInvite reports whether the invitation ev arriving at now is worth
// showing: not to a room we're in, nor one shown not long ago, nor one of
// too many from strangers.
func (s *accountSession) newInvite(ev xmpp.RoomInviteEvent, now time.Time) bool {
	known := s.inRoster(bareJID(ev.Sender))
	s.rooms.mu.Lock()
	defer s.rooms.mu.Unlock()
	if _, ok := s.rooms.rooms[ev.Room]; ok {
		return false
	}
	maps.DeleteFunc(s.rooms.invited, func(_ string, at time.Time) bool { return now.Sub(at) >= roomInviteRepeat })
	if _, ok := s.rooms.invited[ev.Room]; ok || !known && len(s.rooms.invited) >= roomInviteLimit {
		return false
	}
	if s.rooms.invited == nil {
		s.rooms.invited = map[string]time.Time{}
	}
	s.rooms.invited[ev.Room] = now
	return true
}

// roomBroadcastDelay gathers a room's state changes into one broadcast:
// joining a busy room brings a presence per occupant.
const roomBroadcastDelay = 150 * time.Millisecond

// roomJoinTimeout is how long JoinRoom waits for the room to answer.
const roomJoinTimeout = 20 * time.Second

// roomInfoTimeout bounds asking a room what it is before joining it.
const roomInfoTimeout = 10 * time.Second

// trustsOccupantID reports whether st's room stamps occupant-ids, so one on
// a stanza from it is the room's and not something its sender made up.
func (st roomState) trustsOccupantID(id string) bool {
	return st.info.OccupantID && id != ""
}

// ownInRoom reports whether the stanza ev in st's room, archived or not, is
// from account, us: by occupant-id where the room stamps them (it outlives
// nick changes), else by the real JID the room gives, else by nick. sure is
// unset for one told by nick alone from before we were in: anyone could have
// had it then.
func (st roomState) ownInRoom(account string, ev xmpp.MessageEvent, archived bool) (own, sure bool) {
	if st.trustsOccupantID(ev.OccupantID) && st.occupantID != "" {
		return ev.OccupantID == st.occupantID, true
	}
	if ev.RealJID != "" {
		return bareJID(ev.RealJID) == bareJID(account), true
	}
	nick := resourcePart(ev.From)
	before := archived || !ev.SentAt.IsZero() && ev.SentAt.Before(st.enteredAt)
	return nick != "" && nick == st.nick, !before
}

// everyoneLeft forgets who's in the room, us not being there to see any
// more: whoever has a nick later may not be who had it.
func (st *roomState) everyoneLeft(now time.Time) {
	for nick := range st.occupants {
		st.left[nick] = now
	}
	clear(st.occupants)
}

// isRoom reports whether addr is one of the account's rooms.
func (s *accountSession) isRoom(addr string) bool {
	s.rooms.mu.Lock()
	defer s.rooms.mu.Unlock()
	_, ok := s.rooms.rooms[addr]
	return ok
}

// isPerson reports whether addr is known here to be someone's address, not a
// room's. What the server says of it proves nothing: taking a contact for a
// room would have what's written to them sent unencrypted.
func (s *accountSession) isPerson(ctx context.Context, addr string) bool {
	if addr == bareJID(s.account.JID) || s.subscribed(addr) {
		return true
	}
	known, err := s.db.HasPeerKeys(ctx, storage.HasPeerKeysParams{AccountJid: s.account.JID, PeerJid: addr})
	if err != nil {
		slog.Warn("looking up whether an address had keys", "jid", s.account.JID, "address", addr, "err", err)
		return true
	}
	return known
}

// hasChat reports whether addr has a chat row: a roster entry, a room or
// a private chat in one.
func (s *accountSession) hasChat(addr string) bool {
	return s.inRoster(addr) || s.isRoom(addr) || s.isRoomPrivate(addr)
}

// isRoomPrivate reports whether addr, an occupant JID, has a private chat.
func (s *accountSession) isRoomPrivate(addr string) bool {
	nick := resourcePart(addr)
	if nick == "" {
		return false
	}
	s.rooms.mu.Lock()
	defer s.rooms.mu.Unlock()
	st, ok := s.rooms.rooms[bareJID(addr)]
	return ok && st.privates[nick]
}

// room is a copy of addr's state, without its waiters.
func (s *accountSession) room(addr string) (roomState, bool) {
	s.rooms.mu.Lock()
	defer s.rooms.mu.Unlock()
	st, ok := s.rooms.rooms[addr]
	if !ok {
		return roomState{}, false
	}
	cp := *st
	cp.occupants = make(map[string]ui.Occupant, len(st.occupants))
	for k, v := range st.occupants {
		cp.occupants[k] = v
	}
	cp.privates = make(map[string]bool, len(st.privates))
	for k, v := range st.privates {
		cp.privates[k] = v
	}
	cp.members = maps.Clone(st.members)
	cp.realJIDs = maps.Clone(st.realJIDs)
	cp.left = maps.Clone(st.left)
	cp.waiters = nil
	return cp, true
}

// updateRoom runs fn on addr's state, reporting whether it's a room of ours.
func (s *accountSession) updateRoom(addr string, fn func(st *roomState)) bool {
	s.rooms.mu.Lock()
	defer s.rooms.mu.Unlock()
	st, ok := s.rooms.rooms[addr]
	if ok {
		fn(st)
	}
	return ok
}

// roomAddrs is every room's JID.
func (s *accountSession) roomAddrs() []string {
	s.rooms.mu.Lock()
	defer s.rooms.mu.Unlock()
	addrs := make([]string, 0, len(s.rooms.rooms))
	for addr := range s.rooms.rooms {
		addrs = append(addrs, addr)
	}
	slices.Sort(addrs)
	return addrs
}

// putRoom adds addr to the rooms in memory, or updates what it's joined as.
func (s *accountSession) putRoom(addr, name, nick, password string, bookmarked bool) {
	s.rooms.mu.Lock()
	defer s.rooms.mu.Unlock()
	if s.rooms.rooms == nil {
		s.rooms.rooms = map[string]*roomState{}
	}
	st, ok := s.rooms.rooms[addr]
	if !ok {
		st = &roomState{since: s.now(), occupants: map[string]ui.Occupant{}, left: map[string]time.Time{}, privates: map[string]bool{}, members: map[string]bool{}, realJIDs: map[string]string{}}
		s.rooms.rooms[addr] = st
	}
	st.name, st.nick, st.password, st.bookmarked = cmp.Or(name, st.name), nick, password, bookmarked
}

// bookmark is addr's room, st, as its bookmark.
func (st *roomState) bookmark(addr string) xmpp.Bookmark {
	return xmpp.Bookmark{Room: addr, Name: st.name, Nick: st.nick, Password: st.password, Autojoin: true}
}

// persistRoom stores addr's room as it is in memory.
func (s *accountSession) persistRoom(ctx context.Context, addr string) {
	s.rooms.persisting.Lock()
	defer s.rooms.persisting.Unlock()
	st, ok := s.room(addr)
	if !ok {
		return
	}
	from, fromAt := st.archiveFrom.columns()
	if err := s.db.UpsertRoom(ctx, storage.UpsertRoomParams{
		AccountJid: s.account.JID, Jid: addr, Name: st.name, Nick: st.nick, Password: st.password, Bookmarked: st.bookmarked, ArchiveFrom: from, ArchiveFromAt: fromAt,
	}); err != nil {
		slog.Warn("persisting room", "jid", s.account.JID, "room", addr, "err", err)
	}
}

// setArchiveFrom notes where addr's archive is to be read on from, stored
// with the room if it is: one being joined the first time isn't yet.
func (s *accountSession) setArchiveFrom(ctx context.Context, addr string, cursor *mamCursor) {
	s.rooms.persisting.Lock()
	defer s.rooms.persisting.Unlock()
	s.updateRoom(addr, func(st *roomState) { st.archiveFrom = cursor })
	from, fromAt := cursor.columns()
	if err := s.db.SetRoomArchiveFrom(ctx, storage.SetRoomArchiveFromParams{AccountJid: s.account.JID, Jid: addr, ArchiveFrom: from, ArchiveFromAt: fromAt}); err != nil {
		slog.Warn("persisting how far a room's archive is read", "jid", s.account.JID, "room", addr, "err", err)
	}
}

// columns is c as rooms.archiveFrom and archiveFromAt have it.
func (c *mamCursor) columns() (from sql.NullString, at int64) {
	if c == nil {
		return sql.NullString{}, 0
	}
	return sql.NullString{String: c.archiveID, Valid: true}, c.sentAt
}

// roomCursor is the cursor columns stored as from and at.
func roomCursor(from sql.NullString, at int64) *mamCursor {
	if !from.Valid {
		return nil
	}
	return &mamCursor{archiveID: from.String, sentAt: at}
}

// loadRooms puts the stored rooms in memory, returning them. The roster has
// to be loaded: a person stored as a room is left out.
func (s *accountSession) loadRooms(ctx context.Context) []storage.ListRoomsRow {
	rows, err := s.db.ListRooms(ctx, s.account.JID)
	if err != nil {
		slog.Warn("loading rooms", "jid", s.account.JID, "err", err)
		return nil
	}
	rows = slices.DeleteFunc(rows, func(r storage.ListRoomsRow) bool { return s.isPerson(ctx, r.Jid) })
	for _, r := range rows {
		s.putRoom(r.Jid, r.Name, r.Nick, r.Password, r.Bookmarked)
		s.updateRoom(r.Jid, func(st *roomState) {
			st.subject, st.archiveFrom = r.Subject, roomCursor(r.ArchiveFrom, r.ArchiveFromAt)
		})
	}
	privates, err := s.db.ListRoomPrivates(ctx, s.account.JID)
	if err != nil {
		slog.Warn("loading private chats in rooms", "jid", s.account.JID, "err", err)
	}
	for _, p := range privates {
		s.updateRoom(p.Room, func(st *roomState) { st.privates[p.Nick] = true })
	}
	return rows
}

// privateAddrs is every private chat's occupant JID, by room.
func (s *accountSession) privateAddrs() []string {
	var out []string
	for _, room := range s.roomAddrs() {
		st, _ := s.room(room)
		for nick := range st.privates {
			out = append(out, room+"/"+nick)
		}
	}
	slices.Sort(out)
	return out
}

// newPrivateChat is the private chat with occupant addr, with its latest
// page of history.
func (s *accountSession) newPrivateChat(ctx context.Context, addr string) (chat ui.Chat, hist []ui.Message, hasMore bool) {
	room, nick := bareJID(addr), resourcePart(addr)
	st, _ := s.room(room)
	chat, hist, hasMore = s.newChat(ctx, addr, nick+" · "+cmp.Or(st.name, room), nil)
	chat.PrivateRoom = room
	chat.EncryptionMode = "none"
	if o, in := st.occupants[nick]; in {
		chat.Presence = o.Presence
	}
	return chat, hist, hasMore
}

// ensurePrivateChat gives occupant addr a private chat, broadcast, if it
// has none yet.
func (s *accountSession) ensurePrivateChat(ctx context.Context, srv *ipc.Server, accountIdx int, addr string) {
	room, nick := bareJID(addr), resourcePart(addr)
	added := false
	s.updateRoom(room, func(st *roomState) {
		if !st.privates[nick] {
			st.privates[nick], added = true, true
		}
	})
	if !added {
		return
	}
	if err := s.db.UpsertRoomPrivate(ctx, storage.UpsertRoomPrivateParams{AccountJid: s.account.JID, Room: room, Nick: nick}); err != nil {
		slog.Warn("persisting private chat", "with", addr, "err", err)
	}
	chat, hist, hasMore := s.newPrivateChat(ctx, addr)
	broadcast(srv, ui.ChatAddedMsg{AccountIdx: accountIdx, Chat: chat, Messages: hist, HistoryMore: hasMore})
}

// newRoomChat is addr's chat row, with its latest page of history.
func (s *accountSession) newRoomChat(ctx context.Context, addr string) (chat ui.Chat, hist []ui.Message, hasMore bool) {
	st, _ := s.room(addr)
	chat, hist, hasMore = s.newChat(ctx, addr, st.name, nil)
	applyRoomState(&chat, st)
	return chat, hist, hasMore
}

// applyRoomState puts st on chat.
func applyRoomState(chat *ui.Chat, st roomState) {
	chat.Room = true
	chat.Nick, chat.Subject, chat.Joined, chat.JoinError = st.nick, st.subject, st.joined, st.joinErr
	chat.Occupants = sortedOccupants(st.occupants)
	chat.Private = st.info.Private()
	chat.MaxReactions, chat.AllowedReactions = st.info.MaxReactions, st.info.AllowedReactions
	chat.Moderation = st.info.Moderation
}

func sortedOccupants(m map[string]ui.Occupant) []ui.Occupant {
	out := make([]ui.Occupant, 0, len(m))
	for _, o := range m {
		out = append(out, o)
	}
	slices.SortFunc(out, func(a, b ui.Occupant) int {
		return cmp.Compare(strings.ToLower(a.Nick), strings.ToLower(b.Nick))
	})
	return out
}

// broadcastRoomChat tells attached clients about addr's chat (an upsert).
func (s *accountSession) broadcastRoomChat(ctx context.Context, srv *ipc.Server, accountIdx int, addr string) {
	chat, hist, hasMore := s.newRoomChat(ctx, addr)
	if unread, err := s.db.GetChatUnread(ctx, storage.GetChatUnreadParams{
		AccountJid: s.account.JID, RosterJid: addr,
	}); err == nil {
		chat.Unread = int(unread)
	}
	broadcast(srv, ui.ChatAddedMsg{AccountIdx: accountIdx, Chat: chat, Messages: hist, HistoryMore: hasMore})
}

// broadcastRoomState broadcasts addr's state soon, once for a burst of
// changes.
func (s *accountSession) broadcastRoomState(srv *ipc.Server, accountIdx int, addr string) {
	s.rooms.mu.Lock()
	defer s.rooms.mu.Unlock()
	if s.rooms.timers == nil {
		s.rooms.timers = map[string]*time.Timer{}
	}
	if _, pending := s.rooms.timers[addr]; pending {
		return
	}
	s.rooms.timers[addr] = time.AfterFunc(roomBroadcastDelay, func() {
		s.rooms.mu.Lock()
		delete(s.rooms.timers, addr)
		s.rooms.mu.Unlock()
		st, ok := s.room(addr)
		if !ok {
			return
		}
		broadcast(srv, ui.RoomStateMsg{
			AccountIdx: accountIdx,
			Room:       addr,
			Nick:       st.nick,
			Subject:    st.subject,
			Joined:     st.joined,
			JoinError:  st.joinErr,
			Occupants:  sortedOccupants(st.occupants),
			Private:    st.info.Private(),
			// What the room became decides what's sent to it.
			EncryptionMode:   s.roomEncryptionMode(context.Background(), addr),
			MaxReactions:     st.info.MaxReactions,
			AllowedReactions: st.info.AllowedReactions,
			Moderation:       st.info.Moderation,
		})
	})
}

// defaultNick is the nick a room is joined with when none was given: our
// JID's localpart.
func defaultNick(accountJID string) string {
	if at := strings.IndexByte(accountJID, '@'); at > 0 {
		return accountJID[:at]
	}
	return accountJID
}

// enterRooms joins every room on a new stream, then catches up with the
// bookmarks other clients changed meanwhile.
func enterRooms(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession) {
	client, err := s.liveClient()
	if err != nil {
		return
	}
	for _, addr := range s.roomAddrs() {
		s.sendJoin(ctx, srv, accountIdx, client, addr, false)
	}
	s.syncBookmarks(ctx, srv, accountIdx, client)
}

// sendJoin asks addr what it is, then to enter it, for the history since
// its newest stored message. Unless create, a room that doesn't exist (one
// destroyed since) isn't entered: that would make it again, empty.
func (s *accountSession) sendJoin(ctx context.Context, srv *ipc.Server, accountIdx int, client *xmpp.Client, addr string, create bool) {
	if _, ok := s.room(addr); !ok {
		return
	}
	infoCtx, cancel := context.WithTimeout(ctx, roomInfoTimeout)
	info, err := client.RoomInfo(infoCtx, addr)
	cancel()
	if se := (stanza.Error{}); !create && errors.As(err, &se) && se.Condition == stanza.ItemNotFound {
		slog.Warn("not joining a room that no longer exists", "jid", s.account.JID, "room", addr)
		s.updateRoom(addr, func(st *roomState) {
			st.joined, st.joinErr = false, errRoomGone.Error()
			st.everyoneLeft(s.now())
		})
		s.broadcastRoomState(srv, accountIdx, addr)
		go s.flushQueued(ctx)
		return
	}
	if err != nil {
		// A room our join is about to create has nothing to say yet. Of one
		// known before, what it said then stands until it's asked again.
		slog.Debug("asking room what it is", "jid", s.account.JID, "room", addr, "err", err)
		s.updateRoom(addr, func(st *roomState) { st.infoCurrent = false })
	} else {
		s.setRoomInfo(ctx, addr, info)
	}
	st, ok := s.room(addr)
	if !ok {
		return
	}
	var since time.Time
	if latest, err := s.db.GetLatestMessageDelay(ctx, storage.GetLatestMessageDelayParams{
		AccountJid: s.account.JID, RosterJid: nullString(addr),
	}); err == nil && latest > 0 {
		since = time.Unix(latest, 0)
	}
	if st.archiveFrom == nil {
		latest, err := s.db.GetLatestRoomStanzaID(ctx, storage.GetLatestRoomStanzaIDParams{
			AccountJid: s.account.JID, RosterJid: nullString(addr),
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("finding a room's newest message", "jid", s.account.JID, "room", addr, "err", err)
		}
		s.setArchiveFrom(ctx, addr, &mamCursor{archiveID: latest.RoomStanzaID.String, sentAt: latest.Delay})
	}
	s.updateRoom(addr, func(st *roomState) {
		st.joined, st.joinErr = false, ""
		st.everyoneLeft(s.now())
	})
	slog.Debug("joining room", "jid", s.account.JID, "room", addr, "nick", st.nick, "since", since)
	// A room with an archive is read from it once in (see syncRoomArchive),
	// all of what was missed rather than a few of the latest.
	opts := xmpp.JoinOptions{Password: st.password, Show: presenceShow(s.status()), Since: since, NoHistory: st.info.MAM}
	if err := client.JoinRoom(ctx, addr, st.nick, opts); err != nil {
		slog.Warn("joining room", "jid", s.account.JID, "room", addr, "err", err)
		s.updateRoom(addr, func(st *roomState) { st.joinErr = err.Error() })
	}
	s.broadcastRoomState(srv, accountIdx, addr)
}

// errRoomGone is a room we were in that doesn't exist anymore.
var errRoomGone = errors.New("the room no longer exists")

// roomsOffline marks every room left, the stream having ended.
func (s *accountSession) roomsOffline(srv *ipc.Server, accountIdx int) {
	for _, addr := range s.roomAddrs() {
		var waiters []chan error
		s.updateRoom(addr, func(st *roomState) {
			st.joined, st.joinErr = false, ""
			st.everyoneLeft(s.now())
			waiters, st.waiters = st.waiters, nil
		})
		for _, w := range waiters {
			w <- errors.New("disconnected")
		}
		s.broadcastRoomState(srv, accountIdx, addr)
	}
}

// syncBookmarks makes the rooms match our bookmarks (XEP-0402): joins those
// another client added, leaves those it removed.
func (s *accountSession) syncBookmarks(ctx context.Context, srv *ipc.Server, accountIdx int, client *xmpp.Client) {
	bookmarks, err := client.Bookmarks(ctx)
	if err != nil {
		slog.Warn("fetching bookmarks", "jid", s.account.JID, "err", err)
		return
	}
	bookmarks = s.importLegacyBookmarks(ctx, client, bookmarks)
	listed := map[string]bool{}
	for _, b := range bookmarks {
		st, known := s.room(b.Room)
		if !b.Autojoin {
			continue
		}
		listed[b.Room] = true
		if known {
			if !st.bookmarked || (b.Name != "" && b.Name != st.name) {
				s.putRoom(b.Room, b.Name, st.nick, st.password, true)
				s.persistRoom(ctx, b.Room)
				if b.Name != st.name {
					s.broadcastRoomChat(ctx, srv, accountIdx, b.Room)
				}
			}
			continue
		}
		if s.isPerson(ctx, b.Room) {
			slog.Warn("not joining a person bookmarked as a room", "jid", s.account.JID, "address", b.Room)
			broadcast(srv, ui.NoticeMsg{Text: b.Room + " is a person, but your bookmarks have them as a group chat: not joined"})
			continue
		}
		slog.Debug("joining a room bookmarked elsewhere", "jid", s.account.JID, "room", b.Room)
		s.putRoom(b.Room, b.Name, cmp.Or(b.Nick, defaultNick(s.account.JID)), b.Password, true)
		s.persistRoom(ctx, b.Room)
		s.broadcastRoomChat(ctx, srv, accountIdx, b.Room)
		s.sendJoin(ctx, srv, accountIdx, client, b.Room, false)
	}
	for _, addr := range s.roomAddrs() {
		if st, ok := s.room(addr); ok && st.bookmarked && !listed[addr] {
			slog.Debug("leaving a room unbookmarked elsewhere", "jid", s.account.JID, "room", addr)
			if err := client.LeaveRoom(ctx, addr, st.nick); err != nil {
				slog.Warn("leaving room", "room", addr, "err", err)
			}
			s.forgetRoom(ctx, srv, accountIdx, addr)
		}
	}
}

// importLegacyBookmarks adds to bookmarks the rooms to join only our
// legacy bookmarks (XEP-0048) have, an older client's, publishing them
// beside the rest. One we had bookmarked was unbookmarked elsewhere, on a
// server keeping the two apart: it's dropped from there too.
func (s *accountSession) importLegacyBookmarks(ctx context.Context, client *xmpp.Client, bookmarks []xmpp.Bookmark) []xmpp.Bookmark {
	legacy, err := client.LegacyBookmarks(ctx)
	if err != nil {
		slog.Debug("fetching legacy bookmarks", "jid", s.account.JID, "err", err)
		return bookmarks
	}
	for _, b := range legacy {
		if !b.Autojoin || slices.ContainsFunc(bookmarks, func(have xmpp.Bookmark) bool { return have.Room == b.Room }) {
			continue
		}
		if st, ok := s.room(b.Room); ok && st.bookmarked {
			if err := client.RemoveLegacyBookmark(ctx, b.Room); err != nil {
				slog.Warn("removing legacy room bookmark", "room", b.Room, "err", err)
			}
			continue
		}
		if s.isPerson(ctx, b.Room) {
			bookmarks = append(bookmarks, b) // for syncBookmarks to refuse
			continue
		}
		slog.Debug("importing a legacy room bookmark", "jid", s.account.JID, "room", b.Room)
		if err := client.PublishBookmark(ctx, b); err != nil {
			slog.Warn("publishing an imported room bookmark", "room", b.Room, "err", err)
		}
		bookmarks = append(bookmarks, b)
	}
	return bookmarks
}

// forgetRoom drops addr's room and chat; its history stays.
func (s *accountSession) forgetRoom(ctx context.Context, srv *ipc.Server, accountIdx int, addr string) {
	s.rooms.mu.Lock()
	st := s.rooms.rooms[addr]
	delete(s.rooms.rooms, addr)
	s.rooms.mu.Unlock()
	if st != nil {
		for _, w := range st.waiters {
			w <- errors.New("left the room")
		}
	}
	s.rooms.persisting.Lock()
	err := s.db.DeleteRoom(ctx, storage.DeleteRoomParams{AccountJid: s.account.JID, Jid: addr})
	s.rooms.persisting.Unlock()
	if err != nil {
		slog.Warn("deleting room", "room", addr, "err", err)
	}
	forgetChat(ctx, s.db, s.account.JID, addr)
	broadcast(srv, ui.ChatRemovedMsg{AccountIdx: accountIdx, Address: addr})
	// Private chats go through the room, gone with it.
	if st != nil {
		if err := s.db.DeleteRoomPrivates(ctx, storage.DeleteRoomPrivatesParams{AccountJid: s.account.JID, Room: addr}); err != nil {
			slog.Warn("deleting private chats", "room", addr, "err", err)
		}
		for nick := range st.privates {
			forgetChat(ctx, s.db, s.account.JID, addr+"/"+nick)
			broadcast(srv, ui.ChatRemovedMsg{AccountIdx: accountIdx, Address: addr + "/" + nick})
		}
	}
}

// handleRoomPresence applies an occupant's presence to their room.
func (s *accountSession) handleRoomPresence(ctx context.Context, srv *ipc.Server, accountIdx int, ev xmpp.RoomPresenceEvent) {
	var waiters []chan error
	var failure error
	var entered, created, renamed, unknown, catchUp, private, rejoin bool
	var creation *roomCreation
	ok := s.updateRoom(ev.Room, func(st *roomState) {
		st.heardAt = s.now()
		self := ev.Has(xmpp.MUCStatusSelf) || ev.Nick == st.nick
		if ev.RealJID != "" {
			st.realJIDs[ev.Nick] = ev.RealJID
			switch ev.Affiliation {
			case "owner", "admin", "member":
				st.members[ev.RealJID] = true
			case "none", "outcast":
				delete(st.members, ev.RealJID)
			}
		}
		if ev.Available {
			if ev.RealJID == "" {
				delete(st.realJIDs, ev.Nick) // whoever had the nick before
			}
			st.occupants[ev.Nick] = ui.Occupant{
				Nick: ev.Nick, JID: ev.RealJID, Affiliation: ev.Affiliation, Role: ev.Role,
				Presence: presenceFromShow(ev.Show),
			}
			if !self {
				return
			}
			renamed = st.nick != ev.Nick
			st.nick, st.occupantID = ev.Nick, ev.OccupantID
			if st.nickWaiter != nil && ev.Nick == st.pendingNick {
				st.nickWaiter <- nil
				st.nickWaiter, st.pendingNick = nil, ""
			}
			created = ev.Has(xmpp.MUCStatusCreated)
			creation, st.creation = st.creation, nil
			if !st.joined {
				entered = true
				st.joined, st.joinErr, st.enteredAt = true, "", s.now()
				waiters, st.waiters = st.waiters, nil
				unknown = !st.infoCurrent
				catchUp = st.info.MAM
				private = st.info.Private()
			}
			return
		}
		delete(st.occupants, ev.Nick)
		if !self {
			st.left[ev.Nick] = s.now()
			return
		}
		if ev.Has(xmpp.MUCStatusNickChanged) && ev.NewNick != "" {
			st.nick, renamed = ev.NewNick, true
			return
		}
		st.joined = false
		st.joinErr = removalReason(ev)
		// Not by anyone's doing: back in (XEP-0045 §11.1).
		if ev.Has(xmpp.MUCStatusError) && !ev.Destroyed && s.now().Sub(st.rejoinedAt) > roomSelfPingInterval {
			st.rejoinedAt, rejoin = s.now(), true
		}
		st.everyoneLeft(s.now())
		failure = errors.New(cmp.Or(st.joinErr, "left the room"))
		waiters, st.waiters = st.waiters, nil
	})
	if !ok {
		return
	}
	for _, w := range waiters {
		w <- failure
	}
	if renamed {
		s.persistRoom(ctx, ev.Room)
	}
	if rejoin {
		go func() {
			if client, err := s.liveClient(); err == nil {
				slog.Warn("the room dropped us; rejoining", "jid", s.account.JID, "room", ev.Room)
				s.sendJoin(ctx, srv, accountIdx, client, ev.Room, false)
			}
		}()
	}
	if private {
		go func() {
			if client, err := s.liveClient(); err == nil {
				s.refreshRoomMembers(ctx, client, ev.Room)
			}
			// Now known whom to encrypt what's queued for.
			s.flushQueued(ctx)
		}()
	} else if (entered && (!unknown || catchUp)) || (failure != nil && !rejoin) {
		go s.flushQueued(ctx)
	}
	if creation != nil && !created {
		creation.done <- fmt.Errorf("%s already exists", ev.Room)
	}
	if created {
		go func() {
			client, err := s.liveClient()
			if err != nil {
				if creation != nil {
					creation.done <- err
				}
				return
			}
			if creation != nil {
				slog.Debug("created room; configuring it", "jid", s.account.JID, "room", ev.Room)
				// Its form asked for first (XEP-0045 §10.1.3).
				var form []xmpp.FormField
				if form, err = client.RoomConfig(ctx, ev.Room); err == nil {
					err = client.SetRoomConfig(ctx, ev.Room, formValues(form, creation.config))
				}
			} else {
				slog.Debug("created room; accepting its default configuration", "jid", s.account.JID, "room", ev.Room)
				err = client.ConfigureInstantRoom(ctx, ev.Room)
			}
			if err != nil {
				slog.Warn("configuring new room", "room", ev.Room, "err", err)
			}
			// Before it existed, it had nothing to say of itself.
			s.refreshRoomInfo(ctx, client, ev.Room)
			s.broadcastRoomState(srv, accountIdx, ev.Room)
			if creation != nil {
				creation.done <- err
			}
		}()
	} else if catchUp {
		go func() {
			if client, err := s.liveClient(); err == nil {
				s.syncRoomArchive(ctx, srv, accountIdx, client, ev.Room)
			}
		}()
	} else if unknown {
		go func() {
			if client, err := s.liveClient(); err == nil {
				s.refreshRoomInfo(ctx, client, ev.Room)
			}
			s.flushQueued(ctx)
		}()
	}
	s.broadcastRoomState(srv, accountIdx, ev.Room)
}

// formValues is those of values whose field is in form.
func formValues(form []xmpp.FormField, values map[string]string) map[string]string {
	out := make(map[string]string, len(values))
	for _, f := range form {
		if v, ok := values[f.Var]; ok {
			out[f.Var] = v
		}
	}
	return out
}

// setRoomInfo takes what room says it is. One found private has encryption
// as its chat's setting from then on, unless the user chose otherwise: the
// room (or a lookup failing) can't turn it off, only the user.
func (s *accountSession) setRoomInfo(ctx context.Context, room string, info xmpp.RoomInfo) {
	s.updateRoom(room, func(st *roomState) { st.info, st.infoCurrent, st.infoKnown = info, true, true })
	if !info.Private() || s.roomEncryptionSetting(ctx, room) != "" {
		return
	}
	if err := s.db.SetChatEncryptionMode(ctx, storage.SetChatEncryptionModeParams{AccountJid: s.account.JID, RosterJid: room, Mode: "omemo-v1"}); err != nil {
		slog.Warn("storing a private room's encryption", "jid", s.account.JID, "room", room, "err", err)
	}
}

// refreshRoomInfo asks room what it is again.
func (s *accountSession) refreshRoomInfo(ctx context.Context, client *xmpp.Client, room string) {
	ctx, cancel := context.WithTimeout(ctx, roomInfoTimeout)
	defer cancel()
	info, err := client.RoomInfo(ctx, room)
	if err != nil {
		slog.Warn("asking room what it is", "room", room, "err", err)
		return
	}
	s.setRoomInfo(ctx, room, info)
	if st, _ := s.room(room); st.joined && info.Private() {
		s.refreshRoomMembers(ctx, client, room)
	}
}

// setMembers has members be the room's. If that's complete, those of before,
// what was known on asking, not among them were removed while we weren't
// there to see it.
func (st *roomState) setMembers(before map[string]bool, members []string, complete bool) {
	if complete {
		for m := range before {
			delete(st.members, m)
		}
	}
	for _, m := range members {
		st.members[m] = true
	}
}

// refreshRoomMembers reads who's affiliated with room, whom its encrypted
// messages are for whether they're in it or not.
func (s *accountSession) refreshRoomMembers(ctx context.Context, client *xmpp.Client, room string) {
	ctx, cancel := context.WithTimeout(ctx, roomInfoTimeout)
	defer cancel()
	before, _ := s.room(room)
	members, complete, err := client.RoomMembers(ctx, room)
	if err != nil {
		// The room may keep its member list to its admins: who's in it, and
		// who was seen in it, is what's left.
		slog.Debug("reading room members", "room", room, "err", err)
		return
	}
	s.updateRoom(room, func(st *roomState) { st.setMembers(before.members, members, complete) })
}

// roomRecipients is whom a message encrypted for room is for: its members
// and everyone in it, but us.
func (s *accountSession) roomRecipients(room string) []string {
	st, _ := s.room(room)
	set := maps.Clone(st.members)
	for _, o := range st.occupants {
		if o.JID != "" {
			set[o.JID] = true
		}
	}
	delete(set, bareJID(s.account.JID))
	return slices.Sorted(maps.Keys(set))
}

// roomEncryptionSetting is the encryption stored for room's chat, "" for
// none: the user never chose any, nor was the room ever private.
func (s *accountSession) roomEncryptionSetting(ctx context.Context, room string) string {
	mode, err := s.db.GetChatEncryptionMode(ctx, storage.GetChatEncryptionModeParams{AccountJid: s.account.JID, RosterJid: room})
	if err != nil {
		return ""
	}
	return mode
}

// roomEncryptionMode is room's outgoing encryption: legacy OMEMO, what
// group chats use everywhere, by default in a room that is private
// (members-only, showing real JIDs), or once was; else none.
func (s *accountSession) roomEncryptionMode(ctx context.Context, room string) string {
	switch s.roomEncryptionSetting(ctx, room) {
	case "none":
		return "none"
	case "":
		if st, _ := s.room(room); !st.info.Private() {
			return "none"
		}
	}
	return "omemo-v1"
}

// checkRoomEncryption refuses what would be sent to room with encryption
// mode if it can't be as the user expects: encrypted, in a room that isn't
// private (any more), or unencrypted, in one that hasn't said what it is.
func (s *accountSession) checkRoomEncryption(ctx context.Context, room, mode string) error {
	st, _ := s.room(room)
	switch {
	case mode != "none" && st.infoKnown && !st.info.Private():
		return errors.New("this room was private and isn't any more, so it can't be encrypted: choose none as its encryption to send anyway")
	case !st.infoKnown && (mode != "none" || s.roomEncryptionSetting(ctx, room) == ""):
		return errors.New("the room hasn't said yet whether it's private: not sent, try again in a moment")
	}
	return nil
}

// decryptRoomMessage decrypts an encrypted message in room, from the
// sender's real JID: their presence says it, or the room's archive. Failing
// that, the body says why. keyTransport is set for one with no content; for
// untrusted, see checkSenderTrust.
func (s *accountSession) decryptRoomMessage(ctx context.Context, room string, st roomState, ev xmpp.MessageEvent, own bool) (content xmpp.EnvelopeContent, untrusted string, failed, keyTransport bool) {
	fail := func(why string) (xmpp.EnvelopeContent, string, bool, bool) {
		return xmpp.EnvelopeContent{Body: "[message could not be decrypted: " + why + "]"}, "", true, false
	}
	sender := cmp.Or(ev.RealJID, st.realJIDs[resourcePart(ev.From)])
	// Told by a nick alone from before we were in, it may have been someone
	// else's then: worth trying, but a failure says nothing of them.
	guessed := !own && ev.RealJID == "" && !ev.SentAt.IsZero() && ev.SentAt.Before(st.enteredAt)
	if own {
		sender = bareJID(s.account.JID)
	}
	if sender == "" {
		return fail("the room doesn't say who sent it")
	}
	var mgr *omemolib.Manager
	var protocol omemolib.Protocol
	var enc *omemolib.EncryptedMessage
	var err error
	if ev.EncryptedV1 != nil {
		protocol = omemolib.ProtocolV1
		enc, err = xmpp.DecodeOmemoMessageV1(ev.EncryptedV1, sender)
	} else {
		protocol = omemolib.ProtocolV2
		enc, err = xmpp.DecodeOmemoMessage(ev.Encrypted, sender)
	}
	if err != nil {
		return fail(err.Error())
	}
	if mgr = s.omemoManagerFor(protocol); mgr == nil {
		s.waitOmemoReady(ctx, omemoSetupGrace)
		mgr = s.omemoManagerFor(protocol)
	}
	if mgr == nil {
		return fail("omemo isn't ready")
	}
	refreshUnlistedSender(ctx, s, protocol, mgr, enc.Sender)
	pt, untrusted, err := decryptOmemo(ctx, s, protocol, mgr, enc)
	switch {
	case errors.Is(err, omemolib.ErrOwnDeviceKeyMissing):
		return fail("not encrypted for this device")
	case err != nil:
		slog.Warn("decrypting room message", "room", room, "from", ev.From, "sender", sender, "err", err)
		if guessed && enc.Payload != nil && !errors.Is(err, errDeviceBlocked) {
			return fail("the room doesn't say who sent it")
		}
		if !guessed && errors.Is(err, omemolib.ErrUnknownSession) {
			s.healLater(ctx, mgr, protocol, enc.Sender, sender)
		}
		if enc.Payload == nil {
			return xmpp.EnvelopeContent{}, "", false, true // key material only: no message missed
		}
		return xmpp.EnvelopeContent{Body: omemoFailureText(err)}, "", true, false
	case pt == nil:
		return xmpp.EnvelopeContent{}, "", false, true
	}
	content, err = omemoContent(protocol, pt, xmpp.EnvelopeCheck{From: sender, To: room, Groupchat: true, SentAt: ev.SentAt})
	switch {
	case err != nil:
		slog.Warn("room message's envelope refused", "room", room, "from", ev.From, "sender", sender, "err", err)
		return fail(err.Error())
	case content.Body == "":
		return xmpp.EnvelopeContent{}, "", false, true
	}
	return content, untrusted, false, false
}

// presenceFromShow maps a <show/> value to a Presence of someone available.
func presenceFromShow(show string) ui.Presence {
	return mapPresence(xmpp.PresenceEvent{Available: true, Show: show})
}

// removalReason says why the room let us go, with the reason it gave, ""
// when we left.
func removalReason(ev xmpp.RoomPresenceEvent) string {
	var why string
	switch {
	case ev.Destroyed:
		why = "the room was destroyed"
	// A kick (307) with it is no one's doing (XEP-0045 §11.1).
	case ev.Has(xmpp.MUCStatusError):
		return "disconnected from the room"
	case ev.Has(xmpp.MUCStatusBanned):
		why = "banned from the room"
	case ev.Has(xmpp.MUCStatusKicked):
		why = "kicked from the room"
	case ev.Has(xmpp.MUCStatusRemoved), ev.Has(xmpp.MUCStatusMembersOnly):
		return "no longer a member"
	case ev.Has(xmpp.MUCStatusShutdown):
		return "the room's service shut down"
	default:
		return ""
	}
	if ev.Reason != "" {
		why += ": " + ev.Reason
	}
	return why
}

// handlePresenceError takes an error presence from a room as its refusal to
// let us in, reporting whether it was from one.
func (s *accountSession) handlePresenceError(srv *ipc.Server, accountIdx int, ev xmpp.PresenceErrorEvent) bool {
	room := bareJID(ev.From)
	var waiters []chan error
	reason := joinErrorText(ev.Condition, ev.Reason)
	ok := s.updateRoom(room, func(st *roomState) {
		if st.joined {
			// A nick change refused.
			if st.nickWaiter != nil && resourcePart(ev.From) == st.pendingNick {
				err := errors.New(reason)
				if ev.Condition == "not-acceptable" {
					err = errNickLocked
				}
				st.nickWaiter <- err
				st.nickWaiter, st.pendingNick = nil, ""
			}
			return
		}
		st.joinErr = reason
		waiters, st.waiters = st.waiters, nil
	})
	if !ok {
		return false
	}
	go s.flushQueued(context.Background())
	slog.Warn("room refused us", "jid", s.account.JID, "room", room, "reason", ev.Reason)
	for _, w := range waiters {
		w <- errors.New(reason)
	}
	s.broadcastRoomState(srv, accountIdx, room)
	return true
}

// errNickLocked is a room refusing any nick but the one it reserved for us
// (XEP-0045 §7.6).
var errNickLocked = errors.New("the room only takes the nick reserved for you")

// joinErrorText words a room's refusal (XEP-0045 §7.2.6-7.2.11).
func joinErrorText(condition, reason string) string {
	switch condition {
	case "not-acceptable":
		return errNickLocked.Error()
	case "conflict":
		return "that nick is taken in the room"
	case "registration-required":
		return "the room is for members only"
	case "forbidden":
		return "banned from the room"
	case "not-authorized":
		return "the room needs a password"
	case "service-unavailable":
		return "the room is full"
	case "item-not-found":
		return "the room doesn't exist"
	case "not-allowed":
		return "the room can't be created"
	case "jid-malformed":
		return "the nick isn't valid"
	}
	return reason
}

// handleRoomSubject stores and broadcasts a room's new subject.
func (s *accountSession) handleRoomSubject(ctx context.Context, srv *ipc.Server, accountIdx int, ev xmpp.RoomSubjectEvent) {
	if !s.updateRoom(ev.Room, func(st *roomState) {
		st.heardAt = s.now()
		st.subject = ev.Subject
		if st.subjectWaiter != nil && ev.Nick == st.nick {
			st.subjectWaiter <- nil
			st.subjectID, st.subjectWaiter = "", nil
		}
	}) {
		return
	}
	if err := s.db.SetRoomSubject(ctx, storage.SetRoomSubjectParams{AccountJid: s.account.JID, Jid: ev.Room, Subject: ev.Subject}); err != nil {
		slog.Warn("persisting room subject", "room", ev.Room, "err", err)
	}
	s.broadcastRoomState(srv, accountIdx, ev.Room)
}

// roomStanzaRef is what to refer to our stored message id in room by:
// the stanza-id the room gave it (XEP-0444 §3.2), else id.
func (s *accountSession) roomStanzaRef(ctx context.Context, room, id string) string {
	return cmp.Or(s.roomStanzaID(ctx, room, id), id)
}

// roomStanzaID is the stanza-id room gave our stored message id, "" for
// none.
func (s *accountSession) roomStanzaID(ctx context.Context, room, id string) string {
	ref, err := s.db.GetRoomStanzaIDByIDAttr(ctx, storage.GetRoomStanzaIDByIDAttrParams{
		AccountJid: s.account.JID, RosterJid: nullString(room), IDAttr: nullString(id),
	})
	if err != nil || !ref.Valid {
		return ""
	}
	return ref.String
}

// correctedBy is the message the correction ref in chat corrected, ref
// itself if it's no correction we applied: a retraction naming a
// correction retracts the original, and with it every correction
// (XEP-0424 §6).
func (s *accountSession) correctedBy(ctx context.Context, chat, ref string) string {
	id, err := s.db.CorrectedByCorrection(ctx, storage.CorrectedByCorrectionParams{
		AccountJid: s.account.JID, RosterJid: chat, Ref: nullString(ref),
	})
	if err != nil || !id.Valid {
		return ref
	}
	return id.String
}

// tooOldToRetract reports whether our stored message id in chat to, a
// room or a private chat through one, is older than the room takes
// retractions of, and that limit (XEP-0424 §6.2).
func (s *accountSession) tooOldToRetract(ctx context.Context, to, id string) (time.Duration, bool) {
	if !s.isRoom(bareJID(to)) {
		return 0, false
	}
	st, _ := s.room(bareJID(to))
	limit := st.info.RetractMaxAge
	if limit == 0 {
		return 0, false
	}
	row, err := s.storedSender(ctx, to, id)
	if err != nil {
		return 0, false
	}
	return limit, s.now().Sub(time.Unix(row.Delay, 0)) > limit
}

// retractRef is what a retraction of our stored message id in chat to
// names: in a room, the stanza-id it gave the message (XEP-0424 §4).
func (s *accountSession) retractRef(ctx context.Context, to, id string) string {
	if !s.isRoom(to) {
		return id
	}
	return s.roomStanzaRef(ctx, to, id)
}

// moderated flags the message ev retracts in room as retracted, ev being
// a moderator's retraction (XEP-0425): only from the room itself, of a
// message by the stanza ID the room gave it (§3.1, §5).
func (s *accountSession) moderated(ctx context.Context, srv *ipc.Server, accountIdx int, room string, ev xmpp.MessageEvent) {
	if ev.From != room {
		slog.Warn("dropping a moderation not from the room", "room", room, "from", ev.From)
		return
	}
	target, err := s.db.GetIDAttrByRoomStanzaID(ctx, storage.GetIDAttrByRoomStanzaIDParams{
		AccountJid: s.account.JID, RosterJid: nullString(room), RoomStanzaID: nullString(ev.RetractID),
	})
	if err != nil || !target.Valid {
		return
	}
	if _, err := s.db.MarkRoomMessageModerated(ctx, storage.MarkRoomMessageModeratedParams{
		AccountJid: s.account.JID, RosterJid: nullString(room), RoomStanzaID: nullString(ev.RetractID),
	}); err != nil {
		slog.Warn("persisting a moderation", "room", room, "err", err)
		return
	}
	broadcast(srv, ui.MessageRetractedMsg{AccountIdx: accountIdx, From: room, RetractID: target.String})
}

// roomTargetID is the stored id of the message ref refers to in room: by
// its room stanza-id, else ref itself.
func (s *accountSession) roomTargetID(ctx context.Context, room, ref string) string {
	if ref == "" {
		return ""
	}
	id, err := s.db.GetIDAttrByRoomStanzaID(ctx, storage.GetIDAttrByRoomStanzaIDParams{
		AccountJid: s.account.JID, RosterJid: nullString(room), RoomStanzaID: nullString(ref),
	})
	if err != nil || !id.Valid {
		return ref
	}
	return id.String
}

// nickHeldSince reports whether nick was the same occupant's at at as when
// they sent something (sent, unix seconds), as far as we saw: not if it left
// in between (XEP-0308 §7), nor if we began following the room in between.
// Of two times both before that, there's no telling: they're taken as one's.
func (st *roomState) nickHeldSince(nick string, sent int64, at time.Time) bool {
	if left, ok := st.left[nick]; ok {
		return sent > left.Unix()
	}
	return sent >= st.since.Unix() || !at.IsZero() && at.Before(st.since)
}

// storedSender is who sent the stored message id in chat, and when.
func (s *accountSession) storedSender(ctx context.Context, chat, id string) (storage.GetMessageSenderByIDAttrRow, error) {
	return s.db.GetMessageSenderByIDAttr(ctx, storage.GetMessageSenderByIDAttrParams{
		AccountJid: s.account.JID, RosterJid: nullString(chat), IDAttr: nullString(id),
	})
}

// roomSentBy reports whether the stored message id in room was sent by
// from, or by us when own: in a room anyone could otherwise correct or
// retract anyone's. A retraction in a room that hides real JIDs must be
// by the same occupant-id, a nick not being enough (XEP-0424 §6).
func (s *accountSession) roomSentBy(ctx context.Context, room, id string, ev xmpp.MessageEvent, own, retraction bool) bool {
	row, err := s.storedSender(ctx, room, id)
	if err != nil {
		return false
	}
	if own || row.Sent {
		return own && row.Sent
	}
	// The occupant-id outlives a nick, which someone else could take after.
	st, _ := s.room(room)
	if st.trustsOccupantID(ev.OccupantID) && row.Occupantid.Valid {
		return row.Occupantid.String == ev.OccupantID
	}
	if retraction && !st.info.NonAnonymous {
		return false
	}
	return row.Fromattr.String == ev.From && st.nickHeldSince(resourcePart(ev.From), row.Delay, ev.SentAt)
}

// privateSentBy reports whether the stored message id in our private chat
// with occupant peer was sent by whoever had its nick at at.
func (s *accountSession) privateSentBy(ctx context.Context, peer, id string, at time.Time) bool {
	row, err := s.storedSender(ctx, peer, id)
	if err != nil {
		return false
	}
	st, _ := s.room(bareJID(peer))
	return !row.Sent && st.nickHeldSince(resourcePart(peer), row.Delay, at)
}

// roomMessageForUs reports whether msg in room is for us, as nick there:
// naming us, or replying to one of ours.
func (s *accountSession) roomMessageForUs(ctx context.Context, room, nick string, msg ui.Message) bool {
	return !msg.IsMe && (ui.Mentions(msg.Content, nick) || s.repliesToOwn(ctx, room, msg.ReplyToID))
}

// repliesToOwn reports whether the stored message id in room is one of
// ours.
func (s *accountSession) repliesToOwn(ctx context.Context, room, id string) bool {
	if id == "" {
		return false
	}
	row, err := s.storedSender(ctx, room, id)
	return err == nil && row.Sent
}

// replyAuthor is who sent the stored message id in chat, for a reply to
// name (XEP-0461 §3): an occupant JID in a room or a private chat in one,
// else a bare JID; "" if unknown.
func (s *accountSession) replyAuthor(ctx context.Context, chat, id string) string {
	row, err := s.storedSender(ctx, chat, id)
	switch {
	case err != nil:
		return ""
	case !row.Sent && s.isRoom(chat):
		return row.Fromattr.String
	case !row.Sent:
		return chat
	case s.isRoom(chat) || s.isRoomPrivate(chat):
		if st, ok := s.room(bareJID(chat)); ok {
			return bareJID(chat) + "/" + st.nick
		}
		return ""
	default:
		return s.account.JID
	}
}

// handleRoomMessage stores and broadcasts a message in a room, reporting
// whether ev was one in ours. Rooms are plaintext: an encrypted message in
// one is stored as unreadable.
func handleRoomMessage(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession, ev xmpp.MessageEvent) bool {
	s.updateRoom(bareJID(ev.From), func(st *roomState) { st.heardAt = s.now() })
	_, ok := roomMessage(ctx, srv, accountIdx, s, ev, false)
	return ok
}

// roomMessage applies a message in a room: stores it, or the correction,
// retraction or reactions it is. A new message from the room's archive
// (archived) is returned for the caller to broadcast in its batch; a live
// one is broadcast, counted and maybe notified about here.
func roomMessage(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession, ev xmpp.MessageEvent, archived bool) (*ui.Message, bool) {
	room := bareJID(ev.From)
	st, ok := s.room(room)
	if !ok {
		return nil, false
	}
	if !archived && !st.info.StanzaIDs {
		// A room that doesn't say it assigns them could pass on one the
		// sender made up (XEP-0359 §6).
		ev.RoomStanzaID = ""
	}
	nick := resourcePart(ev.From)
	own, sure := st.ownInRoom(s.account.JID, ev, archived)
	own = own && ev.Groupchat
	// A reaction set belongs to a person, not to a nick they may change or
	// hand on (XEP-0444 §4.1). A nick's real JID seen in presence is its
	// present holder's, an archived message's maybe not.
	reactor := ev.From
	_, present := st.occupants[nick]
	switch {
	case own:
		reactor = meReactorJID
	case st.trustsOccupantID(ev.OccupantID):
		reactor = "occupant:" + ev.OccupantID
	case ev.RealJID != "":
		reactor = bareJID(ev.RealJID)
	case !archived && present && st.realJIDs[nick] != "":
		reactor = bareJID(st.realJIDs[nick])
	}
	occupantID := ""
	if st.trustsOccupantID(ev.OccupantID) {
		occupantID = ev.OccupantID
	}

	if ev.ReactionTargetID != "" {
		target := s.roomTargetID(ctx, room, s.correctedBy(ctx, room, ev.ReactionTargetID))
		if left, ok := st.left[nick]; ok && reactor == ev.From && ev.SentAt.After(left) {
			s.retireReactor(ctx, room, target, reactor, left)
		}
		if ok, err := replaceReactions(ctx, s, room, target, reactor, ev.Reactions, ev.SentAt); err != nil {
			slog.Warn("persisting room reactions", "room", room, "err", err)
		} else if !ok {
			return nil, true
		}
		broadcast(srv, ui.MessageReactionsMsg{
			AccountIdx: accountIdx, From: room, MessageID: target,
			Reactions: loadReactionsForMessage(ctx, s, room, target),
		})
		return nil, true
	}

	if ev.RetractID != "" && ev.Moderated {
		s.moderated(ctx, srv, accountIdx, room, ev)
		return nil, true
	}
	if ev.RetractID != "" {
		target := s.roomTargetID(ctx, room, s.correctedBy(ctx, room, ev.RetractID))
		if own && !sure || !s.roomSentBy(ctx, room, target, ev, own, true) {
			slog.Warn("dropping a room retraction not from the message's sender", "room", room, "from", ev.From)
			return nil, true
		}
		if _, err := s.db.MarkMessageRetracted(ctx, storage.MarkMessageRetractedParams{
			AccountJid: s.account.JID, IDAttr: nullString(target), RosterJid: nullString(room), Sent: own,
		}); err != nil {
			slog.Warn("persisting room retraction", "err", err)
		}
		broadcast(srv, ui.MessageRetractedMsg{AccountIdx: accountIdx, From: room, RetractID: target})
		return nil, true
	}

	// Before any decrypt: a message's key is used up the first time, and the
	// archive brings again what came live, maybe at the same time: from here
	// to the insert, see accountSession.omemoMu.
	if ev.Encrypted != nil || ev.EncryptedV1 != nil {
		s.omemoMu.Lock()
		defer s.omemoMu.Unlock()
	}
	if ev.ID != "" {
		if exists, err := s.db.MessageExistsByIDAttr(ctx, storage.MessageExistsByIDAttrParams{
			AccountJid: s.account.JID, RosterJid: nullString(room), IDAttr: nullString(ev.ID),
		}); err == nil && exists {
			// Our own message's echo: the room has it, and says what it
			// calls it.
			if own {
				if ev.RoomStanzaID != "" {
					if err := s.db.SetRoomStanzaID(ctx, storage.SetRoomStanzaIDParams{
						AccountJid: s.account.JID, RosterJid: nullString(room), IDAttr: nullString(ev.ID), RoomStanzaID: nullString(ev.RoomStanzaID),
					}); err != nil {
						slog.Warn("persisting room stanza-id", "err", err)
					}
				}
				if _, err := s.db.MarkMessageDelivered(ctx, storage.MarkMessageDeliveredParams{
					AccountJid: s.account.JID, IDAttr: nullString(ev.ID), RosterJid: nullString(room),
				}); err != nil {
					slog.Warn("persisting room echo", "err", err)
				}
				broadcast(srv, ui.MessageDeliveredMsg{AccountIdx: accountIdx, From: room, MessageID: ev.ID})
			}
			return nil, true
		}
	}

	// Erased here for good: the room still has it.
	if ev.ID != "" {
		if purged, err := s.db.MessagePurgedByIDAttr(ctx, storage.MessagePurgedByIDAttrParams{
			AccountJid: s.account.JID, RosterJid: room, IDAttr: nullString(ev.ID),
		}); err == nil && purged {
			return nil, true
		}
	}

	// An OMEMO 2 correction only says it's one once decrypted.
	if (ev.ReplaceID != "" || ev.Encrypted != nil) && ev.ID != "" {
		if applied, err := s.db.CorrectionAppliedByIDAttr(ctx, storage.CorrectionAppliedByIDAttrParams{
			AccountJid: s.account.JID, RosterJid: room, IDAttr: nullString(ev.ID),
		}); err == nil && applied {
			return nil, true
		}
	}

	e2e := ev.Encrypted != nil || ev.EncryptedV1 != nil || ev.Unreadable != ""
	e2eeMethod := ""
	switch {
	case ev.EncryptedV1 != nil:
		e2eeMethod = "omemo-v1"
	case ev.Encrypted != nil:
		e2eeMethod = "omemo-v2"
	}
	body, decryptFailed, untrusted := ev.Body, false, ""
	if ev.Unreadable != "" {
		body, ev.OOBURLs, decryptFailed = unreadableBody(ev.Unreadable), nil, true
	}
	if ev.Encrypted != nil || ev.EncryptedV1 != nil {
		content, key, failed, keyTransport := s.decryptRoomMessage(ctx, room, st, ev, own)
		if keyTransport {
			return nil, true
		}
		body, decryptFailed, untrusted = content.Body, failed, key
		switch {
		case failed:
		case ev.Encrypted != nil:
			ev.ReplyToID, ev.ReplaceID = content.ReplyToID, content.ReplaceID
			ev.Unstyled = ev.Unstyled || content.Unstyled
		default:
			body = stripReplyQuote(body, ev.ReplyToID)
		}
	}
	body = stripMediaThumbnail(body)
	ev.OOBURLs = messageAttachments(ev.OOBURLs, body)

	if decryptFailed {
		ev.ReplaceID = "" // see handleIncomingMessage
	}
	if ev.ReplaceID != "" {
		if own && !sure || !s.roomSentBy(ctx, room, ev.ReplaceID, ev, own, false) {
			slog.Warn("dropping a room correction not from the message's sender", "room", room, "from", ev.From)
			return nil, true
		}
		_, err := correctMessageBody(ctx, s.keys, s.db, storage.UpdateMessageBodyByIDParams{
			AccountJid: s.account.JID, Edited: true, Unstyled: ev.Unstyled,
			E2eEncrypted: e2e, E2eeMethod: nullString(e2eeMethod), UntrustedKey: nullString(untrusted),
			IDAttr: nullString(ev.ReplaceID), RosterJid: nullString(room), Sent: own,
		}, body)
		if err != nil {
			slog.Warn("persisting room correction", "err", err)
		}
		if ev.ID != "" {
			if err := s.db.InsertAppliedCorrection(ctx, storage.InsertAppliedCorrectionParams{
				AccountJid: s.account.JID, RosterJid: room, IDAttr: nullString(ev.ID),
				ArchiveID: nullString(ev.RoomStanzaID), ReplaceID: nullString(ev.ReplaceID),
			}); err != nil {
				slog.Warn("recording applied room correction", "err", err)
			}
		}
		broadcast(srv, ui.MessageCorrectedMsg{AccountIdx: accountIdx, From: room, ReplaceID: ev.ReplaceID, NewContent: body, Unstyled: ev.Unstyled, Encrypted: e2e, EncMethod: e2eeMethod, UntrustedKey: untrusted})
		return nil, true
	}

	author := cmp.Or(nick, st.name, room)
	if own {
		author = "me"
	}
	replyTo := s.roomTargetID(ctx, room, ev.ReplyToID)
	quotedAuthor, quotedPreview := resolveReplyQuote(ctx, s, room, st.name, replyTo)

	sentAt := ev.SentAt
	if sentAt.IsZero() {
		sentAt = s.now()
	}
	stanzaType := "groupchat"
	text, stored := sealTextForStore(s.keys, body, ev.OOBURLs, quotedPreview)
	defer stored() // should a panic skip the stored() below
	storeID, err := s.db.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid:        s.account.JID,
		Sent:              own,
		FromAttr:          nullString(ev.From),
		IDAttr:            nullString(ev.ID),
		Body:              text.body,
		KeyGen:            text.gen,
		StanzaType:        stanzaType,
		E2eEncrypted:      e2e,
		E2eeMethod:        nullString(e2eeMethod),
		Delay:             sentAt.Unix(),
		RosterJid:         nullString(room),
		ReplyToIDAttr:     nullString(replyTo),
		ReplyQuoteAuthor:  nullString(quotedAuthor),
		ReplyQuotePreview: text.quote,
		OobUrls:           text.attachments,
		OccupantID:        nullString(occupantID),
		Unstyled:          ev.Unstyled,
		UntrustedKey:      nullString(untrusted),
	})
	stored()
	if err != nil {
		slog.Warn("persisting room message", "room", room, "err", err)
		return nil, true
	}
	if ev.RoomStanzaID != "" && ev.ID != "" {
		if err := s.db.SetRoomStanzaID(ctx, storage.SetRoomStanzaIDParams{
			AccountJid: s.account.JID, RosterJid: nullString(room), IDAttr: nullString(ev.ID), RoomStanzaID: nullString(ev.RoomStanzaID),
		}); err != nil {
			slog.Warn("persisting room stanza-id", "err", err)
		}
	}

	msg := ui.Message{
		ID:            ev.ID,
		StoreID:       storeID,
		Author:        author,
		Content:       body,
		SentAt:        sentAt,
		IsMe:          own,
		Encrypted:     e2e,
		EncMethod:     e2eeMethod,
		UntrustedKey:  untrusted,
		Attachments:   ev.OOBURLs,
		DecryptFailed: decryptFailed,
		QuotedAuthor:  quotedAuthor,
		QuotedPreview: quotedPreview,
		Unstyled:      ev.Unstyled,
	}
	msg.ReplyToID = replyTo
	if archived {
		return &msg, true
	}
	broadcast(srv, ui.IncomingMessageMsg{AccountIdx: accountIdx, From: room, ReplyToID: replyTo, Message: msg})
	// A busy room would be unread, and notify, all day: only what's for us
	// is.
	forUs := s.roomMessageForUs(ctx, room, st.nick, msg)
	if forUs {
		countUnread(ctx, srv, s, room, []ui.Message{msg})
	}
	if mayFetchFromRoom(s, ev, false) {
		autoDownloadAttachments(srv, accountIdx, s, room, []ui.Message{msg})
	}
	if forUs && shouldNotify(s.account.JID, room, decryptFailed, own) {
		daemon.Notify(cmp.Or(st.name, room)+" · "+nick, notifyPreview(body, ev.OOBURLs, ev.Unstyled))
	}
	return nil, true
}

// joinedRoom is what a call acting on room, which we must be in, needs.
func (a *adapter) joinedRoom(accountIdx int, room string) (*accountSession, *xmpp.Client, roomState, error) {
	s, client, err := a.online(accountIdx)
	if err != nil {
		return nil, nil, roomState{}, err
	}
	st, ok := s.room(room)
	switch {
	case !ok:
		return nil, nil, st, fmt.Errorf("not in %s", room)
	case !st.joined:
		return nil, nil, st, errors.New("not in the room yet")
	}
	return s, client, st, nil
}

// JoinRoom enters room as nick and bookmarks it, once the room let us in.
// A room new to us that refuses is dropped again.
func (a *adapter) JoinRoom(accountIdx int, room, nick, password string) error {
	return a.joinRoom(accountIdx, room, "", nick, password, nil)
}

// joinRoom is JoinRoom, the room named name where we have none for it, and
// configured by creation when our join creates it.
func (a *adapter) joinRoom(accountIdx int, room, name, nick, password string, creation *roomCreation) error {
	s, client, err := a.online(accountIdx)
	if err != nil {
		return err
	}
	j, err := jid.Parse(strings.TrimSpace(room))
	if err != nil || j.Localpart() == "" {
		return fmt.Errorf("%q isn't a room address", room)
	}
	room = j.Bare().String()
	// A room's address a release without group chats put on the roster
	// has no subscription: the room is joined as any other.
	if s.isPerson(context.Background(), room) {
		return fmt.Errorf("%s is a person, not a room", room)
	}
	nick = cmp.Or(strings.TrimSpace(nick), defaultNick(s.account.JID))
	// Entering a room the first time as whoever, as the nick it reserved
	// for us if any (XEP-0045 §7.12).
	if _, known := s.room(room); !known && nick == defaultNick(s.account.JID) {
		nickCtx, cancel := context.WithTimeout(context.Background(), roomInfoTimeout)
		if reserved, err := client.ReservedNick(nickCtx, room); err == nil && reserved != "" {
			nick = reserved
		}
		cancel()
	}
	if err := xmpp.ValidRoomNick(room, nick); err != nil {
		return err
	}
	ctx := context.Background()

	prior, known := s.room(room)
	if known && prior.joined && prior.nick == nick {
		return nil
	}
	s.putRoom(room, cmp.Or(prior.name, name), nick, password, prior.bookmarked)
	answer := make(chan error, 1)
	s.updateRoom(room, func(st *roomState) {
		st.waiters = append(st.waiters, answer)
		if creation != nil {
			st.creation = creation
		}
	})
	if !known {
		s.broadcastRoomChat(ctx, a.srv, accountIdx, room)
	}
	s.sendJoin(ctx, a.srv, accountIdx, client, room, true)

	select {
	case err = <-answer:
	case <-time.After(roomJoinTimeout):
		err = errors.New("the room didn't answer")
	}
	if err != nil {
		if !known {
			s.forgetRoom(ctx, a.srv, accountIdx, room)
		}
		return err
	}

	st, _ := s.room(room)
	// The room's own name only when nobody named its bookmark (XEP-0402).
	if st.name == "" && st.info.Name != "" {
		s.putRoom(room, st.info.Name, st.nick, password, prior.bookmarked)
		st, _ = s.room(room)
	}
	if err := client.PublishBookmark(ctx, st.bookmark(room)); err != nil {
		slog.Warn("bookmarking room", "room", room, "err", err)
	} else {
		s.putRoom(room, st.name, st.nick, password, true)
	}
	s.persistRoom(ctx, room)
	s.broadcastRoomChat(ctx, a.srv, accountIdx, room)
	return nil
}

// roomCreation is how CreateRoom wants the room its join creates
// configured, and where it waits to hear it was.
type roomCreation struct {
	config map[string]string
	done   chan error
}

// roomCreateTimeout bounds waiting for a new room to be configured.
const roomCreateTimeout = 20 * time.Second

// CreateRoom makes a room named name on our server's group chat service,
// at localpart (made up when ""), joins it as its owner and invites
// invitees. A private group is members-only with everyone's address shown,
// so encrypted; a public channel is open, anonymous and listed. Both stay
// when everyone leaves. Inviting is best-effort: the room is returned with
// an error naming whom it couldn't.
func (a *adapter) CreateRoom(accountIdx int, name, localpart string, public bool, invitees []string) (string, error) {
	_, client, err := a.online(accountIdx)
	if err != nil {
		return "", err
	}
	name = strings.TrimSpace(name)
	ctx, cancel := context.WithTimeout(context.Background(), roomInfoTimeout)
	defer cancel()
	service, err := client.ConferenceService(ctx)
	if err != nil {
		return "", err
	}
	if service == "" {
		return "", errors.New("your server has no group chat service")
	}
	localpart = strings.TrimSpace(localpart)
	if localpart == "" && public {
		localpart = roomSlug(name)
	}
	if localpart == "" {
		localpart = randomRoomLocalpart()
	}
	j, err := jid.Parse(localpart + "@" + service)
	if err != nil {
		return "", fmt.Errorf("%q can't be a room's address", localpart)
	}
	room := j.Bare().String()
	if _, err := client.RoomInfo(ctx, room); err == nil {
		return "", fmt.Errorf("%s already exists", room)
	} else if se := (stanza.Error{}); !errors.As(err, &se) || se.Condition != stanza.ItemNotFound {
		return "", err
	}

	config := map[string]string{
		"muc#roomconfig_roomname":       name,
		"muc#roomconfig_persistentroom": "1",
		"muc#roomconfig_membersonly":    "1",
		"muc#roomconfig_whois":          "anyone",
		"muc#roomconfig_publicroom":     "0",
	}
	if public {
		config["muc#roomconfig_membersonly"], config["muc#roomconfig_whois"], config["muc#roomconfig_publicroom"] = "0", "moderators", "1"
	}
	creation := &roomCreation{config: config, done: make(chan error, 2)}
	if err := a.joinRoom(accountIdx, room, name, "", "", creation); err != nil {
		return "", err
	}
	select {
	case err = <-creation.done:
	case <-time.After(roomCreateTimeout):
		err = errors.New("the room didn't answer")
	}
	if err != nil {
		if leaveErr := a.LeaveRoom(accountIdx, room); leaveErr != nil {
			slog.Warn("leaving a room that couldn't be set up", "room", room, "err", leaveErr)
		}
		return "", fmt.Errorf("setting up %s: %w", room, err)
	}
	var failed []string
	for _, who := range invitees {
		if err := a.InviteToRoom(accountIdx, room, who); err != nil {
			slog.Warn("inviting to a new room", "room", room, "who", who, "err", err)
			failed = append(failed, who)
		}
	}
	if len(failed) > 0 {
		return room, fmt.Errorf("couldn't invite %s", strings.Join(failed, ", "))
	}
	return room, nil
}

// roomSlug is name as a room's localpart: lowercase, words joined by -.
func roomSlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		default:
			dash = true
		}
	}
	return b.String()
}

// randomRoomLocalpart is a private group's address: one no one guesses.
func randomRoomLocalpart() string {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	var b [12]byte
	_, _ = rand.Read(b[:])
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	return string(b[:])
}

// LeaveRoom exits room and drops its bookmark; history stays.
func (a *adapter) LeaveRoom(accountIdx int, room string) error {
	s, client, err := a.online(accountIdx)
	if err != nil {
		return err
	}
	st, ok := s.room(room)
	if !ok {
		return fmt.Errorf("not in %s", room)
	}
	ctx := context.Background()
	if err := client.LeaveRoom(ctx, room, st.nick); err != nil {
		return err
	}
	a.dropRoom(ctx, s, client, accountIdx, room)
	return nil
}

// DestroyRoom destroys room, which we own (XEP-0045 §10.9), and drops it as
// LeaveRoom does.
func (a *adapter) DestroyRoom(accountIdx int, room string) error {
	s, client, st, err := a.joinedRoom(accountIdx, room)
	if err != nil {
		return err
	}
	if st.occupants[st.nick].Affiliation != "owner" {
		return errors.New("only its owners can destroy it")
	}
	ctx := context.Background()
	if err := client.DestroyRoom(ctx, room); err != nil {
		if se := (stanza.Error{}); errors.As(err, &se) && (se.Condition == stanza.Forbidden || se.Condition == stanza.NotAllowed) {
			return errors.New("the room doesn't let you")
		}
		return err
	}
	a.dropRoom(ctx, s, client, accountIdx, room)
	return nil
}

// dropRoom forgets room we're no longer in, with its bookmarks.
func (a *adapter) dropRoom(ctx context.Context, s *accountSession, client *xmpp.Client, accountIdx int, room string) {
	if err := client.RemoveBookmark(ctx, room); err != nil {
		slog.Warn("removing room bookmark", "room", room, "err", err)
	}
	// Or the next sync would bring it back from there.
	if err := client.RemoveLegacyBookmark(ctx, room); err != nil {
		slog.Warn("removing legacy room bookmark", "room", room, "err", err)
	}
	s.forgetRoom(ctx, a.srv, accountIdx, room)
	// A release without group chats put some rooms' addresses on the roster
	// (see connectAccountLocal): left there, the room would come back as a
	// contact's chat.
	if s.inRoster(room) {
		if err := a.RemoveContact(accountIdx, room); err != nil {
			slog.Warn("removing the room's roster entry", "room", room, "err", err)
		}
	}
}

// StartChat gives address a chat without asking them for anything, as a
// message from them would (see ensureChat).
func (a *adapter) StartChat(accountIdx int, address string) error {
	s, err := a.session(accountIdx)
	if err != nil {
		return err
	}
	j, err := jid.Parse(strings.TrimSpace(address))
	if err != nil {
		return fmt.Errorf("%q isn't an address", address)
	}
	ctx := context.Background()
	// An occupant JID: a private chat through their room.
	if s.isRoom(j.Bare().String()) && j.Resourcepart() != "" {
		s.ensurePrivateChat(ctx, a.srv, accountIdx, j.String())
		return nil
	}
	ensureChat(ctx, a.srv, accountIdx, s, j.Bare().String())
	return nil
}

// handlePrivateMessage stores and broadcasts a message sent privately
// between us and an occupant of one of our rooms, reporting whether ev was
// one. Only the two of us and the room relaying it see it.
func handlePrivateMessage(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession, ev xmpp.MessageEvent) bool {
	peer := ev.From
	if ev.Outgoing {
		peer = ev.To
	}
	room, nick := bareJID(peer), resourcePart(peer)
	if !s.isRoom(room) || nick == "" {
		return false
	}
	s.ensurePrivateChat(ctx, srv, accountIdx, peer)

	if ev.ReactionTargetID != "" {
		reactor := peer
		if ev.Outgoing {
			reactor = meReactorJID
		}
		ev.ReactionTargetID = s.correctedBy(ctx, peer, ev.ReactionTargetID)
		if ok, err := replaceReactions(ctx, s, peer, ev.ReactionTargetID, reactor, ev.Reactions, ev.SentAt); err != nil {
			slog.Warn("persisting private reactions", "with", peer, "err", err)
		} else if !ok {
			return true
		}
		broadcast(srv, ui.MessageReactionsMsg{
			AccountIdx: accountIdx, From: peer, MessageID: ev.ReactionTargetID,
			Reactions: loadReactionsForMessage(ctx, s, peer, ev.ReactionTargetID),
		})
		return true
	}
	if ev.RetractID != "" {
		ev.RetractID = s.correctedBy(ctx, peer, ev.RetractID)
		if !ev.Outgoing && !s.privateSentBy(ctx, peer, ev.RetractID, ev.SentAt) {
			slog.Warn("dropping a private retraction not from the message's sender", "from", peer)
			return true
		}
		n, err := s.db.MarkMessageRetracted(ctx, storage.MarkMessageRetractedParams{
			AccountJid: s.account.JID, IDAttr: nullString(ev.RetractID), RosterJid: nullString(peer), Sent: ev.Outgoing,
		})
		if err != nil {
			slog.Warn("persisting private retraction", "err", err)
		}
		if n > 0 {
			broadcast(srv, ui.MessageRetractedMsg{AccountIdx: accountIdx, From: peer, RetractID: ev.RetractID})
		}
		return true
	}

	body := ev.Body
	decryptFailed := false
	switch {
	case ev.Encrypted != nil || ev.EncryptedV1 != nil:
		body = "[message could not be decrypted: encrypted private messages in rooms aren't supported]"
		decryptFailed = true
	case ev.Unreadable != "":
		body, ev.OOBURLs, decryptFailed = unreadableBody(ev.Unreadable), nil, true
	}
	body = stripMediaThumbnail(body)
	ev.OOBURLs = messageAttachments(ev.OOBURLs, body)

	if ev.ReplaceID != "" {
		if !ev.Outgoing && !s.privateSentBy(ctx, peer, ev.ReplaceID, ev.SentAt) {
			slog.Warn("dropping a private correction not from the message's sender", "from", peer)
			return true
		}
		n, err := correctMessageBody(ctx, s.keys, s.db, storage.UpdateMessageBodyByIDParams{
			AccountJid: s.account.JID, Edited: true, Unstyled: ev.Unstyled,
			IDAttr: nullString(ev.ReplaceID), RosterJid: nullString(peer), Sent: ev.Outgoing,
		}, body)
		if err != nil {
			slog.Warn("persisting private correction", "err", err)
		}
		if n > 0 {
			broadcast(srv, ui.MessageCorrectedMsg{AccountIdx: accountIdx, From: peer, ReplaceID: ev.ReplaceID, NewContent: body, Unstyled: ev.Unstyled})
		}
		return true
	}

	if ev.ID != "" {
		if exists, err := s.db.MessageExistsByIDAttr(ctx, storage.MessageExistsByIDAttrParams{
			AccountJid: s.account.JID, RosterJid: nullString(peer), IDAttr: nullString(ev.ID),
		}); err == nil && exists {
			return true
		}
	}

	author := nick
	if ev.Outgoing {
		author = "me"
	}
	st, _ := s.room(room)
	quotedAuthor, quotedPreview := resolveReplyQuote(ctx, s, peer, nick, ev.ReplyToID)
	sentAt := ev.SentAt
	if sentAt.IsZero() {
		sentAt = s.now()
	}
	text, stored := sealTextForStore(s.keys, body, ev.OOBURLs, quotedPreview)
	defer stored() // should a panic skip the stored() below
	storeID, err := s.db.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid:        s.account.JID,
		Sent:              ev.Outgoing,
		FromAttr:          nullString(ev.From),
		ToAttr:            nullString(ev.To),
		IDAttr:            nullString(ev.ID),
		Body:              text.body,
		KeyGen:            text.gen,
		StanzaType:        "chat",
		Delay:             sentAt.Unix(),
		RosterJid:         nullString(peer),
		ReplyToIDAttr:     nullString(ev.ReplyToID),
		ReplyQuoteAuthor:  nullString(quotedAuthor),
		ReplyQuotePreview: text.quote,
		OobUrls:           text.attachments,
		Unstyled:          ev.Unstyled,
	})
	stored()
	if err != nil {
		slog.Warn("persisting private message", "with", peer, "err", err)
		return true
	}
	msg := ui.Message{
		ID:            ev.ID,
		StoreID:       storeID,
		Author:        author,
		Content:       body,
		SentAt:        sentAt,
		IsMe:          ev.Outgoing,
		Attachments:   ev.OOBURLs,
		DecryptFailed: decryptFailed,
		QuotedAuthor:  quotedAuthor,
		QuotedPreview: quotedPreview,
		Unstyled:      ev.Unstyled,
	}
	broadcast(srv, ui.IncomingMessageMsg{AccountIdx: accountIdx, From: peer, ReplyToID: ev.ReplyToID, Message: msg})
	countUnread(ctx, srv, s, peer, []ui.Message{msg})
	if mayFetchFromRoom(s, ev, false) {
		autoDownloadAttachments(srv, accountIdx, s, peer, []ui.Message{msg})
	}
	if shouldNotify(s.account.JID, peer, decryptFailed, ev.Outgoing) {
		daemon.Notify(nick+" · "+cmp.Or(st.name, room), notifyPreview(body, ev.OOBURLs, ev.Unstyled))
	}
	return true
}

// roomSelfPingInterval is how often each room is asked whether it still
// has us (XEP-0410).
const roomSelfPingInterval = 5 * time.Minute

// roomSelfPingTimeout bounds one self-ping: a room's service may be gone.
const roomSelfPingTimeout = 30 * time.Second

// selfPingRooms checks on client's stream, until it ends, that every room
// we think we're in still has us, rejoining one that dropped us: a room
// restarting forgets its occupants without a word.
func selfPingRooms(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession, client *xmpp.Client) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic self-pinging rooms", "jid", s.account.JID, "panic", r)
		}
	}()
	ticker := time.NewTicker(roomSelfPingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if s.client.Load() != client || client.Closed() {
			return
		}
		s.checkRooms(ctx, func(ctx context.Context, room, nick string) xmpp.SelfPingResult {
			ctx, cancel := context.WithTimeout(ctx, roomSelfPingTimeout)
			defer cancel()
			return client.SelfPing(ctx, room, nick)
		}, func(room string) { s.sendJoin(ctx, srv, accountIdx, client, room, false) })
		for _, room := range s.roomAddrs() {
			s.broadcastRoomState(srv, accountIdx, room)
		}
	}
}

// checkRooms self-pings every room we're in that has gone silent,
// rejoining those that no longer have us. One we asked for a new nick
// isn't: which nick it has us as is still open (XEP-0410 §4).
func (s *accountSession) checkRooms(ctx context.Context, ping func(ctx context.Context, room, nick string) xmpp.SelfPingResult, rejoin func(room string)) {
	for _, room := range s.roomAddrs() {
		st, ok := s.room(room)
		if !ok || !st.joined || st.pendingNick != "" || s.now().Sub(st.heardAt) < roomSelfPingInterval {
			continue
		}
		if ping(ctx, room, st.nick) != xmpp.NotJoined {
			continue
		}
		slog.Warn("the room dropped us; rejoining", "jid", s.account.JID, "room", room)
		rejoin(room)
	}
}

// roomNickTimeout is how long SetRoomNick waits for the room to answer.
const roomNickTimeout = 15 * time.Second

// SetRoomNick changes our nick in room (XEP-0045 §7.6), and in its
// bookmark once the room took it.
func (a *adapter) SetRoomNick(accountIdx int, room, nick string) error {
	s, client, st, err := a.joinedRoom(accountIdx, room)
	if err != nil {
		return err
	}
	nick = strings.TrimSpace(nick)
	if err := xmpp.ValidRoomNick(room, nick); err != nil {
		return err
	}
	if st.nick == nick {
		return nil
	}
	answer := make(chan error, 1)
	s.updateRoom(room, func(st *roomState) { st.pendingNick, st.nickWaiter = nick, answer })
	ctx := context.Background()
	if err := client.SetRoomPresence(ctx, room, nick, presenceShow(s.status())); err != nil {
		s.updateRoom(room, func(st *roomState) { st.pendingNick, st.nickWaiter = "", nil })
		return err
	}
	select {
	case err = <-answer:
	case <-time.After(roomNickTimeout):
		s.updateRoom(room, func(st *roomState) { st.pendingNick, st.nickWaiter = "", nil })
		err = errors.New("the room didn't answer")
	}
	if errors.Is(err, errNickLocked) {
		// Which one it is (XEP-0045 §7.6).
		if reserved, rerr := client.ReservedNick(ctx, room); rerr == nil && reserved != "" {
			err = fmt.Errorf("%w: %s", errNickLocked, reserved)
		}
	}
	if err != nil {
		return err
	}
	st, _ = s.room(room)
	if st.bookmarked {
		if err := client.PublishBookmark(ctx, st.bookmark(room)); err != nil {
			slog.Warn("updating room bookmark's nick", "room", room, "err", err)
		}
	}
	s.persistRoom(ctx, room)
	return nil
}

// SetRoomSubject changes room's subject, once the room took it.
func (a *adapter) SetRoomSubject(accountIdx int, room, subject string) error {
	s, client, st, err := a.joinedRoom(accountIdx, room)
	if err != nil {
		return err
	}
	if st.subject == subject {
		return nil
	}
	answer, id := make(chan error, 1), xmpp.NewID()
	s.updateRoom(room, func(st *roomState) { st.subjectID, st.subjectWaiter = id, answer })
	if err = client.SetRoomSubject(context.Background(), room, id, subject); err == nil {
		select {
		case err = <-answer:
		case <-time.After(roomNickTimeout):
			err = errors.New("the room didn't answer")
		}
	}
	s.updateRoom(room, func(st *roomState) {
		if st.subjectWaiter == answer {
			st.subjectID, st.subjectWaiter = "", nil
		}
	})
	return err
}

// InviteToRoom invites who to room. A members-only room lets in only its
// members: as its admin we make them one, and the room relays the
// invitation, which may do so itself when we aren't. Anyone whose devices
// don't take a direct invitation gets one relayed too.
func (a *adapter) InviteToRoom(accountIdx int, room, who string) error {
	s, client, st, err := a.joinedRoom(accountIdx, room)
	if err != nil {
		return err
	}
	who = bareJID(strings.TrimSpace(who))
	if who == "" || !strings.Contains(who, "@") {
		return fmt.Errorf("%q isn't an address", who)
	}
	ctx := context.Background()
	if !st.info.MembersOnly {
		if client.TakesDirectInvites(ctx, who) {
			return client.InviteToRoom(ctx, who, room, st.password, "")
		}
		return client.InviteThroughRoom(ctx, room, who, "")
	}
	if own := st.occupants[st.nick].Affiliation; (own == "owner" || own == "admin") && !st.members[who] {
		if err := client.SetAffiliation(ctx, room, who, "member"); err != nil {
			return fmt.Errorf("making %s a member: %w", who, err)
		}
		s.updateRoom(room, func(st *roomState) { st.members[who] = true })
	}
	return client.InviteThroughRoom(ctx, room, who, "")
}

// RoomRegistration asks room what registering with it takes (XEP-0045
// §7.10): nothing when we're registered already, else the form's fields as
// settings, our nick in it filled in.
func (a *adapter) RoomRegistration(accountIdx int, room string) (ui.RoomRegistration, error) {
	s, client, err := a.online(accountIdx)
	if err != nil {
		return ui.RoomRegistration{}, err
	}
	st, ok := s.room(room)
	if !ok {
		return ui.RoomRegistration{}, fmt.Errorf("not in %s", room)
	}
	ctx, cancel := context.WithTimeout(context.Background(), roomInfoTimeout)
	defer cancel()
	reg, err := client.RoomRegistration(ctx, room)
	if err != nil {
		return ui.RoomRegistration{}, roomRegistrationError(err)
	}
	settings := roomSettings(reg.Fields)
	for i := range settings {
		if settings[i].Var == roomNickField && settings[i].Value == "" {
			settings[i].Value = st.nick
		}
	}
	return ui.RoomRegistration{Registered: reg.Registered, Instructions: reg.Instructions, Settings: settings}, nil
}

// roomNickField is the nick asked for in a room's registration form.
const roomNickField = "muc#register_roomnick"

// RegisterWithRoom registers with room, its form filled in with values,
// by field.
func (a *adapter) RegisterWithRoom(accountIdx int, room string, values map[string]string) error {
	s, client, err := a.online(accountIdx)
	if err != nil {
		return err
	}
	if _, ok := s.room(room); !ok {
		return fmt.Errorf("not in %s", room)
	}
	ctx, cancel := context.WithTimeout(context.Background(), roomInfoTimeout)
	defer cancel()
	return roomRegistrationError(client.RegisterWithRoom(ctx, room, values))
}

// roomRegistrationError is err from registering with a room, said for the
// user (XEP-0045 §7.10).
func roomRegistrationError(err error) error {
	var se stanza.Error
	if !errors.As(err, &se) {
		return err
	}
	switch se.Condition {
	case stanza.Conflict:
		return errors.New("that nick is someone else's in the room")
	case stanza.ServiceUnavailable, stanza.FeatureNotImplemented, stanza.NotAllowed, stanza.Forbidden:
		return errors.New("the room doesn't take registrations")
	case stanza.RegistrationRequired:
		return errors.New("the room takes registrations only from its members")
	case stanza.BadRequest, stanza.NotAcceptable:
		return errors.New("the room wants more filled in")
	}
	return err
}

// RequestVoice asks room's moderators to let us speak in it (XEP-0045
// §7.13), where we're a visitor.
func (a *adapter) RequestVoice(accountIdx int, room string) error {
	_, client, st, err := a.joinedRoom(accountIdx, room)
	if err != nil {
		return err
	}
	if st.occupants[st.nick].Role != "visitor" {
		return errors.New("you can already speak in it")
	}
	return client.RequestVoice(context.Background(), room)
}

// ModerateMessage retracts someone's message id in room for everyone, as
// one of its moderators (XEP-0425), by the stanza ID the room gave it.
func (a *adapter) ModerateMessage(accountIdx int, room, id string) error {
	s, client, st, err := a.joinedRoom(accountIdx, room)
	if err != nil {
		return err
	}
	switch {
	case !st.info.Moderation:
		return errors.New("the room doesn't let its moderators remove messages")
	case st.occupants[st.nick].Role != "moderator":
		return errors.New("only the room's moderators can remove others' messages")
	}
	ref := s.roomStanzaID(context.Background(), room, id)
	if ref == "" {
		return errors.New("the room gave the message no ID to remove it by")
	}
	return client.Moderate(context.Background(), room, ref)
}

// affiliationRanks is the affiliation lists, in the order they're shown.
var affiliationRanks = []string{"owner", "admin", "member", "outcast"}

// RoomAffiliations reads room's affiliation lists, which its owners and
// admins may (XEP-0045 §9.5, §9.8, §10.5, §10.8). A list the room won't
// show us is left out; only all of them refused is an error.
func (a *adapter) RoomAffiliations(accountIdx int, room string) ([]ui.RoomAffiliate, error) {
	_, client, st, err := a.joinedRoom(accountIdx, room)
	if err != nil {
		return nil, err
	}
	if !administers(st) {
		return nil, errNotAdmin
	}
	ctx, cancel := context.WithTimeout(context.Background(), roomInfoTimeout)
	defer cancel()
	var list []ui.RoomAffiliate
	var lastErr error
	got := 0
	for _, affiliation := range affiliationRanks {
		affiliates, err := client.AffiliationList(ctx, room, affiliation)
		if err != nil {
			lastErr = err
			continue
		}
		got++
		slices.SortFunc(affiliates, func(a, b xmpp.Affiliate) int { return strings.Compare(a.JID, b.JID) })
		for _, af := range affiliates {
			list = append(list, ui.RoomAffiliate{Address: af.JID, Affiliation: af.Affiliation, Nick: af.Nick, Reason: af.Reason})
		}
	}
	if got == 0 {
		return nil, affiliationError(lastErr)
	}
	return list, nil
}

// SetRoomAffiliation makes address an owner, admin, member or outcast of
// room, or none of them (XEP-0045 §9, §10).
func (a *adapter) SetRoomAffiliation(accountIdx int, room, address, affiliation string) error {
	s, client, st, err := a.joinedRoom(accountIdx, room)
	if err != nil {
		return err
	}
	if !administers(st) {
		return errNotAdmin
	}
	if affiliation != "none" && !slices.Contains(affiliationRanks, affiliation) {
		return fmt.Errorf("%q isn't an affiliation", affiliation)
	}
	j, err := jid.Parse(strings.TrimSpace(address))
	if err != nil {
		return fmt.Errorf("%q isn't an address", address)
	}
	who := j.Bare().String()
	if err := client.SetAffiliation(context.Background(), room, who, affiliation); err != nil {
		return affiliationError(err)
	}
	s.updateRoom(room, func(st *roomState) {
		if affiliation == "owner" || affiliation == "admin" || affiliation == "member" {
			st.members[who] = true
		} else {
			delete(st.members, who)
		}
	})
	return nil
}

var errNotAdmin = errors.New("only its owners and admins can")

// administers reports whether we can edit st's affiliation lists.
func administers(st roomState) bool {
	own := st.occupants[st.nick].Affiliation
	return own == "owner" || own == "admin"
}

// affiliationError says what a room's refusal of an affiliation list or a
// change to one means.
func affiliationError(err error) error {
	var se stanza.Error
	if !errors.As(err, &se) {
		return err
	}
	switch se.Condition {
	case stanza.Forbidden, stanza.NotAllowed:
		return errors.New("the room doesn't let you")
	case stanza.Conflict:
		return errors.New("the room needs another owner first")
	case stanza.NotAcceptable, stanza.JIDMalformed, stanza.BadRequest:
		return errors.New("the room doesn't take that address")
	}
	return err
}

// DeclineRoomInvite declines inviter's invitation to room, which the room
// relayed (XEP-0045 §7.8.2).
func (a *adapter) DeclineRoomInvite(accountIdx int, room, inviter string) error {
	_, client, err := a.online(accountIdx)
	if err != nil {
		return err
	}
	return client.DeclineRoomInvite(context.Background(), room, inviter, "")
}

// chatStateOptions is how to send a chat state to chat to, reporting
// whether to send one: a room and a private chat in one take theirs
// whenever chat states are on, as there's no knowing whether everyone in
// it shows them.
func (s *accountSession) chatStateOptions(to string) (xmpp.SendOptions, bool) {
	_, standalone := s.chatStatesFor(to)
	return xmpp.SendOptions{Groupchat: s.isRoom(to), MUCPrivate: s.isRoomPrivate(to)}, standalone
}

// chatStatesFor is chatStatesTo for any chat: in a room we're in, or
// privately with an occupant, both kinds go whenever they're enabled.
func (s *accountSession) chatStatesFor(to string) (inMessages, standalone bool) {
	switch {
	case s.isRoom(to):
		st, _ := s.room(to)
		on := chatStatesEnabled.Load() && st.joined
		return on, on
	case s.isRoomPrivate(to):
		on := chatStatesEnabled.Load()
		return on, on
	}
	return s.chatStatesTo(to)
}

// roomTyping broadcasts an occupant's chat state in a room, or in a
// private chat with them; ours, echoed back, isn't shown.
func (s *accountSession) roomTyping(srv *ipc.Server, accountIdx int, ev xmpp.ChatStateEvent) {
	room, nick, _ := strings.Cut(ev.From, "/")
	st, ok := s.room(room)
	if !ok || nick == "" {
		return
	}
	typing := ev.State == xmpp.ChatStateComposing
	if s.isRoomPrivate(ev.From) {
		broadcast(srv, ui.TypingMsg{AccountIdx: accountIdx, From: ev.From, Typing: typing})
	}
	if ev.Groupchat && nick != st.nick {
		broadcast(srv, ui.TypingMsg{AccountIdx: accountIdx, From: room, Nick: nick, Typing: typing})
	}
}

// ModerateOccupant kicks, bans, gives or takes voice from, or makes or
// unmakes a moderator of nick in room. A ban is of their address, which
// the room must have shown us.
func (a *adapter) ModerateOccupant(accountIdx int, room, nick, action string) error {
	_, client, st, err := a.joinedRoom(accountIdx, room)
	if err != nil {
		return err
	}
	o, ok := st.occupants[nick]
	if !ok {
		return fmt.Errorf("%s isn't in the room", nick)
	}
	ctx := context.Background()
	switch action {
	case ui.ModKick:
		err = client.SetRole(ctx, room, nick, "none")
	case ui.ModVoice, ui.ModUnmoderator:
		err = client.SetRole(ctx, room, nick, "participant")
	case ui.ModRevokeVoice:
		err = client.SetRole(ctx, room, nick, "visitor")
	case ui.ModModerator:
		err = client.SetRole(ctx, room, nick, "moderator")
	case ui.ModBan:
		if o.JID == "" {
			return fmt.Errorf("the room doesn't show %s's address", nick)
		}
		err = client.SetAffiliation(ctx, room, o.JID, "outcast")
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	return moderationError(err)
}

// RoomSettings reads room's settings from its configuration form: the
// ones a person sets, not hidden or fixed text.
func (a *adapter) RoomSettings(accountIdx int, room string) ([]ui.RoomSetting, error) {
	s, client, err := a.online(accountIdx)
	if err != nil {
		return nil, err
	}
	if _, ok := s.room(room); !ok {
		return nil, fmt.Errorf("not in %s", room)
	}
	ctx, cancel := context.WithTimeout(context.Background(), roomInfoTimeout)
	defer cancel()
	fields, err := client.RoomConfig(ctx, room)
	if err != nil {
		var se stanza.Error
		if errors.As(err, &se) && (se.Condition == stanza.Forbidden || se.Condition == stanza.NotAllowed) {
			return nil, errors.New("only the room's owners can")
		}
		return nil, err
	}
	return roomSettings(fields), nil
}

// roomSettings is fields as settings, of the kinds there are. A field of
// no type, or one XEP-0004 doesn't list, is text-single (§3.3).
func roomSettings(fields []xmpp.FormField) []ui.RoomSetting {
	kinds := map[string]string{"text-single": "text", "text-private": "secret", "boolean": "bool", "list-single": "choice"}
	unshown := []string{"fixed", "hidden", "jid-single", "jid-multi", "list-multi", "text-multi"}
	var out []ui.RoomSetting
	for _, f := range fields {
		kind, ok := kinds[f.Type]
		if !ok && !slices.Contains(unshown, f.Type) {
			kind, ok = "text", true
		}
		if !ok || f.Var == "" || f.Var == "FORM_TYPE" {
			continue
		}
		setting := ui.RoomSetting{Var: f.Var, Kind: kind, Label: f.Label, Value: f.Value(), Desc: strings.TrimSpace(f.Desc), Required: f.Required != nil}
		if kind == "bool" {
			setting.Value = "0"
			if v := f.Value(); v == "1" || v == "true" {
				setting.Value = "1"
			}
		}
		for _, o := range f.Options {
			setting.Options = append(setting.Options, ui.RoomSettingOption{Value: o.Value, Label: cmp.Or(o.Label, o.Value)})
		}
		out = append(out, setting)
	}
	return out
}

// Room configuration fields kage keeps track of itself (XEP-0045 §16.5.3).
const (
	roomNameField   = "muc#roomconfig_roomname"
	roomSecretField = "muc#roomconfig_roomsecret"
)

// SaveRoomSettings changes room's settings in values, by field. The room
// is asked again what it is after: it may have become private, or stopped
// being, and its encryption with it. A new name and password are ours
// too, and the bookmark's.
func (a *adapter) SaveRoomSettings(accountIdx int, room string, values map[string]string) error {
	s, client, err := a.online(accountIdx)
	if err != nil {
		return err
	}
	if _, ok := s.room(room); !ok {
		return fmt.Errorf("not in %s", room)
	}
	if len(values) == 0 {
		return nil
	}
	ctx := context.Background()
	if err := client.SetRoomConfig(ctx, room, values); err != nil {
		return moderationError(err)
	}
	st, _ := s.room(room)
	name, renamed := values[roomNameField]
	password, rekeyed := values[roomSecretField]
	if renamed || rekeyed {
		if !rekeyed {
			password = st.password
		}
		s.putRoom(room, cmp.Or(name, st.name), st.nick, password, st.bookmarked)
		s.persistRoom(ctx, room)
		st, _ = s.room(room)
		if st.bookmarked {
			if err := client.PublishBookmark(ctx, st.bookmark(room)); err != nil {
				slog.Warn("updating room bookmark", "room", room, "err", err)
			}
		}
		s.broadcastRoomChat(ctx, a.srv, accountIdx, room)
	}
	s.refreshRoomInfo(ctx, client, room)
	s.broadcastRoomState(a.srv, accountIdx, room)
	return nil
}

// moderationError says what a room's refusal of a moderation means.
func moderationError(err error) error {
	var se stanza.Error
	if !errors.As(err, &se) {
		return err
	}
	switch se.Condition {
	case stanza.Forbidden, stanza.NotAllowed:
		return errors.New("the room doesn't let you")
	case stanza.ItemNotFound:
		return errors.New("they're not in the room")
	}
	return err
}

// roomSubjectBounced answers the SetRoomSubject waiting on ev's message,
// reporting whether there was one.
func (s *accountSession) roomSubjectBounced(ev xmpp.MessageBouncedEvent) bool {
	answered := false
	s.updateRoom(bareJID(ev.From), func(st *roomState) {
		if st.subjectWaiter != nil && ev.ID != "" && ev.ID == st.subjectID {
			st.subjectWaiter <- errors.New(cmp.Or(ev.Reason, "the room refused"))
			st.subjectID, st.subjectWaiter = "", nil
			answered = true
		}
	})
	return answered
}

// presenceToRooms sends our new status to every room we're in: a room has
// only the presence sent to it.
func (s *accountSession) presenceToRooms(ctx context.Context, client *xmpp.Client, show string) {
	for _, room := range s.roomAddrs() {
		if st, ok := s.room(room); ok && st.joined {
			if err := client.SetRoomPresence(ctx, room, st.nick, show); err != nil {
				slog.Warn("sending status to room", "room", room, "err", err)
			}
		}
	}
}

// Room archive catch-up (XEP-0313 §3.3.2): the latest page on a first
// join, else everything after the newest message stored.
const (
	roomArchivePage  = 100
	roomArchiveFirst = 50
	// roomArchiveMaxPages guards against a server never reporting complete.
	roomArchiveMaxPages = 2000
)

// syncOwedRoomArchives reads on the archives a drop cut short, of the rooms
// a resumed stream is still in.
func (s *accountSession) syncOwedRoomArchives(ctx context.Context, srv *ipc.Server, accountIdx int, client *xmpp.Client) {
	for _, room := range s.roomAddrs() {
		if st, ok := s.room(room); ok && st.joined && st.info.MAM {
			s.syncRoomArchive(ctx, srv, accountIdx, client, room)
		}
	}
}

// syncRoomArchive reads what room's archive has that we don't, after the
// newest message stored when we joined, or as far as an earlier try got.
func (s *accountSession) syncRoomArchive(ctx context.Context, srv *ipc.Server, accountIdx int, client *xmpp.Client, room string) {
	defer s.rooms.archiveSyncs.lock(room)()
	st, _ := s.room(room)
	if st.archiveFrom == nil {
		return
	}
	cursor := *st.archiveFrom
	// Set by a page the room says may still change (XEP-0313 §4.3.2): the
	// next join reads on from before it.
	unstable := false
	for page := 0; page < roomArchiveMaxPages; page++ {
		res, latest, err := fetchRoomArchivePage(ctx, client, room, cursor)
		if err != nil {
			slog.Warn("reading room archive", "jid", s.account.JID, "room", room, "after", cursor, "err", err)
			if errors.Is(err, xmpp.ErrArchiveUnanswered) {
				s.checkUnanswered(ctx, client)
			}
			return
		}
		var msgs, fetchable []ui.Message
		for _, am := range res.Items {
			ev := roomArchiveEvent(am)
			if msg, _ := roomMessage(ctx, srv, accountIdx, s, ev, true); msg != nil {
				msgs = append(msgs, *msg)
				if mayFetchFromRoom(s, ev, true) {
					fetchable = append(fetchable, *msg)
				}
			}
		}
		slog.Debug("room archive page", "jid", s.account.JID, "room", room, "after", cursor, "items", len(res.Items), "new", len(msgs), "complete", res.Complete)
		if len(msgs) > 0 {
			broadcast(srv, ui.HistorySyncedMsg{AccountIdx: accountIdx, From: room, Messages: msgs})
			st, _ := s.room(room)
			countUnread(ctx, srv, s, room, slices.DeleteFunc(slices.Clone(msgs), func(m ui.Message) bool {
				return !s.roomMessageForUs(ctx, room, st.nick, m)
			}))
			autoDownloadAttachments(srv, accountIdx, s, room, fetchable)
		}
		// The page may be out of date by now: the end it says it is, there's
		// more after. The next stream reads it again.
		if client.Ended() {
			return
		}
		// The latest page is all a first join reads; a later one reads on.
		unstable = unstable || res.Unstable && !latest
		if latest || res.Complete || res.Last == "" || res.Last == cursor.archiveID {
			if !unstable {
				s.setArchiveFrom(ctx, room, nil)
			}
			return
		}
		// A page of nothing worth showing leaves the time as it was: read
		// on from, an older one is safe.
		next := mamCursor{archiveID: res.Last, sentAt: cursor.sentAt}
		if n := len(res.Items); n > 0 {
			next.sentAt = cmp.Or(unixOrZero(res.Items[n-1].SentAt), cursor.sentAt)
		}
		if !unstable {
			s.setArchiveFrom(ctx, room, &next)
		}
		cursor = next
	}
}

// fetchRoomArchivePage fetches the page of room's archive after cursor. An
// id the room no longer knows (item-not-found, or an empty page for it) is
// read on from by its time; without one it's the latest page.
func fetchRoomArchivePage(ctx context.Context, client *xmpp.Client, room string, cursor mamCursor) (page xmpp.ArchivePage, latest bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, archivePageTimeout)
	defer cancel()
	if cursor.archiveID != "" {
		page, err = client.FetchRoomArchive(ctx, room, cursor.archiveID, roomArchivePage)
		unknown := xmpp.ArchiveIDUnknown(err) || err == nil && len(page.Items) == 0 && page.Last == "" && !page.Complete
		if !unknown {
			return page, false, err
		}
		if cursor.sentAt > 0 {
			slog.Debug("room archive read on by time", "room", room, "unknown", cursor.archiveID, "since", cursor.sentAt)
			page, err = client.FetchRoomArchiveSince(ctx, room, time.Unix(cursor.sentAt, 0), roomArchivePage)
			return page, false, err
		}
	}
	page, err = client.FetchRoomArchive(ctx, room, "", roomArchiveFirst)
	return page, true, err
}

// roomArchiveEvent is an item of a room's archive as the message it was.
func roomArchiveEvent(am xmpp.ArchivedMessage) xmpp.MessageEvent {
	ev := xmpp.MessageEvent{
		ID:               cmp.Or(am.ID, am.ArchiveID),
		From:             am.From,
		Body:             am.Body,
		SentAt:           am.SentAt,
		ReplaceID:        am.ReplaceID,
		ReplyToID:        am.ReplyToID,
		Unstyled:         am.Unstyled,
		RetractID:        am.RetractID,
		Moderated:        am.Moderated,
		ReactionTargetID: am.ReactionTargetID,
		Reactions:        am.Reactions,
		Encrypted:        am.Encrypted,
		EncryptedV1:      am.EncryptedV1,
		OOBURLs:          am.OOBURLs,
		Groupchat:        true,
		RoomStanzaID:     am.ArchiveID,
		OccupantID:       am.OccupantID,
		RealJID:          am.RealJID,
	}
	return ev
}

// encryptForRoom encrypts plaintext once for every recipient in room (see
// roomRecipients), with device lists not refreshed lately fetched again. It
// also returns the devices that got no copy.
func encryptForRoom(ctx context.Context, s *accountSession, mgr *omemolib.Manager, protocol omemolib.Protocol, room string, plaintext []byte) (*omemolib.EncryptedMessage, []omemolib.DeviceError, error) {
	recipients := s.roomRecipients(room)
	if len(recipients) == 0 {
		return nil, nil, errors.New("no one in the room to encrypt for yet")
	}
	for _, r := range recipients {
		refreshPeerDevicesIfStale(ctx, s, protocol, r, mgr.SyncDevices)
	}
	enc, deviceErrs, err := mgr.EncryptMessageTo(ctx, recipients, plaintext)
	if err != nil && allUntrusted(deviceErrs) {
		return nil, deviceErrs, fmt.Errorf("no device in %s is trusted: approve them from the participants' menus; message not sent", room)
	}
	if err != nil {
		return nil, deviceErrs, fmt.Errorf("omemo-encrypting for %s: %w (device errors: %v)", room, err, deviceErrs)
	}
	// Each member someone can't read for is told about in the log: a
	// message to the room otherwise looks sent to all.
	keyed := map[omemolib.DeviceID]bool{}
	for _, k := range enc.Keys {
		keyed[k.Device] = true
	}
	for _, r := range recipients {
		devices, err := mgr.KnownDevices(ctx, r)
		if err != nil || !slices.ContainsFunc(devices, func(d omemolib.DeviceID) bool { return keyed[d] }) {
			slog.Warn("send: room message carries no key for a member; they won't read it", "room", room, "member", r, "devices", devices, "err", err)
		}
	}
	for _, de := range deviceErrs {
		slog.Debug("send: room message not encrypted for a device", "room", room, "device_jid", de.Device.JID, "device_id", de.Device.ID, "err", de.Err)
	}
	return enc, deviceErrs, nil
}
