package ui

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

func (m Model) currentChatIndex() int {
	if m.chats == nil {
		return -1
	}
	idx := m.chats.GlobalIndex()
	if idx < 0 || idx >= len(m.chats.Items()) {
		return -1
	}
	return idx
}

func (m Model) currentMessages() []Message {
	if m.currentAccount < 0 || m.currentAccount >= len(m.accounts) {
		return nil
	}
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 {
		return nil
	}
	return m.accounts[m.currentAccount].Messages[chatIdx]
}

// currentAccountConnecting reports whether the current account's background
// connect (see AccountConnectedMsg/AccountLiveMsg) hasn't finished yet.
// loadingAccounts is whether there are no accounts to show only because the
// daemon hasn't answered with them yet.
func (m Model) loadingAccounts() bool {
	return m.accountsPending && len(m.accounts) == 0
}

func (m Model) currentAccountConnecting() bool {
	return m.currentAccount >= 0 && m.currentAccount < len(m.accounts) && m.accounts[m.currentAccount].Connecting
}

func (m Model) currentChat() (Chat, bool) {
	if chatIdx := m.currentChatIndex(); chatIdx >= 0 {
		if chat, ok := m.listChat(chatIdx); ok {
			return chat, true
		}
	}
	return Chat{}, false
}

func (m *Model) setCurrentMessages(msgs []Message) {
	if m.currentAccount < 0 || m.currentAccount >= len(m.accounts) {
		return
	}
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 {
		return
	}
	if m.accounts[m.currentAccount].Messages == nil {
		m.accounts[m.currentAccount].Messages = make(map[int][]Message)
	}
	m.accounts[m.currentAccount].Messages[chatIdx] = msgs
}

// chatIndexByAddress returns the index of the chat with the given address
// within the given account, or -1 if none matches.
func (m Model) chatIndexByAddress(accountIdx int, address string) int {
	if accountIdx < 0 || accountIdx >= len(m.accounts) {
		return -1
	}
	for i, item := range m.accounts[accountIdx].Chats {
		if chat := item; chat.Address == address {
			return i
		}
	}
	return -1
}

// maybeLoadHistoryWindow loads a window around edgeMsg, the loaded edge
// reached, if storage has more that way and none is loading. Not for an
// unstored message, which has no row to page from.
func (m *Model) maybeLoadHistoryWindow(older bool, edgeMsg Message) Cmd {
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 || m.currentAccount < 0 || m.currentAccount >= len(m.accounts) {
		return nil
	}
	if edgeMsg.StoreID == 0 || m.loadingHistoryWindow[chatIdx] {
		return nil
	}
	acct := m.accounts[m.currentAccount]
	if older && !acct.HistoryMore[chatIdx] {
		return nil
	}
	if !older && !acct.HistoryNewer[chatIdx] {
		return nil
	}
	chat, ok := m.currentChat()
	if !ok {
		return nil
	}
	anchor := &HistoryAnchor{Delay: edgeMsg.SentAt.Unix(), StoreID: edgeMsg.StoreID}
	cmd := m.daemon.LoadHistoryWindow(m.currentAccount, chat.Address, anchor)
	if cmd == nil {
		// No command means no HistoryWindowMsg will ever come back, so
		// marking the fetch in flight would block this chat's paging for the
		// rest of the session. See markHistoryWindowLoading.
		return nil
	}
	m.markHistoryWindowLoading(chatIdx, edgeMsg.ID)
	return cmd
}

// loadLatest loads a chat's latest messages, nil if the daemon can't.
func (m *Model) loadLatest(accountIdx, chatIdx int) Cmd {
	cmd := m.daemon.LoadHistoryWindow(accountIdx, m.accounts[accountIdx].Chats[chatIdx].Address, nil)
	if cmd != nil && accountIdx == m.currentAccount {
		m.markHistoryWindowLoading(chatIdx, "")
	}
	return cmd
}

