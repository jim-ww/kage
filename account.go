package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"maps"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/gpg"
	"github.com/jim-ww/kage/daemon"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
)

// accountSession is everything needed to send, receive and persist for one
// configured account. client is swapped on reconnect while RPCs read it, so
// it's an atomic pointer.
type accountSession struct {
	account    config.Account
	accountIdx int // index into adapter.sessions; set once at connect time, needed to replay queued sends via adapter.send
	client     atomic.Pointer[xmpp.Client]
	tlsConfig  *tls.Config      // reused on reconnect; nil means Dial's default verified config
	db         *storage.Queries // shared across every account: one database, rows scoped by account.JID
	gpg        gpg.Encrypter
	useGPG     bool // mirrors config.UseGPG; gates gpg encrypt/decrypt on incoming/outgoing messages
	useKeyring bool // mirrors config.UseKeyring; gates whether ResolvePassword tries the OS keyring
	// omemoMgrV2/omemoMgrV1 are nil until setupOmemo builds them on a dialed
	// client. Each protocol has its own identity and device pool.
	//
	// Atomic because reconnects rebuild them while the event loop, MAM
	// backfill and sends read them. Read through omemoV1/omemoV2, once per
	// operation: never re-read halfway through an encrypt.
	omemoMgrV2 atomic.Pointer[omemolib.Manager]
	omemoMgrV1 atomic.Pointer[omemolib.Manager]

	// vcardPhotos is, by bare JID, the hash of the vCard photo each contact
	// last said they have in presence (XEP-0153), "" for none: their avatar
	// where they publish none over PEP.
	vcardPhotos sync.Map

	// unlistedSenders are the devices a message came from that weren't on
	// their owner's device list, by protocol and device, each refetched
	// once (see refreshUnlistedSender).
	unlistedSenders sync.Map

	healing healing

	wish onlineWish // see wantOnline
	own  ownStatus  // see status
	// closing is held by goOffline: coming online again waits for it.
	closing sync.Mutex
	// adapter is what superviseAccount runs s for, for flushQueued.
	adapter atomic.Pointer[adapter]
	// flushing keeps to one flush of a chat's queue at a time: two would
	// send a row twice. Per chat: one may be uploading a file for long.
	flushing chatLocks
	// goingOut are the queued sends too far gone to take back, by LocalID
	// (see claimQueued).
	goingOutMu sync.Mutex
	goingOut   map[string]bool

	// omemoReady is closed once setupOmemo first finishes, so an OMEMO message
	// arriving before that can wait instead of being undecryptable (see
	// waitOmemoReady). nil skips waiting.
	omemoReady     chan struct{}
	omemoReadyOnce sync.Once

	// omemoWaitGaveUp latches once waitOmemoReady timed out, so an account
	// whose OMEMO setup never succeeds stalls its (sequential) event loop
	// once, not on every message.
	omemoWaitGaveUp atomic.Bool

	// peerDeviceSyncedAt is when each protocol+peer's OMEMO device list was
	// last re-fetched, so not every message waits on a PEP IQ.
	peerDeviceSyncedAt map[string]time.Time
	peerDeviceSyncMu   sync.Mutex

	// keys seal private text at rest (crypto/localstore); shared by every
	// account.
	keys *storeKeys

	roster atomic.Pointer[map[string]rosterEntry] // bare JID -> cached roster entry, for display and RenameContact

	// blocked is the server's blocklist (XEP-0191), for showing it.
	blocked blockedSet

	// rooms are the group chats (XEP-0045) the account is in (rooms.go).
	rooms roomSet

	// chatStates is what each contact (bare JID) has shown of chat states
	// (XEP-0085): true once they've sent one, false once they've sent a
	// message without; absent until either. See chatStatesTo.
	chatStatesMu sync.Mutex
	chatStates   map[string]bool

	// chatStatesSent is the chat state each chat was last told, on its own
	// or as a content message's <active/>; absent is active. Held across
	// the send, so two never interleave. See sendChatState.
	chatStateOrder   chatLocks // see lockChatStateOrder
	chatStatesSentMu sync.Mutex
	chatStatesSent   map[string]xmpp.ChatState

	// chatsAway are the chats no TUI shows, each with the timer telling it
	// we're inactive, then gone. See chatHidden.
	chatsAwayMu sync.Mutex
	chatsAway   map[string]*chatAway

	// sentReactions are our reactions by stanza id, kept a while in case
	// one bounces. See revertBouncedReaction.
	sentReactionsMu sync.Mutex
	sentReactions   map[string]sentReaction

	// sentChanges are our edits, reactions and retractions by stanza id,
	// until the server acknowledges them.
	sentChangesMu sync.Mutex
	sentChanges   map[string]sentChange

	// rosterMu serializes roster's copy-modify-store cycles (see
	// mutateRoster): presence, device names and avatars update it from
	// separate goroutines, and overlapping cycles would drop updates.
	rosterMu sync.Mutex

	// omemoMu serializes OMEMO decrypt+persist between the live path and MAM
	// backfill: decrypting one message twice concurrently consumes its
	// prekey or cached message key in the first, failing the second. Held
	// too from reading an OpenPGP message to storing it, and by a change of
	// trust, so no message is stored marked as from a key trusted meanwhile.
	omemoMu sync.Mutex

	// gpgPending is what arrived while the gpg key was locked (gpg_unlock.go).
	gpgPending gpgPending

	// callMu guards call, the account's one call in progress (callsession.go).
	callMu sync.Mutex
	// missedSIDs are the last calls missed as another was on, see
	// firstWhileBusy. Guarded by callMu.
	missedSIDs []string
	call       *callSession

	// transfers are the files being sent or offered over Jingle, by
	// session ID (filetransfer.go).
	transfers sync.Map

	// ackMu guards ackPending/ackTimer, see trackForServerAck.
	ackMu      sync.Mutex
	ackPending []pendingAck
	ackTimer   *time.Timer

	// archiveSyncing keeps to one backfill at a time, archiveSyncAgain has
	// it run again for a caller that came while it ran, and archiveSyncOwed
	// is one cut short, owed once the account is back; see
	// triggerArchiveSync.
	archiveSyncing   atomic.Bool
	archiveSyncAgain atomic.Bool
	archiveSyncOwed  atomic.Bool
}

// triggerArchiveSync runs syncArchive for s. One already running is run
// again once done instead, as it may be past contacts that have more by
// now. One cut short by an unanswered query has the connection checked,
// and is owed: superviseAccount runs it once it's reconnected.
func triggerArchiveSync(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession) {
	s.coalesceArchiveSync(func() bool { return runArchiveSync(ctx, srv, accountIdx, s) })
}

// coalesceArchiveSync is triggerArchiveSync's one-at-a-time part: run, or
// have the run under way run again once done; a run that didn't go through
// isn't repeated.
func (s *accountSession) coalesceArchiveSync(run func() bool) {
	s.archiveSyncAgain.Store(true)
	for s.archiveSyncAgain.Load() && s.archiveSyncing.CompareAndSwap(false, true) {
		s.archiveSyncAgain.Store(false)
		done := run()
		s.archiveSyncing.Store(false)
		if !done {
			return
		}
	}
}

// runArchiveSync is one triggerArchiveSync run, reporting whether it went
// through.
func runArchiveSync(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession) bool {
	client := s.client.Load()
	if client == nil {
		return false
	}
	s.archiveSyncOwed.Store(false)
	slog.Debug("syncArchive starting", "jid", s.account.JID)
	start := time.Now()
	broadcast(srv, ui.HistorySyncStartedMsg{AccountIdx: accountIdx})
	err := syncArchiveWith(ctx, srv, accountIdx, s, client)
	broadcast(srv, ui.HistorySyncFinishedMsg{AccountIdx: accountIdx})
	slog.Debug("syncArchive done", "jid", s.account.JID, "elapsed", time.Since(start), "err", err)
	if err == nil {
		return true
	}
	s.archiveSyncOwed.Store(true)
	slog.Warn("archive sync cut short by an unanswered query", "jid", s.account.JID, "err", err)
	s.checkUnanswered(ctx, client)
	return false
}

// checkUnanswered ends client's stream if it's dead, a query having gone
// unanswered. Every IQ gets an answer (RFC 6120 §8.2.3): none is the stream
// being gone, or the server slow. A dead one would otherwise wait for the
// next keepalive.
func (s *accountSession) checkUnanswered(ctx context.Context, client *xmpp.Client) {
	if ctx.Err() != nil || client.Closed() || client.Ended() {
		return
	}
	endDeadStream(s.account.JID, client, client.CheckAlive(ctx, keepAliveSilence))
}

// archivePageTimeout is how long an archive query's page is waited for.
var archivePageTimeout = 30 * time.Second

type pendingAck struct {
	to, id string
}

// ackDebounce is how long trackForServerAck waits after the last send before
// pinging, so a burst of messages shares one ping.
const ackDebounce = 500 * time.Millisecond

// trackForServerAck has a sent message confirmed as reaching the server: a
// send without error only means it reached the local socket buffer (see
// Message.ServerAcked). With stream management the server says so itself
// (XEP-0198 §4, see markHandled); without, a debounced XEP-0199 ping does,
// its answer coming after the server handled what we sent before it.
func (s *accountSession) trackForServerAck(a *adapter, accountIdx int, to, id string) {
	if client := s.openClient(); client != nil && client.StreamManaged() {
		return
	}
	s.ackMu.Lock()
	defer s.ackMu.Unlock()
	s.ackPending = append(s.ackPending, pendingAck{to: to, id: id})
	if s.ackTimer != nil {
		s.ackTimer.Stop()
	}
	s.ackTimer = time.AfterFunc(ackDebounce, func() {
		s.confirmPendingAcks(context.Background(), a.srv, accountIdx)
	})
}

// confirmPendingAcks pings the server once and marks every queued message
// ServerAcked when it answers, or failed if the stream ends first: without
// stream management nothing says whether they got through. The answer is
// waited for as long as the stream lasts - a slow one isn't a dead one
// (keepAlive tells those apart). Runs on its own goroutine
// (time.AfterFunc), so it recovers its own panics.
func (s *accountSession) confirmPendingAcks(ctx context.Context, srv *ipc.Server, accountIdx int) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic confirming server acks", "jid", s.account.JID, "panic", r, "stack", string(debug.Stack()))
		}
	}()

	s.ackMu.Lock()
	pending := s.ackPending
	s.ackPending = nil
	s.ackTimer = nil
	s.ackMu.Unlock()
	if len(pending) == 0 {
		return
	}

	client := s.openClient()
	if client == nil {
		return // offline: the batch stays unacked rather than guessed
	}

	err := client.Ping(ctx)
	persistCtx, persistCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer persistCancel()
	if err != nil {
		slog.Warn("stream ended before the server confirmed messages; marking them failed", "jid", s.account.JID, "batch", len(pending), "err", err)
		for _, p := range pending {
			s.markSendFailed(persistCtx, srv, accountIdx, p.to, p.id)
		}
		return
	}
	for _, p := range pending {
		s.markServerAcked(persistCtx, srv, accountIdx, p.to, p.id)
	}
}

// settleTimeout bounds how long closing waits for the server to confirm
// what was sent.
const settleTimeout = 2 * time.Second

// settle has what was sent on s's stream confirmed before it's closed on
// purpose, marking failed whatever the server doesn't confirm in time:
// otherwise it would show as neither reaching the server nor failed,
// never to be retried. A change to a message is queued for the next time.
func (s *accountSession) settle(srv *ipc.Server) {
	client := s.openClient()
	if client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), settleTimeout)
	defer cancel()
	if !client.StreamManaged() {
		s.confirmPendingAcks(ctx, srv, s.accountIdx)
		return
	}
	left := client.Settle(ctx)
	if len(left) == 0 {
		return
	}
	slog.Warn("closing with messages the server hasn't confirmed; marking them failed", "jid", s.account.JID, "count", len(left))
	persistCtx, persistCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer persistCancel()
	var failed []string
	for _, m := range s.withoutMoot(left) {
		if c, ok := s.sentChange(m.ID); ok {
			s.requeueChange(persistCtx, m.ID, c, failed)
			continue
		}
		s.markSendFailed(persistCtx, srv, s.accountIdx, s.sentTo(m), m.ID)
		failed = append(failed, m.ID)
	}
}

// markHandled marks the messages the server acknowledged handling
// (XEP-0198 §4) ServerAcked. Chat states and the like among them aren't
// stored, and are passed over.
func (s *accountSession) markHandled(ctx context.Context, srv *ipc.Server, accountIdx int, msgs []xmpp.SentMessage) {
	for _, m := range msgs {
		s.dropSentChange(m.ID)
		s.markServerAcked(ctx, srv, accountIdx, s.sentTo(m), m.ID)
	}
}

// sentTo is the chat address one of our messages is stored under: a
// contact's or room's bare JID, or a room occupant's for a private message.
func (s *accountSession) sentTo(m xmpp.SentMessage) string {
	if m.Type != "groupchat" && s.isRoomPrivate(m.To) {
		return m.To
	}
	return bareJID(m.To)
}

// markServerAcked marks our message id to to as having reached the server.
func (s *accountSession) markServerAcked(ctx context.Context, srv *ipc.Server, accountIdx int, to, id string) {
	n, err := s.db.MarkMessageServerAcked(ctx, storage.MarkMessageServerAckedParams{
		AccountJid: s.account.JID,
		IDAttr:     nullString(id),
		RosterJid:  nullString(to),
	})
	if err != nil {
		slog.Warn("persisting server ack", "jid", s.account.JID, "to", to, "err", err)
	}
	if n == 0 {
		return
	}
	broadcast(srv, ui.MessageServerAckedMsg{AccountIdx: accountIdx, To: to, MessageID: id})
}

// markSendFailed marks our message id to to as never having reached the
// server.
func (s *accountSession) markSendFailed(ctx context.Context, srv *ipc.Server, accountIdx int, to, id string) {
	n, err := s.db.MarkMessageSendFailed(ctx, storage.MarkMessageSendFailedParams{
		AccountJid: s.account.JID,
		IDAttr:     nullString(id),
		RosterJid:  nullString(to),
	})
	if err != nil {
		slog.Warn("persisting send failure", "jid", s.account.JID, "to", to, "err", err)
	}
	if n == 0 {
		return
	}
	broadcast(srv, ui.MessageSendFailedMsg{AccountIdx: accountIdx, To: to, MessageID: id})
}

