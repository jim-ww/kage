package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/jim-ww/kage/ui/event"

	"github.com/jim-ww/kage/ui/modal"
)

// trimMessagesFront drops the oldest of msgs past limit (<= 0: none),
// returning how many, for indices into them to shift.
func trimMessagesFront(msgs []Message, limit int) ([]Message, int) {
	if limit <= 0 || len(msgs) <= limit {
		return msgs, 0
	}
	drop := len(msgs) - limit
	trimmed := make([]Message, limit)
	copy(trimmed, msgs[drop:])
	return trimmed, drop
}

// appendAndTrim appends newMsgs to a chat's loaded messages and trims them
// to maxMessagesPerChat, setting HistoryMore if any were dropped. The
// selection stays on its message, and the view on what it shows (see
// followTail).
func (m *Model) appendAndTrim(accountIdx, chatIdx int, newMsgs ...Message) {
	m.anchorView(accountIdx, chatIdx)
	m.accounts[accountIdx].Messages[chatIdx] = append(m.accounts[accountIdx].Messages[chatIdx], newMsgs...)
	m.trimChat(accountIdx, chatIdx)
}

// trimChat trims a chat's loaded messages to maxMessagesPerChat, as
// appendAndTrim does.
func (m *Model) trimChat(accountIdx, chatIdx int) {
	msgs := m.accounts[accountIdx].Messages[chatIdx]
	isOpenChat := accountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	trimmed, drop := trimMessagesFront(msgs, m.maxMessagesPerChat)
	if drop > 0 {
		if m.accounts[accountIdx].HistoryMore == nil {
			m.accounts[accountIdx].HistoryMore = make(map[int]bool)
		}
		m.accounts[accountIdx].HistoryMore[chatIdx] = true
		m.countUnloaded(accountIdx, chatIdx, drop, 0)
	}
	m.accounts[accountIdx].Messages[chatIdx] = trimmed
	if isOpenChat {
		m.selectedMsg = max(0, m.selectedMsg-drop)
	}
}

// placeAndTrim puts newMsgs, just stored, into a chat's loaded messages
// where storage orders them - by second, then by row, so after every
// message of their second - then trims as appendAndTrim does. One belonging
// outside the loaded window is left out, to show when that part loads:
// before it with older history unloaded, or at or after its end with newer
// unloaded. newest reports whether the last of newMsgs ended up last.
func (m *Model) placeAndTrim(accountIdx, chatIdx int, newMsgs ...Message) (newest bool) {
	m.anchorView(accountIdx, chatIdx)
	acct := &m.accounts[accountIdx]
	isOpenChat := accountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	msgs := acct.Messages[chatIdx]
	placed := false
	for _, msg := range newMsgs {
		newest = false
		at := msg.SentAt.Unix()
		if len(msgs) > 0 {
			if acct.HistoryMore[chatIdx] && at < msgs[0].SentAt.Unix() {
				m.countUnloaded(accountIdx, chatIdx, 1, 0)
				continue
			}
			if acct.HistoryNewer[chatIdx] && at >= msgs[len(msgs)-1].SentAt.Unix() {
				m.countUnloaded(accountIdx, chatIdx, 0, 1)
				continue
			}
		}
		i := len(msgs)
		for i > 0 && msgs[i-1].SentAt.Unix() > at {
			i--
		}
		selected := m.selectedMsg < len(msgs) // on a message, not past the end
		msgs = slices.Insert(msgs, i, msg)
		placed = true
		newest = i == len(msgs)-1
		if isOpenChat {
			// The selection stays on its message.
			if selected && i <= m.selectedMsg {
				m.selectedMsg++
			}
			if m.flashMsgIdx >= i {
				m.flashMsgIdx++
			}
		}
	}
	if !placed {
		return false
	}
	acct.Messages[chatIdx] = msgs
	m.trimChat(accountIdx, chatIdx)
	return newest
}

// adoptStored gives the shown copy of a message we sent, at i, what the
// daemon stored it as: its row (without which paging can't anchor on it,
// see maybeLoadHistoryWindow) and its time.
func (m *Model) adoptStored(accountIdx, chatIdx, i int, stored Message) {
	if stored.StoreID != 0 {
		m.accounts[accountIdx].Messages[chatIdx][i].StoreID = stored.StoreID
	}
	m.retime(accountIdx, chatIdx, i, stored.SentAt)
}

// retime dates the loaded message at i by sentAt, if known: what the
// daemon stored our own message under, by the server's clock, where it was
// shown by ours when sent. It moves if the new time places it elsewhere.
func (m *Model) retime(accountIdx, chatIdx, i int, sentAt time.Time) {
	if sentAt.IsZero() {
		return
	}
	m.anchorView(accountIdx, chatIdx)
	msgs := m.accounts[accountIdx].Messages[chatIdx]
	msg := msgs[i]
	msg.SentAt = sentAt
	at := sentAt.Unix()
	msgs = slices.Delete(msgs, i, i+1)
	j := len(msgs)
	for j > 0 && msgs[j-1].SentAt.Unix() > at {
		j--
	}
	// Among messages of the same second, it keeps its place.
	for j > i && msgs[j-1].SentAt.Unix() == at {
		j--
	}
	msgs = slices.Insert(msgs, j, msg)
	m.accounts[accountIdx].Messages[chatIdx] = msgs

	if j != i && accountIdx == m.currentAccount && chatIdx == m.currentChatIndex() {
		// The selection and flash stay on their messages.
		moved := func(k int) int {
			switch {
			case k == i:
				return j
			case i < k && k <= j:
				return k - 1
			case j <= k && k < i:
				return k + 1
			}
			return k
		}
		if m.selectedMsg < len(msgs) {
			m.selectedMsg = moved(m.selectedMsg)
		}
		if m.flashMsgIdx >= 0 {
			m.flashMsgIdx = moved(m.flashMsgIdx)
		}
	}
	if m.isChatOnScreen(accountIdx, chatIdx) {
		m.followTail()
	}
}

// noteNewest makes msg, now the newest loaded in a chat, its preview and
// activity: its own time, never moving the activity back.
func (m *Model) noteNewest(accountIdx, chatIdx int, msg Message) Cmd {
	chat := m.accounts[accountIdx].Chats[chatIdx]
	chat.LastMessage = MessagePreviewContent(msg)
	if msg.SentAt.After(chat.LastActivity) {
		chat.LastActivity = msg.SentAt
	}
	m.accounts[accountIdx].Chats[chatIdx] = chat
	return m.sortChatsByActivity(accountIdx)
}

// viewAnchor is where the open chat's view was before its messages changed:
// at the bottom, or on the message at its top, by ID, and how many of that
// message's lines were scrolled past.
type viewAnchor struct {
	atBottom bool
	id       string
	localID  string
	into     int
}

// anchorView notes where the view of a chat is, if it's the open one,
// before its messages change, for followTail to keep it there.
func (m *Model) anchorView(accountIdx, chatIdx int) {
	if !m.isChatOnScreen(accountIdx, chatIdx) {
		return
	}
	a := m.viewPlace()
	m.tailAnchor = &a
}

