package ui

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/atotto/clipboard"

	"github.com/jim-ww/kage/ui/emojipicker"
	"github.com/jim-ww/kage/ui/modal"
)

// localIDSeq backs newLocalID.
var localIDSeq atomic.Uint64

// newLocalID returns a fresh Message.LocalID.
func newLocalID() string {
	return fmt.Sprintf("local-%d-%d", time.Now().UnixNano(), localIDSeq.Add(1))
}

// trimComposed drops blank lines and trailing whitespace, keeping the first
// line's indentation so a pasted block stays aligned. Text with nothing
// visible comes back empty.
func trimComposed(s string) string {
	if isBlank(s) {
		return ""
	}
	s = strings.TrimRightFunc(s, unicode.IsSpace)
	for {
		line, rest, ok := strings.Cut(s, "\n")
		if !ok || !isBlank(line) {
			return s
		}
		s = rest
	}
}

// isBlank reports whether s shows nothing: only whitespace and invisible
// format characters (zero-width space, joiners, direction marks...).
func isBlank(s string) bool {
	for _, r := range s {
		if !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

// sendCurrentInput sends what's composed - a message, reply, edit or
// attachments - and clears the input.
func (m *Model) sendCurrentInput() Cmd {
	var cmds []Cmd

	text := trimComposed(m.composeValue())
	hasAttachments := len(m.pendingAttachments) > 0 && m.editingMsg.empty()
	if text == "" && !hasAttachments {
		return nil
	}
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 {
		return nil
	}
	if m.openChatAddress != "" && (m.openChatAccountIdx != m.currentAccount || m.openChatAddress != m.selectedAddress()) {
		// The list has moved on from the chat this was composed for: show
		// what's composed for the one it's on.
		return m.enterChatPane()
	}
	shown := len(m.currentMessages())

	if hasAttachments {
		chat, ok := m.currentChat()
		if !ok || chat.Address == "" {
			return m.showNotification("no chat selected")
		}
		var sendOpts SendOptions
		if !m.replyTo.empty() {
			sendOpts = m.pendingReplyOptions()
			m.replyTo = msgRef{}
		}
		for _, a := range m.pendingAttachments {
			delete(m.finishedTransfers, a.path)
		}
		if text != "" {
			// The caption is its own message (see startAttachedSend).
			cmds = append(cmds, m.sendText(text, chat, sendOpts))
			m.typingSent()
		}
		cmds = append(cmds, m.startAttachedSend(chat.Address, sendOpts))
		m.pendingAttachments = nil
		m.selectedAttachment = -1
		m.restoreStashedDraft()
		m.notifyTypingStopped()
		cmds = append(cmds, m.saveChatDraft(m.currentAccount, chatIdx, m.composeValue()))
		m.updateSizes()
		cmds = append(cmds, m.loadTailAfterSend())
		return Batch(cmds...)
	}

	isEdit := !m.editingMsg.empty()
	if isEdit {
		// An edit, sent as a XEP-0308 correction if the message has an ID.
		// Looked up by identity: indices move while the edit is typed.
		msgs := m.currentMessages()
		editIdx := m.editingMsg.index(msgs)
		switch {
		case editIdx < 0:
			cmds = append(cmds, m.showNotification("message no longer loaded; edit not saved"))
		case text == msgs[editIdx].Content:
			// Unchanged edit: nothing to send or record.
		default:
			msgs[editIdx].Content = text
			msgs[editIdx].Edited = true
			m.setCurrentMessages(msgs)
			if editIdx == len(msgs)-1 {
				if chatIdx := m.currentChatIndex(); chatIdx >= 0 {
					cmds = append(cmds, m.setChatLastMessage(m.currentAccount, chatIdx, MessagePreviewContent(msgs[editIdx])))
				}
			}

			if chat, ok := m.currentChat(); ok && chat.Address != "" && msgs[editIdx].ID != "" {
				// The whole message again, the reply it is included.
				opts := replySendOptions(msgs, msgs[editIdx].ReplyToID)
				if opts.ReplyToID != "" && opts.QuotedAuthor == "" {
					opts.QuotedAuthor, opts.QuotedBody = msgs[editIdx].QuotedAuthor, msgs[editIdx].QuotedPreview
				}
				opts.ReplaceID = msgs[editIdx].ID
				cmds = append(cmds, m.sendChange(chat.Address, text, opts, "edit"))
				m.typingSent()
			}
		}
		m.editingMsg = msgRef{}
		m.input.Placeholder = "message..."
	} else {
		// Send new message, optionally quoting a reply.
		var sendOpts SendOptions
		if !m.replyTo.empty() {
			sendOpts = m.pendingReplyOptions()
			m.replyTo = msgRef{}
		}
		chat, ok := m.currentChat()
		if !ok || chat.Address == "" {
			// Nothing sent: keep the typed text rather than clearing it.
			cmds = append(cmds, m.showNotification("not connected; message not sent"))
			if chatIdx := m.currentChatIndex(); chatIdx >= 0 {
				cmds = append(cmds, m.saveChatDraft(m.currentAccount, chatIdx, m.composeValue()))
			}
			m.updateSizes()
			return Batch(cmds...)
		}
		cmds = append(cmds, m.sendText(text, chat, sendOpts))
		m.typingSent()
	}

	m.restoreStashedDraft()
	m.notifyTypingStopped()
	// Re-read: the send re-sorted the chat list.
	if chatIdx := m.currentChatIndex(); chatIdx >= 0 {
		cmds = append(cmds, m.saveChatDraft(m.currentAccount, chatIdx, m.composeValue()))
	}
	m.updateSizes()
	if len(m.currentMessages()) > shown && m.autofocus.covers(true) {
		m.selectedMsg = len(m.currentMessages()) - 1
	}
	m.refreshViewport()
	m.viewport.GotoBottom()
	if !isEdit {
		cmds = append(cmds, m.loadTailAfterSend())
	}
	return Batch(cmds...)
}

// loadTailAfterSend loads the latest window when a message was sent while
// an older one is shown (paged up, or jumped to a search result or date), so
// the sent message lands where it belongs rather than at the bottom of
// stale history.
func (m *Model) loadTailAfterSend() Cmd {
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 || m.currentAccount < 0 || m.currentAccount >= len(m.accounts) {
		return nil
	}
	if !m.accounts[m.currentAccount].HistoryNewer[chatIdx] {
		return nil
	}
	return m.jumpToLatestMessage()
}

// replyQuote is a replied-to message's author and one-line preview.
type replyQuote struct{ author, preview string }

// pendingReplyOptions is the reply half of a SendOptions for m.replyTo. A
// target no longer loaded is still replied to by ID (XEP-0461), quoted as it
// was when picked; one without an ID yet can't be.
func (m Model) pendingReplyOptions() SendOptions {
	msgs := m.currentMessages()
	if idx := m.replyTo.index(msgs); idx >= 0 {
		rt := msgs[idx]
		if rt.ID == "" {
			return SendOptions{}
		}
		return SendOptions{
			ReplyToID:    rt.ID,
			QuotedAuthor: rt.Author,
			QuotedBody:   MessagePreviewContent(rt),
		}
	}
	if m.replyTo.id == "" {
		return SendOptions{}
	}
	return SendOptions{ReplyToID: m.replyTo.id, QuotedAuthor: m.replyQuote.author, QuotedBody: m.replyQuote.preview}
}

// replySendOptions is the reply half of a SendOptions for replyToID, quoting
// the target if it's loaded.
func replySendOptions(msgs []Message, replyToID string) SendOptions {
	if replyToID == "" {
		return SendOptions{}
	}
	opts := SendOptions{ReplyToID: replyToID}
	if rt := messageIndexByID(msgs, replyToID); rt >= 0 {
		opts.QuotedAuthor = msgs[rt].Author
		opts.QuotedBody = MessagePreviewContent(msgs[rt])
	}
	return opts
}

// echoEncryption marks msg, about to be sent to chat, encrypted as it will
// go out: Send never falls back to plaintext, so the chat's mode is how.
func (m Model) echoEncryption(msg *Message, chat Chat) {
	switch mode := m.encryptionModeOrDefault(chat.EncryptionMode); {
	case mode == "gpg", mode == "omemo-v1", mode == "omemo-v2":
		msg.Encrypted, msg.EncMethod = true, mode
	case mode != "none":
		// Legacy stored mode (e.g. removed "omemo-auto") - the actual
		// protocol is resolved by the daemon; unknown here.
		msg.Encrypted, msg.EncMethod = true, "omemo"
	}
}

// sendText echoes text into chat right away and sends it in the background -
// a plain message, or the caption typed alongside staged attachments, which
// is always its own message, never bundled into an attachment's body.
// sendOpts carries the reply target (if any), captured by the caller before
// m.replyTo is cleared. The outcome arrives as textSentMsg.
func (m *Model) sendText(text string, chat Chat, sendOpts SendOptions) Cmd {
	newMsg := Message{
		Author:    "me",
		Content:   text,
		SentAt:    now(),
		IsMe:      true,
		ReplyToID: sendOpts.ReplyToID,
		LocalID:   newLocalID(),

		QuotedAuthor:  sendOpts.QuotedAuthor,
		QuotedPreview: sendOpts.QuotedBody,
	}
	sendOpts.LocalID = newMsg.LocalID
	m.echoEncryption(&newMsg, chat)

	daemon, accountIdx, to := m.daemon, m.currentAccount, chat.Address
	cmds := []Cmd{m.sends.chat(accountIdx, to).run(func() Msg {
		id, err := daemon.Send(accountIdx, to, text, sendOpts)
		return textSentMsg{accountIdx: accountIdx, to: to, localID: sendOpts.LocalID, id: id, err: err}
	})}

	msgs := append(m.currentMessages(), newMsg)
	m.setCurrentMessages(msgs)
	if chatIdx := m.currentChatIndex(); chatIdx >= 0 {
		cmds = append(cmds, m.setChatLastMessage(m.currentAccount, chatIdx, MessagePreviewContent(newMsg)))
	}
	return Batch(cmds...)
}

// sendChange queues a send changing one already made (an edit, reaction or
// retraction) behind the chat's earlier sends; what names it in the notice
// should it fail.
func (m *Model) sendChange(to, text string, opts SendOptions, what string) Cmd {
	daemon, accountIdx := m.daemon, m.currentAccount
	return m.sends.chat(accountIdx, to).run(func() Msg {
		_, err := daemon.Send(accountIdx, to, text, opts)
		return changeSentMsg{what: what, err: err}
	})
}

// changeSentMsg is the daemon's answer to a sendChange.
type changeSentMsg struct {
	what string
	err  error
}

// sending reports whether msg is a sendText echo the daemon hasn't answered
// for yet: edited, deleted or reacted to now, the change would stay here
// while the message goes out as it was.
func (msg Message) sending() bool {
	return msg.IsMe && msg.LocalID != "" && msg.ID == "" && !msg.Pending && !msg.Failed
}

const stillSending = "still sending; try again in a moment"

// textSentMsg is the daemon's answer to a sendText or a resend.
type textSentMsg struct {
	accountIdx int
	to         string
	localID    string
	id         string
	err        error
	// supersedes is the ID of the stored message a resend replaces, kept
	// should it fail again (see SendOptions.SupersedesID).
	supersedes string
}

// applyTextSent marks the message sendText echoed with how its send went.
func (m *Model) applyTextSent(msg textSentMsg) Cmd {
	var cmd Cmd
	switch {
	case errors.Is(msg.err, ErrQueued):
		// Queued for replay once the account reconnects (see the daemon's
		// flushOutbox), shown as Pending until MessageSendResolvedMsg
		// reconciles it by LocalID.
		cmd = m.showNotification("message queued")
	case msg.err != nil:
		cmd = m.showNotification("send failed: " + msg.err.Error())
	}
	chatIdx := m.chatIndexByAddress(msg.accountIdx, msg.to)
	if chatIdx < 0 {
		return cmd
	}
	msgs := m.accounts[msg.accountIdx].Messages[chatIdx]
	idx := messageIndexByLocalID(msgs, msg.localID)
	if idx < 0 {
		return cmd
	}
	isOpenChat := msg.accountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	switch {
	case msg.err == nil:
		if dup := messageIndexByID(msgs, msg.id); dup >= 0 && dup != idx {
			// Its stored copy got here first, in a history window.
			msgs, selected := removeMessageAt(msgs, idx, m.selectedMsg)
			m.accounts[msg.accountIdx].Messages[chatIdx] = msgs
			if isOpenChat {
				m.selectedMsg = selected
				m.refreshViewport()
			}
			return cmd
		}
		msgs[idx].ID = msg.id
	case errors.Is(msg.err, ErrQueued):
		if msgs[idx].ID != "" || msgs[idx].Failed {
			return nil // its MessageSendResolvedMsg got here first
		}
		msgs[idx].Pending = true
		msgs[idx].Encrypted, msgs[idx].EncMethod = false, ""
		msgs[idx].ID = cmp.Or(msgs[idx].ID, msg.supersedes)
	default:
		// Still shown, so the text isn't lost, but flagged.
		msgs[idx].Failed = true
		msgs[idx].Encrypted, msgs[idx].EncMethod = false, ""
		msgs[idx].ID = cmp.Or(msgs[idx].ID, msg.supersedes)
	}
	if isOpenChat {
		m.refreshViewport()
	}
	return cmd
}

// The action* methods act on the selected message or chat, for keys and
// menus alike.

// actionDeleteMessage asks to delete the selected message; a retracted one,
// to purge it (see purgeSelectedMsg).
func (m *Model) actionDeleteMessage() Cmd {
	if m.currentChatIndex() < 0 {
		return nil
	}
	msgs := m.currentMessages()
	if len(msgs) == 0 {
		return m.showNotification("no messages to delete")
	}
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return nil
	}
	msg := msgs[m.selectedMsg]
	if _, ok := m.selectedFileTransfer(); ok {
		return m.actionStopFile()
	}
	if msg.sending() {
		return m.showNotification(stillSending)
	}
	if msg.Retracted {
		// Second delete on an already-retracted message: this one really
		// erases it, here and in storage. The detail shows the hidden
		// original, not MessagePreviewContent's "message deleted".
		detail := fmt.Sprintf("%s: %s\n", msg.Author, previewText(messagePreviewBody(msg), previewLen))
		return m.confirm("Erase this message for good?",
			detail+"Wipes the original from local storage. Can't be undone; the peer's copy stays.",
			m.onSelectedMsg(func(m *Model) Cmd {
				cmd := m.purgeSelectedMsg()
				m.refreshViewport()
				return cmd
			}))
	}
	return m.confirm("Delete message?", fmt.Sprintf("%s: %s", msg.Author, previewText(MessagePreviewContent(msg), previewLen)),
		m.onSelectedMsg((*Model).deleteSelectedMessage))
}

// canModerate reports whether msg, someone else's in the open room, can be
// removed for everyone by us, one of its moderators (XEP-0425).
func (m Model) canModerate(msg Message) bool {
	chat, ok := m.currentChat()
	if !ok || !chat.Room || !chat.Moderation || !chat.Joined || msg.IsMe || msg.Retracted || msg.ID == "" {
		return false
	}
	return slices.ContainsFunc(chat.Occupants, func(o Occupant) bool { return o.Nick == chat.Nick && o.Role == "moderator" })
}

// actionModerateMessage asks to remove the selected message for everyone
// in the room; it's flagged once the room announces it.
func (m *Model) actionModerateMessage() Cmd {
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) || !m.canModerate(msgs[m.selectedMsg]) {
		return nil
	}
	msg := msgs[m.selectedMsg]
	chat, _ := m.currentChat()
	accountIdx, daemon := m.currentAccount, m.daemon
	// Nothing makes every client honor it (XEP-0425 §6).
	return m.confirm("Remove for everyone?", fmt.Sprintf("%s: %s\nClients that don't support removal keep showing it.", msg.Author, previewText(MessagePreviewContent(msg), previewLen)),
		func(*Model) Cmd {
			return func() Msg { return daemon.ModerateMessage(accountIdx, chat.Address, msg.ID) }
		})
}

