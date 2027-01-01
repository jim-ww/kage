package ui

import (
	"strings"

	"github.com/jim-ww/kage/ui/sty"

	"github.com/jim-ww/kage/ui/cells"
	"github.com/jim-ww/kage/ui/modal"
)

// contextMenuItem is one entry in a right-click popup menu: a label plus
// the action it runs when clicked. run mutates m directly (pointer
// receiver) and returns whatever Cmd the equivalent keybinding would.
type contextMenuItem struct {
	label string
	// key, when set, is a single-letter shortcut that runs the item straight
	// from the keyboard while the menu is open, shown right-aligned on its
	// row. It's checked before the menu's own navigation/close keys, so a
	// letter ConfirmNo uses ("n") only belongs on an item that itself means
	// "no".
	key rune
	run func(m *Model) Cmd
}

// menuModalID finds the open menu, to rebuild it (see refreshContextMenu).
const menuModalID = "menu"

// contextMenuBody is a menu modal's body: a modal.Menu of items' labels and
// keys, plus the items themselves, whose run picking one calls.
type contextMenuBody struct {
	*modal.Menu
	items []contextMenuItem
	// refresh, when set, rebuilds title and items from the model's current
	// state - for a menu whose actions depend on something that can change
	// while it's open (the call menu: a call ringing, connecting, ending).
	// See refreshContextMenu.
	refresh func(m *Model) (string, []contextMenuItem)
	// call marks the call menu, see openCallMenu.
	call bool
	// header, when set, is drawn above the items - something the menu's
	// actions are about (the avatar menu: the current avatar).
	header interface{ View() string }
	width  int
}

func (b *contextMenuBody) View() string {
	if b.header == nil {
		return b.Menu.View()
	}
	// Centered: a picture hugging the left edge looks misplaced.
	header := b.header.View()
	if pad := (b.width - cells.BlockWidth(header)) / 2; pad > 0 {
		indent := strings.Repeat(" ", pad)
		header = indent + strings.ReplaceAll(header, "\n", "\n"+indent)
	}
	return header + "\n" + b.Menu.View()
}

func (b *contextMenuBody) SetSize(width, height int) {
	b.width = width
	if b.header != nil {
		height -= strings.Count(b.header.View(), "\n") + 1
	}
	b.Menu.SetSize(width, max(1, height))
}

func (b *contextMenuBody) PreferredWidth() int {
	w := b.Menu.PreferredWidth()
	if b.header != nil {
		w = max(w, cells.BlockWidth(b.header.View()))
	}
	return w
}

func menuItems(items []contextMenuItem) []modal.MenuItem {
	out := make([]modal.MenuItem, len(items))
	for i, item := range items {
		out[i] = modal.MenuItem{Label: item.label, Key: item.key}
	}
	return out
}

// openContextMenu opens a menu of items, titled with what they act on. An
// item's run happens after the menu has closed, so it can open another
// (a submenu).
func (m *Model) openContextMenu(title string, items []contextMenuItem) *contextMenuBody {
	if len(items) == 0 {
		return nil
	}
	if title == "" {
		title = contextMenuDefaultTitle
	}
	menu := modal.NewMenu(menuItems(items)...)
	menu.MatchKey = matchesLetter
	menu.Styles.Cursor = onAccent(m.styles.colors.accentCyan)
	menu.Styles.Hover = sty.NewStyle().Foreground(m.styles.colors.accentCyan)
	menu.Styles.Key = sty.NewStyle().Foreground(m.styles.colors.time)
	body := &contextMenuBody{Menu: menu, items: items}
	m.openModal(&modal.Modal[*Model]{
		ID:    menuModalID,
		Title: title,
		Body:  body,
		OnSubmit: func(m *Model, v any) Cmd {
			return body.items[v.(int)].run(m)
		},
	})
	return body
}

// refreshContextMenu rebuilds the open menu from current state if it was
// opened with a refresh func, and closes it if nothing applicable is left.
func (m *Model) refreshContextMenu() {
	md := m.modals.Find(menuModalID)
	if md == nil {
		return
	}
	body := md.Body.(*contextMenuBody)
	if body.refresh == nil {
		return
	}
	title, items := body.refresh(m)
	if len(items) == 0 {
		m.modals.Remove(menuModalID)
		return
	}
	md.Title, body.items = title, items
	body.SetItems(menuItems(items)...)
}