// viewPlace is where the view of the open chat is now, for restoreView.
func (m *Model) viewPlace() viewAnchor {
	a := viewAnchor{atBottom: m.viewport.AtBottom()}
	msgs := m.currentMessages()
	if a.atBottom || len(m.msgOffsets) == 0 || len(m.msgOffsets) != len(msgs) {
		return a
	}
	top := m.viewport.YOffset()
	i := m.msgIndexAtOffset(top)
	a.id, a.localID, a.into = msgs[i].ID, msgs[i].LocalID, top-m.msgOffsets[i]
	return a
}

// followTail repaints the open chat after appendAndTrim/placeAndTrim: at
// the bottom if it was, else with the same message at the top, so new
// messages never move what's being read; else on the selected message.
func (m *Model) followTail() {
	a := m.tailAnchor
	m.tailAnchor = nil
	if a == nil {
		a = &viewAnchor{atBottom: m.viewport.AtBottom()}
	}
	m.restoreView(*a)
}

// restoreView repaints the open chat with the view back at a: the bottom, or
// the message that was at the top, else the selected one.
func (m *Model) restoreView(a viewAnchor) {
	m.refreshViewport()
	if a.atBottom {
		m.viewport.GotoBottom()
		return
	}
	if a.id != "" || a.localID != "" {
		msgs := m.currentMessages()
		i := -1
		if a.id != "" {
			i = messageIndexByID(msgs, a.id)
		}
		if i < 0 && a.localID != "" {
			i = messageIndexByLocalID(msgs, a.localID)
		}
		if i >= 0 && i < len(m.msgOffsets) {
			top := m.msgOffsets[i] + a.into
			if i+1 < len(m.msgOffsets) {
				// Wrapped wider, the message may have fewer lines now.
				top = min(top, m.msgOffsets[i+1]-1)
			}
			m.viewport.SetYOffset(top)
			return
		}
	}
	m.applyScrollMargin(m.selectedMsg)
}

// mergeLiveTail appends to fresh, a just-loaded tail window, the messages of
// old newer than fresh's last: ones that arrived while it loaded.
func mergeLiveTail(fresh, old []Message) []Message {
	if len(old) == 0 {
		return fresh
	}
	seen := make(map[string]bool, len(fresh))
	for _, m := range fresh {
		if m.ID != "" {
			seen[m.ID] = true
		}
	}
	var cutoff time.Time
	if len(fresh) > 0 {
		cutoff = fresh[len(fresh)-1].SentAt
	}
	for _, m := range old {
		if m.ID != "" && seen[m.ID] {
			continue
		}
		if m.SentAt.After(cutoff) {
			fresh = append(fresh, m)
		}
	}
	return fresh
}

// askAfterTyping is how long the keyboard has to be still before something
// not asked for puts a question up: a letter meant for a message would
// answer it.
const askAfterTyping = 2 * time.Second

// asksUninvited reports whether msg opens a question the user didn't ask
// for.
func asksUninvited(msg Msg) bool {
	switch msg.(type) {
	case RoomInviteMsg, VoiceRequestMsg, GPGLockedMsg:
		return true
	}
	return false
}

