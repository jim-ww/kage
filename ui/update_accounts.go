package ui

import (
	"maps"

	"github.com/jim-ww/kage/ui/modal"
)

// What handleEventMsg hands on about accounts, chats and contacts.

// onChatAdded applies a ChatAddedMsg.
func (m Model) onChatAdded(msg ChatAddedMsg) (Model, Cmd) {
	if msg.AccountIdx < 0 || msg.AccountIdx >= len(m.accounts) {
		return m, nil
	}
	// An upsert, so a push that merely renames a contact (another of our
	// clients editing the roster) updates the row in place instead of
	// appending a second one for the same address.
	if idx := m.chatIndexByAddress(msg.AccountIdx, msg.Chat.Address); idx >= 0 {
		if !m.accounts[msg.AccountIdx].Chats[idx].bringUpToDate(msg.Chat) || msg.AccountIdx != m.currentAccount {
			return m, nil
		}
		return m, m.relistChats(m.selectedAddress())
	}
	// A chat the user hid stays hidden, until unhidden or, by a message,
	// auto-unhidden.
	if m.isChatHidden(msg.AccountIdx, msg.Chat.Address) {
		m.updateChatEverywhere(msg.AccountIdx, msg.Chat.Address, func(chat *Chat) { chat.bringUpToDate(msg.Chat) })
		return m, nil
	}
	chat := msg.Chat
	chat.Hidden = false
	if len(msg.Messages) > 0 {
		last := msg.Messages[len(msg.Messages)-1]
		chat.LastMessage = NewestPreview(last)
		chat.LastActivity = last.SentAt
	}
	chatIdx := len(m.accounts[msg.AccountIdx].Chats)
	m.accounts[msg.AccountIdx].Chats = append(m.accounts[msg.AccountIdx].Chats, chat)
	if len(msg.Messages) > 0 {
		if m.accounts[msg.AccountIdx].Messages == nil {
			m.accounts[msg.AccountIdx].Messages = make(map[int][]Message)
		}
		m.accounts[msg.AccountIdx].Messages[chatIdx] = msg.Messages
	}
	if msg.HistoryMore {
		if m.accounts[msg.AccountIdx].HistoryMore == nil {
			m.accounts[msg.AccountIdx].HistoryMore = make(map[int]bool)
		}
		m.accounts[msg.AccountIdx].HistoryMore[chatIdx] = true
	}
	var cmd Cmd
	if msg.AccountIdx == m.currentAccount {
		cmd = m.chats.SetItems(chatItems(m.accounts[msg.AccountIdx].Chats))
	}
	return m, cmd
}

// bringUpToDate gives the row the name, the subscription and the kind of
// chat pushed has, reporting whether any differed.
func (chat *Chat) bringUpToDate(pushed Chat) bool {
	renamed := pushed.Name != "" && chat.Name != pushed.Name
	resubscribed := chat.Subscription != pushed.Subscription || chat.SubscriptionPending != pushed.SubscriptionPending ||
		chat.SubscriptionRequest != pushed.SubscriptionRequest
	// A row made ahead of the daemon's (see openChatByAddress) learns what
	// kind of chat it is.
	retyped := chat.Room != pushed.Room || chat.PrivateRoom != pushed.PrivateRoom
	if retyped {
		chat.Room, chat.PrivateRoom, chat.EncryptionMode = pushed.Room, pushed.PrivateRoom, pushed.EncryptionMode
		chat.Nick, chat.Subject, chat.Joined, chat.JoinError, chat.Occupants = pushed.Nick, pushed.Subject, pushed.Joined, pushed.JoinError, pushed.Occupants
		chat.Presence = pushed.Presence
	}
	if renamed {
		chat.Name = pushed.Name
	}
	chat.Subscription, chat.SubscriptionPending, chat.SubscriptionRequest = pushed.Subscription, pushed.SubscriptionPending, pushed.SubscriptionRequest
	return renamed || resubscribed || retyped
}

// onContactAdded applies a ContactAddedMsg.
func (m Model) onContactAdded(msg ContactAddedMsg) (Model, Cmd) {
	body := m.contactsOpen()
	md := m.modals.Find(addContactModalID)
	if body == nil || md == nil || body.accountIdx != msg.AccountIdx {
		return m, nil
	}
	form := md.Body.(*modal.Form)
	form.SetBusy("")
	if msg.Err != nil {
		form.SetError(msg.Err.Error())
		return m, nil
	}
	keys := parseAddress(form.Values()[0]).keys
	m.modals.Remove(addContactModalID)
	cmd := m.unhideChat(msg.AccountIdx, msg.Address) // asked for by adding it
	if m.chatIndexByAddress(msg.AccountIdx, msg.Address) < 0 {
		chat := Chat{Name: msg.Address, Address: msg.Address}
		m.accounts[msg.AccountIdx].Chats = append(m.accounts[msg.AccountIdx].Chats, chat)
		if msg.AccountIdx == m.currentAccount {
			cmd = m.chats.SetItems(chatItems(m.accounts[msg.AccountIdx].Chats))
		}
	}
	m.refreshContacts()
	return m, Batch(cmd, m.showNotification("contact added: "+msg.Address), m.confirmLinkedKeys(msg.AccountIdx, msg.Address, keys))
}

