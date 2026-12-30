package ui

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"time"

	"github.com/jim-ww/kage/ui/modal"
)

func (m *Model) switchAccount(index int) Cmd {
	if index < 0 || index >= len(m.accounts) || index == m.currentAccount || m.accounts[index].Removed {
		return nil
	}
	// As the account it was typed from, an edit given up first: its text is
	// no draft to be paused over.
	m.cancelPending()
	m.notifyTypingStopped()
	m.currentAccount = index
	m.forgetHistoryLoads()
	m.lastClickedMsgIdx = -1
	m.lastClickTime = time.Time{}
	m.selectedMsg = 0
	m.chats.ClearFilter() // typed for the other account's chats
	cmd := m.chats.SetItems(chatItems(m.accounts[index].Chats))
	m.chats.Select(0)
	if msgs := m.currentMessages(); len(msgs) > 0 {
		m.selectedMsg = len(msgs) - 1
	}
	m.refreshViewport()
	m.viewport.GotoBottom()
	return Batch(cmd, m.saveLastAccount())
}

// saveLastAccount has the current account opened at startup, without a
// default one.
func (m *Model) saveLastAccount() Cmd {
	if m.currentAccount < 0 || m.currentAccount >= len(m.accounts) {
		return nil
	}
	d, last := m.daemon, LastAccount(m.accounts[m.currentAccount].Name)
	return m.lastAccountSave.send(func() { _ = d.SaveState(last) })
}

// scrolledPastFirstPage reports whether the chat viewport has scrolled up
// more than one full screen's worth of content away from the bottom — the
// "jump to latest" button's show/hide condition. A plain !AtBottom() would
// show it the instant the bottom line scrolls out of view even by one row,
// which is still the first screenful the user would see if they scrolled
// the rest of the way down themselves; the button is for the case where
// they've paged/navigated far enough that "latest" is no longer one
// scroll away.
//
// If the currently loaded window isn't the live tail (HistoryNewer set —
// paged up far enough to fall off the tail window, or landed on a search
// result), "distance from the bottom of this window" is meaningless as a
// proxy for "distance from the actual latest message": the window can be
// short (little history left in that direction, or a narrow search-result
// window) and scrolling around inside it would cross the local YOffset/
// TotalLineCount threshold back and forth, flickering the button even
// though the real latest message is nowhere close. In that case the button
// always shows — jumpToLatestMessage does a real fetch back to the tail
// regardless of where in this window the viewport happens to sit.
func (m Model) scrolledPastFirstPage() bool {
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 || m.currentAccount < 0 || m.currentAccount >= len(m.accounts) {
		return false
	}
	if m.accounts[m.currentAccount].HistoryNewer[chatIdx] {
		return true
	}
	height := m.viewport.Height()
	if height <= 0 {
		return false
	}
	return m.viewport.YOffset() < m.viewport.TotalLineCount()-2*height
}

// jumpToLatestMessage scrolls the chat viewport to the bottom and moves the
// selection to the newest loaded message — used by the floating "jump to
// latest" button shown whenever the viewport has scrolled away from the
// bottom (via message navigation, paging, or landing on a search result).
// If the currently loaded window isn't the live tail (HistoryNewer set —
// paged up, or landed on a search result), that's a real fetch anchored on
// nil (see HistoryAnchor's doc comment: nil means "the true latest window"),
// same as opening the chat fresh. Otherwise it's already showing the tail,
// so this is just a local selection/scroll move — no round trip needed.
func (m *Model) jumpToLatestMessage() Cmd {
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 || m.currentAccount < 0 || m.currentAccount >= len(m.accounts) {
		return nil
	}
	if m.accounts[m.currentAccount].HistoryNewer[chatIdx] && !m.loadingHistoryWindow[chatIdx] {
		if chat, ok := m.currentChat(); ok {
			if cmd := m.daemon.LoadHistoryWindow(m.currentAccount, chat.Address, nil); cmd != nil {
				m.markHistoryWindowLoading(chatIdx, "")
				return cmd
			}
		}
	}

	msgs := m.currentMessages()
	if len(msgs) == 0 {
		m.viewport.GotoBottom()
		return nil
	}
	old := m.selectedMsg
	m.selectedMsg = len(msgs) - 1
	m.refreshViewportSelection(old, m.selectedMsg)
	m.viewport.GotoBottom()
	return nil
}