// handleEventMsg handles every message but keys; handled is false for
// those.
func (m Model) handleEventMsg(msg Msg) (Model, Cmd, bool) {
	if asksUninvited(msg) {
		if wait := askAfterTyping - time.Since(m.lastKey); wait > 0 {
			return m, Tick(wait, func(time.Time) Msg { return msg }), true
		}
	}
	if m, cmd, handled := m.handleRoomMsg(msg); handled {
		return m, cmd, true
	}
	switch msg := msg.(type) {

	case WindowSizeMsg:
		m.width = msg.Width
		m.termHeight = msg.Height
		m.updateSizes()
		return m, nil, true

	case FocusMsg:
		m.focused = true
		return m, nil, true

	case BlurMsg:
		m.focused = false
		return m, nil, true

	case event.MouseClick:
		if !m.mouseEnabled {
			return m, nil, true
		}
		model, cmd := m.handleMouseClick(msg)
		return model.(Model), cmd, true

	case event.MouseWheel:
		if !m.mouseEnabled {
			return m, nil, true
		}
		model, cmd := m.handleMouseWheel(msg)
		return model.(Model), cmd, true

	case event.MouseMotion:
		if !m.mouseEnabled {
			return m, nil, true
		}
		model, cmd := m.handleMouseMotion(msg)
		return model.(Model), cmd, true

	case event.MouseRelease:
		if !m.mouseEnabled {
			return m, nil, true
		}
		model, cmd := m.handleMouseRelease(msg)
		return model.(Model), cmd, true

	case openPendingChatMsg:
		return m, m.openPendingChat(), true

	case noticeClearMsg:
		if msg.id == m.noticeID {
			m.noticeText = ""
		}
		return m, nil, true

	case transferProgressChanMsg:
		m.setTransferProgress(msg.FileTransferProgressMsg)
		return m, listenForTransferChan(msg.ch), true

	case openResultMsg:
		model, cmd := m.onOpenResult(msg)
		return model, cmd, true

	case yankImageResultMsg:
		if msg.downloaded {
			m.clearTransfer(msg.target)
			delete(m.downloadsInFlight, msg.target)
			retryFailedMediaThumbs()
			m.refreshViewportKeepBottom()
		}
		if msg.err != nil {
			return m, m.showNotification("copy failed: " + msg.err.Error()), true
		}
		return m, m.showNotification("image copied"), true

	case attachmentSizeMsg:
		model, cmd := m.onAttachmentSize(msg)
		return model, cmd, true

	case saveResultMsg:
		m.clearTransfer(msg.target)
		delete(m.downloadsInFlight, msg.target)
		if msg.err != nil {
			return m, m.showNotification("save failed: " + msg.err.Error()), true
		}
		retryFailedMediaThumbs()
		m.refreshViewportKeepBottom()
		return m, m.showNotification("saved " + msg.path), true

	case linkPreviewMsg:
		if applyLinkPreview(msg) {
			m.refreshViewportKeepBottom()
		}
		return m, nil, true

	case AttachmentCachedMsg:
		if msg.AccountIdx == m.currentAccount {
			if chat, ok := m.currentChat(); ok && chat.Address == msg.From {
				m.refreshViewportKeepBottom()
			}
		}
		return m, nil, true

	case mediaPreviewFetchedMsg:
		if msg.err != nil {
			return m, m.showNotification("preview of " + attachmentDisplayName(msg.target) + " failed: " + msg.err.Error()), true
		}
		m.refreshViewportKeepBottom()
		return m, nil, true

	case mediaThumbMsg:
		if applyMediaThumb(msg) {
			m.refreshViewportKeepBottom()
		}
		return m, nil, true

	case FileTransferProgressMsg:
		m.setTransferProgress(msg)
		return m, nil, true

	case FileTransferDoneMsg:
		m.clearTransfer(msg.ID)
		return m, nil, true

	case clipboardPasteResultMsg:
		if msg.err != nil {
			return m, m.showNotification("paste: " + msg.err.Error()), true
		}
		m.stageAttachment(msg.path)
		return m, nil, true

	case ComposedSendResultMsg:
		model, cmd := m.onComposedSendResult(msg)
		return model, cmd, true

	case FileSendResultMsg:
		model, cmd := m.onFileSendResult(msg)
		return model, cmd, true

	case IncomingMessageMsg:
		model, cmd := m.onIncomingMessage(msg)
		return model, cmd, true

	case HistoryWindowMsg:
		model, cmd := m.onHistoryWindow(msg)
		return model, cmd, true

	case HistorySearchResultMsg:
		model, cmd := m.onHistorySearchResult(msg)
		return model, cmd, true

	case ChatFilesMsg:
		return m, m.fillChatFiles(msg), true

	case chatFileSizesMsg:
		return m, m.fetchChatFileSizes(msg), true

	case MessageCorrectedMsg:
		model, cmd := m.onMessageCorrected(msg)
		return model, cmd, true

	case MessageRetractedMsg:
		model, cmd := m.onMessageRetracted(msg)
		return model, cmd, true

	case FileTransferUpdatedMsg:
		return m, m.applyFileTransferUpdate(msg), true

	case directUnencryptedMsg:
		return m, m.askSendUnencrypted(msg), true

	case MessageDeliveredMsg:
		model, cmd := m.onMessageDelivered(msg)
		return model, cmd, true

	case MessageServerAckedMsg:
		model, cmd := m.onMessageServerAcked(msg)
		return model, cmd, true

	case MessageSendFailedMsg:
		model, cmd := m.onMessageSendFailed(msg)
		return model, cmd, true

	case textSentMsg:
		cmd := m.applyTextSent(msg)
		return m, cmd, true

	case changeSentMsg:
		if errors.Is(msg.err, ErrQueued) {
			return m, m.showNotification(msg.what + " queued"), true
		}
		if msg.err != nil {
			return m, m.showNotification(msg.what + " not delivered: " + msg.err.Error()), true
		}
		return m, nil, true

	case MessageSendResolvedMsg:
		model, cmd := m.onMessageSendResolved(msg)
		return model, cmd, true

	case OutboxDeletedMsg:
		model, cmd := m.onOutboxDeleted(msg)
		return model, cmd, true

	case MessagePurgedMsg:
		model, cmd := m.onMessagePurged(msg)
		return model, cmd, true

	case MessageReactionsMsg:
		model, cmd := m.onMessageReactions(msg)
		return model, cmd, true

	case AccountAddedMsg:
		m.modals.Remove(addAccountModalID)
		if m.accountIndexByJID(msg.Account.Name) >= 0 {
			// Its AccountAppearedMsg came first and added it.
			return m, nil, true
		}
		m.accounts = append(m.accounts, msg.Account)
		return m, m.showNotification("account added: " + msg.Account.Name), true

	case AccountAppearedMsg:
		if m.accountIndexByJID(msg.Account.Name) >= 0 {
			return m, nil, true // already known: our own add, or a repeat
		}
		if msg.Index != len(m.accounts) {
			// Our list is out of line with the daemon's, so it can't be
			// placed; the next start resyncs.
			return m, nil, true
		}
		m.accounts = append(m.accounts, msg.Account)
		return m, m.showNotification("account added elsewhere: " + msg.Account.Name), true

	case AccountAddErrorMsg:
		if md := m.modals.Find(addAccountModalID); md != nil {
			body := md.Body.(*addAccountBody)
			body.SetBusy("")
			body.SetError(msg.Err.Error())
		}
		return m, nil, true

	case VCardMsg:
		m.applyVCard(msg)
		m.applyProfileVCard(msg)
		return m, nil, true

	case VCardSavedMsg:
		return m, m.profileSaved(msg), true

	case PeerDevicesMsg, DeviceTrustSetMsg, OmemoSessionResetMsg:
		return m, m.deviceTrustUpdate(msg), true

	case DeviceTrustChangedMsg:
		m.unmarkTrusted(msg.AccountIdx, msg.TrustedKey)
		return m, Batch(m.deviceTrustUpdate(msg), m.openPGPKeysUpdate(msg)), true

	case PeerOpenPGPKeysMsg, OpenPGPKeyTrustSetMsg:
		return m, m.openPGPKeysUpdate(msg), true

	case OmemoDeviceListMsg:
		m.deviceListResult(msg.AccountIdx, msg.Local, msg.Devices, msg.Err)
		return m, nil, true

	case OmemoDevicePurgedMsg:
		if !m.deviceListResult(msg.AccountIdx, msg.Local, msg.Devices, msg.Err) {
			return m, nil, true
		}
		return m, m.showNotification("omemo device list updated"), true

	case ChatAddedMsg:
		model, cmd := m.onChatAdded(msg)
		return model, cmd, true

	case ChatRemovedMsg:
		if msg.AccountIdx < 0 || msg.AccountIdx >= len(m.accounts) {
			return m, nil, true
		}
		selected := m.selectedAddress()
		if !m.removeChatAt(msg.AccountIdx, m.chatIndexByAddress(msg.AccountIdx, msg.Address)) || msg.AccountIdx != m.currentAccount {
			return m, nil, true
		}
		return m, m.relistChats(selected), true

	case ContactAddedMsg:
		model, cmd := m.onContactAdded(msg)
		return model, cmd, true

	case ContactRemovedMsg:
		if !m.contactResult(msg.AccountIdx, msg.Err) {
			return m, nil, true
		}
		var cmd Cmd
		selected := m.selectedAddress()
		if idx := m.chatIndexByAddress(msg.AccountIdx, msg.Address); m.removeChatAt(msg.AccountIdx, idx) && msg.AccountIdx == m.currentAccount {
			cmd = m.relistChats(selected)
		}
		m.refreshContacts()
		return m, Batch(cmd, m.showNotification("contact removed: "+msg.Address)), true

	case ChatResyncedMsg:
		switch {
		case msg.Err != nil:
			return m, m.showNotification("re-sync failed: " + msg.Err.Error()), true
		case msg.Recovered == 0:
			return m, m.showNotification("re-sync: nothing missing"), true
		}
		return m, m.showNotification("re-sync: " + strconv.Itoa(msg.Recovered) + " messages recovered"), true

	case BlockedSetMsg:
		model, cmd := m.onBlockedSet(msg)
		return model, cmd, true

	case SubscriptionAnsweredMsg:
		switch {
		case msg.Err != nil:
			return m, m.showNotification("answering " + msg.Address + ": " + msg.Err.Error()), true
		case msg.Allow:
			return m, m.showNotification(msg.Address + " can see your status"), true
		}
		return m, m.showNotification(msg.Address + " can't see your status"), true

	case chatRenamedMsg:
		if msg.err != nil {
			return m, m.showNotification("rename failed: " + msg.err.Error()), true
		}
		return m, m.applyRename(msg), true

	case ContactResubscribedMsg:
		if !m.contactResult(msg.AccountIdx, msg.Err) {
			return m, nil, true
		}
		return m, m.showNotification("resubscribe sent: " + msg.Address), true

	case AccountConnectedMsg:
		model, cmd := m.onAccountConnected(msg)
		return model, cmd, true

	case NoticeMsg:
		return m, m.showNotification(msg.Text), true

	case UntrustedDevicesMsg:
		if chat, ok := m.currentChat(); !ok || msg.AccountIdx != m.currentAccount || chat.Address != msg.Chat {
			return m, nil, true
		}
		return m, m.showNotification(fmt.Sprintf("%d untrusted device(s) didn't get it: see the chat menu's OMEMO devices", msg.Count)), true

	case GPGLockedMsg:
		return m, m.askGPGUnlock(msg), true

	case gpgUnlockedMsg:
		return m, m.gpgUnlocked(msg), true

	case gpgRetriedMsg:
		if msg.err != nil {
			return m, m.showNotification(msg.err.Error()), true
		}
		return m, nil, true

	case MessageDecryptedMsg:
		return m, m.applyMessageDecrypted(msg), true

	case AccountsSnapshotMsg:
		model, cmd := m.onAccountsSnapshot(msg)
		return model, cmd, true

	case AccountLiveMsg:
		model, cmd := m.onAccountLive(msg)
		return model, cmd, true

	case AccountConnectErrorMsg:
		if msg.Index < 0 || msg.Index >= len(m.accounts) {
			return m, nil, true
		}
		m.accounts[msg.Index].Connecting = false
		m.accounts[msg.Index].ConnectError = msg.Err.Error()
		if msg.Index == m.currentAccount {
			m.refreshViewport()
		}
		return m, m.showNotification("account " + m.accounts[msg.Index].Name + " failed to connect: " + msg.Err.Error()), true

	case AccountStatusSetMsg:
		if msg.Index < 0 || msg.Index >= len(m.accounts) {
			return m, nil, true
		}
		if msg.Err != nil {
			return m, m.showNotification("setting status: " + msg.Err.Error()), true
		}
		return m, m.showNotification("status: " + presenceLabel(msg.Status)), true

	case AccountStatusChangedMsg:
		if msg.Index < 0 || msg.Index >= len(m.accounts) {
			return m, nil, true
		}
		return m, m.applyAccountStatus(msg), true

	case ChatSettingMsg:
		return m, m.applyChatSetting(msg), true

	case AccountRemovedMsg:
		model, cmd := m.onAccountRemoved(msg)
		return model, cmd, true

	case AccountRemoveErrorMsg:
		if msg.Index < 0 || msg.Index >= len(m.accounts) {
			return m, nil, true
		}
		if msg.Deleting {
			return m, m.showNotification("deleting account: " + msg.Err.Error()), true
		}
		return m, m.showNotification("removing account: " + msg.Err.Error()), true

	case HistorySyncStartedMsg:
		if msg.AccountIdx >= 0 && msg.AccountIdx < len(m.accounts) {
			m.accounts[msg.AccountIdx].SyncingHistory = true
		}
		return m, nil, true

	case HistorySyncFinishedMsg:
		if msg.AccountIdx >= 0 && msg.AccountIdx < len(m.accounts) {
			m.accounts[msg.AccountIdx].SyncingHistory = false
		}
		return m, nil, true

	case HistorySyncedMsg:
		model, cmd := m.onHistorySynced(msg)
		return model, cmd, true

	case ChatUnreadMsg:
		model, cmd := m.onChatUnread(msg)
		return model, cmd, true

	case ChatDraftMsg:
		accountIdx := m.accountIndexByJID(msg.AccountJID)
		chatIdx := m.chatIndexByAddress(accountIdx, msg.ChatAddress)
		if chatIdx < 0 {
			return m, nil, true
		}
		return m, m.applyChatDraft(accountIdx, chatIdx, msg.Text), true

	case chatSwitchSettledMsg:
		model, cmd := m.onChatSwitchSettled(msg)
		return model, cmd, true

	case flashClearMsg:
		if msg.gen == m.flashGen {
			m.flashMsgIdx = -1
			m.refreshViewport()
		}
		return m, nil, true

	case typingPauseMsg:
		if m.typingActiveTo == msg.addr && m.typingGen == msg.gen && !m.typingPaused {
			return m, m.setTyping(msg.addr, TypingPaused), true
		}
		return m, nil, true

	case composingFailedMsg:
		m.onComposingFailed(msg)
		return m, nil, true

	case AccountPasswordChangedMsg:
		model, cmd := m.onAccountPasswordChanged(msg)
		return model, cmd, true

	case StoragePasswordChangedMsg:
		model, cmd := m.onStoragePasswordChanged(msg)
		return model, cmd, true

	case StorageKeyRotatedMsg:
		if msg.Err != nil {
			return m, m.showNotification("rotating the storage key: " + msg.Err.Error()), true
		}
		return m, m.showNotification(fmt.Sprintf("new storage key: re-encrypting %d stored items in the background", msg.Total)), true

	case draftSaveMsg:
		if m.draftSaveGen != msg.gen || m.currentAccount != msg.accountIdx {
			return m, nil, true
		}
		if chat, ok := m.currentChat(); ok && chat.Address == msg.addr {
			if chatIdx := m.currentChatIndex(); chatIdx >= 0 {
				return m, m.saveChatDraft(msg.accountIdx, chatIdx, m.composeValue()), true
			}
		}
		return m, nil, true

	case TypingMsg:
		return m, m.setPeerTyping(msg.AccountIdx, msg.From, msg.Nick, msg.Typing), true

	case peerTypingExpiredMsg:
		if m.peerTypingGen[peerTypingKey(msg.accountIdx, msg.from, msg.nick)] != msg.gen {
			// A newer "composing" rearmed the timer, or something already
			// cleared the indicator - this one is stale.
			return m, nil, true
		}
		return m, m.setPeerTyping(msg.accountIdx, msg.from, msg.nick, false), true

	case IncomingCallMsg:
		model, cmd := m.handleIncomingCallMsg(msg)
		return model, cmd, true

	case CallStateMsg:
		model, cmd := m.handleCallStateMsg(msg)
		return model, cmd, true

	case callTickMsg:
		model, cmd := m.handleCallTick(msg)
		return model, cmd, true

	case callClearMsg:
		if m.call != nil && m.call.accountIdx == msg.accountIdx && m.call.gen == msg.gen {
			m.call = nil
			m.updateSizes()
			m.refreshContextMenu()
			m.refreshDesktopVolume()
		}
		return m, nil, true

	case CallActionResultMsg:
		if msg.Err != nil {
			return m, m.showNotification("call " + msg.Action.callAction() + " failed: " + msg.Err.Error()), true
		}
		return m, nil, true

	case AudioDevicesMsg:
		return m, m.handleAudioDevicesMsg(msg), true

	case MissedCallMsg:
		return m, m.showNotification("missed call from " + msg.From + " (busy)"), true

	case hoverDevicesRevealMsg:
		if msg.gen == m.hoverGen && m.hover != nil && m.hover.id == msg.id {
			m.hover.devicesID = msg.id
		}
		return m, nil, true

	case DeviceNameMsg:
		model, cmd := m.onDeviceName(msg)
		return model, cmd, true

	case avatarPreviewLoadedMsg:
		m.applyAvatarPreviewLoaded(msg)
		return m, nil, true
	case AvatarPublishedMsg:
		what := "avatar published"
		if msg.Removed {
			what = "avatar removed"
		}
		if msg.Err != nil {
			return m, m.showNotification(what + ": " + msg.Err.Error()), true
		}
		return m, m.showNotification(what), true
	case OwnAvatarSyncedMsg:
		m.ownAvatarSynced(msg.AccountIdx)
		return m, nil, true
	case AvatarUpdatedMsg:
		// Decoded already; this only redraws.
		return m, nil, true
	case PresenceMsg:
		model, cmd := m.onPresence(msg)
		return model, cmd, true
	}

	return m, nil, false
}

