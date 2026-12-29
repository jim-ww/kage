package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jim-ww/kage/crypto/gpg"
	"github.com/jim-ww/kage/daemon"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
)

// handleIncomingMessage decrypts, stores and broadcasts an incoming message,
// a correction (XEP-0308) or retraction, which only flags (XEP-0424).
func handleIncomingMessage(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession, msgEv xmpp.MessageEvent) {
	if msgEv.Groupchat {
		handleRoomMessage(ctx, srv, accountIdx, s, msgEv)
		return
	}
	with := msgEv.From
	if msgEv.Outgoing {
		with = msgEv.To
	}
	if resourcePart(with) != "" && s.isRoom(bareJID(with)) {
		// With an occupant, though it doesn't say so (XEP-0045 §7.5 only
		// recommends it): not the room itself speaking.
		msgEv.MUCPrivate = true
	}
	if msgEv.MUCPrivate {
		// Not to be taken for the room's own chat: one through a room we're
		// not in has nowhere to go.
		if !handlePrivateMessage(ctx, srv, accountIdx, s, msgEv) {
			slog.Debug("dropping a private message through a room we're not in", "from", msgEv.From, "to", msgEv.To)
		}
		return
	}
	// A "sent" carbon (XEP-0280) is from our own JID; its chat is To.
	peer := bareJID(msgEv.From)
	if msgEv.Outgoing {
		peer = bareJID(msgEv.To)
	}

	// A contact's message without a chat state says their client doesn't
	// do them; a message with one was noted already, as a ChatStateEvent.
	content := msgEv.Body != "" || msgEv.Encrypted != nil || msgEv.EncryptedV1 != nil
	if content && !msgEv.Outgoing && !msgEv.ChatStates && msgEv.ReactionTargetID == "" && msgEv.RetractID == "" {
		s.noteChatStates(peer, false)
	}

	if msgEv.ReactionTargetID != "" {
		from, reactor := peer, peer
		if msgEv.Outgoing {
			reactor = meReactorJID // from another of our devices
		}
		msgEv.ReactionTargetID = s.correctedBy(ctx, from, msgEv.ReactionTargetID)
		if ok, err := replaceReactions(ctx, s, from, msgEv.ReactionTargetID, reactor, msgEv.Reactions, msgEv.SentAt); err != nil {
			slog.Warn("persisting reactions", "from", from, "err", err)
		} else if !ok {
			return
		}
		broadcast(srv, ui.MessageReactionsMsg{
			AccountIdx: accountIdx,
			From:       from,
			MessageID:  msgEv.ReactionTargetID,
			Reactions:  loadReactionsForMessage(ctx, s, from, msgEv.ReactionTargetID),
		})
		return
	}

	if msgEv.RetractID != "" {
		from := peer
		msgEv.RetractID = s.correctedBy(ctx, from, msgEv.RetractID)
		n, err := s.db.MarkMessageRetracted(ctx, storage.MarkMessageRetractedParams{
			AccountJid: s.account.JID,
			IDAttr:     nullString(msgEv.RetractID),
			RosterJid:  nullString(from),
			Sent:       msgEv.Outgoing,
		})
		if err != nil {
			slog.Warn("persisting retraction flag", "err", err)
		}
		// Only the message's own sender's, as matched in storage (§6).
		if n > 0 {
			broadcast(srv, ui.MessageRetractedMsg{
				AccountIdx: accountIdx,
				From:       from,
				RetractID:  msgEv.RetractID,
			})
		}
		return
	}

	body := msgEv.Body
	oobURLs := msgEv.OOBURLs
	e2eEncrypted := msgEv.Encrypted != nil || msgEv.EncryptedV1 != nil || msgEv.OpenPGP != nil || msgEv.Unreadable != ""
	e2eeMethod := ""
	switch {
	case msgEv.Encrypted != nil:
		e2eeMethod = "omemo-v2"
	case msgEv.EncryptedV1 != nil:
		e2eeMethod = "omemo-v1"
	case msgEv.OpenPGP != nil:
		e2eeMethod = "gpg"
	}
	decryptFailed, untrusted := false, ""
	if msgEv.Unreadable != "" {
		body, oobURLs, decryptFailed = unreadableBody(msgEv.Unreadable), nil, true
	}

	// From the decrypt to the insert, see accountSession.omemoMu.
	s.omemoMu.Lock()
	defer s.omemoMu.Unlock()

	if msgEv.Encrypted != nil || msgEv.EncryptedV1 != nil {
		// A stored message can't be decrypted again, its key is consumed.
		if msgEv.ID != "" {
			if exists, err := s.db.MessageExistsByIDAttr(ctx, storage.MessageExistsByIDAttrParams{
				AccountJid: s.account.JID,
				RosterJid:  nullString(peer),
				IDAttr:     nullString(msgEv.ID),
			}); err == nil && exists {
				slog.Debug("omemo message already stored, skipping re-decrypt", "id", msgEv.ID, "from", msgEv.From)
				return
			}
			// Nor an applied correction, which has no row (see
			// appliedCorrections in schema.sql); an OMEMO 2 one only says
			// it's one once decrypted.
			if msgEv.ReplaceID != "" || msgEv.Encrypted != nil {
				if exists, err := s.db.CorrectionAppliedByIDAttr(ctx, storage.CorrectionAppliedByIDAttrParams{
					AccountJid: s.account.JID,
					RosterJid:  peer,
					IDAttr:     nullString(msgEv.ID),
				}); err == nil && exists {
					slog.Debug("correction already applied, skipping re-decrypt", "id", msgEv.ID, "from", msgEv.From)
					return
				}
			}
		}

		slog.Debug("received omemo message", "from", msgEv.From, "jid", s.account.JID)

		var mgr *omemolib.Manager
		var protocol omemolib.Protocol
		var enc *omemolib.EncryptedMessage
		var err error
		if msgEv.Encrypted != nil {
			mgr, protocol = s.omemoV2(), omemolib.ProtocolV2
			enc, err = xmpp.DecodeOmemoMessage(msgEv.Encrypted, bareJID(msgEv.From))
		} else {
			mgr, protocol = s.omemoV1(), omemolib.ProtocolV1
			enc, err = xmpp.DecodeOmemoMessageV1(msgEv.EncryptedV1, bareJID(msgEv.From))
		}
		if err != nil {
			slog.Warn("decoding omemo message", "from", msgEv.From, "err", err)
			return
		}
		if mgr == nil {
			// Usually a message arriving before setupOmemo finished.
			s.waitOmemoReady(ctx, omemoSetupGrace)
			mgr = s.omemoManagerFor(protocol)
		}
		if mgr != nil {
			refreshUnlistedSender(ctx, s, protocol, mgr, enc.Sender)
		}
		if mgr == nil {
			// Stored as undecryptable, not dropped.
			slog.Warn("received omemo message but omemo isn't ready", "from", msgEv.From, "jid", s.account.JID)
			body = "[message could not be decrypted: omemo isn't ready]"
			decryptFailed = true
		} else if pt, key, err := decryptOmemo(ctx, s, protocol, mgr, enc); errors.Is(err, omemolib.ErrOwnDeviceKeyMissing) {
			// Not for this device: nothing lost.
			slog.Debug("omemo message has no key for this device, skipping", "from", msgEv.From)
			return
		} else if err != nil {
			// Surface the failure in the chat instead of dropping the message
			// entirely - a silently vanished message looks indistinguishable
			// from "nothing was sent", which makes this undiagnosable from the UI.
			slog.Warn("decrypting omemo message failed", "from", msgEv.From, "err", err)
			body = omemoFailureText(err)
			decryptFailed = true
			if errors.Is(err, omemolib.ErrUnknownSession) {
				// This message is lost, but the sender would keep sending on
				// a session we don't have: build one (XEP-0384 §6). Any other
				// failure is left to the user to reset (§8).
				s.healLater(ctx, mgr, protocol, enc.Sender, bareJID(msgEv.From))
			}
			if enc.Payload == nil {
				// Key material only: no message was missed (§8).
				return
			}
		} else if pt == nil {
			slog.Debug("omemo message was key-transport only (no content)", "from", msgEv.From)
			return // key-transport message: session established/refreshed, no content to show
		} else if content, err := omemoContent(protocol, pt, xmpp.EnvelopeCheck{From: msgEv.From, To: cmp.Or(msgEv.To, s.account.JID), SentAt: msgEv.SentAt}); err != nil {
			slog.Warn("omemo message's envelope refused", "from", msgEv.From, "err", err)
			body = "[message could not be decrypted: " + err.Error() + "]"
			decryptFailed = true
		} else if content.OptOut && !msgEv.Outgoing {
			body = noteOmemoOptOut(ctx, s, peer, content.OptOutReason)
		} else if content.Body == "" {
			slog.Debug("omemo message has no content", "from", msgEv.From)
			return
		} else {
			slog.Debug("omemo message decrypted successfully", "from", msgEv.From)
			body, untrusted = content.Body, key
			if protocol == omemolib.ProtocolV2 {
				msgEv.ReplyToID, msgEv.ReplaceID = content.ReplyToID, content.ReplaceID
				msgEv.Unstyled = msgEv.Unstyled || content.Unstyled
			} else {
				body = stripReplyQuote(body, msgEv.ReplyToID)
			}
			if !msgEv.Outgoing {
				// Writing encrypted again takes back an opt-out (§5.7).
				clearOmemoOptOut(ctx, s, peer)
			}
		}
	}
	var gpgLocked *openPGPMessage
	if msgEv.OpenPGP != nil {
		m := openPGPMessage{data: msgEv.OpenPGP, from: msgEv.From, to: openPGPRecipient(s, msgEv.To, peer, msgEv.Outgoing), sentAt: msgEv.SentAt}
		if msgEv.ID != "" {
			// Read already: gpg isn't run, nor a pinentry shown, again.
			if exists, err := s.db.MessageExistsByIDAttr(ctx, storage.MessageExistsByIDAttrParams{
				AccountJid: s.account.JID, RosterJid: nullString(peer), IDAttr: nullString(msgEv.ID),
			}); err == nil && exists {
				return
			}
			if applied, err := s.db.CorrectionAppliedByIDAttr(ctx, storage.CorrectionAppliedByIDAttrParams{
				AccountJid: s.account.JID, RosterJid: peer, IDAttr: nullString(msgEv.ID),
			}); err == nil && applied {
				return
			}
		}
		if !s.useGPG {
			body, decryptFailed = "[message could not be decrypted: gpg is disabled]", true
		} else if content, key, err := readOpenPGP(ctx, s, m); gpg.IsLocked(err) {
			// Read once the key is unlocked.
			body, decryptFailed, gpgLocked = openPGPLockedBody, true, &m
		} else if err != nil {
			slog.Warn("reading OpenPGP message", "from", msgEv.From, "err", err)
			body, decryptFailed = "[message could not be decrypted: "+err.Error()+"]", true
		} else if content.Body == "" {
			return
		} else {
			body, untrusted = content.Body, key
			msgEv.ReplyToID, msgEv.ReplaceID = content.ReplyToID, content.ReplaceID
			msgEv.Unstyled = msgEv.Unstyled || content.Unstyled
		}
	}
	body = stripMediaThumbnail(body)
	oobURLs = messageAttachments(oobURLs, body)

	from := peer // chats are keyed by bare JID (roster entries); From with a resource never matches

	if decryptFailed {
		// A correction that can't be read is shown beside what it corrects,
		// not in place of it.
		msgEv.ReplaceID = ""
	}
	if msgEv.ReplaceID != "" {
		n, err := correctMessageBody(ctx, s.keys, s.db, storage.UpdateMessageBodyByIDParams{
			AccountJid:   s.account.JID,
			E2eEncrypted: e2eEncrypted,
			E2eeMethod:   nullString(e2eeMethod),
			Edited:       true,
			Unstyled:     msgEv.Unstyled,
			UntrustedKey: nullString(untrusted),
			IDAttr:       nullString(msgEv.ReplaceID),
			RosterJid:    nullString(from),
			Sent:         msgEv.Outgoing,
		}, body)
		if err != nil {
			slog.Warn("persisting correction", "err", err)
		}
		if msgEv.ID != "" {
			if err := s.db.InsertAppliedCorrection(ctx, storage.InsertAppliedCorrectionParams{
				AccountJid: s.account.JID,
				RosterJid:  from,
				IDAttr:     nullString(msgEv.ID),
				ReplaceID:  nullString(msgEv.ReplaceID),
			}); err != nil {
				slog.Warn("recording applied correction", "err", err)
			}
		}
		// Only the message's own sender's, as matched in storage.
		if n > 0 {
			broadcast(srv, ui.MessageCorrectedMsg{
				AccountIdx:   accountIdx,
				From:         from,
				ReplaceID:    msgEv.ReplaceID,
				NewContent:   body,
				Unstyled:     msgEv.Unstyled,
				Encrypted:    e2eEncrypted,
				EncMethod:    e2eeMethod,
				UntrustedKey: untrusted,
			})
		}
		return
	}

	// A redelivered message is stored already; broadcasting it again would
	// show a duplicate.
	if msgEv.ID != "" {
		if exists, err := s.db.MessageExistsByIDAttr(ctx, storage.MessageExistsByIDAttrParams{
			AccountJid: s.account.JID,
			RosterJid:  nullString(from),
			IDAttr:     nullString(msgEv.ID),
		}); err == nil && exists {
			slog.Debug("message already stored, skipping duplicate", "id", msgEv.ID, "from", msgEv.From)
			return
		}
	}

	chatName := s.rosterName(from)
	quotedAuthor, quotedPreview := resolveReplyQuote(ctx, s, from, chatName, msgEv.ReplyToID)

	// Before the insert: ChatAddedMsg carries the stored history, and this
	// message follows as IncomingMessageMsg.
	ensureChat(ctx, srv, accountIdx, s, from)

	// Unknown only to a caller that didn't say; xmpp always does.
	sentAt := msgEv.SentAt
	if sentAt.IsZero() {
		sentAt = s.now()
	}
	text, stored := sealTextForStore(s.keys, body, oobURLs, quotedPreview)
	defer stored() // should a panic skip the stored() below
	storeID, err := s.db.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid:        s.account.JID,
		Sent:              msgEv.Outgoing,
		FromAttr:          nullString(msgEv.From),
		IDAttr:            nullString(msgEv.ID),
		Body:              text.body,
		KeyGen:            text.gen,
		E2eEncrypted:      e2eEncrypted,
		E2eeMethod:        nullString(e2eeMethod),
		StanzaType:        "chat",
		Delay:             sentAt.Unix(),
		RosterJid:         nullString(from),
		ReplyToIDAttr:     nullString(msgEv.ReplyToID),
		ReplyQuoteAuthor:  nullString(quotedAuthor),
		ReplyQuotePreview: text.quote,
		OobUrls:           text.attachments,
		Unstyled:          msgEv.Unstyled,
		UntrustedKey:      nullString(untrusted),
	})
	stored()
	if err != nil {
		// Not broadcast without a stored row.
		slog.Warn("persisting received message", "err", err)
		return
	}
	if gpgLocked != nil {
		defer gpgDecryptLocked(srv, accountIdx, s, gpgPendingMsg{storeID: storeID, from: from, msg: *gpgLocked})
	}

	// Ours from another device (a sent carbon) is "me", as on the MAM and
	// history paths.
	author := chatName
	if msgEv.Outgoing {
		author = "me"
	}
	newMsg := ui.Message{
		ID:            msgEv.ID,
		StoreID:       storeID,
		Author:        author,
		Content:       body,
		SentAt:        sentAt,
		IsMe:          msgEv.Outgoing,
		Encrypted:     e2eEncrypted,
		EncMethod:     e2eeMethod,
		UntrustedKey:  untrusted,
		Attachments:   oobURLs,
		DecryptFailed: decryptFailed,
		QuotedAuthor:  quotedAuthor,
		QuotedPreview: quotedPreview,
		Unstyled:      msgEv.Unstyled,
	}
	broadcast(srv, ui.IncomingMessageMsg{
		AccountIdx: accountIdx,
		From:       from,
		ReplyToID:  msgEv.ReplyToID,
		Message:    newMsg,
	})
	countUnread(ctx, srv, s, from, []ui.Message{newMsg})
	autoDownloadAttachments(srv, accountIdx, s, from, fromContacts(s, from, []ui.Message{newMsg}))

	if shouldNotify(s.account.JID, from, decryptFailed, msgEv.Outgoing) {
		daemon.Notify(s.rosterName(from), notifyPreview(body, oobURLs, msgEv.Unstyled))
	}
}