// actionRetryMessage resends a failed message under its LocalID, so a
// MessageSendResolvedMsg for a queued retry still finds it.
func (m *Model) actionRetryMessage() Cmd {
	if m.currentChatIndex() < 0 {
		return nil
	}
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) || !msgs[m.selectedMsg].Failed {
		return m.showNotification("no failed message selected")
	}
	idx := m.selectedMsg
	if len(msgs[idx].PendingAttachmentPaths) > 0 {
		// Failed attachments (see failedAttachmentPlaceholder): upload again.
		chat, ok := m.currentChat()
		if !ok || chat.Address == "" {
			return m.showNotification("not connected; message not sent")
		}
		reply := replySendOptions(msgs, msgs[idx].ReplyToID)
		return m.retryAttachedSend(chat.Address, reply, msgs[idx].PendingAttachmentPaths, msgs[idx].LocalID)
	}
	if len(msgs[idx].Attachments) > 0 {
		return m.showNotification("can't retry attachments")
	}
	chat, ok := m.currentChat()
	if !ok || chat.Address == "" {
		return m.showNotification("not connected; message not sent")
	}

	sendOpts := SendOptions{LocalID: msgs[idx].LocalID}
	if sendOpts.LocalID == "" {
		sendOpts.LocalID = newLocalID()
	}
	if msgs[idx].ID != "" {
		// See SendOptions.SupersedesID.
		sendOpts.SupersedesID = msgs[idx].ID
	}
	if reply := replySendOptions(msgs, msgs[idx].ReplyToID); reply.ReplyToID != "" {
		sendOpts.ReplyToID = reply.ReplyToID
		sendOpts.QuotedAuthor = reply.QuotedAuthor
		sendOpts.QuotedBody = reply.QuotedBody
	}

	// Sending again, as a sendText echo is until the daemon answers
	// (textSentMsg); the ID it supersedes is back should it fail.
	msgs[idx].LocalID, msgs[idx].ID, msgs[idx].Failed = sendOpts.LocalID, "", false
	m.echoEncryption(&msgs[idx], chat)
	daemon, accountIdx, to, text := m.daemon, m.currentAccount, chat.Address, msgs[idx].Content
	cmds := []Cmd{m.sends.chat(accountIdx, to).run(func() Msg {
		id, err := daemon.Send(accountIdx, to, text, sendOpts)
		return textSentMsg{accountIdx: accountIdx, to: to, localID: sendOpts.LocalID, id: id, err: err, supersedes: sendOpts.SupersedesID}
	})}

	m.setCurrentMessages(msgs)
	if chatIdx := m.currentChatIndex(); chatIdx >= 0 && idx == len(msgs)-1 {
		cmds = append(cmds, m.setChatLastMessage(m.currentAccount, chatIdx, MessagePreviewContent(msgs[idx])))
	}
	m.refreshViewport()
	return Batch(cmds...)
}