// onOpenResult applies an openResultMsg.
func (m Model) onOpenResult(msg openResultMsg) (Model, Cmd) {
	m.clearTransfer(msg.target)
	delete(m.downloadsInFlight, msg.target)
	label := msg.target
	if msg.isAttachment {
		label = attachmentDisplayName(msg.target)
	}
	if msg.err != nil {
		return m, m.showNotification("failed to open " + label)
	}
	retryFailedMediaThumbs()
	m.refreshViewportKeepBottom()
	return m, m.showNotification("opened " + label)
}

// onAttachmentSize applies an attachmentSizeMsg.
func (m Model) onAttachmentSize(msg attachmentSizeMsg) (Model, Cmd) {
	delete(m.attachmentSizeFetching, msg.target)
	if msg.ok {
		if m.attachmentSizes == nil {
			m.attachmentSizes = make(map[string]int64)
		}
		m.attachmentSizes[msg.target] = msg.size
	} else {
		if m.attachmentSizeFailed == nil {
			m.attachmentSizeFailed = make(map[string]bool)
		}
		m.attachmentSizeFailed[msg.target] = true
	}
	m.relabelChatFiles()
	if info := m.modals.Find(infoModalID); info != nil {
		info.Body.(*modal.Text).SetLines(m.infoLines()...)
	}
	return m, nil
}