// shouldNotify decides whether an incoming message from `from` raises a
// desktop notification: not when notifications are off, not for our own
// message or one we couldn't decrypt, not for a chat someone has on screen,
// and not for a chat the user muted.
func shouldNotify(accountJID, from string, decryptFailed, outgoing bool) bool {
	incomingKey := focusedChatKey(accountJID, from)
	chatIsFocused := clientFocus.chatVisible(incomingKey)
	muted := mutedChats.has(accountJID, from)
	slog.Debug("notify decision", "incomingKey", incomingKey, "clients", clientFocus.describe(), "chatIsFocused", chatIsFocused, "muted", muted, "notifyEnabled", notifyEnabled.Load(), "decryptFailed", decryptFailed, "outgoing", outgoing)
	return notifyEnabled.Load() && !decryptFailed && !chatIsFocused && !muted && !outgoing
}

// healBrokenSession builds a new OMEMO session with sender, typically
// after we lost ours while sender still uses it, and tells sender's device
// alone with a key-transport message: it can't learn otherwise
// (XEP-0384 §6).
func healBrokenSession(ctx context.Context, s *accountSession, mgr *omemolib.Manager, protocol omemolib.Protocol, sender omemolib.Device, peerBareJID string) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	client, err := s.liveClient()
	if err != nil {
		return err
	}
	// Fetched ahead: the manager fetches holding the device's lock, which
	// decrypting its next message waits for.
	transport := client.OmemoTransport()
	if protocol == omemolib.ProtocolV1 {
		transport = client.OmemoTransportV1()
	}
	bundle, err := transport.FetchBundle(ctx, sender)
	if err != nil {
		slog.Warn("healing broken omemo session: fetching the device's keys", "peer", peerBareJID, "device", sender.ID, "err", err)
		return err
	}
	ctx = context.WithValue(ctx, fetchedBundleKey{}, fetchedBundle{sender, bundle})
	if err := mgr.ResetSession(ctx, sender); err != nil {
		slog.Warn("healing broken omemo session: clearing stale session", "peer", peerBareJID, "device", sender.ID, "err", err)
		return err
	}
	enc, err := mgr.EncryptKeyTransportFor(ctx, omemolib.Device{JID: peerBareJID, ID: sender.ID})
	if err != nil {
		slog.Warn("healing broken omemo session: rebuilding session failed", "peer", peerBareJID, "device", sender.ID, "err", err)
		return err
	}
	if err := sendKeyTransport(ctx, s, protocol, peerBareJID, enc); err != nil {
		slog.Warn("healing broken omemo session: sending key-transport reply failed", "peer", peerBareJID, "device", sender.ID, "err", err)
		return err
	}
	slog.Debug("healing broken omemo session: rebuilt session and sent key-transport reply", "peer", peerBareJID, "device", sender.ID)
	return nil
}