// unackedResender is the *xmpp.Client resendUnacked needs.
type unackedResender interface {
	Unacked() []xmpp.SentMessage
	Resend(xmpp.SentMessage) error
}

// resendUnacked sends again, on a stream that didn't resume the broken one,
// the messages of ours that stream's server never acknowledged (XEP-0198
// §4). Those to a room, which isn't rejoined yet, are marked failed, and
// changes to a room's messages queued until it is.
func (s *accountSession) resendUnacked(ctx context.Context, a *adapter, client unackedResender) {
	var failed []string
	for _, m := range s.withoutMoot(client.Unacked()) {
		inRoom := m.Type == "groupchat" || s.isRoomPrivate(m.To)
		if c, ok := s.sentChange(m.ID); ok {
			if inRoom {
				s.requeueChange(ctx, m.ID, c, failed)
			} else if err := client.Resend(m); err != nil {
				slog.Warn("resending an unacknowledged change", "jid", s.account.JID, "to", c.to, "err", err)
				s.requeueChange(ctx, m.ID, c, failed)
			}
			continue
		}
		if inRoom {
			s.markSendFailed(ctx, a.srv, s.accountIdx, s.sentTo(m), m.ID)
			failed = append(failed, m.ID)
			continue
		}
		to := bareJID(m.To)
		// Only messages of ours stored, not yet acknowledged: no chat
		// states, receipts or the like gone stale.
		n, err := s.db.MarkMessageResent(ctx, storage.MarkMessageResentParams{
			AccountJid: s.account.JID,
			IDAttr:     nullString(m.ID),
			RosterJid:  nullString(to),
		})
		if err != nil || n == 0 {
			continue
		}
		if err := client.Resend(m); err != nil {
			slog.Warn("resending an unacknowledged message", "jid", s.account.JID, "to", to, "err", err)
			s.markSendFailed(ctx, a.srv, s.accountIdx, to, m.ID)
			failed = append(failed, m.ID)
			continue
		}
		slog.Debug("resent an unacknowledged message", "jid", s.account.JID, "to", to, "id", m.ID)
		s.trackForServerAck(a, s.accountIdx, to, m.ID)
	}
}

// queuedSend is one outbox row for adapter.flushOutbox to replay. filePath
// is set for a staged attachment (uploaded, then sent with body as text).
type queuedSend struct {
	dbID     int64 // storage.Outbox.ID
	to, body string
	opts     ui.SendOptions
	filePath string
}

// enqueueOutbox stores a send for adapter.flushOutbox to replay once online.
// A reaction, retraction or correction of a message that was itself still
// queued has no target ID yet - see adapter.send.
func (s *accountSession) enqueueOutbox(ctx context.Context, to, body string, opts ui.SendOptions) error {
	return s.enqueueOutboxRow(ctx, to, body, opts, "")
}

// queueSend is enqueueOutbox for a send that can't go now, returning
// ui.ErrQueued, or why it isn't queued either.
func (s *accountSession) queueSend(ctx context.Context, to, body string, opts ui.SendOptions) error {
	if err := s.enqueueOutbox(ctx, to, body, opts); err != nil {
		return fmt.Errorf("can't be sent yet, and queuing failed: %w", err)
	}
	s.dropSuperseded(ctx, to, opts)
	slog.Debug("message queued", "jid", s.account.JID, "to", to)
	return ui.ErrQueued
}

// dropSuperseded deletes the failed message a retry sent with opts replaces
// (see ui.SendOptions.SupersedesID), now that the retry is stored.
func (s *accountSession) dropSuperseded(ctx context.Context, to string, opts ui.SendOptions) {
	if opts.SupersedesID == "" {
		return
	}
	if _, err := s.db.DeleteMessageByID(ctx, storage.DeleteMessageByIDParams{
		AccountJid: s.account.JID,
		IDAttr:     nullString(opts.SupersedesID),
		RosterJid:  nullString(to),
	}); err != nil {
		slog.Warn("clearing the failed message a retry replaces", "jid", s.account.JID, "to", to, "err", err)
	}
}

// enqueueOutboxFile is enqueueOutbox's counterpart for a staged attachment's
// upload+send.
func (s *accountSession) enqueueOutboxFile(ctx context.Context, to, text, path string, opts ui.SendOptions) error {
	return s.enqueueOutboxRow(ctx, to, text, opts, path)
}

func (s *accountSession) enqueueOutboxRow(ctx context.Context, to, body string, opts ui.SendOptions, filePath string) error {
	_, err := s.insertOutboxEntry(ctx, to, body, opts, filePath, false, "")
	return err
}

// markOutboxFailed stores a real send failure as a failed outbox row, so a
// restarted TUI still shows the message as failed. A queued one's row is
// marked instead (see queuedSendFailed).
func (s *accountSession) markOutboxFailed(ctx context.Context, to, body string, opts ui.SendOptions, errText string) error {
	_, err := s.insertOutboxEntry(ctx, to, body, opts, "", true, errText)
	return err
}

func (s *accountSession) insertOutboxEntry(ctx context.Context, to, body string, opts ui.SendOptions, filePath string, failed bool, errText string) (storage.Outbox, error) {
	if opts.LocalID != "" {
		if err := s.db.DeleteFailedOutboxEntry(ctx, storage.DeleteFailedOutboxEntryParams{AccountJid: s.account.JID, LocalID: opts.LocalID}); err != nil {
			return storage.Outbox{}, err
		}
	}
	text, stored := sealTextForStore(s.keys, body, opts.OOBURLs, opts.QuotedBody)
	defer stored()
	return s.db.InsertOutboxEntry(ctx, storage.InsertOutboxEntryParams{
		AccountJid:       s.account.JID,
		LocalID:          opts.LocalID,
		ToAttr:           to,
		Body:             text.body.String,
		KeyGen:           text.gen,
		FilePath:         nullString(filePath),
		ReplaceID:        nullString(opts.ReplaceID),
		ReplyToID:        nullString(opts.ReplyToID),
		QuotedAuthor:     nullString(opts.QuotedAuthor),
		QuotedBody:       text.quote,
		RetractID:        nullString(opts.RetractID),
		ReactionTargetID: nullString(opts.ReactionTargetID),
		Reactions:        joinOOBURLs(opts.Reactions),
		OobUrls:          text.attachments,
		Failed:           failed,
		ErrorText:        nullString(errText),
	})
}

// pendingOutboxMessagesByPeer is every queued or failed new message and
// attachment in the outbox, by recipient, oldest first, to show at the end
// of their chat. Reactions, retractions and corrections are skipped: they
// change a message already shown.
func pendingOutboxMessagesByPeer(ctx context.Context, queries *storage.Queries, acct config.Account, k *storeKeys) (map[string][]ui.Message, error) {
	rows, err := queries.ListOutboxByAccount(ctx, acct.JID)
	if err != nil {
		return nil, err
	}
	byPeer := make(map[string][]ui.Message)
	for _, r := range rows {
		if r.Replaceid.Valid || r.Retractid.Valid || r.Reactiontargetid.Valid {
			continue
		}
		byPeer[r.Toattr] = append(byPeer[r.Toattr], outboxRowToMessage(r, k))
	}
	return byPeer, nil
}

// loadOutbox is every not-failed outbox send, oldest first, for flushOutbox
// - which must never resend one the user already saw fail.
func (s *accountSession) loadOutbox(ctx context.Context) ([]queuedSend, error) {
	rows, err := s.db.ListPendingOutboxByAccount(ctx, s.account.JID)
	if err != nil {
		return nil, err
	}
	queued := make([]queuedSend, len(rows))
	for i, r := range rows {
		queued[i] = s.openQueued(r)
	}
	return queued, nil
}

func (s *accountSession) openQueued(r storage.Outbox) queuedSend {
	text := openOutboxText(r, s.keys)
	return queuedSend{
		dbID:     r.ID,
		to:       r.Toattr,
		body:     text.body.String,
		filePath: r.Filepath.String,
		opts: ui.SendOptions{
			LocalID:          r.Localid,
			ReplaceID:        r.Replaceid.String,
			ReplyToID:        r.Replytoid.String,
			QuotedAuthor:     r.Quotedauthor.String,
			QuotedBody:       text.quote.String,
			RetractID:        r.Retractid.String,
			ReactionTargetID: r.Reactiontargetid.String,
			Reactions:        splitOOBURLs(r.Reactions),
			OOBURLs:          splitOOBURLs(text.attachments),
		},
	}
}

// nextQueued is the row of to's queue after the one with id after, 0 for
// the first; false when there's none.
func (s *accountSession) nextQueued(ctx context.Context, to string, after int64) (storage.Outbox, bool) {
	row, err := s.db.NextPendingOutboxEntry(ctx, storage.NextPendingOutboxEntryParams{
		AccountJid: s.account.JID, ToAttr: to, AfterID: after,
	})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.Warn("reading a chat's queue", "jid", s.account.JID, "to", to, "err", err)
	}
	return row, err == nil
}

var errGoingOut = errors.New("it's being sent already")

// claimQueued takes q to send it, false if the user has deleted it: from
// then on, until release, they can't.
func (s *accountSession) claimQueued(ctx context.Context, q queuedSend) (release func(), ok bool) {
	s.goingOutMu.Lock()
	defer s.goingOutMu.Unlock()
	if row, ok := s.nextQueued(ctx, q.to, q.dbID-1); !ok || row.ID != q.dbID {
		return nil, false
	}
	if s.goingOut == nil {
		s.goingOut = map[string]bool{}
	}
	s.goingOut[q.opts.LocalID] = true
	return func() {
		s.goingOutMu.Lock()
		defer s.goingOutMu.Unlock()
		delete(s.goingOut, q.opts.LocalID)
	}, true
}

// discardQueued is deleteOutboxByLocalID for the user, errGoingOut if it's
// too late for that.
func (s *accountSession) discardQueued(ctx context.Context, localID string) (to string, found bool, err error) {
	s.goingOutMu.Lock()
	defer s.goingOutMu.Unlock()
	if s.goingOut[localID] {
		return "", false, errGoingOut
	}
	return s.deleteOutboxByLocalID(ctx, localID)
}

func (s *accountSession) deleteOutboxRow(ctx context.Context, dbID int64) error {
	return s.db.DeleteOutboxEntry(ctx, dbID)
}