// onComposedSendResult applies a ComposedSendResultMsg.
func (m Model) onComposedSendResult(msg ComposedSendResultMsg) (Model, Cmd) {
	for _, path := range msg.Paths {
		m.clearTransfer(path)
	}
	if len(msg.Messages) == 0 {
		if msg.Err != nil {
			notification := "send failed: " + msg.Err.Error()
			if msg.Err.Error() == uploadCanceledMsg {
				notification = uploadCanceledMsg
			}
			cmd, ok := m.showFailedAttachmentPlaceholder(msg)
			if !ok {
				return m, Batch(m.showNotification(notification), m.offerDirectSend(msg))
			}
			return m, Batch(m.showNotification(notification), cmd, m.offerDirectSend(msg))
		}
		if msg.Queued {
			cmd := m.attachmentQueued(msg)
			return m, cmd
		}
		return m, nil
	}
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.To)
	if chatIdx < 0 {
		return m, m.showNotification("message sent")
	}
	if m.accounts[msg.AccountIdx].Messages == nil {
		m.accounts[msg.AccountIdx].Messages = make(map[int][]Message)
	}
	existing := m.accounts[msg.AccountIdx].Messages[chatIdx]
	var lastContent string
	newMsgs := make([]Message, 0, len(msg.Messages))
	for _, sent := range msg.Messages {
		newMsg := Message{
			ID:          sent.ID,
			LocalID:     sent.LocalID,
			Author:      "me",
			Content:     sent.Content,
			SentAt:      now(),
			IsMe:        true,
			Attachments: sent.Attachments,

			QuotedAuthor:  msg.QuotedAuthor,
			QuotedPreview: msg.QuotedPreview,
		}
		newMsg.ReplyToID = msg.ReplyToID
		lastContent = MessagePreviewContent(newMsg)
		// Each message's broadcast usually arrived before this batch
		// result, so is shown already. Not a retry's placeholder, which
		// is patched in place below.
		isRetriedPlaceholder := msg.RetryOfLocalID != "" && newMsg.LocalID == msg.RetryOfLocalID
		if !isRetriedPlaceholder &&
			(messageIndexByID(existing, newMsg.ID) >= 0 || messageIndexByLocalID(existing, newMsg.LocalID) >= 0) {
			continue
		}
		newMsgs = append(newMsgs, newMsg)
	}
	// A retry's first outcome patches the existing Failed placeholder
	// (by LocalID) in place instead of appending a duplicate row — any
	// further files in the batch still append as usual.
	if msg.RetryOfLocalID != "" && len(newMsgs) > 0 {
		if idx := messageIndexByLocalID(existing, msg.RetryOfLocalID); idx >= 0 {
			newMsgs[0].LocalID = msg.RetryOfLocalID
			existing[idx] = newMsgs[0]
			m.accounts[msg.AccountIdx].Messages[chatIdx] = existing
			newMsgs = newMsgs[1:]
		}
	}
	m.appendAndTrim(msg.AccountIdx, chatIdx, newMsgs...)
	var cmds []Cmd
	cmds = append(cmds, m.setChatLastMessage(msg.AccountIdx, chatIdx, lastContent))
	// Re-resolved after the sort setChatLastMessage just applied - see
	// IncomingMessageMsg. Guarded rather than returned on, so a send
	// failure is still reported even if the chat went away meanwhile.
	chatIdx = m.chatIndexByAddress(msg.AccountIdx, msg.To)
	if msg.Err != nil {
		notification := "send failed: " + msg.Err.Error()
		if msg.Err.Error() == uploadCanceledMsg {
			notification = uploadCanceledMsg
		}
		cmds = append(cmds, m.showNotification(notification), m.offerDirectSend(msg))
		if placeholder, ok := failedAttachmentPlaceholder(msg); ok && chatIdx >= 0 {
			m.appendAndTrim(msg.AccountIdx, chatIdx, placeholder)
		}
	}
	if chatIdx >= 0 && msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex() {
		m.followNew(true)
	}
	if msg.Queued {
		cmds = append(cmds, m.attachmentQueued(msg))
	}
	return m, Batch(cmds...)
}