// fetchedBundle is a device's bundle, passed in a context under
// fetchedBundleKey to a manager that would fetch it.
type fetchedBundle struct {
	dev    omemolib.Device
	bundle omemolib.Bundle
}

type fetchedBundleKey struct{}

// prefetchTransport is a Transport that takes the bundle its context has.
type prefetchTransport struct{ omemolib.Transport }

func (t prefetchTransport) FetchBundle(ctx context.Context, dev omemolib.Device) (omemolib.Bundle, error) {
	if f, ok := ctx.Value(fetchedBundleKey{}).(fetchedBundle); ok && f.dev == dev {
		return f.bundle, nil
	}
	return t.Transport.FetchBundle(ctx, dev)
}

// maxHealing is how many sessions an account builds anew at once: anyone
// can send messages that ask for it.
const maxHealing = 8

// inBackground runs heal, for a session with dev, unless one runs already
// or too many do: its next message asks again. Events wait for nothing on
// the network, least of all on a server not ours that may never answer.
func (h *healing) inBackground(dev omemolib.Device, heal func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.devices[dev] || len(h.devices) >= maxHealing {
		return
	}
	if h.devices == nil {
		h.devices = map[omemolib.Device]bool{}
	}
	h.devices[dev] = true
	go func() {
		defer func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			delete(h.devices, dev)
		}()
		heal()
	}()
}