// deleteOutboxByLocalID discards a queued send unsent. found is false if it's
// gone already, e.g. flushOutbox sent it meanwhile.
func (s *accountSession) deleteOutboxByLocalID(ctx context.Context, localID string) (to string, found bool, err error) {
	to, err = s.db.DeleteOutboxEntryByLocalID(ctx, storage.DeleteOutboxEntryByLocalIDParams{
		AccountJid: s.account.JID,
		LocalID:    localID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return to, err == nil, err
}

// rosterEntry is a contact's cached roster state.
type rosterEntry struct {
	Name      string
	Subs      string
	Ask       bool                  // a subscription request we sent is still pending
	Requested bool                  // they asked for our presence, not answered yet (the server asks again at every login until it is)
	Presence  ui.Presence           // last known live presence; zero value (PresenceOffline) until a PresenceEvent arrives
	Resources []ui.ResourcePresence // currently online devices (full-JID resources), sorted by resource name
}

// setRosterPresence records bareJID's live presence in the roster cache, so
// a TUI attaching later gets it from listAccounts. resource ("" if none) is
// folded into Resources.
func (s *accountSession) setRosterPresence(bareJID, resource string, presence ui.Presence) {
	s.mutateRoster(func(entries map[string]rosterEntry) {
		e := entries[bareJID]
		was := e.Presence
		e.Resources = ui.WithResource(e.Resources, resource, presence)
		if resource == "" {
			e.Presence = presence
		} else {
			e.Presence = ui.AggregatePresence(e.Resources)
		}
		// Logs changes of the aggregate, which the chat list shows, not of
		// each stanza.
		if was != e.Presence {
			slog.Debug("contact presence changed", "jid", s.account.JID, "contact", bareJID,
				"resource", resource, "resource_presence", presence, "from", was, "to", e.Presence)
		}
		entries[bareJID] = e
	})
}

// forgetPresence marks every contact offline, in the cache and every TUI,
// for a connection that's gone: their going offline meanwhile never reaches
// us, and the next connection's server only tells who's online.
func (s *accountSession) forgetPresence(srv *ipc.Server, accountIdx int) {
	for contact, e := range derefRoster(s.roster.Load()) {
		resources := make([]string, 0, len(e.Resources)+1)
		for _, r := range e.Resources {
			resources = append(resources, r.Resource)
		}
		if len(resources) == 0 && e.Presence != ui.PresenceOffline {
			resources = append(resources, "") // known from a presence without a resource
		}
		for _, resource := range resources {
			s.setRosterPresence(contact, resource, ui.PresenceOffline)
			broadcast(srv, ui.PresenceMsg{AccountIdx: accountIdx, From: contact, Presence: ui.PresenceOffline, Resource: resource})
		}
	}
}

// resolveDeviceName looks up a contact resource's client name (XEP-0030
// disco#info), caches and broadcasts it. Runs on its own goroutine: many
// clients answer slowly or never, and the UI shows the resource until then.
func (s *accountSession) resolveDeviceName(ctx context.Context, srv *ipc.Server, accountIdx int, bareJID, resource string) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic resolving device name", "jid", s.account.JID, "peer", bareJID, "resource", resource, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	// Asked once per device, not on every presence it sends (XEP-0030
	// §6.1).
	for _, r := range derefRoster(s.roster.Load())[bareJID].Resources {
		if r.Resource == resource && r.Name != "" {
			return
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := s.client.Load()
	if client == nil {
		return
	}
	name, err := client.DeviceName(ctx, bareJID+"/"+resource)
	if err != nil || name == "" {
		return
	}

	s.mutateRoster(func(entries map[string]rosterEntry) {
		e := entries[bareJID]
		// Copied: concurrent readers share the old slice.
		e.Resources = slices.Clone(e.Resources)
		for i := range e.Resources {
			if e.Resources[i].Resource == resource {
				e.Resources[i].Name = name
			}
		}
		entries[bareJID] = e
	})

	broadcast(srv, ui.DeviceNameMsg{
		AccountIdx: accountIdx,
		From:       bareJID,
		Resource:   resource,
		Name:       name,
	})
}

func derefRoster(m *map[string]rosterEntry) map[string]rosterEntry {
	if m == nil {
		return nil
	}
	return *m
}

// liveClient is the account's client, or an error while it's offline, or
// going to be: what's sent on a stream being closed may never arrive.
func (s *accountSession) liveClient() (*xmpp.Client, error) {
	client := s.client.Load()
	if client == nil || client.Closed() || client.Ended() || s.unwanted() {
		return nil, fmt.Errorf("account %s is offline", s.account.JID)
	}
	return client, nil
}

// openClient is s's client, though its stream may have ended by itself, or
// nil if there's none or it was closed on purpose.
func (s *accountSession) openClient() *xmpp.Client {
	if client := s.client.Load(); client != nil && !client.Closed() {
		return client
	}
	return nil
}

// writeLost reports whether a write to client failed for its stream ending:
// the write fails first, the end is noticed next.
func writeLost(client *xmpp.Client) bool {
	select {
	case <-client.Done():
		return true
	case <-time.After(time.Second):
		return false
	}
}

// noteChatStates records whether peer has shown doing chat states.
func (s *accountSession) noteChatStates(peer string, supported bool) {
	s.chatStatesMu.Lock()
	defer s.chatStatesMu.Unlock()
	if s.chatStates == nil {
		s.chatStates = map[string]bool{}
	}
	s.chatStates[peer] = supported
}

// chatStatesTo says what chat states may go to peer, as XEP-0085 §5.1 has
// it without asking their client: content messages carry <active/> until
// peer replies without chat states - that's how they're asked - and
// typing notifications on their own only go once peer has shown sending
// chat states too. None at all when chat_states_disabled, nor to anyone
// who may not see our presence (§9).
func (s *accountSession) chatStatesTo(peer string) (inMessages, standalone bool) {
	if !chatStatesEnabled.Load() || !s.seesPresence(peer) {
		return false, false
	}
	s.chatStatesMu.Lock()
	defer s.chatStatesMu.Unlock()
	supported, known := s.chatStates[peer]
	return !known || supported, known && supported
}

// seesPresence reports whether sender may see our presence: our own
// account, or a contact subscribed to it. Delivery receipts (XEP-0184 §8)
// and chat states (XEP-0085 §9) tell that we're online, so only they get
// them. Until the roster's loaded, anyone, as before it was asked.
func (s *accountSession) seesPresence(sender string) bool {
	if sender == bareJID(s.account.JID) {
		return true
	}
	entries := s.roster.Load()
	if entries == nil {
		return true
	}
	e, ok := (*entries)[sender]
	return ok && (e.Subs == "from" || e.Subs == "both")
}

// now is the time by the server's clock (see xmpp.Client.Now), which dates
// what the server archives: what we store under it sorts with that.
func (s *accountSession) now() time.Time {
	if client := s.client.Load(); client != nil {
		return client.Now()
	}
	return time.Now()
}

// rosterName is bareJID's roster name, or bareJID if it has none.
func (s *accountSession) rosterName(bareJID string) string {
	entries := s.roster.Load()
	if entries == nil {
		return bareJID
	}
	if e, ok := (*entries)[bareJID]; ok && e.Name != "" {
		return e.Name
	}
	return bareJID
}

// seesOurPresence reports whether bareJID is subscribed to our presence
// (subscription "from" or "both"): it already knows when we're online.
func (s *accountSession) seesOurPresence(bareJID string) bool {
	entries := s.roster.Load()
	if entries == nil {
		return false
	}
	subs := (*entries)[bareJID].Subs
	return subs == "from" || subs == "both"
}

// inRoster reports whether bareJID has a roster entry, i.e. a chat row.
func (s *accountSession) inRoster(bareJID string) bool {
	entries := s.roster.Load()
	if entries == nil {
		return false
	}
	_, ok := (*entries)[bareJID]
	return ok
}

// isContact reports whether bareJID is a server roster item, one the user
// added or accepted: a chat a stranger's message opened has a local entry
// alone (see ensureChat), with no subscription.
func (s *accountSession) isContact(bareJID string) bool {
	entries := s.roster.Load()
	if entries == nil {
		return false
	}
	e, ok := (*entries)[bareJID]
	return ok && e.Subs != ""
}

// subscribed reports whether bareJID is a contact sharing presence with us
// either way, or one we asked to.
func (s *accountSession) subscribed(bareJID string) bool {
	e, ok := derefRoster(s.roster.Load())[bareJID]
	return ok && (e.Ask || e.Subs == "to" || e.Subs == "from" || e.Subs == "both")
}

// ownResources is this account's other online devices' resources, known
// from their presence like a contact's (RFC 6121 §4.4.2). Lets
// rejectAndNotifyOwnDevices address each one: not every server fans a
// bare-JID message out to all of them.
func (s *accountSession) ownResources() []string {
	return s.onlineResources(s.account.JID)
}

// onlineResources are bareJID's resources online now, as their presence
// says.
func (s *accountSession) onlineResources(bareJID string) []string {
	entries := s.roster.Load()
	if entries == nil {
		return nil
	}
	e, ok := (*entries)[bareJID]
	if !ok {
		return nil
	}
	resources := make([]string, 0, len(e.Resources))
	for _, r := range e.Resources {
		if r.Presence != ui.PresenceOffline {
			resources = append(resources, r.Resource)
		}
	}
	return resources
}

// connectAndSuperviseAccount reports an account's stored chats first, then
// connects, backfills through MAM (XEP-0313) and supervises the connection.
func connectAndSuperviseAccount(ctx context.Context, srv *ipc.Server, a *adapter, idx int, acct config.Account, queries *storage.Queries, k *storeKeys) {
	// Only here, once per daemon: listAccounts builds this again for every
	// TUI attaching, when transfers may well be under way.
	interruptFileTransfers(ctx, queries, acct.JID)
	slog.Debug("connectAccountLocal starting", "jid", acct.JID)
	start := time.Now()
	sess, uiAcct, err := connectAccountLocal(ctx, acct, queries, k)
	if err != nil {
		slog.Debug("connectAccountLocal failed", "jid", acct.JID, "elapsed", time.Since(start), "err", err)
		broadcast(srv, ui.AccountConnectErrorMsg{Index: idx, Err: wireError(err.Error())})
		return
	}
	sess.accountIdx = idx
	sess.useGPG = a.useGPG
	sess.useKeyring = a.useKeyring
	slog.Debug("connectAccountLocal done", "jid", acct.JID, "elapsed", time.Since(start), "chats", len(uiAcct.Chats))

	// Registered before dialing, which can take long offline: a send
	// meanwhile must find the session and queue.
	a.mu.Lock()
	a.sessions[idx] = sess
	a.mu.Unlock()

	if uiAcct.Status == ui.PresenceOffline {
		uiAcct.Connecting = false
		broadcast(srv, ui.AccountConnectedMsg{Index: idx, Account: uiAcct})
		return
	}
	broadcast(srv, ui.AccountConnectedMsg{Index: idx, Account: uiAcct})

	slog.Debug("connectAccountLive starting", "jid", acct.JID)
	start = time.Now()
	want, _ := sess.wantOnline(ctx)
	newChats, newMessages, newHistoryMore, err := connectAccountLive(ctx, want, a, sess)
	if want.Err() != nil {
		tellNewChats(srv, idx, newChats, newMessages)
		return // taken offline meanwhile
	}
	if err != nil {
		slog.Debug("connectAccountLive failed", "jid", acct.JID, "elapsed", time.Since(start), "err", err)
		broadcast(srv, ui.AccountConnectErrorMsg{Index: idx, Err: wireError(err.Error())})
		go retryInitialConnect(ctx, want, srv, a, idx, sess)
		return
	}
	slog.Debug("connectAccountLive done", "jid", acct.JID, "elapsed", time.Since(start), "new_chats", len(newChats))

	broadcast(srv, ui.AccountLiveMsg{Index: idx, NewChats: newChats, NewMessages: newMessages, NewHistoryMore: newHistoryMore, SupportsInvisible: invisibleSupported(sess)})
	if client := sess.client.Load(); client != nil {
		go sess.refreshBlocklist(ctx, srv, client)
	}

	// Alongside syncArchive, not after it: events arriving during a long
	// backfill would wait unprocessed.
	go superviseAccount(ctx, want, srv, a, idx, sess)
	// Sends queued by a previous run.
	go a.flushOutbox(ctx, sess)

	triggerArchiveSync(ctx, srv, idx, sess)
}

// tellNewChats tells the TUIs of the chats a connection loaded before the
// account was taken offline: the next one takes their contacts for known.
func tellNewChats(srv *ipc.Server, accountIdx int, chats []ui.Chat, messages map[int][]ui.Message) {
	for i, chat := range chats {
		broadcast(srv, ui.ChatAddedMsg{AccountIdx: accountIdx, Chat: chat, Messages: messages[i]})
	}
}

// retryInitialConnect retries connectAccountLive with backoff after the first
// attempt failed. Unlike reconnectWithBackoff it repeats the whole first-time
// setup, then carries on as connectAndSuperviseAccount does.
func retryInitialConnect(ctx, want context.Context, srv *ipc.Server, a *adapter, idx int, sess *accountSession) {
	const maxBackoff = 60 * time.Second
	backoff := time.Second
	for {
		if !sess.waitToRetry(want, backoff) {
			return
		}

		newChats, newMessages, newHistoryMore, err := connectAccountLive(ctx, want, a, sess)
		if err != nil {
			slog.Warn("retrying initial connect failed", "jid", sess.account.JID, "err", err, "backoff", backoff)
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
			continue
		}

		slog.Debug("initial connect succeeded on retry", "jid", sess.account.JID)
		broadcast(srv, ui.AccountLiveMsg{Index: idx, NewChats: newChats, NewMessages: newMessages, NewHistoryMore: newHistoryMore, SupportsInvisible: invisibleSupported(sess)})
		if client := sess.client.Load(); client != nil {
			go sess.refreshBlocklist(ctx, srv, client)
		}
		go superviseAccount(ctx, want, srv, a, idx, sess)
		go a.flushOutbox(ctx, sess)

		triggerArchiveSync(ctx, srv, idx, sess)
		return
	}
}

// connectAccountLocal loads acct's stored roster and history, no network.
// The returned ui.Account has Connecting set.
func connectAccountLocal(ctx context.Context, acct config.Account, queries *storage.Queries, k *storeKeys) (*accountSession, ui.Account, error) {
	keyring, err := contactKeyring()
	if err != nil {
		return nil, ui.Account{}, fmt.Errorf("account %s: contacts' OpenPGP keys: %w", acct.JID, err)
	}
	sess := &accountSession{
		account:    acct,
		db:         queries,
		gpg:        gpg.Encrypter{Imported: keyring},
		keys:       k,
		omemoReady: make(chan struct{}),
	}
	rows, err := queries.ListRoster(ctx, acct.JID)
	if err != nil {
		return nil, ui.Account{}, fmt.Errorf("account %s: loading local roster: %w", acct.JID, err)
	}
	slog.Debug("local roster loaded", "jid", acct.JID, "contacts", len(rows))
	entries := make(map[string]rosterEntry, len(rows))
	for _, r := range rows {
		entries[r.Jid] = rosterEntry{Name: r.Name, Subs: r.Subs, Ask: r.Ask}
	}
	// Stored directly: nothing else has sess yet.
	sess.roster.Store(&entries)
	// Before any chat is built: a room's is built differently.
	roomRows := sess.loadRooms(ctx)

	unreadRows, err := queries.ListChatUnread(ctx, acct.JID)
	if err != nil {
		slog.Warn("loading chat unread counts", "jid", acct.JID, "err", err)
	}
	unread := make(map[string]int, len(unreadRows))
	for _, r := range unreadRows {
		unread[r.Rosterjid] = int(r.Count)
	}
	// Only chats in the roster count towards the badge: a count without a
	// chat row could never be cleared.
	badge := make(map[string]int, len(unread))
	for _, r := range rows {
		if n := unread[r.Jid]; n > 0 {
			badge[r.Jid] = n
		}
	}
	for _, r := range roomRows {
		if n := unread[r.Jid]; n > 0 {
			badge[r.Jid] = n
		}
	}
	for _, addr := range sess.privateAddrs() {
		if n := unread[addr]; n > 0 {
			badge[addr] = n
		}
	}
	unreadBadge.seedAccount(acct.JID, badge)

	draftRows, err := queries.ListChatDrafts(ctx, acct.JID)
	if err != nil {
		slog.Warn("loading chat drafts", "jid", acct.JID, "err", err)
	}
	drafts := make(map[string]string, len(draftRows))
	for _, r := range draftRows {
		drafts[r.Rosterjid] = loadDraft(r, k)
	}

	pendingByPeer, err := pendingOutboxMessagesByPeer(ctx, queries, acct, k)
	if err != nil {
		slog.Warn("loading pending outbox messages", "jid", acct.JID, "err", err)
	}

	chats := make([]ui.Chat, 0, len(rows))
	messages := make(map[int][]ui.Message, len(rows))
	historyMore := make(map[int]bool, len(rows))
	for _, r := range rows {
		// A room's address on the roster is the room we're in, not a contact.
		if sess.isRoom(r.Jid) {
			continue
		}
		i := len(chats)
		chat, hist, hasMore := sess.newChat(ctx, r.Jid, r.Name, pendingByPeer[r.Jid])
		chat.Unread, chat.Draft, chat.Subscription, chat.SubscriptionPending = unread[r.Jid], drafts[r.Jid], r.Subs, r.Ask
		if len(hist) > 0 {
			messages[i] = hist
		}
		chats = append(chats, chat)
		historyMore[i] = hasMore
	}
	for _, r := range roomRows {
		i := len(chats)
		chat, hist, hasMore := sess.newRoomChat(ctx, r.Jid)
		chat.Unread, chat.Draft = unread[r.Jid], drafts[r.Jid]
		if len(hist) > 0 {
			messages[i] = hist
		}
		chats = append(chats, chat)
		historyMore[i] = hasMore
	}
	for _, addr := range sess.privateAddrs() {
		i := len(chats)
		chat, hist, hasMore := sess.newPrivateChat(ctx, addr)
		chat.Unread, chat.Draft = unread[addr], drafts[addr]
		if len(hist) > 0 {
			messages[i] = hist
		}
		chats = append(chats, chat)
		historyMore[i] = hasMore
	}
	return sess, ui.Account{Name: acct.JID, Alias: acct.Alias, Chats: chats, Messages: messages, HistoryMore: historyMore, Connecting: true, Status: accountStatus(acct.Status)}, nil
}

// connectAccountLive dials sess's account, sets up GPG and OMEMO, and merges
// the live roster into sess's. It returns chats only for contacts new to
// it, and their history by their index among these.
func connectAccountLive(ctx, want context.Context, a *adapter, sess *accountSession) ([]ui.Chat, map[int][]ui.Message, map[int]bool, error) {
	slog.Debug("resolving password", "jid", sess.account.JID)
	start := time.Now()
	password, err := sess.account.ResolvePassword(sess.useKeyring)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("account %s: %w", sess.account.JID, err)
	}
	slog.Debug("password resolved", "jid", sess.account.JID, "elapsed", time.Since(start))

	var tlsConfig *tls.Config // nil: Dial's default verified config
	slog.Debug("dialing", "jid", sess.account.JID)
	start = time.Now()
	client, err := xmpp.Connect(want, sess.account.JID, password, tlsConfig)
	if err != nil {
		slog.Debug("dial failed", "jid", sess.account.JID, "elapsed", time.Since(start), "err", err)
		return nil, nil, nil, fmt.Errorf("account %s: %w", sess.account.JID, err)
	}
	slog.Debug("dialed", "jid", sess.account.JID, "elapsed", time.Since(start))
	sess.tlsConfig = tlsConfig
	if !sess.useClient(want, client) {
		client.Close()
		return nil, nil, nil, fmt.Errorf("account %s: taken offline while connecting", sess.account.JID)
	}
	client.SetReceiptPolicy(sess.seesPresence)
	client.SetJingleCheck(sess.jingleVerdict)
	defer sess.watchSetup(want)()

	// GPG, OMEMO and the roster fetch are independent, so run concurrently.
	var wg sync.WaitGroup
	if sess.useGPG && sess.account.GPGKeyID != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slog.Debug("publishOwnGPGKey starting", "jid", sess.account.JID)
			start := time.Now()
			publishOwnGPGKey(ctx, sess)
			slog.Debug("publishOwnGPGKey done", "jid", sess.account.JID, "elapsed", time.Since(start))
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		slog.Debug("setupOmemo starting", "jid", sess.account.JID)
		start := time.Now()
		setupOmemo(ctx, sess)
		slog.Debug("setupOmemo done", "jid", sess.account.JID, "elapsed", time.Since(start))
	}()

	// Warmed here so listAccounts, which a starting TUI waits on, doesn't
	// make this round trip.
	wg.Add(1)
	go func() {
		defer wg.Done()
		discoCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		start := time.Now()
		supported := client.InvisibleSupported(discoCtx)
		slog.Debug("invisible-presence support resolved", "jid", sess.account.JID, "supported", supported, "elapsed", time.Since(start))
	}()

	slog.Debug("fetching live roster", "jid", sess.account.JID)
	start = time.Now()
	contacts, _, err := sess.fetchRoster(ctx, client)
	if err != nil {
		slog.Debug("roster fetch failed", "jid", sess.account.JID, "elapsed", time.Since(start), "err", err)
		wg.Wait()
		client.Close()
		return nil, nil, nil, fmt.Errorf("account %s: fetching roster: %w", sess.account.JID, err)
	}
	slog.Debug("live roster fetched", "jid", sess.account.JID, "elapsed", time.Since(start), "contacts", len(contacts))
	wg.Wait()
	if err := sess.sendInitialPresence(ctx, a, client); err != nil {
		return nil, nil, nil, err
	}
	go sess.refreshOwnPhoto(ctx, client)

	// A pre-fetch snapshot, used only to decide which contacts are new to
	// us (and so need a chat row built below). The authoritative merge
	// happens in one shot further down, under rosterMu.
	snapshot := derefRoster(sess.roster.Load())

	// Loaded once up front rather than per-contact: a chatDraft row can exist
	// for a JID even when it's not yet "known" to the roster cache below
	// (e.g. the contact was removed and re-added while a draft sat unsent).
	draftRows, err := sess.db.ListChatDrafts(ctx, sess.account.JID)
	if err != nil {
		slog.Warn("loading chat drafts", "jid", sess.account.JID, "err", err)
	}
	drafts := make(map[string]string, len(draftRows))
	for _, r := range draftRows {
		drafts[r.Rosterjid] = loadDraft(r, sess.keys)
	}

	var newChats []ui.Chat
	newChatIdx := make(map[string]int)
	newMessages := make(map[int][]ui.Message)
	newHistoryMore := make(map[int]bool)
	for _, c := range contacts {
		prior, known := snapshot[c.JID]
		if err := sess.db.UpsertRoster(ctx, storage.UpsertRosterParams{
			AccountJid: sess.account.JID, Jid: c.JID, Name: c.Name, Subs: c.Subscription, Ask: c.Ask,
		}); err != nil {
			slog.Warn("persisting roster entry", "jid", c.JID, "err", err)
		}
		if known {
			continue
		}
		idx := len(newChats)
		chat, hist, hasMore := sess.newChat(ctx, c.JID, c.Name, nil)
		chat.Draft, chat.Presence, chat.Resources = drafts[c.JID], prior.Presence, prior.Resources
		chat.Subscription, chat.SubscriptionPending = c.Subscription, c.Ask
		if len(hist) > 0 {
			newMessages[idx] = hist
		}
		newChatIdx[c.JID] = idx
		newChats = append(newChats, chat)
		newHistoryMore[idx] = hasMore
	}
	// Presence may have arrived during the fetch, so only the fields the
	// roster is authoritative for are written onto the current entries.
	merged := sess.mutateRoster(func(entries map[string]rosterEntry) {
		for _, c := range contacts {
			e := entries[c.JID]
			e.Name, e.Subs, e.Ask = c.Name, c.Subscription, c.Ask
			entries[c.JID] = e
		}
	})
	// Chats built above captured presence from the pre-fetch snapshot; give
	// them whatever the merge settled on.
	for jid, idx := range newChatIdx {
		entry, ok := merged[jid]
		if !ok {
			continue
		}
		chat := newChats[idx]
		if chat.Presence == entry.Presence && slices.Equal(chat.Resources, entry.Resources) {
			continue
		}
		chat.Presence, chat.Resources = entry.Presence, entry.Resources
		newChats[idx] = chat
	}

	resyncPeerDeviceLists(ctx, sess, merged)

	return newChats, newMessages, newHistoryMore, nil
}

// deviceResyncWorkers is how many contacts' device lists
// resyncPeerDeviceLists fetches at once.
const deviceResyncWorkers = 4

// setupSilence is keepAliveSilence for a connection still being set up,
// checked as often: nothing works before it's done.
var setupSilence = keepAliveSilence

// watchSetup ends s's stream if its connection dies while being set up,
// before superviseAccount watches it, so what waits on it fails. It watches
// until stop is called.
func (s *accountSession) watchSetup(want context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(want)
	done := make(chan struct{})
	go func() {
		defer close(done)
		keepAlive(ctx, s, setupSilence, setupSilence)
	}()
	return func() {
		cancel()
		<-done
	}
}

// resyncPeerDeviceLists re-fetches every contact's OMEMO device lists on
// connect. The manager only refreshes an empty cached list by itself and
// otherwise relies on PEP pushes, which can be missed while offline.
// Best-effort, in the background: each contact's server answers for itself,
// or never does. A send to one not re-fetched yet does so first (see
// refreshPeerDevicesIfStale).
func resyncPeerDeviceLists(ctx context.Context, s *accountSession, roster map[string]rosterEntry) {
	s.forgetPeerDeviceSyncs(maps.Keys(roster))
	// Read once: a reconnect can swap them mid-loop.
	v2, v1 := s.omemoV2(), s.omemoV1()
	go func() {
		_ = forEachConcurrently(ctx, maps.Keys(roster), deviceResyncWorkers, func(ctx context.Context, peer string) error {
			recoverAndLog(s.account.JID, "resyncing omemo device lists", func() {
				s.resyncPeerDevices(ctx, omemolib.ProtocolV2, v2, peer)
				s.resyncPeerDevices(ctx, omemolib.ProtocolV1, v1, peer)
			})
			return nil // the others' are still wanted
		})
	}()
}

func (s *accountSession) resyncPeerDevices(ctx context.Context, protocol omemolib.Protocol, mgr *omemolib.Manager, peer string) {
	if mgr == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	if err := mgr.SyncDevices(ctx, peer); err != nil {
		slog.Debug("resyncing omemo device list on connect failed", "protocol", protocol, "peer", peer, "jid", s.account.JID, "err", err)
		return
	}
	s.notePeerDevicesSynced(protocol, peer)
	slog.Debug("resynced omemo device list on connect", "protocol", protocol, "peer", peer, "jid", s.account.JID)
}

// interruptFileTransfers marks the transfers a daemon that stopped left
// unfinished as failed: nothing carries them on.
func interruptFileTransfers(ctx context.Context, queries *storage.Queries, accountJID string) {
	if err := queries.InterruptFileTransfers(ctx, accountJID); err != nil {
		slog.Warn("marking unfinished file transfers", "jid", accountJID, "err", err)
	}
}

// connectAccount is connectAccountLocal and connectAccountLive in one, for a
// newly added account, which has no stored history to show first.
func connectAccount(ctx context.Context, a *adapter, acct config.Account) (*accountSession, ui.Account, error) {
	sess, uiAcct, err := connectAccountLocal(ctx, acct, a.queries, a.keys)
	if err != nil {
		return nil, ui.Account{}, err
	}
	sess.useGPG = a.useGPG
	sess.useKeyring = a.useKeyring

	want, _ := sess.wantOnline(ctx)
	newChats, newMessages, newHistoryMore, err := connectAccountLive(ctx, want, a, sess)
	if err != nil {
		return nil, ui.Account{}, err
	}
	uiAcct.Status = ui.PresenceOnline

	stored := len(uiAcct.Chats)
	uiAcct.Chats = append(uiAcct.Chats, newChats...)
	if uiAcct.Messages == nil {
		uiAcct.Messages = make(map[int][]ui.Message)
	}
	for idx, msgs := range newMessages {
		uiAcct.Messages[stored+idx] = msgs
	}
	if uiAcct.HistoryMore == nil {
		uiAcct.HistoryMore = make(map[int]bool)
	}
	for idx, more := range newHistoryMore {
		uiAcct.HistoryMore[stored+idx] = more
	}
	uiAcct.Connecting = false

	return sess, uiAcct, nil
}

// superviseAccount runs listen for s, reconnecting after an unexpected
// disconnect, until the client is closed on purpose.
func superviseAccount(ctx, want context.Context, srv *ipc.Server, a *adapter, accountIdx int, s *accountSession) {
	s.adapter.Store(a)
	go keepAlive(want, s, keepAliveInterval, keepAliveSilence)

	resumed := false
	for {
		// Every new stream has to enter its rooms again; a resumed one is
		// still in them.
		if !resumed {
			go enterRooms(ctx, srv, accountIdx, s)
		}
		go selfPingRooms(ctx, srv, accountIdx, s, s.client.Load())
		// Found before the first file is sent, not by it; a stream that
		// carries on another already knows it.
		go recoverAndLog(s.account.JID, "prefetching the upload service", func() {
			s.client.Load().PrefetchUploadService(ctx)
		})
		listen(ctx, srv, accountIdx, s)

		client := s.client.Load()
		if client.Closed() || want.Err() != nil {
			s.roomsOffline(srv, accountIdx)
			return
		}
		slog.Warn("account disconnected; reconnecting", "jid", s.account.JID, "err", client.Err())
		resumed = reconnectWithBackoff(ctx, want, a, s, client)
		if want.Err() != nil {
			s.roomsOffline(srv, accountIdx)
			return
		}

		// What was sent while disconnected is only in the archive, unless
		// the server kept it for the resumed stream; a sync the drop cut
		// short is owed either way.
		// Alongside listen, as at the first connect: events arriving during
		// a long backfill would wait unprocessed.
		if !resumed || s.archiveSyncOwed.Load() {
			go triggerArchiveSync(ctx, srv, accountIdx, s)
		}
		// A new stream reads them as it enters the rooms.
		if resumed {
			go s.syncOwedRoomArchives(ctx, srv, accountIdx, s.client.Load())
		}
	}
}

const (
	// keepAliveInterval is how often each account pings its server: under
	// the idle timeout of NATs on the path.
	keepAliveInterval = 60 * time.Second

	// keepAliveSilence is how long a connection may go with nothing read
	// from the server and nothing we write moving before it's taken for
	// dead (see xmpp.Client.CheckAlive). Generous: a false positive costs a
	// reconnect and a MAM resync.
	keepAliveSilence = 20 * time.Second
)

// wallNow is the current time without its monotonic clock reading, so
// durations between such times are wall clock time. The monotonic clock
// stops while the machine sleeps (Linux CLOCK_MONOTONIC), which would hide
// a sleep from keepAlive; a wall clock step counts as one too, costing only
// a reconnect.
func wallNow() time.Time {
	return time.Now().Round(0)
}

// keepAliveWait is how long to wait before the next keepalive: interval,
// or half the idle time the server says it allows (XEP-0478) if that's
// shorter, so it never takes us for idle.
func keepAliveWait(client *xmpp.Client, interval time.Duration) time.Duration {
	if client == nil {
		return interval
	}
	if idle := client.IdleTimeout(); idle > 0 && idle/2 < interval {
		return max(idle/2, time.Second)
	}
	return interval
}

// keepAlive pings s's server on a timer, killing the connection when a ping
// goes unanswered so superviseAccount reconnects. A half-open TCP connection
// (NAT timeout, sleep) never errors on read, and writes still succeed
// locally, so an idle account wouldn't notice otherwise.
//
// A tick arriving long after the last one means the machine slept or the
// process was suspended: messages sent meanwhile are only in the archive,
// so that forces a reconnect and resync too, even if the connection still
// works.
func keepAlive(ctx context.Context, s *accountSession, interval, silence time.Duration) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic in keepalive", "jid", s.account.JID, "panic", r, "stack", string(debug.Stack()))
		}
	}()

	const suspendGapThreshold = 3 * keepAliveInterval

	timer := time.NewTimer(interval)
	defer timer.Stop()
	lastTick := wallNow()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}

		now := wallNow()
		gap := now.Sub(lastTick)
		lastTick = now

		client, err := s.liveClient()
		timer.Reset(keepAliveWait(client, interval))
		if err != nil {
			continue // offline; reconnectWithBackoff owns getting back
		}

		if gap > suspendGapThreshold {
			slog.Warn("keepalive: large gap since last tick, likely process suspend; forcing reconnect", "jid", s.account.JID, "gap", gap)
			client.Kill()
			continue
		}

		err = client.CheckAlive(ctx, silence)
		if err == nil {
			continue
		}
		if client.Closed() || ctx.Err() != nil {
			return // shutting down, not a dead connection
		}
		// Otherwise the stream ended by itself; superviseAccount reconnects.
		endDeadStream(s.account.JID, client, err)
	}
}