// onFileSendResult applies a FileSendResultMsg.
func (m Model) onFileSendResult(msg FileSendResultMsg) (Model, Cmd) {
	m.clearTransfer(msg.Path)
	if msg.Err != nil {
		if msg.Err.Error() == uploadCanceledMsg {
			return m, m.showNotification(uploadCanceledMsg)
		}
		return m, m.showNotification("file send failed: " + msg.Err.Error())
	}
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.To)
	if chatIdx < 0 {
		return m, m.showNotification("file sent: " + filepath.Base(msg.Path))
	}
	if m.accounts[msg.AccountIdx].Messages == nil {
		m.accounts[msg.AccountIdx].Messages = make(map[int][]Message)
	}
	newMsg := Message{
		ID:          msg.ID,
		Author:      "me",
		Content:     msg.URL,
		SentAt:      now(),
		IsMe:        true,
		Attachments: []string{msg.URL},

		QuotedAuthor:  msg.QuotedAuthor,
		QuotedPreview: msg.QuotedPreview,
	}
	newMsg.ReplyToID = msg.ReplyToID
	lastMsgCmd := m.setChatLastMessage(msg.AccountIdx, chatIdx, MessagePreviewContent(newMsg))
	notice := m.showNotification("file sent: " + filepath.Base(msg.Path))
	// Re-resolved after the sort setChatLastMessage just applied - see
	// IncomingMessageMsg.
	if chatIdx = m.chatIndexByAddress(msg.AccountIdx, msg.To); chatIdx < 0 {
		return m, Batch(lastMsgCmd, notice)
	}
	// Same race as ComposedSendResultMsg's batch: the upload runs async,
	// so the daemon's broadcast of this very message can land before the
	// result does and already be in the chat.
	if messageIndexByID(m.accounts[msg.AccountIdx].Messages[chatIdx], newMsg.ID) >= 0 {
		return m, Batch(lastMsgCmd, notice)
	}
	m.appendAndTrim(msg.AccountIdx, chatIdx, newMsg)
	if msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex() {
		m.followNew(true)
	}
	return m, Batch(lastMsgCmd, notice)
}

// onIncomingMessage applies an IncomingMessageMsg.
func (m Model) onIncomingMessage(msg IncomingMessageMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.From)
	if chatIdx < 0 {
		// A hidden chat comes back when they write, unless
		// auto_unhide_disabled.
		if m.autoUnhideDisabled || !m.isChatHidden(msg.AccountIdx, msg.From) {
			return m, nil
		}
		unhideCmd := m.unhideChat(msg.AccountIdx, msg.From)
		if chatIdx = m.chatIndexByAddress(msg.AccountIdx, msg.From); chatIdx < 0 {
			return m, unhideCmd
		}
		next, cmd := m.onIncomingMessage(msg)
		return next, Batch(unhideCmd, cmd)
	}
	if i := messageIndexByID(m.accounts[msg.AccountIdx].Messages[chatIdx], msg.Message.ID); i >= 0 {
		// Our own message, shown already when we sent it.
		m.adoptStored(msg.AccountIdx, chatIdx, i, msg.Message)
		return m, nil
	}
	if i := messageIndexByLocalID(m.accounts[msg.AccountIdx].Messages[chatIdx], msg.Message.LocalID); i >= 0 {
		// A replayed queued send, whose placeholder has no ID yet.
		m.adoptStored(msg.AccountIdx, chatIdx, i, msg.Message)
		return m, nil
	}
	if m.accounts[msg.AccountIdx].Messages == nil {
		m.accounts[msg.AccountIdx].Messages = make(map[int][]Message)
	}
	// Their message ends their typing; not every client says "active".
	var typingCmd Cmd
	if !msg.Message.IsMe {
		typingCmd = Batch(m.setPeerTyping(msg.AccountIdx, msg.From, "", false), m.setPeerTyping(msg.AccountIdx, msg.From, msg.Message.Author, false))
	}
	newMsg := msg.Message
	newMsg.ReplyToID = msg.ReplyToID
	if newMsg.SentAt.IsZero() {
		newMsg.SentAt = now()
	}
	// Placed by when it was sent: one delayed on its way (offline
	// storage, a re-sent stanza) can be older than what's shown.
	if !m.placeAndTrim(msg.AccountIdx, chatIdx, newMsg) {
		if m.isChatOnScreen(msg.AccountIdx, chatIdx) {
			m.followTail()
		}
		return m, typingCmd
	}
	cmd := m.noteNewest(msg.AccountIdx, chatIdx, newMsg)
	// Looked up again: the new activity re-sorted the chats.
	if chatIdx = m.chatIndexByAddress(msg.AccountIdx, msg.From); chatIdx < 0 {
		return m, Batch(typingCmd, cmd)
	}
	if m.isChatOnScreen(msg.AccountIdx, chatIdx) {
		m.followNew(newMsg.IsMe)
	}
	return m, Batch(typingCmd, cmd)
}

// onHistoryWindow applies a HistoryWindowMsg.
func (m Model) onHistoryWindow(msg HistoryWindowMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.From)
	if chatIdx < 0 {
		return m, nil
	}
	// The marks are the account on screen's (see forgetHistoryLoads).
	var anchorID string
	if msg.AccountIdx == m.currentAccount {
		delete(m.loadingHistoryWindow, chatIdx)
		anchorID = m.pendingWindowAnchor[chatIdx]
		delete(m.pendingWindowAnchor, chatIdx)
	}
	if msg.Err != nil {
		// Only the in-flight mark is cleared, so paging can retry.
		return m, m.showNotification("loading history: " + msg.Err.Error())
	}
	if m.accounts[msg.AccountIdx].HistoryMore == nil {
		m.accounts[msg.AccountIdx].HistoryMore = make(map[int]bool)
	}
	if m.accounts[msg.AccountIdx].HistoryNewer == nil {
		m.accounts[msg.AccountIdx].HistoryNewer = make(map[int]bool)
	}
	m.accounts[msg.AccountIdx].HistoryMore[chatIdx] = msg.HasOlder
	m.accounts[msg.AccountIdx].HistoryNewer[chatIdx] = msg.HasNewer
	if m.accounts[msg.AccountIdx].Messages == nil {
		m.accounts[msg.AccountIdx].Messages = make(map[int][]Message)
	}
	// The window replaces what was loaded; a tail window keeps messages
	// that arrived while it loaded (see mergeLiveTail).
	newMessages := msg.Messages
	if !msg.HasNewer {
		newMessages = mergeLiveTail(newMessages, m.accounts[msg.AccountIdx].Messages[chatIdx])
	}
	m.accounts[msg.AccountIdx].Messages[chatIdx] = newMessages
	chat := &m.accounts[msg.AccountIdx].Chats[chatIdx]
	chat.HistoryBefore, chat.HistoryAfter = msg.Older, 0
	if msg.HasNewer {
		chat.HistoryAfter = max(0, msg.Total-msg.Older-len(msg.Messages))
	}
	if msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex() {
		// The selection stays on its message, by ID; else the last one.
		if idx := messageIndexByID(newMessages, anchorID); idx >= 0 {
			m.selectedMsg = idx
		} else {
			m.selectedMsg = len(newMessages) - 1
		}
		if j := m.pendingScrollJump; j != nil && j.accountIdx == msg.AccountIdx && j.chatAddress == msg.From {
			m.pendingScrollJump = nil
			m.landScrollJump(newMessages, msg.AnchorStoreID)
			return m, nil
		}
		if j := m.pendingDateJump; j != nil && j.accountIdx == msg.AccountIdx && j.chatAddress == msg.From {
			m.pendingDateJump = nil
			m.landOnDate(newMessages, j.day)
			return m, nil
		}
		if anchorID != "" && anchorID == m.pendingReplyJump {
			m.pendingReplyJump = ""
			if idx := messageIndexByID(newMessages, anchorID); idx >= 0 {
				m.flashMsgIdx = idx
				m.flashGen++
				m.refreshViewportFullScrollToCentered(idx)
				return m, flashTimer(m.flashGen)
			}
		}
		if anchorID == "" && !msg.HasNewer {
			// The latest window, as jump-to-latest asks for: its end.
			m.refreshViewport()
			m.viewport.GotoBottom()
			return m, nil
		}
		m.refreshViewportFullScrollToCentered(m.selectedMsg)
	}
	return m, nil
}