// actionLeaveChat opens the leave-chat confirmation popup for the selected
// chat (viewChats' DeleteMsg / a chat-item context-menu's "Leave chat").
func (m *Model) actionHideChat() Cmd {
	chat, ok := m.currentChat()
	if !ok {
		return m.showNotification("no chat selected")
	}
	detail := chat.Name
	if chat.Address != "" {
		detail = fmt.Sprintf("%s <%s>", chat.Name, chat.Address)
	}
	return m.confirm("Hide chat?", detail+"\nNothing is deleted — unhide it from the contact manager.",
		m.onSelectedChat((*Model).hideSelectedChat))
}

// actionResyncChat re-walks the selected chat's server archive for messages
// that never arrived, as a Cmd since it's network I/O (see
// Daemon.ResyncChat).
func (m *Model) actionResyncChat() Cmd {
	chat, ok := m.currentChat()
	if !ok {
		return m.showNotification("no chat selected")
	}
	daemon, accountIdx, address := m.daemon, m.currentAccount, chat.Address
	return Batch(
		m.showNotification("re-syncing "+chat.Name+"…"),
		func() Msg { return daemon.ResyncChat(accountIdx, address) },
	)
}

// actionRenameChat asks for the selected chat's name, prefilled with its
// custom one if any - not with the JID, which would pin it as the name.
func (m *Model) actionRenameChat() Cmd {
	chat, ok := m.currentChat()
	if !ok {
		return m.showNotification("no chat selected")
	}
	if chat.InRoom() {
		return m.showNotification("a group chat is named by its owners")
	}

	value := ""
	if chat.Name != chat.Address {
		value = chat.Name
	}
	accountIdx := m.currentAccount
	return m.openModal(&modal.Modal[*Model]{
		Title: "Rename chat",
		Body:  m.newInput(value, chat.Address, "Name: ", "rename"),
		OnSubmit: func(m *Model, v any) Cmd {
			return m.renameChat(accountIdx, chat, v.(string))
		},
	})
}