// callKeepAliveSilence is keepAliveSilence for a call that lost its media,
// leaving time to reconnect within recoveryTimeout.
const callKeepAliveSilence = 8 * time.Second

// checkAlive ends s's stream if its connection is dead, as keepAlive does,
// for a call that lost its media.
func (s *accountSession) checkAlive() {
	client, err := s.liveClient()
	if err != nil {
		return
	}
	if err := client.CheckAlive(context.Background(), callKeepAliveSilence); err != nil {
		endDeadStream(s.account.JID, client, err)
	}
}

// endDeadStream ends client's stream if err, from CheckAlive, says it's
// gone, so superviseAccount reconnects, and reports whether it did: a dead
// connection is just closed, a broken stream is closed with a stream error
// first (RFC 6120 §4.6.1, §4.6.2).
func endDeadStream(jid string, client *xmpp.Client, err error) bool {
	switch {
	case errors.Is(err, xmpp.ErrBrokenStream):
		slog.Warn("stream broken: the server acknowledges but doesn't answer; reconnecting", "jid", jid, "silence", keepAliveSilence)
		client.EndBroken()
	case errors.Is(err, xmpp.ErrSilent):
		slog.Warn("connection silent; reconnecting", "jid", jid, "silence", keepAliveSilence)
		client.Kill()
	default:
		return false
	}
	return true
}