// latestUnloaded has a chat's latest messages loaded once it's opened.
func (m *Model) latestUnloaded(accountIdx, chatIdx int) {
	acct := &m.accounts[accountIdx]
	if acct.HistoryNewer == nil {
		acct.HistoryNewer = make(map[int]bool)
	}
	acct.HistoryNewer[chatIdx] = true
}

// maybeLoadOlderHistory loads older history, at the top of what's loaded.
// Anchored on the oldest stored message: one not stored (yet) at the edge
// has no row to page from, and would stop paging there for good.
func (m *Model) maybeLoadOlderHistory() Cmd {
	msgs := m.currentMessages()
	for _, msg := range msgs {
		if msg.StoreID != 0 {
			return m.maybeLoadHistoryWindow(true, msg)
		}
	}
	return nil
}

// maybeLoadNewerHistory loads newer history, at the bottom of a
// mid-history window, anchored on the newest stored message.
func (m *Model) maybeLoadNewerHistory() Cmd {
	msgs := m.currentMessages()
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].StoreID != 0 {
			return m.maybeLoadHistoryWindow(false, msgs[i])
		}
	}
	return nil
}

// setChatLastMessage sets a chat's preview and activity, re-sorting the list.
func (m *Model) setChatLastMessage(accountIdx, chatIdx int, content string) Cmd {
	if accountIdx < 0 || accountIdx >= len(m.accounts) {
		return nil
	}
	chat := m.accounts[accountIdx].Chats[chatIdx]
	chat.LastMessage = content
	chat.LastActivity = now()
	m.accounts[accountIdx].Chats[chatIdx] = chat
	return m.sortChatsByActivity(accountIdx)
}

// previewChanged previews a change to the loaded message at idx, if it's the
// chat's newest. The chat keeps its place: nothing new was said.
func (m *Model) previewChanged(accountIdx, chatIdx, idx int) Cmd {
	acct := m.accounts[accountIdx]
	msgs := acct.Messages[chatIdx]
	if acct.HistoryNewer[chatIdx] || idx != len(msgs)-1 {
		return nil
	}
	preview := NewestPreview(msgs[idx])
	if acct.Chats[chatIdx].LastMessage == preview {
		return nil
	}
	acct.Chats[chatIdx].LastMessage = preview
	return m.sortChatsByActivity(accountIdx)
}

// changeMessage has change alter the loaded message ref names in the chat
// with address, or set aside there, and shows what became of it. One sent now
// whose stored copy is loaded leaves its place to that. found is false, and
// nothing done, if there's no such message.
func (m *Model) changeMessage(accountIdx int, address string, ref msgRef, change func(*Message)) (cmd Cmd, found bool) {
	chatIdx, idx, found := m.findLoaded(accountIdx, address, ref)
	if !found {
		return m.changeAside(chatKey{accountIdx, address}, ref, change)
	}
	msgs := m.accounts[accountIdx].Messages[chatIdx]
	id := msgs[idx].ID
	change(&msgs[idx])
	if now := msgs[idx].ID; now != id && (messageIndexByID(msgs[:idx], now) >= 0 || messageIndexByID(msgs[idx+1:], now) >= 0) {
		return m.dropMessageAt(accountIdx, chatIdx, idx), true
	}
	// Asked before previewChanged, which may re-sort the chats.
	onScreen := m.isChatOnScreen(accountIdx, chatIdx)
	cmd = m.previewChanged(accountIdx, chatIdx, idx)
	if onScreen {
		m.refreshViewport()
	}
	return cmd, true
}

// findLoaded is where the loaded message ref names is, in the chat with
// address.
func (m Model) findLoaded(accountIdx int, address string, ref msgRef) (chatIdx, idx int, found bool) {
	chatIdx = m.chatIndexByAddress(accountIdx, address)
	if chatIdx < 0 {
		return -1, -1, false
	}
	idx = ref.index(m.accounts[accountIdx].Messages[chatIdx])
	return chatIdx, idx, idx >= 0
}