// renameChat names chat; "" clears the name.
func (m *Model) renameChat(accountIdx int, chat Chat, typed string) Cmd {
	typed = strings.TrimSpace(typed)
	done := chatRenamedMsg{accountIdx: accountIdx, address: chat.Address, old: chat.Name, name: cmp.Or(typed, chat.Address)}
	if done.name == chat.Name || chat.Address == "" {
		return nil
	}
	d := m.daemon
	return func() Msg {
		done.err = d.RenameContact(accountIdx, chat.Address, typed)
		return done
	}
}

// chatRenamedMsg is the server's answer to renameChat.
type chatRenamedMsg struct {
	accountIdx         int
	address, old, name string
	err                error
}

// applyRename shows a chat's new name.
func (m *Model) applyRename(msg chatRenamedMsg) Cmd {
	idx := m.chatIndexByAddress(msg.accountIdx, msg.address)
	if idx < 0 {
		return nil
	}
	chat := m.accounts[msg.accountIdx].Chats[idx]
	chat.Name = msg.name
	m.accounts[msg.accountIdx].Chats[idx] = chat

	// Message.Author is the name, so loaded messages need it changed too.
	msgs := m.accounts[msg.accountIdx].Messages[idx]
	for i := range msgs {
		if !msgs[i].IsMe && msgs[i].Author == msg.old {
			msgs[i].Author = msg.name
		}
	}
	if msg.accountIdx != m.currentAccount {
		return nil
	}
	cmd := m.chats.SetItem(idx, chat)
	if idx == m.currentChatIndex() {
		m.refreshViewport()
	}
	return cmd
}