// healing is the devices whose session is being built anew.
type healing struct {
	mu      sync.Mutex
	devices map[omemolib.Device]bool
}

// healLater is healBrokenSession in the background.
func (s *accountSession) healLater(ctx context.Context, mgr *omemolib.Manager, protocol omemolib.Protocol, sender omemolib.Device, peer string) {
	s.healing.inBackground(sender, func() {
		recoverAndLog(s.account.JID, "healing a broken omemo session", func() {
			healBrokenSession(ctx, s, mgr, protocol, sender, peer)
		})
	})
}

// notifyPreview is body cut to notification length, attachment URLs shown
// as file names, styling markup removed unless the sender marked it
// unstyled (XEP-0393 §5.2).
func notifyPreview(body string, attachments []string, unstyled bool) string {
	if len(attachments) > 0 && strings.TrimSpace(body) == strings.Join(attachments, "\n") {
		names := make([]string, len(attachments))
		for i, a := range attachments {
			names[i] = ui.AttachmentDisplayName(a)
		}
		return "📎 " + strings.Join(names, ", ")
	}
	const max = 120
	// A /me message (XEP-0245): the notification's title names who.
	if action, ok := strings.CutPrefix(body, "/me "); ok {
		body = "* " + action
	}
	body = strings.TrimSpace(body)
	if !unstyled {
		body = ui.StripMessageStyling(body)
	}
	if len(body) <= max {
		return body
	}
	// Cut on a rune boundary: a split character is invalid UTF-8, and
	// notify-send refuses the whole notification.
	cut := max
	for cut > 0 && !utf8.RuneStart(body[cut]) {
		cut--
	}
	return body[:cut] + "…"
}