// dropMessage takes the message ref names out of the chat with address, if
// it's loaded or set aside there; see dropMessageAt.
func (m *Model) dropMessage(accountIdx int, address string, ref msgRef) Cmd {
	chatIdx, idx, found := m.findLoaded(accountIdx, address, ref)
	if !found {
		m.takeAside(chatKey{accountIdx, address}, ref)
		return nil
	}
	return m.dropMessageAt(accountIdx, chatIdx, idx)
}

// dropMessageAt takes the loaded message at idx out of a chat, and shows it
// without. The selection stays on its message, or goes to the one that took
// the place of the one gone, -1 with none left.
func (m *Model) dropMessageAt(accountIdx, chatIdx, idx int) Cmd {
	msgs := slices.Delete(m.accounts[accountIdx].Messages[chatIdx], idx, idx+1)
	m.accounts[accountIdx].Messages[chatIdx] = msgs
	// Asked before syncPreview, which may re-sort the chats.
	onScreen := m.isChatOnScreen(accountIdx, chatIdx)
	cmd := m.syncPreview(accountIdx, chatIdx)
	if !onScreen {
		return cmd
	}
	if m.selectedMsg > idx || m.selectedMsg == len(msgs) {
		m.selectedMsg--
	}
	m.unmarkGone(idx, 1)
	m.refreshViewport()
	return cmd
}

// unmarkGone keeps the flash and the last click on their messages of the
// chat on screen once n of them from first on are gone, or drops them.
func (m *Model) unmarkGone(first, n int) {
	for _, mark := range []*int{&m.flashMsgIdx, &m.lastClickedMsgIdx} {
		switch {
		case *mark >= first+n:
			*mark -= n
		case *mark >= first:
			*mark = -1
		}
	}
}

// syncPreview makes a chat's preview its newest message, once messages came,
// went or moved. While the newest isn't loaded, the preview stays.
func (m *Model) syncPreview(accountIdx, chatIdx int) Cmd {
	acct := m.accounts[accountIdx]
	if acct.HistoryNewer[chatIdx] {
		return nil
	}
	if msgs := acct.Messages[chatIdx]; len(msgs) > 0 {
		return m.noteNewest(accountIdx, chatIdx, msgs[len(msgs)-1])
	}
	acct.Chats[chatIdx].LastMessage = ""
	return m.sortChatsByActivity(accountIdx)
}

// countUnloaded adds to a chat's counts of stored messages before and after
// the loaded ones (Chat.HistoryBefore/HistoryAfter).
func (m *Model) countUnloaded(accountIdx, chatIdx, before, after int) {
	if accountIdx < 0 || accountIdx >= len(m.accounts) || chatIdx < 0 || chatIdx >= len(m.accounts[accountIdx].Chats) {
		return
	}
	chat := m.accounts[accountIdx].Chats[chatIdx]
	chat.HistoryBefore = max(0, chat.HistoryBefore+before)
	chat.HistoryAfter = max(0, chat.HistoryAfter+after)
	m.accounts[accountIdx].Chats[chatIdx] = chat
}

// setChatUnread updates the chat list's unread count for the chat at
// chatIdx and, if that chat's account is currently displayed, refreshes the
// visible list item.
func (m *Model) setChatUnread(accountIdx, chatIdx, count int) Cmd {
	if accountIdx < 0 || accountIdx >= len(m.accounts) {
		return nil
	}
	if chatIdx < 0 || chatIdx >= len(m.accounts[accountIdx].Chats) {
		return nil
	}
	chat := m.accounts[accountIdx].Chats[chatIdx]
	chat.Unread = count
	m.accounts[accountIdx].Chats[chatIdx] = chat
	if accountIdx == m.currentAccount {
		return m.chats.SetItem(chatIdx, chat)
	}
	return nil
}