// reconnectWithBackoff retries connecting with exponential backoff (capped
// at 60s) after prev's stream broke, until it succeeds or want is done, then
// stores the new client on s and starts sending what was queued while it was
// offline: detached, as nothing reads the new stream's events until this
// returns, and an upload can take long. It reports whether prev's stream was
// resumed (XEP-0198), which keeps the roster, presence and rooms as they
// were; until it's known not to be, they're left showing as they were.
func reconnectWithBackoff(ctx, want context.Context, a *adapter, s *accountSession, prev *xmpp.Client) bool {
	const maxBackoff = 60 * time.Second
	backoff := time.Second

	var held *heldPresence
	forget := func() {
		if held == nil {
			held = s.goDark(a.srv, s.accountIdx)
		}
	}
	if !prev.Resumable() {
		forget()
	}

	for {
		if want.Err() != nil {
			forget()
			return false
		}

		password, err := s.account.ResolvePassword(s.useKeyring)
		if err == nil {
			var client *xmpp.Client
			client, err = xmpp.Reconnect(want, prev, password, s.tlsConfig)
			if err == nil && !s.useClient(want, client) {
				client.Close()
				continue
			}
			if err == nil {
				client.SetReceiptPolicy(s.seesPresence)
				client.SetJingleCheck(s.jingleVerdict)
				if !client.Resumed() {
					// Before anything newer can be sent on it.
					s.resendUnacked(ctx, a, client)
				}
				// The OMEMO managers' Transport is bound to the dead client.
				setupOmemo(ctx, s)
				if client.Resumed() {
					slog.Debug("account stream resumed", "jid", s.account.JID)
					if held != nil {
						s.comeBack(a.srv, s.accountIdx, held)
					}
					s.resumeStatus(ctx, a, prev, client)
					go a.flushOutbox(ctx, s)
					return true
				}
				forget()
				// First: a new stream gets no roster pushes until it asked
				// for the roster (see refreshRoster).
				refreshRoster(ctx, a.srv, s.accountIdx, s, client)
				if s.sendInitialPresence(ctx, a, client) != nil {
					return false
				}
				go s.refreshOwnPhoto(ctx, client)
				go s.refreshBlocklist(ctx, a.srv, client)
				resyncPeerDeviceLists(ctx, s, derefRoster(s.roster.Load()))
				slog.Debug("account reconnected", "jid", s.account.JID)
				go a.flushOutbox(ctx, s)
				return false
			}
		}
		forget()

		slog.Warn("reconnecting failed; retrying", "jid", s.account.JID, "err", err, "backoff", backoff)
		s.waitToRetry(want, backoff)
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// listen handles one account's xmpp events until its client's Events
// channel closes.
func listen(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession) {
	for ev := range s.client.Load().Events() {
		dispatchEvent(ctx, srv, accountIdx, s, ev)
	}
}

// dispatchEvent handles one xmpp.Event. Its recover is the only panic
// boundary for event handling: one bad event mustn't kill the daemon.
func dispatchEvent(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession, ev xmpp.Event) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic handling xmpp event", "jid", s.account.JID, "event_type", fmt.Sprintf("%T", ev), "panic", r, "stack", string(debug.Stack()))
		}
	}()
	if s.blockedLocally(ev) {
		slog.Debug("dropping an event from a contact blocked in kage", "jid", s.account.JID, "event_type", fmt.Sprintf("%T", ev))
		return
	}
	switch ev := ev.(type) {
	case xmpp.PresenceEvent:
		from := bareJID(ev.From)
		resource := resourcePart(ev.From)
		presence := mapPresence(ev)
		slog.Debug("presence received", "jid", s.account.JID, "from", from, "resource", resource, "presence", presence, "available", ev.Available, "show", ev.Show)
		s.setRosterPresence(from, resource, presence)
		if !ev.Available {
			s.peerWentOffline(ctx, ev.From)
			s.transferPeerWentOffline(ev.From)
		}
		broadcast(srv, ui.PresenceMsg{
			AccountIdx: accountIdx,
			From:       from,
			Presence:   presence,
			Resource:   resource,
		})
		if from == bareJID(s.account.JID) && ev.VCardPhotoKnown {
			// Another of our devices changed our photo (XEP-0153 §4.3).
			if client := s.client.Load(); client != nil {
				if hash, known := client.OwnPhotoHash(); known && hash != ev.VCardPhoto {
					go s.refreshOwnPhoto(ctx, client)
				}
			}
		}
		if presence != ui.PresenceOffline && resource != "" {
			go s.resolveDeviceName(ctx, srv, accountIdx, from, resource)
			// Avatars are fetched as contacts come online, rather than
			// for the whole roster on connect, and again when the vCard
			// photo they say they have changes.
			if ev.VCardPhotoKnown && s.noteVCardPhoto(from, ev.VCardPhoto) {
				go s.syncAvatar(ctx, srv, accountIdx, from)
			} else {
				go s.syncAvatarOnce(ctx, srv, accountIdx, from)
			}
		}
	case xmpp.SubscriptionRequestEvent:
		s.handleSubscriptionRequest(ctx, srv, accountIdx, bareJID(ev.From))
	case xmpp.RosterPushEvent:
		s.handleRosterPush(ctx, srv, accountIdx, ev)
	case xmpp.BlocklistPushEvent:
		s.applyBlocklistPush(srv, ev)
	case xmpp.MessageEvent:
		handleIncomingMessage(ctx, srv, accountIdx, s, ev)
	case xmpp.JingleMessageEvent:
		s.handleJingleMessage(ctx, srv, accountIdx, ev)
	case xmpp.JingleEvent:
		s.handleJingle(ctx, srv, accountIdx, ev)
	case xmpp.JingleErrorEvent:
		s.handleJingleError(ctx, ev)
	case xmpp.MessageBouncedEvent:
		s.handleBounce(ctx, srv, accountIdx, ev)
	case xmpp.RoomPresenceEvent:
		s.handleRoomPresence(ctx, srv, accountIdx, ev)
	case xmpp.PresenceErrorEvent:
		if !s.handlePresenceError(srv, accountIdx, ev) {
			slog.Debug("presence error", "jid", s.account.JID, "from", ev.From, "reason", ev.Reason)
		}
	case xmpp.RoomConfigChangedEvent:
		if client, err := s.liveClient(); err == nil && s.isRoom(ev.Room) {
			go func() {
				s.refreshRoomInfo(ctx, client, ev.Room)
				s.broadcastRoomState(srv, accountIdx, ev.Room)
			}()
		}
	case xmpp.RoomSubjectEvent:
		s.handleRoomSubject(ctx, srv, accountIdx, ev)
	case xmpp.RoomInviteEvent:
		if s.isRoom(bareJID(ev.Sender)) && !ev.Mediated {
			// From someone in a room, not from the room.
			ev.From = ev.Sender
		}
		if s.newInvite(ev, time.Now()) {
			broadcast(srv, ui.RoomInviteMsg{AccountIdx: accountIdx, Room: ev.Room, From: ev.From, Reason: ev.Reason, Password: ev.Password, Mediated: ev.Mediated})
		}
	case xmpp.VoiceRequestEvent:
		if s.isRoom(ev.Room) {
			broadcast(srv, ui.VoiceRequestMsg{AccountIdx: accountIdx, Room: ev.Room, Nick: ev.Nick, JID: ev.JID})
		}
	case xmpp.RoomInviteDeclinedEvent:
		broadcast(srv, ui.RoomInviteDeclinedMsg{AccountIdx: accountIdx, Room: ev.Room, From: ev.From, Reason: ev.Reason})
	case xmpp.BookmarksChangedEvent:
		if client, err := s.liveClient(); err == nil {
			go s.syncBookmarks(ctx, srv, accountIdx, client)
		}
	case xmpp.ChatStateEvent:
		if s.isRoom(bareJID(ev.From)) {
			s.roomTyping(srv, accountIdx, ev)
			return
		}
		s.noteChatStates(bareJID(ev.From), true)
		broadcast(srv, ui.TypingMsg{
			AccountIdx: accountIdx,
			From:       bareJID(ev.From),
			Typing:     ev.State == xmpp.ChatStateComposing,
		})
	case xmpp.MessagesHandledEvent:
		s.markHandled(ctx, srv, accountIdx, ev.Messages)
	case xmpp.MessageDeliveredEvent:
		from := bareJID(ev.From)
		if s.isRoom(from) {
			// An occupant's receipt is for a private message to them: our
			// room messages aren't theirs to acknowledge (XEP-0184 §5.3).
			if !s.isRoomPrivate(ev.From) {
				return
			}
			from = ev.From
		}
		if _, err := s.db.MarkMessageDelivered(ctx, storage.MarkMessageDeliveredParams{
			AccountJid: s.account.JID,
			IDAttr:     nullString(ev.ID),
			RosterJid:  nullString(from),
		}); err != nil {
			slog.Warn("persisting delivery receipt", "err", err)
		}
		broadcast(srv, ui.MessageDeliveredMsg{
			AccountIdx: accountIdx,
			From:       from,
			MessageID:  ev.ID,
		})
	case xmpp.AvatarChangedEvent:
		from := bareJID(ev.From)
		slog.Debug("received avatar PEP push", "from", from, "jid", s.account.JID)
		// Not syncAvatarOnce: the avatar changed.
		go s.syncAvatar(ctx, srv, accountIdx, from)
	case xmpp.OpenPGPKeysChangedEvent:
		if from := bareJID(ev.From); from != "" && s.useGPG {
			go openPGPKeysChanged(ctx, s, from)
		}
	case xmpp.DeviceListChangedEvent:
		from := bareJID(ev.From)
		// Our own JID must not be skipped: it's how our other clients'
		// device changes arrive, and without them our messages carry no
		// key for those devices.
		slog.Debug("received omemo device-list PEP push", "protocol", ev.Protocol, "from", from, "jid", s.account.JID)
		if from == "" {
			return
		}
		mgr := s.omemoV2()
		if ev.Protocol == omemolib.ProtocolV1 {
			mgr = s.omemoV1()
		}
		if mgr == nil {
			return
		}
		// Off the event loop: a slow fetch mustn't hold up messages.
		go func() {
			if err := mgr.SyncDevices(ctx, from); err != nil {
				slog.Warn("resyncing omemo device list after PEP push", "protocol", ev.Protocol, "from", from, "err", err)
				return
			}
			slog.Debug("resynced omemo device list after PEP push", "protocol", ev.Protocol, "from", from, "jid", s.account.JID)
			if from == bareJID(s.account.JID) {
				reannounceOwnDevice(ctx, s, ev.Protocol, mgr)
			}
		}()
	}
}

// presenceNames is each ui.Presence's config.toml status name, also its
// <show/> value (RFC 6121 §4.7.2.1) for chat/away/xa/dnd. Online has none:
// "" in config, no <show/> on the wire.
var presenceNames = map[ui.Presence]string{
	ui.PresenceChat: "chat", ui.PresenceAway: "away", ui.PresenceXA: "xa", ui.PresenceDND: "dnd",
	ui.PresenceOffline: "offline", ui.PresenceInvisible: "invisible",
}