// onHistorySearchResult applies a HistorySearchResultMsg.
func (m Model) onHistorySearchResult(msg HistorySearchResultMsg) (Model, Cmd) {
	md := m.modals.Find(searchResultsModalID)
	if md == nil {
		return m, nil
	}
	body := md.Body.(*searchResultsBody)
	if body.accountIdx != msg.AccountIdx || body.chatAddress != msg.From || body.query != msg.Query {
		// A later search (or the results being closed) superseded this
		// result — discard it rather than overwrite unrelated state.
		return m, nil
	}
	body.status = ""
	if msg.Err != nil {
		body.err = msg.Err.Error()
		return m, nil
	}
	body.messages, body.matches = msg.Messages, make([]int, len(msg.Messages))
	for i := range body.matches {
		body.matches[i] = i
	}
	body.relist()
	return m, nil
}

// unmarkTrusted has the account's loaded messages from key, trusted now,
// shown like any other.
func (m *Model) unmarkTrusted(accountIdx int, key string) {
	if key == "" || accountIdx < 0 || accountIdx >= len(m.accounts) {
		return
	}
	for _, msgs := range m.accounts[accountIdx].Messages {
		for i := range msgs {
			if msgs[i].UntrustedKey == key {
				msgs[i].UntrustedKey = ""
			}
		}
	}
	m.refreshViewport()
}

// onMessageCorrected applies a MessageCorrectedMsg.
func (m Model) onMessageCorrected(msg MessageCorrectedMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.From)
	if chatIdx < 0 {
		return m, nil
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	idx := messageIndexByID(msgs, msg.ReplaceID)
	if idx < 0 {
		return m, nil
	}
	msgs[idx].Content = msg.NewContent
	msgs[idx].Unstyled = msg.Unstyled
	msgs[idx].Encrypted = msg.Encrypted
	msgs[idx].EncMethod = msg.EncMethod
	msgs[idx].UntrustedKey = msg.UntrustedKey
	msgs[idx].Edited = true
	// Asked before setChatLastMessage: the activity bump it applies
	// re-sorts the list, after which chatIdx names a different chat (see
	// IncomingMessageMsg).
	isOpenChat := msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	var cmd Cmd
	if idx == len(msgs)-1 {
		cmd = m.setChatLastMessage(msg.AccountIdx, chatIdx, MessagePreviewContent(msgs[idx]))
	}
	if isOpenChat {
		m.refreshViewport()
	}
	return m, cmd
}

// onMessageRetracted applies a MessageRetractedMsg.
func (m Model) onMessageRetracted(msg MessageRetractedMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.From)
	if chatIdx < 0 {
		return m, nil
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	idx := messageIndexByID(msgs, msg.RetractID)
	if idx < 0 {
		return m, nil
	}
	msgs[idx].Retracted = true
	// Asked before setChatLastMessage: the activity bump it applies
	// re-sorts the list, after which chatIdx names a different chat (see
	// IncomingMessageMsg).
	isOpenChat := msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	var cmd Cmd
	if idx == len(msgs)-1 {
		cmd = m.setChatLastMessage(msg.AccountIdx, chatIdx, retractedPreview)
	}
	if isOpenChat {
		m.refreshViewport()
	}
	return m, cmd
}

// onMessageDelivered applies a MessageDeliveredMsg.
func (m Model) onMessageDelivered(msg MessageDeliveredMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.From)
	if chatIdx < 0 {
		return m, nil
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	idx := messageIndexByID(msgs, msg.MessageID)
	if idx < 0 {
		return m, nil
	}
	msgs[idx].Delivered = true
	if msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex() {
		m.refreshViewport()
	}
	return m, nil
}

// onMessageServerAcked applies a MessageServerAckedMsg.
func (m Model) onMessageServerAcked(msg MessageServerAckedMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.To)
	if chatIdx < 0 {
		return m, nil
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	idx := messageIndexByID(msgs, msg.MessageID)
	if idx < 0 {
		return m, nil
	}
	// Failed before, then resent.
	msgs[idx].ServerAcked, msgs[idx].Failed = true, false
	if msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex() {
		m.refreshViewport()
	}
	return m, nil
}

// onMessageSendFailed applies a MessageSendFailedMsg.
func (m Model) onMessageSendFailed(msg MessageSendFailedMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.To)
	if chatIdx < 0 {
		return m, nil
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	idx := messageIndexByID(msgs, msg.MessageID)
	if idx < 0 {
		return m, nil
	}
	if msg.Reason != "" {
		// Bounced by the recipient's side: not delivered, whatever our
		// own server's ack said - and worth saying even with the chat
		// open, since a ✗ alone doesn't say why.
		msgs[idx].Failed, msgs[idx].ServerAcked = true, false
		if msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex() {
			m.refreshViewport()
		}
		return m, m.showNotification("not delivered to " + msg.To + ": " + msg.Reason)
	}
	if msgs[idx].ServerAcked {
		// Lost the race against a real ack that arrived just before the
		// connection was declared dead - trust the ack, not the timeout.
		return m, nil
	}
	msgs[idx].Failed = true
	var cmd Cmd
	if msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex() {
		m.refreshViewport()
	} else {
		cmd = m.showNotification("send failed: connection dropped")
	}
	return m, cmd
}