// searchTabFiles is the search's Files tab.
const searchTabFiles = 2

// actionSearchChat asks for a query to search the chat's whole history for.
func (m *Model) actionSearchChat() Cmd {
	chat, ok := m.currentChat()
	if !ok || m.currentChatIndex() < 0 {
		return m.showNotification("no chat selected")
	}

	days, err := m.daemon.MessageDays(m.currentAccount, chat.Address)
	if err != nil {
		slog.Warn("listing message days", "chat", chat.Address, "err", err)
	}
	date := modal.NewDate(m.newSearchDatePicker(days))
	date.SubmitLabel = "go"
	tabs := modal.NewTabs(
		modal.Tab{Title: "Search text", Body: m.newInput("", "search messages", "/ ", "search")},
		modal.Tab{Title: "Go to date", Body: date},
		modal.Tab{Title: "Files", Body: m.newInput("", "filter by name, or enter for all", "/ ", "list")},
	)
	tabs.Styles = tabStyles(m.styles.colors)
	return m.openModal(&modal.Modal[*Model]{
		Title: "Search",
		Body:  tabs,
		OnSubmit: func(m *Model, v any) Cmd {
			r := v.(modal.TabResult)
			if day, ok := r.Value.(time.Time); ok {
				return m.jumpToDate(day)
			}
			if r.Tab == searchTabFiles {
				return m.openChatFiles(r.Value.(string))
			}
			return m.searchChat(r.Value.(string))
		},
	})
}

// searchChat searches the chat, opening the results busy meanwhile.
func (m *Model) searchChat(query string) Cmd {
	query = strings.TrimSpace(query)
	chat, ok := m.currentChat()
	if !ok || query == "" {
		return nil
	}

	accountIdx := m.currentAccount
	to := chat.Address
	return Batch(m.openSearchResults(accountIdx, chat, query), m.daemon.SearchHistory(accountIdx, to, query))
}

func (m *Model) actionYankMessage() Cmd {
	if msgs := m.currentMessages(); m.selectedMsg >= 0 && m.selectedMsg < len(msgs) {
		if target := imageAttachment(msgs[m.selectedMsg]); target != "" {
			return m.startYankImage(target)
		}
	}
	if err := m.yankSelectedMsg(); err != nil {
		return m.showNotification("copy failed")
	}
	return m.showNotification("message copied")
}

func (m *Model) actionYankDraft() Cmd {
	if m.composeValue() == "" {
		return nil
	}
	if err := clipboard.WriteAll(m.composeValue()); err != nil {
		return m.showNotification("copy failed")
	}
	return m.showNotification("draft copied")
}

func (m *Model) actionEditMessage() Cmd {
	if m.currentChatIndex() < 0 {
		return nil
	}
	msgs := m.currentMessages()
	idx := m.selectedMsg
	if idx < 0 || idx >= len(msgs) || !msgs[idx].IsMe {
		idx = lastOwnMessageIdx(msgs)
	}
	if idx < 0 {
		return m.showNotification("no message to edit")
	}
	if len(msgs[idx].Attachments) > 0 {
		return m.showNotification("can't edit attachments")
	}
	if msgs[idx].sending() {
		return m.showNotification(stillSending)
	}
	old := m.selectedMsg
	m.selectedMsg = idx
	m.refreshViewportScrollTo(old, idx)
	m.stashDraftForCompose()
	m.editingMsg = refMessage(msgs[idx])
	m.setComposeValue(msgs[idx].Content)
	m.resetDraftHistory(msgs[idx].Content)
	m.input.Placeholder = "edit message..."
	m.updateSizes()
	return m.input.Focus()
}

// lastOwnMessageIdx is the index of our last message, -1 if none.
func lastOwnMessageIdx(msgs []Message) int {
	for i := range slices.Backward(msgs) {
		if msgs[i].IsMe {
			return i
		}
	}
	return -1
}

// actionGoToReplied selects the message the selected one replies to.
func (m *Model) actionGoToReplied() Cmd {
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return nil
	}
	return m.goToReplied(msgs[m.selectedMsg].ReplyToID)
}

// goToReplied selects and flashes the open chat's message with id, first
// loading a history window around it if it isn't loaded.
func (m *Model) goToReplied(id string) Cmd {
	if id == "" {
		return nil
	}
	if target := messageIndexByID(m.currentMessages(), id); target >= 0 {
		return m.flashMessage(target)
	}
	chat, ok := m.currentChat()
	chatIdx := m.currentChatIndex()
	if !ok || chatIdx < 0 {
		return nil
	}
	cmd := m.daemon.LoadHistoryWindow(m.currentAccount, chat.Address, &HistoryAnchor{ID: id})
	if cmd == nil {
		return nil // see markHistoryWindowLoading
	}
	m.markHistoryWindowLoading(chatIdx, id)
	m.pendingDateJump, m.pendingScrollJump = nil, nil
	m.pendingReplyJump = id
	return cmd
}