// accountIndexByJID returns the index of the account with the given JID
// (Account.Name), or -1 if none matches.
func (m Model) accountIndexByJID(jid string) int {
	for i, acct := range m.accounts {
		if acct.Name == jid && !acct.Removed { // it may be added again
			return i
		}
	}
	return -1
}

// peerTypingKey identifies one contact's typing state across accounts.
func peerTypingKey(accountIdx int, from, nick string) string {
	return strconv.Itoa(accountIdx) + "\x00" + from + "\x00" + nick
}

// setPeerTyping records a contact's XEP-0085 state on their chat row, or
// nick's in room from. A "composing" also (re)arms the expiry timer that
// clears the indicator if no contradicting state ever arrives — see
// peerTypingTimeout.
func (m *Model) setPeerTyping(accountIdx int, from, nick string, typing bool) Cmd {
	if accountIdx < 0 || accountIdx >= len(m.accounts) {
		return nil
	}
	chatIdx := m.chatIndexByAddress(accountIdx, from)
	if chatIdx < 0 {
		return nil
	}
	chat := m.accounts[accountIdx].Chats[chatIdx]
	if nick == "" {
		if !typing && !chat.Typing {
			return nil
		}
		chat.Typing = typing
	} else {
		was := slices.Contains(chat.TypingNicks, nick)
		if !typing && !was {
			return nil
		}
		chat.TypingNicks = slices.DeleteFunc(slices.Clone(chat.TypingNicks), func(n string) bool { return n == nick })
		if typing {
			chat.TypingNicks = append(chat.TypingNicks, nick)
		}
	}
	m.accounts[accountIdx].Chats[chatIdx] = chat

	if m.peerTypingGen == nil {
		m.peerTypingGen = map[string]int{}
	}
	key := peerTypingKey(accountIdx, from, nick)
	m.peerTypingGen[key]++
	gen := m.peerTypingGen[key]

	var cmd Cmd
	if accountIdx == m.currentAccount {
		cmd = m.chats.SetItem(chatIdx, chat)
	}
	if !typing {
		return cmd
	}
	return Batch(cmd, peerTypingTimer(accountIdx, from, nick, gen))
}

// typingLabel is who in a room is typing, for the status bar; "" for
// no one.
func typingLabel(nicks []string) string {
	switch n := len(nicks); {
	case n == 0:
		return ""
	case n <= 3:
		return strings.Join(nicks, ", ") + " typing..."
	default:
		return fmt.Sprintf("%d typing...", n)
	}
}

// activeChatKey is the chat being viewed, "" if none, reported to the
// daemon so it doesn't notify about it.
func (m Model) activeChatKey() (accountJID, chatAddress string) {
	if m.selectedView != viewChat || m.currentAccount < 0 || m.currentAccount >= len(m.accounts) {
		return "", ""
	}
	chat, ok := m.currentChat()
	if !ok {
		return "", ""
	}
	return m.accounts[m.currentAccount].Name, chat.Address
}

// isChatFocused reports whether the chat is being read, so a message counts
// as read: viewed, with focus, not idle - as the daemon decides whether to
// notify. Not for re-rendering, see isChatOnScreen.
func (m Model) isChatFocused(accountIdx, chatIdx int) bool {
	return m.isChatOnScreen(accountIdx, chatIdx) && m.selectedView == viewChat && m.looking()
}

// isChatOnScreen reports whether the message pane shows the chat, which then
// needs re-rendering on a change, whatever has focus.
func (m Model) isChatOnScreen(accountIdx, chatIdx int) bool {
	return accountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
}