// messageContextMenuItems builds the right-click menu for the message at
// idx (already selected by the caller — see handleRightClick). Order:
// content actions first (copy/open/save/save as), then compose actions
// (reply/edit/react), then info, then the destructive delete last.
func (m *Model) messageContextMenuItems(idx int) []contextMenuItem {
	msgs := m.currentMessages()
	if idx < 0 || idx >= len(msgs) {
		return nil
	}

	items := fileTransferMenuItems(msgs[idx])
	items = append(items, contextMenuItem{label: "Copy", run: (*Model).actionYankMessage})
	if len(openableItems(msgs[idx])) > 0 {
		items = append(items, contextMenuItem{label: "Open", run: (*Model).actionOpenMessage})
	}
	if len(savableItems(msgs[idx])) > 0 {
		items = append(items,
			contextMenuItem{label: "Save", run: (*Model).actionSaveMessage},
			contextMenuItem{label: "Save as", run: (*Model).actionSaveMessageAs},
		)
	}
	if chat, ok := m.currentChat(); ok && len(previewableUncached(msgs[idx], chat.Address)) > 0 {
		items = append(items, contextMenuItem{label: "Show preview", run: (*Model).actionPreviewMessage})
	}
	items = append(items, contextMenuItem{label: "Reply", run: (*Model).actionReplyMessage})
	if msgs[idx].ReplyToID != "" {
		items = append(items, contextMenuItem{label: "Go to replied message", run: (*Model).actionGoToReplied})
	}
	if m.canEdit(msgs) {
		items = append(items, contextMenuItem{label: "Edit", run: (*Model).actionEditMessage})
	}
	if msgs[idx].Failed {
		items = append(items, contextMenuItem{label: "Retry", run: (*Model).actionRetryMessage})
	}
	// Same entry either way - actionDeleteMessage picks retract vs. purge -
	// but the label says which of the two this press will ask about.
	deleteLabel := "Delete"
	if msgs[idx].Retracted {
		deleteLabel = "Erase for good"
	}
	if expanded, ok := m.messageCollapsible(idx); ok {
		label := "Expand"
		if expanded {
			label = "Collapse"
		}
		items = append(items, contextMenuItem{label: label, run: (*Model).actionToggleExpandMessage})
	}
	items = append(items,
		contextMenuItem{label: "React", run: (*Model).actionReactMessage},
		contextMenuItem{label: "Info", run: (*Model).actionInfoMessage},
		contextMenuItem{label: deleteLabel, run: (*Model).actionDeleteMessage},
	)
	if m.canModerate(msgs[idx]) {
		items = append(items, contextMenuItem{label: "Remove for everyone", run: (*Model).actionModerateMessage})
	}
	for i := range items {
		items[i].run = m.onSelectedMsg(items[i].run)
	}
	return items
}

// openChatMenu opens the selected chat's menu.
func (m *Model) openChatMenu() {
	idx := m.currentChatIndex()
	items := m.chatItemContextMenuItems(idx)
	for i := range items {
		items[i].run = m.onSelectedChat(items[i].run)
	}
	m.openContextMenu(chatMenuTitle(m.listChats(), idx), items)
}

// onSelectedChat is act for a menu or question about the chat selected now:
// it does nothing if by then another is, this one having gone from the list.
func (m *Model) onSelectedChat(act func(*Model) Cmd) func(*Model) Cmd {
	accountIdx, address := m.currentAccount, m.selectedAddress()
	return func(m *Model) Cmd {
		if m.currentAccount != accountIdx || m.selectedAddress() != address {
			return m.showNotification("that chat isn't in the list any more")
		}
		return act(m)
	}
}

// onSelectedMsg is act for a menu or question about the message selected
// now, which it selects again first: meanwhile another may have been, or it
// may have moved.
func (m *Model) onSelectedMsg(act func(*Model) Cmd) func(*Model) Cmd {
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return act
	}
	idx, ref := m.selectedMsg, refMessage(msgs[m.selectedMsg])
	return m.onSelectedChat(func(m *Model) Cmd {
		if !ref.empty() {
			idx = ref.index(m.currentMessages())
		}
		if idx < 0 {
			return m.showNotification("that message isn't loaded any more")
		}
		m.selectedMsg = idx
		return act(m)
	})
}