// flashMessage selects the message at idx, scrolls to it and briefly
// highlights it.
func (m *Model) flashMessage(idx int) Cmd {
	m.selectedMsg = idx
	m.flashMsgIdx = idx
	m.flashGen++
	m.refreshViewportFullScrollTo(idx)
	return flashTimer(m.flashGen)
}

func (m *Model) actionReplyMessage() Cmd {
	if m.currentChatIndex() < 0 {
		return nil
	}
	if len(m.currentMessages()) == 0 {
		return m.showNotification("no message to reply to")
	}
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return nil
	}
	if target := refMessage(msgs[m.selectedMsg]); m.replyTo == target {
		m.replyTo = msgRef{} // pressed/clicked again on the same message: clear reply
	} else {
		m.replyTo = target
		m.replyQuote = replyQuote{author: msgs[m.selectedMsg].Author, preview: MessagePreviewContent(msgs[m.selectedMsg])}
	}
	m.updateSizes()
	m.refreshViewport()
	return m.input.Focus()
}

// actionToggleExpandMessage expands the selected message if it's a long
// one shown collapsed, or collapses it back - what clicking its expand
// button does.
func (m *Model) actionToggleExpandMessage() Cmd {
	idx := m.selectedMsg
	expanded, ok := m.messageCollapsible(idx)
	if !ok {
		return m.showNotification("message is shown in full")
	}
	m.expandedMsgs[msgKey(m.currentMessages()[idx], idx)] = !expanded
	m.refreshViewportFullScrollTo(idx)
	return nil
}

// messageCollapsible reports whether message idx is long enough to be
// shown collapsed (ok), and whether it's currently expanded. Long is a
// matter of how it wraps at the chat's width, so it's asked of the
// renderer: the message drawn expanded and collapsed, compared.
func (m Model) messageCollapsible(idx int) (expanded, ok bool) {
	msgs := m.currentMessages()
	if idx < 0 || idx >= len(msgs) {
		return false, false
	}
	key := msgKey(msgs[idx], idx)
	nameWidth := maxSenderNameWidth(msgs)
	probe := m
	probe.expandedMsgs = map[string]bool{key: true}
	full := strings.Count(probe.renderMessage(msgs[idx], idx, m.messageAreaWidth(), msgs, nameWidth), "\n")
	probe.expandedMsgs = map[string]bool{}
	short := strings.Count(probe.renderMessage(msgs[idx], idx, m.messageAreaWidth(), msgs, nameWidth), "\n")
	return m.expandedMsgs[key], full != short
}

func (m *Model) actionInfoMessage() Cmd {
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return m.showNotification("no message selected")
	}

	// Attachment sizes are fetched here, on asking for the info, not on
	// render: each is a HEAD request (see fetchAttachmentSizeCmd).
	msg := msgs[m.selectedMsg]
	chat, _ := m.currentChat()
	var cmds []Cmd
	for _, a := range msg.Attachments {
		cmds = append(cmds, m.fetchAttachmentSize(a, chat.Address))
	}
	text := modal.NewText(m.infoLines()...)
	text.ActLabel = "copy URL"
	cmds = append(cmds, m.openModal(&modal.Modal[*Model]{
		ID:    infoModalID,
		Title: "Message info",
		Body:  text,
		OnAct: func(m *Model, v any) Cmd {
			if err := clipboard.WriteAll(v.(string)); err != nil {
				return m.showNotification("copy failed")
			}
			return m.showNotification("URL copied")
		},
	}))
	return Batch(cmds...)
}

func (m *Model) actionOpenMessage() Cmd {
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return m.showNotification("no message selected")
	}
	if f, ok := m.selectedFileTransfer(); ok && f.File.State == "offered" && !f.IsMe {
		return m.actionAcceptFile()
	}
	items := openableItems(msgs[m.selectedMsg])
	switch len(items) {
	case 0:
		return m.showNotification("nothing to open")
	case 1:
		// openableItems puts every attachment before any plain link found in
		// Content, so index 0 is an attachment iff there is at least one.
		isAttachment := len(msgs[m.selectedMsg].Attachments) > 0
		return m.startOpen(items[0], isAttachment)
	default:
		return m.openItemMenu("Open which?", items, len(msgs[m.selectedMsg].Attachments), func(m *Model, target string, isAttachment bool) Cmd {
			return m.startOpen(target, isAttachment)
		})
	}
}

func (m *Model) actionSaveMessage() Cmd {
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return m.showNotification("no message selected")
	}
	items := savableItems(msgs[m.selectedMsg])
	switch len(items) {
	case 0:
		return m.showNotification("nothing to save")
	case 1:
		return m.startSave(items[0])
	default:
		return m.openItemMenu("Save which?", items, len(msgs[m.selectedMsg].Attachments), func(m *Model, target string, _ bool) Cmd {
			return m.startSave(target)
		})
	}
}

// actionSaveMessageAs is actionSaveMessage asking where to save, after
// picking which item if there are several.
func (m *Model) actionSaveMessageAs() Cmd {
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return m.showNotification("no message selected")
	}
	items := savableItems(msgs[m.selectedMsg])
	switch len(items) {
	case 0:
		return m.showNotification("nothing to save")
	case 1:
		return m.openSaveAsPrompt(items[0])
	default:
		return m.openItemMenu("Save which as?", items, len(msgs[m.selectedMsg].Attachments), func(m *Model, target string, _ bool) Cmd {
			return m.openSaveAsPrompt(target)
		})
	}
}