// onMessageSendResolved applies a MessageSendResolvedMsg.
func (m Model) onMessageSendResolved(msg MessageSendResolvedMsg) (Model, Cmd) {
	if msg.LocalID == "" && msg.Err != "" {
		return m, m.showNotification("a queued change not delivered: " + msg.Err)
	}
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.To)
	if chatIdx < 0 {
		return m, nil
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	idx := messageIndexByLocalID(msgs, msg.LocalID)
	if idx < 0 {
		return m, nil
	}
	msgs[idx].Pending = false
	var cmd Cmd
	if msg.Err != "" {
		msgs[idx].Failed = true
		if paths := msgs[idx].PendingAttachmentPaths; len(paths) > 0 {
			msgs[idx].Content = FailedFileContent(paths)
		}
		cmd = m.showNotification("send failed: " + msg.Err)
	} else {
		msgs[idx].ID = msg.ID
		msgs[idx].Encrypted = msg.Encrypted
		msgs[idx].EncMethod = msg.EncMethod
		if msg.Attachments != nil {
			msgs[idx].Content = msg.Content
			msgs[idx].Attachments = msg.Attachments
			msgs[idx].PendingAttachmentPaths = nil
		}
	}
	isOpenChat := msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	lastMsgCmd := m.setChatLastMessage(msg.AccountIdx, chatIdx, MessagePreviewContent(msgs[idx]))
	if isOpenChat {
		m.refreshViewport()
	}
	return m, Batch(cmd, lastMsgCmd)
}

// onOutboxDeleted applies an OutboxDeletedMsg.
func (m Model) onOutboxDeleted(msg OutboxDeletedMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.To)
	if chatIdx < 0 {
		return m, nil
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	idx := messageIndexByLocalID(msgs, msg.LocalID)
	if idx < 0 {
		return m, nil
	}
	selectedMsg := m.selectedMsg
	if msg.AccountIdx != m.currentAccount || chatIdx != m.currentChatIndex() {
		selectedMsg = idx // not the open chat - removeMessageAt's adjustment is meaningless, just needs to not go negative below
	}
	msgs, selectedMsg = removeMessageAt(msgs, idx, selectedMsg)
	m.accounts[msg.AccountIdx].Messages[chatIdx] = msgs
	if msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex() {
		m.selectedMsg = selectedMsg
		m.refreshViewport()
	}
	return m, nil
}

// onMessagePurged applies a MessagePurgedMsg.
func (m Model) onMessagePurged(msg MessagePurgedMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.Peer)
	if chatIdx < 0 {
		return m, nil
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	idx := messageIndexByID(msgs, msg.MessageID)
	if idx < 0 {
		return m, nil
	}
	isOpenChat := msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	selectedMsg := m.selectedMsg
	if !isOpenChat {
		selectedMsg = idx // same as OutboxDeletedMsg: no live selection to adjust, just keep it in range
	}
	wasLast := idx == len(msgs)-1
	msgs, selectedMsg = removeMessageAt(msgs, idx, selectedMsg)
	m.accounts[msg.AccountIdx].Messages[chatIdx] = msgs
	var cmd Cmd
	if wasLast {
		preview := ""
		if len(msgs) > 0 {
			preview = MessagePreviewContent(msgs[len(msgs)-1])
		}
		cmd = m.setChatLastMessage(msg.AccountIdx, chatIdx, preview)
	}
	if isOpenChat {
		m.selectedMsg = selectedMsg
		m.refreshViewport()
	}
	return m, cmd
}

// onMessageReactions applies a MessageReactionsMsg.
func (m Model) onMessageReactions(msg MessageReactionsMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.From)
	if chatIdx < 0 {
		return m, nil
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	idx := messageIndexByID(msgs, msg.MessageID)
	if idx < 0 {
		return m, nil
	}
	msgs[idx].Reactions = msg.Reactions
	// Asked before setChatLastMessage: the activity bump it applies
	// re-sorts the list, after which chatIdx names a different chat (see
	// IncomingMessageMsg).
	isOpenChat := msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	var cmd Cmd
	if idx == len(msgs)-1 {
		preview := MessagePreviewContent(msgs[idx])
		if len(msg.Reactions) > 0 {
			preview = "reacted " + renderReactions(msg.Reactions)
		}
		cmd = m.setChatLastMessage(msg.AccountIdx, chatIdx, preview)
	}
	if isOpenChat {
		m.refreshViewport()
	}
	return m, cmd
}

// onHistorySynced applies a HistorySyncedMsg.
func (m Model) onHistorySynced(msg HistorySyncedMsg) (Model, Cmd) {
	if len(msg.Messages) == 0 {
		return m, nil
	}
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.From)
	if chatIdx < 0 {
		return m, nil
	}
	if m.accounts[msg.AccountIdx].Messages == nil {
		m.accounts[msg.AccountIdx].Messages = make(map[int][]Message)
	}
	var lastMsgCmd Cmd
	if m.placeAndTrim(msg.AccountIdx, chatIdx, msg.Messages...) {
		lastMsgCmd = m.noteNewest(msg.AccountIdx, chatIdx, msg.Messages[len(msg.Messages)-1])
	}
	// Re-resolved after the sort, same as IncomingMessageMsg above.
	if chatIdx = m.chatIndexByAddress(msg.AccountIdx, msg.From); chatIdx < 0 {
		return m, lastMsgCmd
	}
	// Same repaint as IncomingMessageMsg above.
	if m.isChatOnScreen(msg.AccountIdx, chatIdx) {
		m.followTail()
	}
	return m, lastMsgCmd
}

// onChatUnread applies a ChatUnreadMsg.
func (m Model) onChatUnread(msg ChatUnreadMsg) (Model, Cmd) {
	accountIdx := m.accountIndexByJID(msg.AccountJID)
	chatIdx := m.chatIndexByAddress(accountIdx, msg.ChatAddress)
	if chatIdx < 0 {
		return m, nil
	}
	if msg.Count > 0 && m.isChatFocused(accountIdx, chatIdx) {
		// Counted before the daemon heard this client had the chat open
		// (focus is reported asynchronously); it's being read.
		return m, m.resetChatUnread(accountIdx, chatIdx)
	}
	return m, m.setChatUnread(accountIdx, chatIdx, msg.Count)
}

// onChatSwitchSettled applies a chatSwitchSettledMsg.
func (m Model) onChatSwitchSettled(msg chatSwitchSettledMsg) (Model, Cmd) {
	if msg.gen != m.chatSwitchGen {
		return m, nil
	}
	trimPreviews()
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 {
		m.selectedMsg = 0
		m.refreshViewport()
		return m, nil
	}
	if msgs := m.currentMessages(); len(msgs) > 0 {
		m.selectedMsg = len(msgs) - 1
	} else {
		m.selectedMsg = 0
	}
	m.refreshViewport()
	m.viewport.GotoBottom()
	return m, nil
}

// onDeviceName applies a DeviceNameMsg.
func (m Model) onDeviceName(msg DeviceNameMsg) (Model, Cmd) {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.From)
	if chatIdx < 0 {
		return m, nil
	}
	chat := m.accounts[msg.AccountIdx].Chats[chatIdx]
	chat = chat.withResourceName(msg.Resource, msg.Name)
	m.accounts[msg.AccountIdx].Chats[chatIdx] = chat
	if msg.AccountIdx == m.currentAccount {
		cmd := m.chats.SetItem(chatIdx, chat)
		return m, cmd
	}
	return m, nil
}