// actionToggleDefaultAccount has the account at index open first at start,
// or, if it does already, the one last in use.
func (m *Model) actionToggleDefaultAccount(index int) Cmd {
	if index < 0 || index >= len(m.accounts) {
		return nil
	}
	if index == m.defaultAccount {
		if err := m.daemon.SaveState(DefaultAccount("")); err != nil {
			return m.showNotification(fmt.Sprintf("unsetting default account: %v", err))
		}
		m.defaultAccount = -1
		// Opened as the default, the current one was never switched to.
		return Batch(m.saveLastAccount(), m.showNotification("the account last in use opens first from now on"))
	}
	if err := m.daemon.SaveState(DefaultAccount(m.accounts[index].Name)); err != nil {
		return m.showNotification(fmt.Sprintf("setting default account: %v", err))
	}
	m.defaultAccount = index
	return m.showNotification(m.accounts[index].DisplayName() + " opens first from now on")
}

// encryptionModeOrDefault returns mode, or m.defaultEncryptionMode
// (config's default_encryption_mode, "omemo-v1" if unset) if mode is unset.
func (m *Model) encryptionModeOrDefault(mode string) string {
	if mode == "" {
		if m.defaultEncryptionMode == "" {
			return "omemo-v1"
		}
		return m.defaultEncryptionMode
	}
	return mode
}

// encryptionModes lists every selectable outgoing-encryption mode, in the
// order they're offered in the encryption picker. "omemo-v1"/"omemo-v2"
// force a specific OMEMO protocol version for this chat.
var encryptionModes = []string{"omemo-v1", "omemo-v2", "gpg", "none"}

// actionOpenEncryptionMenu opens a picker submenu (chat-item context menu's
// "Encryption") listing every mode with the current one marked, so picking
// one sets it directly instead of cycling through them one keypress at a
// time.
func (m *Model) actionOpenEncryptionMenu() Cmd {
	idx := m.currentChatIndex()
	chat, ok := m.listChat(idx)
	if !ok {
		return m.showNotification("no chat selected")
	}
	modes := encryptionModes
	switch {
	case chat.PrivateRoom != "":
		return m.showNotification("private messages in a room go through it, unencrypted")
	case chat.Room && !chat.Private && chat.EncryptionMode == "none":
		return m.showNotification("only a private room (members-only, showing members' addresses) can be encrypted")
	case chat.Room:
		// What groups use everywhere.
		modes = []string{"omemo-v1", "none"}
	}

	current := m.encryptionModeOrDefault(chat.EncryptionMode)
	menuItems := make([]contextMenuItem, 0, len(modes))
	for _, mode := range modes {
		if mode == "gpg" && !m.useGPG {
			continue
		}
		label := encryptionModeLabel(mode)
		if mode == current {
			label = "✓ " + label
		}
		menuItems = append(menuItems, contextMenuItem{
			label: label,
			run:   func(m *Model) Cmd { return m.actionSetChatEncryption(mode) },
		})
	}
	m.openContextMenu("Encryption", menuItems)
	return nil
}

// actionSetChatEncryption sets the selected chat's outgoing message
// encryption to mode directly (the encryption picker's per-mode entries).
func (m *Model) actionSetChatEncryption(mode string) Cmd {
	idx := m.currentChatIndex()
	chat, ok := m.listChat(idx)
	if !ok {
		return m.showNotification("no chat selected")
	}

	if err := m.daemon.SetChatEncryption(m.currentAccount, chat.Address, mode); err != nil {
		return m.showNotification("setting encryption: " + err.Error())
	}
	chat.EncryptionMode = mode
	m.accounts[m.currentAccount].Chats[idx] = chat
	cmd := m.chats.SetItem(idx, chat)
	return Batch(cmd, m.showNotification("Encryption: "+encryptionModeLabel(mode)))
}