// accountStatus maps a config.Account's status name to its ui.Presence;
// anything unknown is online.
func accountStatus(name string) ui.Presence {
	for p, n := range presenceNames {
		if n == name {
			return p
		}
	}
	return ui.PresenceOnline
}

// presenceShow is the <show/> value SetPresence sends for status, "" for
// none (offline is handled by not connecting rather than by any stanza).
func presenceShow(status ui.Presence) string {
	switch status {
	case ui.PresenceChat, ui.PresenceAway, ui.PresenceXA, ui.PresenceDND:
		return presenceNames[status]
	}
	return ""
}

// mapPresence reduces an xmpp.PresenceEvent to the UI's Presence enum.
func mapPresence(ev xmpp.PresenceEvent) ui.Presence {
	if !ev.Available {
		return ui.PresenceOffline
	}
	if p := accountStatus(ev.Show); presenceShow(p) != "" {
		return p
	}
	return ui.PresenceOnline
}

// syncArchive backfills every contact's history from the server archive
// (XEP-0313 MAM): what was sent from other devices or while offline.
// Best-effort per contact, since not every server offers MAM. A query that
// goes unanswered stops it with an error wrapping
// xmpp.ErrArchiveUnanswered: the stream is likely gone, so the contacts
// after it would each wait out the same timeout.
func syncArchive(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession) error {
	return syncArchiveWith(ctx, srv, accountIdx, s, s.client.Load())
}

func syncArchiveWith(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession, client *xmpp.Client) error {
	lastCursor := make(map[string]mamCursor)
	if cursors, err := s.db.ListMamSyncCursors(ctx, s.account.JID); err == nil {
		for _, row := range cursors {
			lastCursor[row.Rosterjid] = mamCursor{archiveID: row.Archiveid, sentAt: row.Lastsentat}
		}
	}

	entries := s.roster.Load()
	if entries == nil {
		return nil
	}
	// With no cursor stored for any contact, this account has never synced
	// (just added): its whole archive is history, not unread. A resumed sync
	// brings what arrived while offline.
	countsUnread := len(lastCursor) > 0
	slog.Debug("syncArchive: contacts to check", "jid", s.account.JID, "contacts", len(*entries))

	// Several contacts at once: each costs at least a round trip even with
	// nothing new. What they store still goes one item at a time (see
	// processMAMItem).
	return forEachConcurrently(ctx, maps.Keys(*entries), archiveSyncWorkers, func(ctx context.Context, peerJID string) error {
		start := time.Now()
		_, err := syncArchiveForContact(ctx, srv, accountIdx, s, client, peerJID, lastCursor[peerJID], false, countsUnread)
		slog.Debug("syncArchiveForContact done", "jid", s.account.JID, "peer", peerJID, "elapsed", time.Since(start), "err", err)
		return err
	})
}

// archiveSyncWorkers is how many contacts' archives syncArchive fetches at
// once.
const archiveSyncWorkers = 4

// forEachConcurrently runs fn for every item, n at a time. The first error
// cancels the ctx the others get, stops handing out items, and is returned
// once those running are done.
func forEachConcurrently[T any](ctx context.Context, items iter.Seq[T], n int, fn func(context.Context, T) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	work := make(chan T)
	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	for range n {
		wg.Go(func() {
			for item := range work {
				if err := fn(ctx, item); err != nil {
					errOnce.Do(func() { firstErr = err; cancel() })
				}
			}
		})
	}
feed:
	for item := range items {
		select {
		case work <- item:
		case <-ctx.Done():
			break feed
		}
	}
	close(work)
	wg.Wait()
	return firstErr
}

// mamCursor is how far a contact's archive has been backfilled: the archive
// id to resume after and its item's time (0 if unknown). The time is kept
// with it because the cursor may sit on an item that has no messages row
// (see recoverMAMCursor).
type mamCursor struct {
	archiveID string
	sentAt    int64
}

// unixOrZero is t as a Unix timestamp, 0 for the zero time.
func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// syncArchiveForContact pages through peerJID's archive after cursor,
// storing and broadcasting each page, and returns how many new messages it
// stored. It stops with an error wrapping xmpp.ErrArchiveUnanswered when a
// query goes unanswered, which says nothing about the archive: the cursor
// stays where the last answered page left it.
//
// resync walks it all to pick up items an earlier sync skipped: they still
// decrypt from the ratchet's skipped-message keys as long as the session
// they're in isn't replaced, so it doesn't heal (see mamWalk) and leaves
// the stored cursor alone (moved back, the next plain sync would heal on
// the old items).
//
// countsUnread counts what it stores as unread: messages that arrived while
// offline, not a first backfill of a whole archive.
func syncArchiveForContact(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession, client *xmpp.Client, peerJID string, cursor mamCursor, resync, countsUnread bool) (int, error) {
	const pageSize = 50
	maxPages := 200 // guards against a misbehaving server never reporting complete
	if resync {
		maxPages = 2000 // the whole archive, not what's new since the cursor
	}

	ownBare := bareJID(s.account.JID)
	name := s.rosterName(peerJID)

	walk := &mamWalk{healed: make(map[omemolib.Device]bool), resync: resync}
	stored := 0
	// Once a page wasn't stable, no later cursor is kept either: it would
	// skip past it.
	unstableSeen := false

	for page := 0; page < maxPages; page++ {
		var newMsgs []ui.Message
		prev := cursor
		pageCtx, cancel := context.WithTimeout(ctx, archivePageTimeout)
		pageStart := time.Now()
		res, err := client.FetchArchive(pageCtx, peerJID, cursor.archiveID, pageSize)
		cancel()
		slog.Debug("mam page fetched", "jid", s.account.JID, "peer", peerJID, "page", page, "elapsed", time.Since(pageStart), "after", prev.archiveID, "items", len(res.Items), "last", res.Last, "complete", res.Complete, "err", err)
		if errors.Is(err, xmpp.ErrArchiveUnanswered) {
			return stored, err
		}
		if err != nil && !(cursor.archiveID != "" && xmpp.ArchiveIDUnknown(err)) {
			break // no MAM here
		}
		if err != nil || (len(res.Items) == 0 && res.Last == "") {
			// The server no longer knows the cursor's id (item-not-found,
			// XEP-0313 §5.1.2), or answers an empty page for it as some
			// do; retry from its time instead.
			if cursor.archiveID == "" {
				break
			}
			recovered, ok, err := s.recoverMAMCursor(ctx, client, peerJID, cursor, pageSize)
			if err != nil {
				return stored, err
			}
			if !ok {
				break
			}
			res = recovered
		}
		complete := res.Complete

		stop := false
		for _, am := range res.Items {
			cursor = mamCursor{archiveID: am.ArchiveID, sentAt: unixOrZero(am.SentAt)}
			// The server archived what a contact blocked in kage sent.
			if localBlocks.has(s.account.JID, peerJID) && bareJID(am.From) != ownBare {
				continue
			}

			outcome := s.processMAMItem(ctx, srv, accountIdx, peerJID, ownBare, name, am, walk)
			if outcome.stopSync && !resync {
				stop = true
				break
			}
			if outcome.msg != nil {
				newMsgs = append(newMsgs, *outcome.msg)
			}
		}
		stored += len(newMsgs)
		if len(newMsgs) > 0 {
			broadcast(srv, ui.HistorySyncedMsg{AccountIdx: accountIdx, From: peerJID, Messages: newMsgs})
			if countsUnread {
				// Messages that arrived while offline count as unread, and
				// are fetched as live ones are.
				countUnread(ctx, srv, s, peerJID, newMsgs)
				autoDownloadAttachments(srv, accountIdx, s, peerJID, fromContacts(s, peerJID, newMsgs))
			}
		}
		// Resume from where the server says the page ended, not from the last
		// item kept: chat states and receipts are archived too and filtered
		// out, so a page can yield no items without being the end. The time
		// stays the last seen item's: as a recovery <start>, older is safe
		// and newer would skip.
		if !stop && res.Last != "" {
			cursor.archiveID = res.Last
		}
		// Advanced even when no item got a messages row, or an undecryptable
		// one would be retried on every sync. Also written when only the
		// time changed, so a recovery walk isn't repeated. Not past a page
		// the server says may still change: the next sync asks again
		// (XEP-0313 §4.3.2).
		if res.Unstable && !unstableSeen {
			slog.Debug("mam page not stable yet; cursor kept for the next sync", "jid", s.account.JID, "peer", peerJID)
		}
		unstableSeen = unstableSeen || res.Unstable
		if cursor != prev && !resync && !unstableSeen {
			if err := s.db.UpsertMamSyncCursor(ctx, storage.UpsertMamSyncCursorParams{
				AccountJid: s.account.JID,
				RosterJid:  peerJID,
				ArchiveID:  cursor.archiveID,
				LastSentAt: cursor.sentAt,
			}); err != nil {
				slog.Warn("persisting mam sync cursor", "peer", peerJID, "err", err)
			}
		}
		if stop || complete || cursor.archiveID == prev.archiveID {
			break
		}
	}
	return stored, nil
}

// recoverMAMCursor re-fetches from cursor's time with an XEP-0313 <start>
// filter, for when the RSM <after> query came back empty though the server
// accepted the id. Without a time (a cursor stored before it was recorded),
// it's looked up from the messages table, and failing that the archive is
// re-walked from the start - safe, since processMAMItem dedupes. ok is false
// if this comes back empty too, so the empty page was real; err is set only
// for a query that went unanswered (xmpp.ErrArchiveUnanswered).
func (s *accountSession) recoverMAMCursor(ctx context.Context, client *xmpp.Client, peerJID string, cursor mamCursor, max uint64) (page xmpp.ArchivePage, ok bool, err error) {
	var since time.Time
	if cursor.sentAt > 0 {
		since = time.Unix(cursor.sentAt, 0)
	} else if delay, err := s.db.GetMessageDelayByArchiveID(ctx, storage.GetMessageDelayByArchiveIDParams{
		AccountJid: s.account.JID,
		ArchiveID:  sql.NullString{String: cursor.archiveID, Valid: true},
	}); err == nil {
		since = time.Unix(delay, 0)
	}

	pageCtx, cancel := context.WithTimeout(ctx, archivePageTimeout)
	defer cancel()
	page, err = client.FetchArchiveSince(pageCtx, peerJID, since, max)
	slog.Debug("mam start-date fallback fetched", "jid", s.account.JID, "peer", peerJID, "since", since, "full_rewalk", since.IsZero(), "items", len(page.Items), "last", page.Last, "complete", page.Complete, "err", err)
	if errors.Is(err, xmpp.ErrArchiveUnanswered) {
		return xmpp.ArchivePage{}, false, err
	}
	if err != nil || (len(page.Items) == 0 && page.Last == "") {
		return xmpp.ArchivePage{}, false, nil
	}
	return page, true, nil
}

// mamWalk is the state of one syncArchiveForContact walk processMAMItem
// needs.
type mamWalk struct {
	// healed is the sender devices this walk already healed a broken
	// session with: one broken session fails every message after it.
	healed map[omemolib.Device]bool
	// resync is a re-walk of the whole archive (see syncArchiveForContact):
	// it neither heals nor stores what it can't decrypt, most of which is
	// old - or purged here, its key long used.
	resync bool
}

// mamItemOutcome is one archive item's result: a new message to report,
// and/or stopSync once an item turned out already stored.
type mamItemOutcome struct {
	msg      *ui.Message
	stopSync bool
}