// resetChatUnread clears a chat's unread count, here and in the daemon - even
// when it's 0 here, which says nothing about the stored count.
func (m *Model) resetChatUnread(accountIdx, chatIdx int) Cmd {
	if accountIdx < 0 || accountIdx >= len(m.accounts) {
		return nil
	}
	if chatIdx < 0 || chatIdx >= len(m.accounts[accountIdx].Chats) {
		return nil
	}
	chat := m.accounts[accountIdx].Chats[chatIdx]
	cmd := m.setChatUnread(accountIdx, chatIdx, 0)
	accountJID, address := m.accounts[accountIdx].Name, chat.Address
	tracker := m.daemon
	return Batch(cmd, func() Msg {
		_ = tracker.ResetChatUnread(accountJID, address)
		return nil
	})
}

// setChatDraft updates the chat list's stored draft text for the chat at
// chatIdx and, if that chat's account is currently displayed, refreshes the
// visible list item. A no-op if the draft didn't actually change.
func (m *Model) setChatDraft(accountIdx, chatIdx int, text string) Cmd {
	if accountIdx < 0 || accountIdx >= len(m.accounts) {
		return nil
	}
	chat := m.accounts[accountIdx].Chats[chatIdx]
	if chat.Draft == text {
		return nil
	}
	chat.Draft = text
	m.accounts[accountIdx].Chats[chatIdx] = chat
	if accountIdx == m.currentAccount {
		return m.chats.SetItem(chatIdx, chat)
	}
	return nil
}

// applyChatDraft takes a draft another TUI stored for the chat with address,
// listed or hidden. The compose box follows if it holds that chat's previous
// draft unchanged; text typed here since is kept, to be saved over it.
func (m *Model) applyChatDraft(accountIdx int, address, text string) Cmd {
	chat, ok := m.chatByAddress(accountIdx, address)
	if !ok || chat.Draft == text {
		return nil
	}
	old := chat.Draft
	delete(m.unsavedDrafts, chatKey{accountIdx, chat.Address}) // stored since
	delete(m.draftFailed, chatKey{accountIdx, chat.Address})
	cmd, _ := m.updateChatEverywhere(accountIdx, address, func(chat *Chat) { chat.Draft = text })
	if accountIdx != m.openChatAccountIdx || chat.Address != m.openChatAddress {
		return cmd
	}
	if m.editingMsg.empty() {
		if m.composeValue() == old {
			m.setComposeValue(text)
			m.pushDraftSnapshot(text)
			m.updateSizes()
		}
		return cmd
	}
	// Mid edit/react the draft waits in the stash, nil for "".
	stashed := ""
	if m.stashedDraft != nil {
		stashed = *m.stashedDraft
	}
	if stashed == old {
		m.stashedDraft = nil
		if text != "" {
			m.stashedDraft = &text
		}
	}
	return cmd
}

// saveChatDraft updates chatIdx's draft in memory and persists it so it
// survives a restart. It's in unsavedDrafts until it's stored.
func (m *Model) saveChatDraft(accountIdx, chatIdx int, text string) Cmd {
	if accountIdx < 0 || accountIdx >= len(m.accounts) {
		return nil
	}
	chat := m.accounts[accountIdx].Chats[chatIdx]
	key := chatKey{accountIdx, chat.Address}
	if _, unsaved := m.unsavedDrafts[key]; chat.Draft == text && !unsaved {
		return nil
	}
	cmd := m.setChatDraft(accountIdx, chatIdx, text)
	if chat.Address == "" {
		return cmd
	}
	if m.unsavedDrafts == nil {
		m.unsavedDrafts = map[chatKey]string{}
	}
	m.unsavedDrafts[key] = text
	accountJID, saver := m.accounts[accountIdx].Name, m.daemon
	return Batch(cmd, func() Msg {
		return draftSavedMsg{key: key, text: text, err: saver.SaveDraft(accountJID, key.address, text)}
	})
}

// draftSavedMsg is the daemon's answer to a saveChatDraft.
type draftSavedMsg struct {
	key  chatKey
	text string
	err  error
}