func (m *Model) showNotification(text string) Cmd {
	m.noticeID++
	m.noticeText = text
	id := m.noticeID
	return Tick(m.noticeDuration, func(time.Time) Msg {
		return noticeClearMsg{id: id}
	})
}

// cancelPending clears any in-progress edit, reply, reaction, or emoji-picker
// composition.
func (m *Model) cancelPending() {
	wasComposing := !m.editingMsg.empty()
	m.editingMsg = msgRef{}
	m.replyTo = msgRef{}
	m.lastClickedMsgIdx = -1
	if wasComposing {
		m.restoreStashedDraft()
		m.notifyTypingStopped()
	}
	m.input.Placeholder = "message..."
	m.updateSizes()
}

// actionChatInfo opens a contact's chat page, or what's known about a group
// chat (or a private chat in one); its link copies itself.
func (m *Model) actionChatInfo() Cmd {
	chat, ok := m.currentChat()
	if !ok {
		return m.showNotification("no chat selected")
	}
	if !chat.Room && chat.PrivateRoom == "" {
		return m.openChatPage(chat)
	}
	lines := roomInfoLines(chat)
	if chat.PrivateRoom != "" {
		lines = m.privateInfoLines(chat)
	}
	text := modal.NewText(lines...)
	text.ActLabel = "copy"
	title := chat.Name
	if title == "" {
		title = chat.Address
	}
	body := &chatInfoBody{Text: text, address: chat.Address, accountIdx: m.currentAccount, base: lines}
	return m.openModal(&modal.Modal[*Model]{
		ID:    chatInfoModalID,
		Title: title,
		Body:  body,
		OnAct: func(m *Model, v any) Cmd { return m.copyText(v.(string)) },
	})
}

const chatInfoModalID = "chat-info"

// applyVCard adds a contact's vCard to their info screen, if it's open.
func (m *Model) applyVCard(msg VCardMsg) {
	if m.applyChatPageVCard(msg) {
		return
	}
	md := m.modals.Find(chatInfoModalID)
	if md == nil {
		return
	}
	body, ok := md.Body.(*chatInfoBody)
	if !ok || body.accountIdx != msg.AccountIdx || body.address != msg.JID {
		return
	}
	if msg.Err != nil {
		body.SetLines(append(slices.Clone(body.base), modal.Line{Text: "Profile: " + msg.Err.Error()})...)
		return
	}
	body.SetLines(append(slices.Clone(body.base), vcardLines(msg.Card)...)...)
}

// chatInfoBody is info lines with the avatar of the chat they're about,
// when there is one, left of them: a group chat's info screen, the top of
// a contact's chat page.
type chatInfoBody struct {
	*modal.Text
	address    string
	accountIdx int
	base       []modal.Line // lines before the vCard's
	height     int          // rows the screen has for it, 0 until sized

	// picture is the avatar rendered at rows, for avatar generation gen.
	picture string
	rows    int
	gen     uint64
	// src is the picture drawn in pixels too, nil for none; cols by
	// prows its cells.
	src         image.Image
	cols, prows int
}

// chatInfoAvatarGap separates the avatar from the info lines.
const chatInfoAvatarGap = 2

// avatarRows is the avatar's height: as tall as the info lines, within
// bounds. 0 without an avatar.
func (b *chatInfoBody) avatarRows() int {
	if !hasAvatarPicture(b.address) {
		return 0
	}
	rows := min(8, max(4, len(b.Lines)))
	if b.height > 0 {
		rows = min(rows, b.height)
	}
	return rows
}