// processMAMItem decrypts and stores one archive item, under s.omemoMu.
func (s *accountSession) processMAMItem(ctx context.Context, srv *ipc.Server, accountIdx int, peerJID, ownBare, name string, am xmpp.ArchivedMessage, walk *mamWalk) mamItemOutcome {
	s.omemoMu.Lock()
	defer s.omemoMu.Unlock()

	// Checked before decrypting: an OMEMO message can't be decrypted twice,
	// its key is consumed. Stored already by an earlier sync...
	if exists, err := s.db.MessageExistsByArchiveID(ctx, storage.MessageExistsByArchiveIDParams{
		AccountJid: s.account.JID,
		ArchiveID:  nullString(am.ArchiveID),
	}); err == nil && exists {
		return mamItemOutcome{}
	}

	// ...or by the live path, which has no archive id...
	if am.ID != "" {
		if exists, err := s.db.MessageExistsByIDAttr(ctx, storage.MessageExistsByIDAttrParams{
			AccountJid: s.account.JID,
			RosterJid:  nullString(peerJID),
			IDAttr:     nullString(am.ID),
		}); err == nil && exists {
			return mamItemOutcome{}
		}
	}

	// ...or purged here since (see purgedMessages in schema.sql)...
	if purged, err := s.db.MessagePurgedByArchiveID(ctx, storage.MessagePurgedByArchiveIDParams{
		AccountJid: s.account.JID,
		ArchiveID:  nullString(am.ArchiveID),
	}); err == nil && purged {
		return mamItemOutcome{}
	}
	if am.ID != "" {
		if purged, err := s.db.MessagePurgedByIDAttr(ctx, storage.MessagePurgedByIDAttrParams{
			AccountJid: s.account.JID,
			RosterJid:  peerJID,
			IDAttr:     nullString(am.ID),
		}); err == nil && purged {
			return mamItemOutcome{}
		}
	}

	// ...or a correction already applied, which has no row of its own (see
	// appliedCorrections in schema.sql).
	if am.ArchiveID != "" {
		if exists, err := s.db.CorrectionAppliedByArchiveID(ctx, storage.CorrectionAppliedByArchiveIDParams{
			AccountJid: s.account.JID,
			ArchiveID:  nullString(am.ArchiveID),
		}); err == nil && exists {
			return mamItemOutcome{}
		}
	}
	if am.ID != "" {
		if exists, err := s.db.CorrectionAppliedByIDAttr(ctx, storage.CorrectionAppliedByIDAttrParams{
			AccountJid: s.account.JID,
			RosterJid:  peerJID,
			IDAttr:     nullString(am.ID),
		}); err == nil && exists {
			return mamItemOutcome{}
		}
	}

	// Retractions, reactions and corrections change a stored message, which
	// may be on screen, so they're applied and broadcast right away.
	if am.RetractID != "" {
		am.RetractID = s.correctedBy(ctx, peerJID, am.RetractID)
		n, err := s.db.MarkMessageRetracted(ctx, storage.MarkMessageRetractedParams{
			AccountJid: s.account.JID,
			IDAttr:     nullString(am.RetractID),
			RosterJid:  nullString(peerJID),
			Sent:       bareJID(am.From) == ownBare,
		})
		if err != nil {
			slog.Warn("persisting mam retraction", "peer", peerJID, "err", err)
		}
		if n > 0 {
			broadcast(srv, ui.MessageRetractedMsg{AccountIdx: accountIdx, From: peerJID, RetractID: am.RetractID})
		}
		return mamItemOutcome{}
	}
	if am.ReactionTargetID != "" {
		reactor := bareJID(am.From)
		if reactor == ownBare {
			reactor = meReactorJID
		}
		am.ReactionTargetID = s.correctedBy(ctx, peerJID, am.ReactionTargetID)
		if ok, err := replaceReactions(ctx, s, peerJID, am.ReactionTargetID, reactor, am.Reactions, am.SentAt); err != nil {
			slog.Warn("persisting mam reactions", "peer", peerJID, "err", err)
		} else if !ok {
			return mamItemOutcome{}
		}
		broadcast(srv, ui.MessageReactionsMsg{
			AccountIdx: accountIdx,
			From:       peerJID,
			MessageID:  am.ReactionTargetID,
			Reactions:  loadReactionsForMessage(ctx, s, peerJID, am.ReactionTargetID),
		})
		return mamItemOutcome{}
	}

	if am.Body == "" && am.Encrypted == nil && am.EncryptedV1 == nil && am.OpenPGP == nil && am.ReplaceID == "" && am.Unreadable == "" {
		return mamItemOutcome{}
	}

	body := am.Body
	oobURLs := am.OOBURLs
	e2eEncrypted := am.Encrypted != nil || am.EncryptedV1 != nil || am.OpenPGP != nil || am.Unreadable != ""
	e2eeMethod := ""
	switch {
	case am.Encrypted != nil:
		e2eeMethod = "omemo-v2"
	case am.EncryptedV1 != nil:
		e2eeMethod = "omemo-v1"
	case am.OpenPGP != nil:
		e2eeMethod = "gpg"
	}
	decryptFailed, untrusted := false, ""
	var gpgLocked *openPGPMessage
	if am.Unreadable != "" {
		body, oobURLs, decryptFailed = unreadableBody(am.Unreadable), nil, true
	} else if am.Encrypted != nil || am.EncryptedV1 != nil {
		var mgr *omemolib.Manager
		var protocol omemolib.Protocol
		var enc *omemolib.EncryptedMessage
		var decodeErr error
		if am.Encrypted != nil {
			mgr, protocol = s.omemoV2(), omemolib.ProtocolV2
			enc, decodeErr = xmpp.DecodeOmemoMessage(am.Encrypted, bareJID(am.From))
		} else {
			mgr, protocol = s.omemoV1(), omemolib.ProtocolV1
			enc, decodeErr = xmpp.DecodeOmemoMessageV1(am.EncryptedV1, bareJID(am.From))
		}
		if mgr != nil && decodeErr == nil {
			refreshUnlistedSender(ctx, s, protocol, mgr, enc.Sender)
		}
		if mgr == nil {
			slog.Warn("mam: decrypting omemo message failed", "jid", s.account.JID, "peer", peerJID, "archive_id", am.ArchiveID, "from", am.From, "sent_at", am.SentAt, "err", "omemo isn't ready")
			body = "[message could not be decrypted: omemo isn't ready]"
			decryptFailed = true
		} else if decodeErr != nil {
			slog.Warn("mam: decrypting omemo message failed", "jid", s.account.JID, "peer", peerJID, "archive_id", am.ArchiveID, "from", am.From, "sent_at", am.SentAt, "err", decodeErr)
			body = "[message could not be decrypted: " + decodeErr.Error() + "]"
			decryptFailed = true
		} else if pt, key, err := decryptOmemo(ctx, s, protocol, mgr, enc); errors.Is(err, omemolib.ErrOwnDeviceKeyMissing) {
			// Not for this device; see handleIncomingMessage.
			slog.Debug("mam: omemo message has no key for this device, skipping", "archive_id", am.ArchiveID, "from", am.From)
			return mamItemOutcome{}
		} else if err != nil {
			// sent_at tells a broken session (recent) from an item older than
			// the ratchet keys that could read it.
			slog.Warn("mam: decrypting omemo message failed", "jid", s.account.JID, "peer", peerJID, "archive_id", am.ArchiveID, "from", am.From, "sent_at", am.SentAt, "err", err)
			body = omemoFailureText(err)
			decryptFailed = true
			if errors.Is(err, omemolib.ErrUnknownSession) && !walk.resync && !walk.healed[enc.Sender] {
				// As handleIncomingMessage does, once per device per sync.
				walk.healed[enc.Sender] = true
				s.healLater(ctx, mgr, protocol, enc.Sender, bareJID(am.From))
			}
			if enc.Payload == nil {
				return mamItemOutcome{} // key material only: no message missed
			}
		} else if pt == nil {
			return mamItemOutcome{} // key-transport only: session established/refreshed, no content to show
		} else if content, err := omemoContent(protocol, pt, xmpp.EnvelopeCheck{From: am.From, To: am.To, SentAt: am.SentAt}); err != nil {
			slog.Warn("mam: omemo message's envelope refused", "jid", s.account.JID, "peer", peerJID, "archive_id", am.ArchiveID, "from", am.From, "err", err)
			body = "[message could not be decrypted: " + err.Error() + "]"
			decryptFailed = true
		} else if content.OptOut && bareJID(am.From) != ownBare {
			body = noteOmemoOptOut(ctx, s, peerJID, content.OptOutReason)
		} else if content.Body == "" {
			return mamItemOutcome{}
		} else {
			body, untrusted = content.Body, key
			if protocol == omemolib.ProtocolV2 {
				am.ReplyToID, am.ReplaceID = content.ReplyToID, content.ReplaceID
				am.Unstyled = am.Unstyled || content.Unstyled
			} else {
				body = stripReplyQuote(body, am.ReplyToID)
			}
		}
	} else if am.OpenPGP != nil {
		m := openPGPMessage{data: am.OpenPGP, from: am.From, to: openPGPRecipient(s, am.To, peerJID, bareJID(am.From) == ownBare), sentAt: am.SentAt}
		if !s.useGPG {
			body, decryptFailed = "[message could not be decrypted: gpg is disabled]", true
		} else if content, key, err := readOpenPGP(ctx, s, m); gpg.IsLocked(err) {
			// Read once the key is unlocked.
			body, decryptFailed, gpgLocked = openPGPLockedBody, true, &m
		} else if err != nil {
			slog.Warn("mam: reading OpenPGP message", "jid", s.account.JID, "peer", peerJID, "archive_id", am.ArchiveID, "from", am.From, "err", err)
			body, decryptFailed = "[message could not be decrypted: "+err.Error()+"]", true
		} else if content.Body == "" {
			return mamItemOutcome{}
		} else {
			body, untrusted = content.Body, key
			am.ReplyToID, am.ReplaceID = content.ReplyToID, content.ReplaceID
			am.Unstyled = am.Unstyled || content.Unstyled
		}
	}
	if decryptFailed && walk.resync {
		return mamItemOutcome{}
	}
	body = stripMediaThumbnail(body)
	oobURLs = messageAttachments(oobURLs, body)
	sent := bareJID(am.From) == ownBare
	quotedAuthor, quotedPreview := resolveReplyQuote(ctx, s, peerJID, name, am.ReplyToID)

	if decryptFailed {
		am.ReplaceID = "" // see handleIncomingMessage
	}
	if am.ReplaceID != "" {
		n, err := correctMessageBody(ctx, s.keys, s.db, storage.UpdateMessageBodyByIDParams{
			AccountJid:   s.account.JID,
			E2eEncrypted: e2eEncrypted,
			E2eeMethod:   nullString(e2eeMethod),
			Edited:       true,
			Unstyled:     am.Unstyled,
			UntrustedKey: nullString(untrusted),
			IDAttr:       nullString(am.ReplaceID),
			RosterJid:    nullString(peerJID),
			Sent:         sent,
		}, body)
		if err != nil {
			slog.Warn("persisting mam correction", "peer", peerJID, "err", err)
		}
		if am.ID != "" || am.ArchiveID != "" {
			if err := s.db.InsertAppliedCorrection(ctx, storage.InsertAppliedCorrectionParams{
				AccountJid: s.account.JID,
				RosterJid:  peerJID,
				IDAttr:     nullString(am.ID),
				ArchiveID:  nullString(am.ArchiveID),
				ReplaceID:  nullString(am.ReplaceID),
			}); err != nil {
				slog.Warn("recording applied mam correction", "peer", peerJID, "err", err)
			}
		}
		if n > 0 {
			broadcast(srv, ui.MessageCorrectedMsg{
				AccountIdx:   accountIdx,
				From:         peerJID,
				ReplaceID:    am.ReplaceID,
				NewContent:   body,
				Unstyled:     am.Unstyled,
				Encrypted:    e2eEncrypted,
				EncMethod:    e2eeMethod,
				UntrustedKey: untrusted,
			})
		}
		return mamItemOutcome{}
	}

	// An item without a stamp is placed as if it arrived now; the cursor
	// keeps it unknown (see mamCursor).
	sentAt := am.SentAt
	if sentAt.IsZero() {
		sentAt = s.now()
	}
	text, stored := sealTextForStore(s.keys, body, oobURLs, quotedPreview)
	defer stored() // should a panic skip the stored() below
	storeID, err := s.db.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid:        s.account.JID,
		Sent:              sent,
		ToAttr:            nullString(am.To),
		FromAttr:          nullString(am.From),
		IDAttr:            nullString(am.ID),
		Body:              text.body,
		KeyGen:            text.gen,
		E2eEncrypted:      e2eEncrypted,
		E2eeMethod:        nullString(e2eeMethod),
		StanzaType:        "chat",
		Delay:             sentAt.Unix(),
		RosterJid:         nullString(peerJID),
		ArchiveID:         nullString(am.ArchiveID),
		OobUrls:           text.attachments,
		ReplyToIDAttr:     nullString(am.ReplyToID),
		ReplyQuoteAuthor:  nullString(quotedAuthor),
		ReplyQuotePreview: text.quote,
		Unstyled:          am.Unstyled,
		UntrustedKey:      nullString(untrusted),
	})
	stored()
	if err != nil {
		if strings.Contains(err.Error(), "archiveID") {
			// Already stored, and so is everything after it.
			return mamItemOutcome{stopSync: true}
		}
		slog.Warn("persisting mam history", "peer", peerJID, "err", err)
		return mamItemOutcome{}
	}
	if gpgLocked != nil {
		gpgDecryptLocked(srv, accountIdx, s, gpgPendingMsg{storeID: storeID, from: peerJID, msg: *gpgLocked})
	}

	author := name
	if sent {
		author = "me"
	}
	return mamItemOutcome{msg: &ui.Message{
		ID:            am.ID,
		StoreID:       storeID,
		Author:        author,
		Content:       body,
		SentAt:        sentAt,
		IsMe:          sent,
		Encrypted:     e2eEncrypted,
		EncMethod:     e2eeMethod,
		UntrustedKey:  untrusted,
		Attachments:   oobURLs,
		DecryptFailed: decryptFailed,
		ReplyToID:     am.ReplyToID,
		QuotedAuthor:  quotedAuthor,
		QuotedPreview: quotedPreview,
		Unstyled:      am.Unstyled,
	}}
}

// bareJID strips a JID's resource.
func bareJID(addr string) string {
	if i := strings.IndexByte(addr, '/'); i >= 0 {
		return addr[:i]
	}
	return addr
}

// resourcePart is a JID's resource, "" if none.
func resourcePart(addr string) string {
	if i := strings.IndexByte(addr, '/'); i >= 0 {
		return addr[i+1:]
	}
	return ""
}

// mutateRoster applies fn to a copy of the cached roster and stores it, under
// rosterMu. Every roster update goes through here. fn must not block: every
// presence stanza does this.
func (s *accountSession) mutateRoster(fn func(entries map[string]rosterEntry)) map[string]rosterEntry {
	s.rosterMu.Lock()
	defer s.rosterMu.Unlock()

	current := derefRoster(s.roster.Load())
	updated := make(map[string]rosterEntry, len(current)+1)
	for k, v := range current {
		updated[k] = v
	}
	fn(updated)
	s.roster.Store(&updated)
	return updated
}

// handleBounce marks our message the recipient's side bounced as failed -
// it never arrived, whatever our own server's ack said - and tells every
// attached TUI why. A bounce whose ID isn't one of our stored messages (a
// chat state, receipt or reaction of ours) has nothing to mark; it's only
// logged.
func (s *accountSession) handleBounce(ctx context.Context, srv *ipc.Server, accountIdx int, ev xmpp.MessageBouncedEvent) {
	if s.roomSubjectBounced(ev) || s.revertBouncedReaction(ctx, srv, accountIdx, ev) {
		return
	}
	peer := bareJID(ev.From)
	if s.isRoomPrivate(ev.From) {
		peer = ev.From
	}
	n, err := s.db.MarkMessageBounced(ctx, storage.MarkMessageBouncedParams{
		AccountJid: s.account.JID,
		IDAttr:     nullString(ev.ID),
		RosterJid:  nullString(peer),
	})
	if err != nil {
		slog.Warn("persisting bounced message", "jid", s.account.JID, "to", peer, "id", ev.ID, "err", err)
	}
	if n == 0 {
		slog.Debug("bounce for nothing we stored", "jid", s.account.JID, "from", ev.From, "id", ev.ID, "reason", ev.Reason)
		return
	}
	slog.Warn("message not delivered", "jid", s.account.JID, "to", ev.From, "id", ev.ID, "reason", ev.Reason)
	broadcast(srv, ui.MessageSendFailedMsg{
		AccountIdx: accountIdx,
		To:         peer,
		MessageID:  ev.ID,
		Reason:     ev.Reason,
	})
}

