package main

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// autoDownloadEnabled, autoDownloadAll and autoDownloadMaxBytes mirror
// cfg.AutoDownload (not off; all) and AutoDownloadMaxMB - same reasoning
// as notifyEnabled.
var (
	autoDownloadEnabled  atomic.Bool
	autoDownloadAll      atomic.Bool
	autoDownloadMaxBytes atomic.Int64
)

// autoDownloadSlots bounds concurrent auto-downloads: an offline catch-up
// can bring many at once.
var autoDownloadSlots = make(chan struct{}, 2)

// autoDownloading is the attachments being fetched right now, so a message
// seen twice (a live copy and its archived one) isn't fetched twice.
var autoDownloading sync.Map

// fromContacts is what of msgs, in the chat with peer, may be fetched
// unasked: fetching a link tells its server our address and that we're
// online, so a stranger's links wait for a click unless auto_download is
// "all"; our own are fine.
func fromContacts(s *accountSession, peer string, msgs []ui.Message) []ui.Message {
	if autoDownloadAll.Load() || s.isContact(peer) {
		return msgs
	}
	return slices.DeleteFunc(slices.Clone(msgs), func(m ui.Message) bool { return !m.IsMe })
}

// mayFetchFromRoom is whether the attachments of ev, a message in a room or
// a private chat in one, may be fetched unasked, by fromContacts's rule:
// ours, or a contact's, known by the real JID the room gives for its
// sender, in the message or, live, for its nick's present holder. A nick
// alone says nothing about who it is, so in a room hiding real JIDs only
// ours are. With auto_download "all", everyone's are.
func mayFetchFromRoom(s *accountSession, ev xmpp.MessageEvent, archived bool) bool {
	if ev.Outgoing || autoDownloadAll.Load() {
		return true
	}
	st, ok := s.room(bareJID(ev.From))
	if !ok {
		return false
	}
	nick := resourcePart(ev.From)
	if own, sure := st.ownInRoom(s.account.JID, ev, archived); own && sure && ev.Groupchat {
		return true
	}
	sender := ev.RealJID
	if _, present := st.occupants[nick]; sender == "" && !archived && present {
		sender = st.realJIDs[nick]
	}
	return sender != "" && s.isContact(bareJID(sender))
}

// trustedHTTPHosts is the hosts of s's own server, fetched from unasked
// even on a private address (a self-hosted server on the user's network):
// the account's domain, and where its upload service serves files from.
func (s *accountSession) trustedHTTPHosts() []string {
	if s == nil {
		return nil
	}
	bare := bareJID(s.account.JID)
	hosts := []string{bare[strings.IndexByte(bare, '@')+1:]}
	if c := s.client.Load(); c != nil {
		for _, h := range c.UploadHosts() {
			if !slices.Contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
	}
	return hosts
}

// autoDownloadAttachments fetches the image and video attachments of
// messages that just arrived in the chat peer - live, or caught up after
// being offline, never older history - into the attachment cache, so every
// TUI can draw their previews; each one cached is broadcast as
// ui.AttachmentCachedMsg. Runs in the background: the caller is the
// message path. Only public addresses are fetched from, and s's own
// server (see trustedHTTPHosts).
func autoDownloadAttachments(srv *ipc.Server, accountIdx int, s *accountSession, peer string, msgs []ui.Message) {
	if !autoDownloadEnabled.Load() {
		return
	}
	maxBytes := autoDownloadMaxBytes.Load()
	trusted := s.trustedHTTPHosts()
	for _, msg := range msgs {
		if msg.DecryptFailed || msg.Retracted {
			continue
		}
		for _, target := range msg.Attachments {
			if !ui.IsPreviewable(target) {
				continue
			}
			if _, busy := autoDownloading.LoadOrStore(target, true); busy {
				continue
			}
			// Before waiting: it isn't fetched if the proxy changes meanwhile.
			ctx, via, release := s.throughProxy(context.Background())
			go recoverAndLog("", "auto-download", func() {
				defer release()
				defer autoDownloading.Delete(target)
				autoDownloadSlots <- struct{}{}
				defer func() { <-autoDownloadSlots }()
				if err := ui.AutoDownloadToCache(ctx, via, target, peer, maxBytes, trusted); err != nil {
					slog.Info("auto-download skipped", "peer", peer, "file", ui.AttachmentDisplayName(target), "err", err)
					return
				}
				broadcast(srv, ui.AttachmentCachedMsg{AccountIdx: accountIdx, From: peer, Target: target})
			})
		}
	}
}