// chatItemContextMenuItems builds the menu for the chat at idx (already
// selected by the caller), opened by right-click or the ChatMenu key: what's
// done to a chat at a glance, the rest on its page. No "Open":
// opening is what a plain click or enter on the row already does, so the
// entry only ever restated the gesture that got you here.
func (m *Model) chatItemContextMenuItems(idx int) []contextMenuItem {
	if idx < 0 || idx >= len(m.chats.Items()) {
		return nil
	}
	chat, _ := m.listChat(idx)
	switch {
	case chat.Room:
		return m.roomChatMenuItems(chat)
	case chat.PrivateRoom != "":
		return m.privateChatMenuItems(chat)
	}
	block := "Block contact"
	switch {
	case chat.Blocked || chat.BlockedLocally:
		block = "Unblock contact"
	case chat.BlockedDomain:
		block = "Unblock " + chatDomain(chat.Address)
	}
	var items []contextMenuItem
	if chat.SubscriptionRequest {
		items = append(items,
			contextMenuItem{label: "Let them see your status", key: 'a', run: func(m *Model) Cmd { return m.answerSubscription(chat.Address, true) }},
			contextMenuItem{label: "Don't let them see your status", key: 'n', run: func(m *Model) Cmd { return m.answerSubscription(chat.Address, false) }},
		)
	}
	items = append(items, []contextMenuItem{
		{label: "Rename", key: 'r', run: (*Model).actionRenameChat},
		pinItem(chat),
		muteItem(chat),
		{label: "Send a file directly", key: 'f', run: (*Model).actionSendFileDirect},
		{label: "Info and settings", key: 'i', run: (*Model).actionChatInfo},
		{label: "Hide chat", key: 'h', run: (*Model).actionHideChat},
		{label: block, key: 'b', run: (*Model).actionToggleBlockChat},
	}...)
	return items
}

// pinItem is chat's menu item pinning or unpinning it.
func pinItem(chat Chat) contextMenuItem {
	label := "Pin chat"
	if chat.Pinned {
		label = "Unpin chat"
	}
	return contextMenuItem{label: label, key: 'p', run: (*Model).actionTogglePinChat}
}

// muteItem is chat's menu item turning its notifications off or on.
func muteItem(chat Chat) contextMenuItem {
	label := "Mute notifications"
	if chat.Muted {
		label = "Unmute notifications"
	}
	return contextMenuItem{label: label, key: 'm', run: (*Model).actionToggleMuteChat}
}

// answerSubscription answers address's request to see our presence, on
// the current account.
func (m *Model) answerSubscription(address string, allow bool) Cmd {
	d, accountIdx := m.daemon, m.currentAccount
	return func() Msg { return d.AnswerSubscription(accountIdx, address, allow) }
}

// contactRowContextMenuItems builds the options menu for the contact-manager
// row at address (already selected by the caller — see contacts.go),
// opened via Enter or a click on the row.
func (m *Model) contactRowContextMenuItems(address string) []contextMenuItem {
	items := []contextMenuItem{}
	// The contact manager is where a hidden chat is reachable again: it
	// lists the whole roster, hidden or not, so a contact you never hear
	// from isn't stranded off the chat list forever.
	if accountIdx := m.contactManagerAccount(); m.isChatHidden(accountIdx, address) {
		items = append(items, contextMenuItem{label: "Unhide chat", run: func(m *Model) Cmd {
			cmd := m.unhideChat(accountIdx, address)
			m.refreshContacts()
			return cmd
		}})
	}
	return append(items,
		contextMenuItem{label: "Resubscribe", run: func(m *Model) Cmd { return m.actionResubscribeContact(address) }},
		contextMenuItem{label: "Remove", run: func(m *Model) Cmd {
			return m.confirm("Remove "+address+"?", "This also unsubscribes from their presence.",
				func(m *Model) Cmd { return m.removeContact(address) })
		}},
	)
}

// contactManagerAccount is the account the contact manager is open for,
// or the current one when it isn't open.
func (m Model) contactManagerAccount() int {
	if body := m.contactsOpen(); body != nil {
		return body.accountIdx
	}
	return m.currentAccount
}

// actionResubscribeContact re-sends a subscription request for address on
// the contact manager's current account, run as a Cmd since it's
// network I/O (see Daemon.ResubscribeContact).
func (m *Model) actionResubscribeContact(address string) Cmd {
	body := m.contactsOpen()
	if body == nil {
		return nil
	}
	accountIdx := body.accountIdx
	manager := m.daemon
	body.setBusy("resubscribing to " + address + "…")
	return func() Msg { return manager.ResubscribeContact(accountIdx, address) }
}

// accountRowContextMenuItems builds the right-click menu for the account at
// idx (already selected/switched to by the caller): what's done to an
// account at a glance, and its settings screen for the rest.
func (m *Model) accountRowContextMenuItems(idx int) []contextMenuItem {
	if idx < 0 || idx >= len(m.accounts) || m.accounts[idx].Removed {
		return nil
	}
	openAtStart := "Open at start"
	if idx == m.defaultAccount {
		openAtStart = "Don't open at start"
	}
	return []contextMenuItem{
		{label: "Status", key: 's', run: func(m *Model) Cmd { return m.actionOpenAccountStatusMenu(idx) }},
		{label: "Settings", key: 'o', run: func(m *Model) Cmd { return m.openSettingsFor(idx, settingsTabAccount) }},
		{label: openAtStart, key: 'd', run: func(m *Model) Cmd { return m.actionToggleDefaultAccount(idx) }},
		{label: "Remove account", key: 'r', run: func(m *Model) Cmd { return m.actionRemoveAccount(idx) }},
	}
}