// onBlockedSet applies a BlockedSetMsg.
func (m Model) onBlockedSet(msg BlockedSetMsg) (Model, Cmd) {
	done, doing := "blocked ", "blocking "
	if !msg.Blocked {
		done, doing = "unblocked ", "unblocking "
	}
	if msg.Err != nil {
		return m, m.showNotification(doing + msg.Address + ": " + msg.Err.Error())
	}
	if msg.Locally && msg.Blocked {
		return m, m.showNotification(done + msg.Address + " in kage only: the server can't block, so other clients still get their messages")
	}
	return m, m.showNotification(done + msg.Address)
}

// onAccountConnected applies an AccountConnectedMsg.
func (m Model) onAccountConnected(msg AccountConnectedMsg) (Model, Cmd) {
	if msg.Index < 0 || msg.Index >= len(m.accounts) {
		return m, nil
	}
	m.accounts[msg.Index] = msg.Account
	m.forgetAside(msg.Index)
	m.stripHiddenChats(msg.Index)
	cmd := m.sortChatsByActivity(msg.Index)
	if msg.Index == m.currentAccount {
		m.refreshViewport()
		cmd = Batch(cmd, m.openPendingChat(), m.landedInChat())
	}
	return m, cmd
}

// onAccountsSnapshot applies an AccountsSnapshotMsg.
func (m Model) onAccountsSnapshot(msg AccountsSnapshotMsg) (Model, Cmd) {
	m.accountsPending = false
	if msg.Err != "" {
		m.refreshViewport()
		return m, m.showNotification("loading accounts: " + msg.Err)
	}
	cmd := m.installAccounts(msg.Accounts, msg.StartAccount)
	m.defaultAccount = msg.DefaultAccount
	var callCmd Cmd
	if msg.CallState != nil {
		m, callCmd = m.handleCallStateMsg(*msg.CallState)
	}
	m.refreshViewport()
	// Re-armed: an AccountConnectedMsg may have landed on the chats this
	// replaced.
	m.landedOnce = false
	return m, Batch(cmd, callCmd, m.openPendingChat(), m.landedInChat())
}

// addLoadedChats adds the chats coming online loaded, with their messages and
// whether there are older ones by index in chats. One listed already is
// brought up to date, and one hidden already stays as it is.
func (m *Model) addLoadedChats(accountIdx int, chats []Chat, messages map[int][]Message, historyMore map[int]bool) Cmd {
	if len(chats) == 0 {
		return nil
	}
	acct := &m.accounts[accountIdx]
	if acct.Messages == nil {
		acct.Messages = make(map[int][]Message)
	}
	if acct.HistoryMore == nil {
		acct.HistoryMore = make(map[int]bool)
	}
	var cmds []Cmd
	for i, chat := range chats {
		if m.isChatHidden(accountIdx, chat.Address) {
			m.updateChatEverywhere(accountIdx, chat.Address, func(hidden *Chat) { hidden.bringUpToDate(chat) })
			continue
		}
		idx := m.chatIndexByAddress(accountIdx, chat.Address)
		if idx < 0 {
			idx = len(acct.Chats)
			acct.Chats = append(acct.Chats, chat)
		} else {
			next, cmd := m.onChatAdded(ChatAddedMsg{AccountIdx: accountIdx, Chat: chat})
			*m = next
			cmds = append(cmds, cmd)
		}
		if len(acct.Messages[idx]) > 0 || len(messages[i]) == 0 {
			continue
		}
		acct.Messages[idx] = messages[i]
		acct.HistoryMore[idx] = historyMore[i]
		row := &acct.Chats[idx]
		row.LastMessage, row.LastActivity, row.HistoryBefore = chat.LastMessage, chat.LastActivity, chat.HistoryBefore
	}
	m.stripHiddenChats(accountIdx)
	return Batch(append(cmds, m.sortChatsByActivity(accountIdx))...)
}

// onAccountLive applies an AccountLiveMsg.
func (m Model) onAccountLive(msg AccountLiveMsg) (Model, Cmd) {
	if msg.Index < 0 || msg.Index >= len(m.accounts) {
		return m, nil
	}
	m.accounts[msg.Index].Connecting = false
	m.accounts[msg.Index].ConnectError = ""
	m.accounts[msg.Index].SupportsInvisible = msg.SupportsInvisible
	cmd := m.addLoadedChats(msg.Index, msg.NewChats, msg.NewMessages, msg.NewHistoryMore)
	if msg.Index == m.currentAccount {
		m.refreshViewport()
		cmd = Batch(cmd, m.openPendingChat(), m.landedInChat())
	}
	return m, cmd
}