// stripReplyQuote removes the leading "> " quote block from the body of a
// reply to replyToID, decrypted from legacy OMEMO: its quote is in the
// ciphertext, out of reach of the <fallback> markup beside it. Every other
// body has its quote marked (XEP-0461), and a quote it still starts with
// is the sender's own (XEP-0393 §6.1.3), kept.
func stripReplyQuote(body, replyToID string) string {
	if replyToID == "" {
		return body
	}
	lines := strings.Split(body, "\n")
	i := 0
	for i < len(lines) && strings.HasPrefix(lines[i], "> ") {
		i++
	}
	if i == 0 {
		return body
	}
	return strings.Join(lines[i:], "\n")
}

// stripMediaThumbnail drops the JPEG thumbnail a shared encrypted file may
// carry on the line after its aesgcm:// URL (XEP-0454 §4): not text to
// show.
func stripMediaThumbnail(body string) string {
	trimmed := strings.TrimRight(body, "\n")
	i := strings.LastIndex(trimmed, "\n")
	if i < 0 || !strings.HasPrefix(trimmed[i+1:], "data:image/jpeg") {
		return body
	}
	rest := trimmed[:i]
	if !strings.HasPrefix(rest[strings.LastIndex(rest, "\n")+1:], "aesgcm://") {
		return body
	}
	return rest
}