// actionRemoveAccount asks, then removes the account at idx: it's
// disconnected and dropped from config.toml and the keyring (see Daemon)
// without touching local storage.
func (m *Model) actionRemoveAccount(idx int) Cmd {
	if idx < 0 || idx >= len(m.accounts) || m.accounts[idx].Removed {
		return m.showNotification("account removal unavailable")
	}
	return m.confirm("Remove account?",
		m.accounts[idx].DisplayName()+" — disconnects it and forgets its password; local history is kept",
		func(m *Model) Cmd { return m.removeAccount(idx) })
}

// actionDeleteAccount asks, then has the daemon delete the account at idx
// from its server and remove it here (see Daemon.DeleteAccount).
func (m *Model) actionDeleteAccount(idx int) Cmd {
	if idx < 0 || idx >= len(m.accounts) || m.accounts[idx].Removed {
		return nil
	}
	return m.confirm("Delete account from server?",
		m.styles.popupDanger.Render(m.accounts[idx].DisplayName()+" is deleted on its server, with its contacts and what the server keeps for it; this can't be undone.")+" Local history is kept.",
		func(m *Model) Cmd {
			deleter := m.daemon
			return func() Msg { return deleter.DeleteAccount(idx) }
		})
}

// removeAccount runs as a Cmd since it purges the account's published
// OMEMO device list over the network before disconnecting (see
// Daemon.RemoveAccount).
func (m *Model) removeAccount(idx int) Cmd {
	daemon := m.daemon
	return func() Msg { return daemon.RemoveAccount(idx) }
}

// accountStatuses lists every selectable account status, in the order
// offered by actionOpenAccountStatusMenu.
var accountStatuses = []Presence{PresenceOnline, PresenceChat, PresenceAway, PresenceXA, PresenceDND, PresenceInvisible, PresenceOffline}

// actionOpenAccountStatusMenu opens a picker submenu (account row context
// menu's "Status") listing every status with the current one marked, so
// picking one sets it directly — mirrors actionOpenEncryptionMenu.
func (m *Model) actionOpenAccountStatusMenu(idx int) Cmd {
	if idx < 0 || idx >= len(m.accounts) {
		return nil
	}
	acct := m.accounts[idx]
	current := acct.Status
	items := make([]contextMenuItem, 0, len(accountStatuses))
	for _, status := range accountStatuses {
		// Invisible only makes sense (and only works) if the server
		// advertised XEP-0186 support via disco — omit it entirely rather
		// than offer a dead menu entry.
		if status == PresenceInvisible && !acct.SupportsInvisible {
			continue
		}
		label := presenceLabel(status)
		if status == current {
			label = "✓ " + label
		}
		items = append(items, contextMenuItem{
			label: label,
			run:   func(m *Model) Cmd { return m.actionSetAccountStatus(idx, status) },
		})
	}
	m.openContextMenu("Status", items)
	return nil
}

// actionSetAccountStatus sets account idx's status directly (the status
// picker's per-status entries) — runs as a Cmd since it may dial or
// disconnect the account over the network.
func (m *Model) actionSetAccountStatus(idx int, status Presence) Cmd {
	if idx < 0 || idx >= len(m.accounts) {
		return nil
	}
	return func() Msg { return m.daemon.SetAccountStatus(idx, status) }
}

// chatMenuTitle names the chat a right-click menu applies to, falling back
// to the generic title when the row isn't a Chat.
func chatMenuTitle(chats []Chat, idx int) string {
	if idx >= 0 && idx < len(chats) && chats[idx].Name != "" {
		return chats[idx].Name
	}
	return contextMenuDefaultTitle
}

// contextMenuDefaultTitle is what a menu is headed when there's nothing
// more specific to name.
const contextMenuDefaultTitle = "Actions"

// openNewChatMenu offers the ways to start a chat on the current account:
// adding a contact, joining a group chat, creating one.
func (m *Model) openNewChatMenu() Cmd {
	if _, ok := m.settingsAccount(); !ok {
		return m.openAddAccount()
	}
	m.openContextMenu("New chat", []contextMenuItem{
		{label: "Add a contact", key: 'a', run: func(m *Model) Cmd {
			// Into the contact manager, where the contact shows once added.
			cmd := m.openContactManager()
			if m.contactsOpen() == nil {
				return cmd
			}
			return Batch(cmd, m.openAddContact(""))
		}},
		{label: "Join a group chat", key: 'j', run: func(m *Model) Cmd { return m.openJoinRoom("", "") }},
		{label: "Create a group chat", key: 'c', run: (*Model).openCreateRoom},
	})
	return nil
}