// avatarSize is the avatar's cells at most rows tall: its own shape, in
// the terminal's cells (see previewSize).
func (b *chatInfoBody) avatarSize(rows int) (cols, prows int) {
	if img, ok := avatarPicture(b.address); ok && img != nil {
		bb := img.Bounds()
		if c, r := previewSize(bb.Dx(), bb.Dy(), 4*rows, rows); c > 0 {
			return c, r
		}
	}
	return 2 * rows, rows
}

// avatar renders the picture once per size and avatar change.
func (b *chatInfoBody) avatar() string {
	rows := b.avatarRows()
	if rows == 0 {
		return ""
	}
	src, pixels := avatarPixelSource(b.address)
	if gen := avatarGeneration(); b.picture == "" || b.rows != rows || b.gen != gen || b.src != src {
		img, _ := avatarPicture(b.address)
		cols, prows := b.avatarSize(rows)
		b.picture, b.rows, b.gen, b.src = renderImageBlocks(img, cols, prows), rows, gen, src
		b.cols, b.prows = cols, prows
		if pixels && b.picture != "" {
			b.picture = imageMarker("avatar-info", src, cols, prows) + b.picture
		}
	} else if pixels {
		// The one mark may stand for another avatar by now.
		imageMarker("avatar-info", src, b.cols, b.prows)
	}
	return b.picture
}

func (b *chatInfoBody) View() string {
	pic := b.avatar()
	if pic == "" {
		return b.Text.View()
	}
	return joinHorizontal(pic, strings.Repeat(" ", chatInfoAvatarGap), b.Text.View())
}

func (b *chatInfoBody) SetSize(width, height int) {
	b.height = height
	if rows := b.avatarRows(); rows > 0 {
		cols, _ := b.avatarSize(rows)
		width = max(1, width-cols-chatInfoAvatarGap)
	}
	b.Text.SetSize(width, height)
}

func (b *chatInfoBody) PreferredWidth() int {
	w := b.Text.PreferredWidth()
	if rows := b.avatarRows(); rows > 0 {
		cols, _ := b.avatarSize(rows)
		w += cols + chatInfoAvatarGap
	}
	return w
}

// moveAccountCursor moves the account switcher's highlight by delta,
// passing over removed accounts, onto its Add account row at the end.
func (m *Model) moveAccountCursor(delta int) {
	rows := append(m.activeAccounts(), len(m.accounts))
	at := 0
	for i, r := range rows {
		if r == m.accountCursor {
			at = i
		}
	}
	m.accountCursor = rows[max(0, min(len(rows)-1, at+delta))]
}

// moveSidebarCursor moves the highlight of the list the sidebar shows a row
// down, or up if delta is negative: a chat is switched to, an account isn't.
func (m *Model) moveSidebarCursor(delta int) {
	if m.selectedView == viewAccounts {
		m.moveAccountCursor(delta)
		return
	}
	if delta < 0 {
		m.chats.CursorUp()
	} else {
		m.chats.CursorDown()
	}
	m.selectChatItem(m.chats.Index())
}

// accountPage is the accounts the switcher has room for, by index: the
// highlighted one's page, with before others on the pages above it.
func (m Model) accountPage() (page []int, before int) {
	all := m.activeAccounts()
	if len(all)*rowAvatarRows < m.chatListHeight() { // and Add account's row
		return all, 0
	}
	// Less Add account's row, and the one saying which are shown.
	fit := max(1, (m.chatListHeight()-2)/rowAvatarRows)
	at := slices.Index(all, m.accountCursor)
	if m.accountCursor >= len(m.accounts) {
		at = len(all) - 1
	}
	before = max(0, at) / fit * fit
	return all[before:min(before+fit, len(all))], before
}

// pickAccount picks row i of the account switcher: switches to that
// account and shows its chats, or, for the row past the accounts, adds
// one.
func (m *Model) pickAccount(i int) Cmd {
	if i >= len(m.accounts) {
		return m.openAddAccount()
	}
	if i < 0 || m.accounts[i].Removed {
		return nil
	}
	cmd := m.switchAccount(i)
	m.setSelectedView(viewChats)
	return cmd
}