// onAccountRemoved applies an AccountRemovedMsg.
func (m Model) onAccountRemoved(msg AccountRemovedMsg) (Model, Cmd) {
	if msg.Index < 0 || msg.Index >= len(m.accounts) {
		return m, nil
	}
	if m.accounts[msg.Index].Removed {
		// Already applied - the removing client gets both the RPC result
		// and the broadcast that tells every other client.
		return m, nil
	}
	acct := &m.accounts[msg.Index]
	name := acct.DisplayName()
	acct.Removed, acct.Connecting, acct.ConnectError = true, false, ""
	acct.Chats, acct.Messages, acct.HistoryMore, acct.HistoryNewer = nil, nil, nil, nil
	delete(m.hiddenChats, msg.Index)
	m.dropComposed(msg.Index)
	m.forgetAside(msg.Index)
	return m, Batch(m.leaveRemovedAccount(), m.showNotification("removed account "+name))
}

// dropComposed forgets what's composed in an account's chats, the open one's
// too.
func (m *Model) dropComposed(accountIdx int) {
	ofAccount := func(key chatKey) bool { return key.accountIdx == accountIdx }
	maps.DeleteFunc(m.composed, func(key chatKey, _ composedExtras) bool { return ofAccount(key) })
	maps.DeleteFunc(m.unsavedDrafts, func(key chatKey, _ string) bool { return ofAccount(key) })
	maps.DeleteFunc(m.draftFailed, func(key chatKey, _ bool) bool { return ofAccount(key) })
	if m.openChatAddress == "" || m.openChatAccountIdx != accountIdx {
		return
	}
	m.typingActiveTo, m.typingPaused = "", false // no one left to tell
	m.cancelPending()
	m.pendingAttachments, m.selectedAttachment = nil, -1
	m.setComposeValue("")
	m.resetDraftHistory("")
	m.openChatAddress = ""
	m.updateSizes()
}

// leaveRemovedAccount switches from an account removed to the first one
// left, or to no chats without one.
func (m *Model) leaveRemovedAccount() Cmd {
	if m.currentAccount >= len(m.accounts) || !m.accounts[m.currentAccount].Removed {
		return nil
	}
	if m.selectedView == viewChat {
		m.setSelectedView(viewChats)
	}
	if active := m.activeAccounts(); len(active) > 0 {
		return m.switchAccount(active[0])
	}
	m.chats.ClearFilter()
	cmd := m.chats.SetItems(nil)
	m.selectedMsg = 0
	m.refreshViewport()
	return cmd
}

// onAccountPasswordChanged applies an AccountPasswordChangedMsg.
func (m Model) onAccountPasswordChanged(msg AccountPasswordChangedMsg) (Model, Cmd) {
	md := m.modals.Find(accountPasswordModalID)
	if md == nil {
		if msg.Err != nil {
			return m, m.showNotification("changing the password: " + msg.Err.Error())
		}
		return m, nil
	}
	form := md.Body.(*modal.Form)
	form.SetBusy("")
	if msg.Err != nil {
		form.SetError(msg.Err.Error())
		return m, nil
	}
	m.modals.Remove(accountPasswordModalID)
	return m, m.showNotification("password changed")
}

// onStoragePasswordChanged applies a StoragePasswordChangedMsg.
func (m Model) onStoragePasswordChanged(msg StoragePasswordChangedMsg) (Model, Cmd) {
	md := m.modals.Find(storagePasswordModalID)
	if md == nil {
		return m, nil
	}
	form := md.Body.(*modal.Form)
	form.SetBusy("")
	if msg.Err != nil {
		form.SetError(msg.Err.Error())
		return m, nil
	}
	m.modals.Remove(storagePasswordModalID)
	return m, m.showNotification("storage password saved")
}

// onPresence applies a PresenceMsg.
func (m Model) onPresence(msg PresenceMsg) (Model, Cmd) {
	var presence Presence
	cmd, found := m.updateChatEverywhere(msg.AccountIdx, msg.From, func(chat *Chat) {
		chat.Resources = WithResource(chat.Resources, msg.Resource, msg.Presence)
		// Without a resource to track, this stanza is the whole story.
		chat.Presence = msg.Presence
		if msg.Resource != "" {
			chat.Presence = AggregatePresence(chat.Resources)
		}
		presence = chat.Presence
	})
	if found && presence == PresenceOffline {
		// They can't still be typing from a resource that just went
		// away, and the "active" that would have said so never comes.
		cmd = Batch(cmd, m.setPeerTyping(msg.AccountIdx, msg.From, "", false))
	}
	return m, cmd
}