// onDraftSaved says a draft wasn't saved, once until one of that chat's is.
// Answers may come out of order: one about an earlier text says nothing of
// the chat's present draft.
func (m *Model) onDraftSaved(msg draftSavedMsg) Cmd {
	if i := m.chatIndexByAddress(msg.key.accountIdx, msg.key.address); i >= 0 && m.accounts[msg.key.accountIdx].Chats[i].Draft != msg.text {
		return nil
	}
	if msg.err == nil {
		delete(m.unsavedDrafts, msg.key)
		delete(m.draftFailed, msg.key)
		return nil
	}
	if _, ok := m.accountAt(msg.key.accountIdx); !ok {
		return nil
	}
	if m.unsavedDrafts == nil {
		m.unsavedDrafts = map[chatKey]string{}
	}
	m.unsavedDrafts[msg.key] = msg.text
	if m.draftFailed[msg.key] {
		return nil
	}
	if m.draftFailed == nil {
		m.draftFailed = map[chatKey]bool{}
	}
	m.draftFailed[msg.key] = true
	return m.showNotification("draft to " + msg.key.address + " not saved: " + msg.err.Error())
}

// draftText is the open chat's draft as typed so far: the compose box's
// text, or the one put aside while a message is edited there.
func (m Model) draftText() string {
	switch {
	case m.editingMsg.empty():
		return m.composeValue()
	case m.stashedDraft != nil:
		return *m.stashedDraft
	}
	return ""
}

// FlushDraft saves the open chat's draft if changed, and those that couldn't
// be saved before or are being saved still, for after the program stops.
// Locking saved them already.
func (m Model) FlushDraft() error {
	if m.lock != nil {
		return nil
	}
	unsaved := maps.Clone(m.unsavedDrafts)
	if chatIdx := m.chatIndexByAddress(m.openChatAccountIdx, m.openChatAddress); m.openChatAddress != "" && chatIdx >= 0 {
		key := chatKey{m.openChatAccountIdx, m.openChatAddress}
		text := m.draftText()
		if _, failed := unsaved[key]; failed || m.accounts[key.accountIdx].Chats[chatIdx].Draft != text {
			if unsaved == nil {
				unsaved = map[chatKey]string{}
			}
			unsaved[key] = text
		}
	}
	var errs []error
	for key, text := range unsaved {
		if err := m.daemon.SaveDraft(m.accounts[key.accountIdx].Name, key.address, text); err != nil {
			errs = append(errs, fmt.Errorf("draft to %s not saved: %w", key.address, err))
		}
	}
	return errors.Join(errs...)
}

// chatKey names a chat by account and address.
type chatKey struct {
	accountIdx int
	address    string
}

// composedExtras is what's composed in a chat besides text: the reply target
// and the files to attach.
type composedExtras struct {
	replyTo            msgRef
	replyQuote         replyQuote
	attachments        []pendingAttachment
	selectedAttachment int
}

// swapComposeDraft puts what's composed in the open chat aside, for when
// it's opened again, and loads the new chat's; a no-op for the same chat. An
// edit is given up, its text not taken for a draft.
func (m *Model) swapComposeDraft(newAccountIdx, newChatIdx int) Cmd {
	if newAccountIdx < 0 || newAccountIdx >= len(m.accounts) {
		return nil
	}
	newChat := m.accounts[newAccountIdx].Chats[newChatIdx]
	if m.openChatAccountIdx == newAccountIdx && m.openChatAddress == newChat.Address {
		return nil
	}

	var cmd Cmd
	if !m.editingMsg.empty() {
		m.cancelPending()
	}
	newKey := chatKey{newAccountIdx, newChat.Address}
	if m.openChatAddress != "" {
		if m.composed == nil {
			m.composed = map[chatKey]composedExtras{}
		}
		m.composed[chatKey{m.openChatAccountIdx, m.openChatAddress}] = composedExtras{m.replyTo, m.replyQuote, m.pendingAttachments, m.selectedAttachment}
		c, ok := m.composed[newKey]
		if !ok {
			c.selectedAttachment = -1
		}
		m.replyTo, m.replyQuote, m.pendingAttachments, m.selectedAttachment = c.replyTo, c.replyQuote, c.attachments, c.selectedAttachment
		delete(m.composed, newKey)
	}
	if oldIdx := m.chatIndexByAddress(m.openChatAccountIdx, m.openChatAddress); oldIdx >= 0 {
		cmd = m.saveChatDraft(m.openChatAccountIdx, oldIdx, m.composeValue())
	}

	m.setComposeValue(newChat.Draft)
	m.resetDraftHistory(newChat.Draft)
	m.openChatAccountIdx = newAccountIdx
	m.openChatAddress = newChat.Address
	return cmd
}