// messageAttachments is a message's files: those marked as such
// (XEP-0066), else the aesgcm:// links its body ends with, all an
// encrypted file is - an <x oob> beside it would give the link away.
func messageAttachments(oobURLs []string, body string) []string {
	if files := slices.DeleteFunc(slices.Clone(oobURLs), func(u string) bool { return !fileURL(u) }); len(files) > 0 {
		return files
	}
	return aesgcmURLsInBody(body)
}

// fileURL reports whether u, from an <x oob>, is a file to fetch: an
// http(s) or aesgcm URL. Any other, a file: URL naming one of ours
// included, is nothing a contact sent (XEP-0066 §7).
func fileURL(u string) bool {
	p, err := url.Parse(u)
	return err == nil && p.Host != "" && (p.Scheme == "https" || p.Scheme == "http" || p.Scheme == "aesgcm")
}

// aesgcmURLsInBody is the aesgcm:// URLs (XEP-0454) on body's last lines:
// encrypted files carry no XEP-0066 marker, but only files use that scheme,
// unlike an https:// link.
func aesgcmURLsInBody(body string) []string {
	lines := strings.Split(body, "\n")
	var urls []string
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "aesgcm://") {
			break
		}
		urls = append(urls, line)
	}
	slices.Reverse(urls)
	return urls
}

// ensureChat gives a peer not in the roster a chat before its message is
// stored: a local roster row, broadcast. Not a server roster item, which
// would ask them for a subscription.
func ensureChat(ctx context.Context, srv *ipc.Server, accountIdx int, s *accountSession, peer string) {
	if peer == "" || peer == s.account.JID {
		return
	}
	var known bool
	s.mutateRoster(func(entries map[string]rosterEntry) {
		if _, ok := entries[peer]; ok {
			known = true
			return
		}
		entries[peer] = rosterEntry{}
	})
	if known {
		return
	}

	slog.Debug("first message from a contact not in the roster; creating a local chat", "jid", s.account.JID, "contact", peer)
	if err := s.db.UpsertRoster(ctx, storage.UpsertRosterParams{
		AccountJid: s.account.JID, Jid: peer,
	}); err != nil {
		slog.Warn("persisting local roster entry for new chat", "contact", peer, "err", err)
	}
	s.broadcastChat(ctx, srv, accountIdx, peer, "")
}