// handleSubscriptionRequest takes peer asking for our presence (RFC 6121
// §3.1.4). It's put to the user, in peer's chat, unless we asked for
// theirs: then sharing ours back is what adding them meant.
func (s *accountSession) handleSubscriptionRequest(ctx context.Context, srv *ipc.Server, accountIdx int, peer string) {
	if peer == "" || peer == s.account.JID {
		return
	}
	entry := derefRoster(s.roster.Load())[peer]
	if entry.Ask || entry.Subs == "to" || entry.Subs == "both" {
		slog.Debug("approving the subscription request of a contact we asked", "jid", s.account.JID, "from", peer, "subs", entry.Subs)
		s.approveSubscription(ctx, peer)
		return
	}
	slog.Debug("subscription request put to the user", "jid", s.account.JID, "from", peer)
	ensureChat(ctx, srv, accountIdx, s, peer)
	s.mutateRoster(func(entries map[string]rosterEntry) {
		e := entries[peer]
		e.Requested = true
		entries[peer] = e
	})
	s.broadcastChat(ctx, srv, accountIdx, peer, derefRoster(s.roster.Load())[peer].Name)
	if shouldNotify(s.account.JID, peer, false, false) {
		daemon.Notify(s.rosterName(peer), "asks to see your status")
	}
}

// answerSubscription answers peer's request for our presence: allowed,
// they get it, and we ask for theirs unless we see it already; denied,
// they're told no (RFC 6121 §3.2).
func (s *accountSession) answerSubscription(ctx context.Context, srv *ipc.Server, accountIdx int, client *xmpp.Client, peer string, allow bool) error {
	if allow {
		if err := s.approveSubscription(ctx, peer); err != nil {
			return err
		}
	} else if err := client.DenySubscription(ctx, peer); err != nil {
		return err
	}
	s.mutateRoster(func(entries map[string]rosterEntry) {
		if e, ok := entries[peer]; ok {
			e.Requested = false
			entries[peer] = e
		}
	})
	s.broadcastChat(ctx, srv, accountIdx, peer, derefRoster(s.roster.Load())[peer].Name)
	return nil
}

// approveSubscription lets peer see our presence and, unless we see theirs
// already or asked, asks for theirs in return.
func (s *accountSession) approveSubscription(ctx context.Context, peer string) error {
	client := s.client.Load()
	if client == nil {
		return fmt.Errorf("not connected")
	}
	if err := client.ApproveSubscription(ctx, peer); err != nil {
		slog.Warn("approving subscription request", "from", peer, "jid", s.account.JID, "err", err)
		return err
	}
	e := derefRoster(s.roster.Load())[peer]
	if e.Ask || e.Subs == "to" || e.Subs == "both" {
		return nil
	}
	if err := client.ResubscribeContact(ctx, peer); err != nil {
		slog.Warn("requesting peer's presence after approving their request", "from", peer, "jid", s.account.JID, "err", err)
	}
	return nil
}

// handleRosterPush applies an RFC 6121 §2.1.6 roster push - a roster change
// this client didn't make - to the cache, storage and attached TUIs.
func (s *accountSession) handleRosterPush(ctx context.Context, srv *ipc.Server, accountIdx int, ev xmpp.RosterPushEvent) {
	// The version of the last push is the one to ask for next (RFC 6121
	// §2.6.3), once it's applied.
	defer s.storeRosterVersion(ctx, ev.Ver)
	peer := bareJID(ev.JID)
	if peer == s.account.JID {
		return // our own bare JID is not a contact
	}
	slog.Debug("roster push received", "jid", s.account.JID, "contact", peer,
		"subscription", ev.Subscription, "ask", ev.Ask, "removed", ev.Removed)

	if ev.Removed {
		s.mutateRoster(func(entries map[string]rosterEntry) { delete(entries, peer) })
		if err := s.db.DeleteRosterByJID(ctx, storage.DeleteRosterByJIDParams{
			AccountJid: s.account.JID, Jid: peer,
		}); err != nil {
			slog.Warn("deleting roster entry after roster push", "contact", peer, "err", err)
		}
		if !s.isRoom(peer) { // a room's chat stays
			forgetChat(ctx, s.db, s.account.JID, peer)
			broadcast(srv, ui.ChatRemovedMsg{AccountIdx: accountIdx, Address: peer})
		}
		return
	}

	s.mutateRoster(func(entries map[string]rosterEntry) {
		e := entries[peer]
		e.Name, e.Subs, e.Ask = ev.Name, ev.Subscription, ev.Ask
		entries[peer] = e
	})
	if err := s.db.UpsertRoster(ctx, storage.UpsertRosterParams{
		AccountJid: s.account.JID, Jid: peer, Name: ev.Name, Subs: ev.Subscription, Ask: ev.Ask,
	}); err != nil {
		slog.Warn("persisting roster entry after roster push", "contact", peer, "err", err)
	}

	// For a known contact too: ChatAddedMsg is an upsert, carrying renames and
	// subscription changes.
	// A contact's presence comes from their server once they approve
	// (RFC 6121 §3.1.5): nothing to probe for.
	// A room's address on the roster is the room, not a contact (see
	// connectAccountLocal).
	if !s.isRoom(peer) {
		s.broadcastChat(ctx, srv, accountIdx, peer, ev.Name)
	}
}

// broadcastChat tells attached clients about a chat that exists daemon-side,
// with whatever history storage holds for it. Safe to call for a chat a
// client already shows: ui.ChatAddedMsg is an upsert.
func (s *accountSession) broadcastChat(ctx context.Context, srv *ipc.Server, accountIdx int, peer, name string) {
	chat, hist, _ := s.newChat(ctx, peer, name, nil)
	entry := derefRoster(s.roster.Load())[peer]
	chat.Presence, chat.Resources = entry.Presence, entry.Resources
	chat.Subscription, chat.SubscriptionPending, chat.SubscriptionRequest = entry.Subs, entry.Ask, entry.Requested
	if unread, err := s.db.GetChatUnread(ctx, storage.GetChatUnreadParams{
		AccountJid: s.account.JID, RosterJid: peer,
	}); err == nil { // no row yet simply means nothing unread
		chat.Unread = int(unread)
	}
	broadcast(srv, ui.ChatAddedMsg{AccountIdx: accountIdx, Chat: chat, Messages: hist})
}

// newChat is peer's chat row as storage and the chat flags have it, with
// its latest page of history and then pending appended. name is its roster
// name, "" for none.
func (s *accountSession) newChat(ctx context.Context, peer, name string, pending []ui.Message) (chat ui.Chat, hist []ui.Message, hasMore bool) {
	name = cmp.Or(name, peer)
	hist, hasMore, _ = loadHistoryWindow(ctx, s, peer, name, nil, historyPageSize)
	hist = append(hist, pending...)
	chat = ui.Chat{
		Name:           name,
		Address:        peer,
		EncryptionMode: resolveEncryptionMode(ctx, s, peer),
		Hidden:         hiddenChats.has(s.account.JID, peer),
		Pinned:         pinnedChats.has(s.account.JID, peer),
		Muted:          mutedChats.has(s.account.JID, peer),
		Blocked:        s.blocked.has(peer),
		BlockedDomain:  s.blocked.hasDomainOf(peer),
		BlockedLocally: localBlocks.has(s.account.JID, peer),
	}
	if len(hist) > 0 {
		_, chat.HistoryBefore = countHistory(ctx, s, peer, &hist[0])
		chat.LastMessage = ui.MessagePreviewContent(hist[len(hist)-1])
		chat.LastActivity = hist[len(hist)-1].SentAt
	}
	return chat, hist, hasMore
}

// omemoSetupGrace is how long an incoming OMEMO message waits for setupOmemo
// before being stored as undecryptable. Generous: setup is several PEP round
// trips and can take seconds.
const omemoSetupGrace = 15 * time.Second

// signalOmemoReady marks this account's OMEMO setup as finished. Idempotent:
// setupOmemo runs on every reconnect.
func (s *accountSession) signalOmemoReady() {
	if s.omemoReady == nil {
		return
	}
	s.omemoReadyOnce.Do(func() { close(s.omemoReady) })
}

// waitOmemoReady blocks until this account's OMEMO setup has completed, ctx
// is done, or d elapses.
func (s *accountSession) waitOmemoReady(ctx context.Context, d time.Duration) {
	if s.omemoReady == nil {
		return
	}
	select {
	case <-s.omemoReady:
		return
	default:
	}
	if s.omemoWaitGaveUp.Load() {
		return
	}
	slog.Debug("waiting for omemo setup to finish", "jid", s.account.JID, "timeout", d)
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-s.omemoReady:
	case <-ctx.Done():
	case <-timer.C:
		s.omemoWaitGaveUp.Store(true)
		slog.Warn("gave up waiting for omemo setup; will not wait again until it succeeds", "jid", s.account.JID, "timeout", d)
	}
}

// fetchRoster is the account's roster from the server. With roster
// versioning, only what changed since the version stored is asked for
// (RFC 6121 §2.6): when the server says nothing did, it's the stored
// roster, unchanged set, and changes come as pushes.
func (s *accountSession) fetchRoster(ctx context.Context, client *xmpp.Client) (contacts []xmpp.Contact, unchanged bool, err error) {
	ver, err := s.db.GetRosterVersion(ctx, s.account.JID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.Warn("reading the stored roster version", "jid", s.account.JID, "err", err)
	}
	res, err := client.FetchRoster(ctx, ver)
	if err != nil {
		return nil, false, err
	}
	if res.Unchanged {
		for jid, e := range derefRoster(s.roster.Load()) {
			// Only the server's: local-only chats have no subscription.
			if e.Subs != "" {
				contacts = append(contacts, xmpp.Contact{JID: jid, Name: e.Name, Subscription: e.Subs, Ask: e.Ask})
			}
		}
		return contacts, true, nil
	}
	s.storeRosterVersion(ctx, res.Ver)
	return res.Contacts, false, nil
}

// storeRosterVersion keeps ver as the roster version to ask for next time,
// unless the server keeps none.
func (s *accountSession) storeRosterVersion(ctx context.Context, ver string) {
	if ver == "" {
		return
	}
	if err := s.db.UpsertRosterVersion(ctx, storage.UpsertRosterVersionParams{AccountJid: s.account.JID, Ver: ver}); err != nil {
		slog.Warn("storing the roster version", "jid", s.account.JID, "err", err)
	}
}

// refreshRoster re-fetches the roster on a reconnected stream, reconciling
// the cache, storage and attached TUIs with the server, contacts it no longer
// lists included (see staleRosterEntries).
//
// It's also what gets the new stream roster pushes at all: RFC 6121 only
// sends them to resources that asked for the roster (§2.1.6, §2.2).
func refreshRoster(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession, client *xmpp.Client) {
	contacts, unchanged, err := s.fetchRoster(ctx, client)
	if err != nil {
		slog.Warn("refreshing roster", "jid", s.account.JID, "err", err)
		return
	}
	if unchanged {
		// What changed comes as roster pushes.
		slog.Debug("roster unchanged since last time", "jid", s.account.JID)
		return
	}
	slog.Debug("roster refreshed", "jid", s.account.JID, "contacts", len(contacts))

	live := make(map[string]string, len(contacts))
	for _, c := range contacts {
		live[c.JID] = c.Name
	}

	var added, removed []string
	s.mutateRoster(func(entries map[string]rosterEntry) {
		for _, c := range contacts {
			e, known := entries[c.JID]
			// Only what the roster is authoritative for, as in
			// connectAccountLive.
			e.Name, e.Subs = c.Name, c.Subscription
			entries[c.JID] = e
			if !known {
				added = append(added, c.JID)
			}
		}
		removed = staleRosterEntries(entries, live)
		for _, jid := range removed {
			delete(entries, jid)
		}
	})

	for _, c := range contacts {
		if err := s.db.UpsertRoster(ctx, storage.UpsertRosterParams{
			AccountJid: s.account.JID, Jid: c.JID, Name: c.Name, Subs: c.Subscription, Ask: c.Ask,
		}); err != nil {
			slog.Warn("persisting refreshed roster entry", "jid", c.JID, "err", err)
		}
	}
	// A room's address on the roster is the room, not a contact: its chat
	// stays as it is.
	added = slices.DeleteFunc(added, s.isRoom)
	for _, jid := range added {
		slog.Debug("roster refresh found a new contact", "jid", s.account.JID, "contact", jid)
		s.broadcastChat(ctx, srv, accountIdx, jid, live[jid])
	}
	for _, jid := range removed {
		slog.Debug("roster refresh dropped a contact the server no longer lists", "jid", s.account.JID, "contact", jid)
		if err := s.db.DeleteRosterByJID(ctx, storage.DeleteRosterByJIDParams{
			AccountJid: s.account.JID, Jid: jid,
		}); err != nil {
			slog.Warn("deleting roster entry after roster refresh", "contact", jid, "err", err)
		}
		if !s.isRoom(jid) {
			forgetChat(ctx, s.db, s.account.JID, jid)
			broadcast(srv, ui.ChatRemovedMsg{AccountIdx: accountIdx, Address: jid})
		}
	}
}

// staleRosterEntries is the cached contacts a fetched roster (live: bare JID
// to name) no longer lists, sorted. Never stale:
//
//   - entries with an empty subscription: local-only chats ensureChat made
//     for someone who messaged us, never on the server's roster;
//   - anything, when the fetch was empty: that's more likely a response
//     without the roster than every contact deleted, which the removal
//     pushes report anyway.
func staleRosterEntries(cached map[string]rosterEntry, live map[string]string) []string {
	if len(live) == 0 {
		return nil
	}
	var stale []string
	for jid, e := range cached {
		if _, ok := live[jid]; ok || e.Subs == "" {
			continue
		}
		stale = append(stale, jid)
	}
	sort.Strings(stale)
	return stale
}

// invisibleSupported reports whether sess's server advertised XEP-0186, from
// the cache connectAccountLive warmed, never a round trip.
func invisibleSupported(sess *accountSession) bool {
	client := sess.client.Load()
	if client == nil {
		return false
	}
	supported, _ := client.InvisibleSupportedCached()
	return supported
}