// msgRef identifies a message by its IDs, not index, for state outliving a
// history load or trim, which move indices.
type msgRef struct {
	id      string // stanza ID; empty until a send actually succeeds
	localID string // client-side correlation key for a locally composed message
	storeID int64  // storage rowid; zero for anything not persisted yet
}

// refMessage builds a msgRef naming msg.
func refMessage(msg Message) msgRef {
	return msgRef{id: msg.ID, localID: msg.LocalID, storeID: msg.StoreID}
}

// empty reports whether r names no message at all - the zero value, used as
// the "not editing anything" state.
func (r msgRef) empty() bool {
	return r.id == "" && r.localID == "" && r.storeID == 0
}

// index locates r within msgs, or -1 if it isn't there any more (trimmed
// off the front, or outside the currently loaded history window).
func (r msgRef) index(msgs []Message) int {
	if i := messageIndexByID(msgs, r.id); i >= 0 {
		return i
	}
	if i := messageIndexByLocalID(msgs, r.localID); i >= 0 {
		return i
	}
	if r.storeID == 0 {
		return -1
	}
	return slices.IndexFunc(msgs, func(msg Message) bool { return msg.StoreID == r.storeID })
}

// messageIndexByID returns the index of the message with the given stanza ID
// within msgs, or -1 if none matches (or id is empty).
func messageIndexByID(msgs []Message, id string) int {
	if id == "" {
		return -1
	}
	// Not IndexFunc, which copies every Message: each reply on screen asks.
	for i := range msgs {
		if msgs[i].ID == id {
			return i
		}
	}
	return -1
}

// messageIndexByLocalID is the index of the message with localID, or -1.
func messageIndexByLocalID(msgs []Message, localID string) int {
	if localID == "" {
		return -1
	}
	return slices.IndexFunc(msgs, func(msg Message) bool { return msg.LocalID == localID })
}

// forgetHistoryLoads drops the in-flight marks, which are only about the
// account on screen (they're keyed by chat position alone, see
// remapChatIndices): kept across a switch, one would sit on another
// account's chat, or be left behind when its answer resolves its chat by
// address, and stop that chat's paging for good. An answer still on its
// way is applied all the same.
func (m *Model) forgetHistoryLoads() {
	m.loadingHistoryWindow = make(map[int]bool)
	m.pendingWindowAnchor = make(map[int]string)
}

// markHistoryWindowLoading marks a history load for chatIdx in flight. Only
// for a load actually started: only its HistoryWindowMsg clears it.
func (m *Model) markHistoryWindowLoading(chatIdx int, anchorID string) {
	if m.loadingHistoryWindow == nil {
		m.loadingHistoryWindow = make(map[int]bool)
	}
	if m.pendingWindowAnchor == nil {
		m.pendingWindowAnchor = make(map[int]string)
	}
	m.loadingHistoryWindow[chatIdx] = true
	m.pendingWindowAnchor[chatIdx] = anchorID
	if m.leftOut == nil {
		m.leftOut = map[chatKey][]Message{}
	}
	m.leftOut[chatKey{m.currentAccount, m.accounts[m.currentAccount].Chats[chatIdx].Address}] = nil
}