// openSaveAsPrompt asks where to save target, prefilled with where a plain
// save would.
func (m *Model) openSaveAsPrompt(target string) Cmd {
	dest := target
	if dir, err := downloadsDir(); err == nil {
		dest = uniqueDestPath(dir, attachmentDisplayName(target))
	}

	return m.openModal(&modal.Modal[*Model]{
		Title: "Save as",
		Body:  m.newInput(dest, "", "Path: ", "save"),
		OnSubmit: func(m *Model, v any) Cmd {
			// An empty path cancels instead of saving nowhere.
			if dest := strings.TrimSpace(v.(string)); dest != "" {
				return m.startSaveAs(target, dest)
			}
			return nil
		},
	})
}

// actionReactMessage opens the emoji picker on the selected message.
func (m *Model) actionReactMessage() Cmd {
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return m.showNotification("no message selected")
	}
	idx := m.selectedMsg
	if msgs[idx].sending() {
		return m.showNotification(stillSending)
	}
	picker := emojipicker.New(rankReactionUsage(m.reactionEmojiUsage))
	picker.SetPicked(myReactionsEmoji(msgs[idx].Reactions))
	if chat, ok := m.currentChat(); ok && chat.Room {
		picker.SetRestrictions(chat.MaxReactions, chat.AllowedReactions)
	}
	picker.Compact = true // the modal titles it and lists its keys
	var picked []string
	react := m.onSelectedMsg(func(m *Model) Cmd { return m.confirmEmojiPick(m.selectedMsg, picked) })
	applyEmojiPickerStyles(&picker, m.styles.colors)
	return Batch(picker.Init(), m.openModal(&modal.Modal[*Model]{
		Title: "React to: " + previewText(MessagePreviewContent(msgs[idx]), previewLen),
		Body:  &emojiPickerBody{picker: &picker},
		OnSubmit: func(m *Model, v any) Cmd {
			picked = v.([]string)
			return react(m)
		},
	}))
}

// openPendingChat opens pendingOpenChatAddress once the current account's
// chats are loaded.
func (m *Model) openPendingChat() Cmd {
	if m.pendingOpenChatAddress == "" {
		return nil
	}
	addr := m.pendingOpenChatAddress
	for i, item := range m.listChats() {
		if chat := item; chat.Address == addr {
			m.pendingOpenChatAddress = ""
			m.landedOnce = true
			m.chats.SelectItem(i)
			model, cmd := m.openCurrentChat()
			*m = model.(Model)
			return cmd
		}
	}
	// Kept: Init runs this before any account is loaded.
	return nil
}

// landedInChat does what opening it would to the chat the TUI starts in,
// which nothing opened: shows the newest message and clears its unread
// count. Called by whichever message first brings the chats in, it acts
// once (landedOnce); the snapshot re-arms it.
func (m *Model) landedInChat() Cmd {
	if m.landedOnce || m.currentChatIndex() < 0 {
		return nil
	}
	m.landedOnce = true
	// Not found: a later arrival mustn't jump to it mid-session.
	m.pendingOpenChatAddress = ""
	if m.selectedView != viewChat {
		return nil
	}
	if msgs := m.currentMessages(); len(msgs) > 0 {
		m.selectedMsg = len(msgs) - 1
	}
	var draftCmd Cmd
	if m.openChatAddress == "" && m.composeValue() != "" {
		// Typed before the chats came.
		m.openChatAccountIdx, m.openChatAddress = m.currentAccount, m.selectedAddress()
	} else {
		draftCmd = m.swapComposeDraft(m.currentAccount, m.currentChatIndex())
	}
	m.refreshViewport()
	m.viewport.GotoBottom()
	return Batch(draftCmd, m.resetChatUnread(m.currentAccount, m.currentChatIndex()), m.saveLastChat())
}

// readOpenChat marks the chat on screen read, when focus or input returns:
// messages arriving meanwhile counted as unread (see isChatFocused).
func (m *Model) readOpenChat() Cmd {
	if m.selectedView != viewChat {
		return nil
	}
	return m.resetChatUnread(m.currentAccount, m.currentChatIndex())
}

func (m Model) openCurrentChat() (Updated, Cmd) {
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 {
		return m, nil
	}
	m.setSelectedView(viewChat)
	// Left mid-history, load the latest window: messages arriving meanwhile
	// weren't appended (see IncomingMessageMsg).
	var jumpCmd Cmd
	if m.currentAccount >= 0 && m.currentAccount < len(m.accounts) &&
		m.accounts[m.currentAccount].HistoryNewer[chatIdx] {
		jumpCmd = m.jumpToLatestMessage()
	}
	oldSel := m.selectedMsg
	if msgs := m.currentMessages(); len(msgs) > 0 {
		m.selectedMsg = len(msgs) - 1
	}
	draftCmd := m.swapComposeDraft(m.currentAccount, m.currentChatIndex())
	m.updateSizes()
	// After updateSizes: the draft changes the viewport's height.
	m.refreshViewportFor(oldSel)
	m.viewport.GotoBottom()
	unreadCmd := m.resetChatUnread(m.currentAccount, m.currentChatIndex())
	return m, Batch(draftCmd, unreadCmd, m.input.Focus(), jumpCmd, m.saveLastChat())
}

// saveLastChat has the current chat reopened at startup. The returned Cmd
// writes the state file, off the UI goroutine.
func (m *Model) saveLastChat() Cmd {
	chat, ok := m.currentChat()
	if !ok || m.currentAccount < 0 || m.currentAccount >= len(m.accounts) {
		return nil
	}
	d, last := m.daemon, LastChat{AccountJID: m.accounts[m.currentAccount].Name, ChatAddress: chat.Address}
	return m.lastChatSave.send(func() { _ = d.SaveState(last) })
}

// canEdit returns true only when selectedMsg is an "IsMe" message and isn't
// an attachment (its body is the upload URL, not editable text).
func (m Model) canEdit(msgs []Message) bool {
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return false
	}
	return msgs[m.selectedMsg].IsMe && len(msgs[m.selectedMsg].Attachments) == 0
}

// retractSelectedMsg flags the selected message deleted; its content is kept.
func (m *Model) retractSelectedMsg() Cmd {
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 {
		return nil
	}
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return nil
	}
	msgs[m.selectedMsg].Retracted = true
	var cmd Cmd
	if m.selectedMsg == len(msgs)-1 {
		cmd = m.setChatLastMessage(m.currentAccount, chatIdx, retractedPreview)
	}
	return cmd
}

// purgeSelectedMsg erases a retracted message for good, locally - the second
// delete (see Daemon.PurgeMessage).
func (m *Model) purgeSelectedMsg() Cmd {
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 {
		return nil
	}
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return nil
	}
	idx := m.selectedMsg
	wasLast := idx == len(msgs)-1
	target := msgs[idx]

	var cmds []Cmd
	// A message with no stanza ID was never persisted under one (so there's
	// nothing for the daemon to look up) - it only has to leave this view.
	if target.ID != "" {
		if chat, ok := m.currentChat(); ok && chat.Address != "" {
			if err := m.daemon.PurgeMessage(m.currentAccount, chat.Address, target.ID); err != nil {
				cmds = append(cmds, m.showNotification("delete not saved: "+err.Error()))
			}
		}
	}

	newMsgs, selectedMsg := removeMessageAt(msgs, idx, idx)
	m.setCurrentMessages(newMsgs)
	m.selectedMsg = selectedMsg
	if wasLast {
		preview := ""
		if len(newMsgs) > 0 {
			preview = MessagePreviewContent(newMsgs[len(newMsgs)-1])
		}
		cmds = append(cmds, m.setChatLastMessage(m.currentAccount, chatIdx, preview))
	}
	return Batch(cmds...)
}

// imageAttachment is msg's first image attachment, "" for none.
func imageAttachment(msg Message) string {
	if msg.Retracted {
		return ""
	}
	for _, a := range msg.Attachments {
		switch previewKind(attachmentDisplayName(a)) {
		case mediaImage, mediaFFmpeg, mediaSVG:
			return a
		}
	}
	return ""
}

// startYankImage copies the image target to the clipboard, downloading it
// into the attachment cache first if it isn't there.
func (m *Model) startYankImage(target string) Cmd {
	chat, _ := m.currentChat()
	jid := chat.Address
	cached := isAttachmentDownloaded(target, jid)
	if !cached {
		if m.downloadsInFlight[target] {
			return m.showNotification("still downloading " + attachmentDisplayName(target))
		}
		if m.downloadsInFlight == nil {
			m.downloadsInFlight = make(map[string]bool)
		}
		m.downloadsInFlight[target] = true
		delete(m.finishedTransfers, target)
		m.seedTransferProgress(target, "downloading "+attachmentDisplayName(target))
	}
	ch := make(chan Msg, 8)
	go func() {
		path, err := cacheAttachment(target, jid, ch)
		if err == nil {
			err = copyImageFile(path)
		}
		ch <- yankImageResultMsg{target: target, downloaded: !cached, err: err}
	}()
	return listenForTransferChan(ch)
}

// yankImageResultMsg is startYankImage's result.
type yankImageResultMsg struct {
	target     string
	downloaded bool // fetched for it, now in the cache
	err        error
}

func (m Model) yankSelectedMsg() error {
	if m.currentChatIndex() < 0 {
		return nil
	}
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return nil
	}
	return clipboard.WriteAll(msgs[m.selectedMsg].Content)
}

// hideSelectedChat takes the selected chat out of the list, deleting nothing.
// It comes back from the contact manager, or when they write unless
// auto_unhide_disabled.
func (m *Model) hideSelectedChat() Cmd {
	return m.hideChat(m.currentAccount, m.currentChatIndex())
}

// sendReaction sets our reactions on the message at idx to newMine
// (XEP-0444).
func (m *Model) sendReaction(idx int, newMine []string) Cmd {
	msgs := m.currentMessages()
	if idx < 0 || idx >= len(msgs) {
		return nil
	}
	if msgs[idx].ID == "" {
		return m.showNotification("message has no id; can't react")
	}
	chat, ok := m.currentChat()
	if !ok || chat.Address == "" {
		return nil
	}
	fitted := chat.fitReactions(myReactionsEmoji(msgs[idx].Reactions), newMine)
	if len(fitted) == 0 && len(newMine) > 0 {
		return m.showNotification("the room doesn't take that reaction")
	}
	newMine = fitted

	msgs[idx].Reactions = setMyReactions(msgs[idx].Reactions, newMine)
	var cmd Cmd
	if idx == len(msgs)-1 {
		if chatIdx := m.currentChatIndex(); chatIdx >= 0 {
			preview := MessagePreviewContent(msgs[idx])
			if len(msgs[idx].Reactions) > 0 {
				preview = "reacted " + renderReactions(msgs[idx].Reactions)
			}
			cmd = m.setChatLastMessage(m.currentAccount, chatIdx, preview)
		}
	}
	return Batch(cmd, m.sendChange(chat.Address, "", SendOptions{
		ReactionTargetID: msgs[idx].ID,
		Reactions:        newMine,
	}, "reaction"))
}
