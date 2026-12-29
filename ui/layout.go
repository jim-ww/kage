package ui

import (
	"strings"
)

// setSelectedView switches the focused view; always through here, as the
// layout depends on it and the compose box's focus must follow it.
func (m *Model) setSelectedView(v selectedView) {
	if v == viewAccounts && m.selectedView != viewAccounts {
		// The switcher opens on the account in use.
		m.accountCursor = m.currentAccount
	}
	m.selectedView = v
	if v == viewChat {
		m.input.Focus()
	} else {
		m.input.Blur()
	}
	m.updateSizes()
}

// enterChatPane focuses the chat pane on the chat the list has selected,
// with that chat's draft in the compose box - not the one last opened with
// enter, whose draft would otherwise be typed on and sent to this chat.
func (m *Model) enterChatPane() Cmd {
	m.setSelectedView(viewChat)
	chatIdx := m.currentChatIndex()
	if chatIdx < 0 {
		return nil
	}
	cmd := m.swapComposeDraft(m.currentAccount, chatIdx)
	m.updateSizes()
	return Batch(cmd, m.saveLastChat())
}

func (m *Model) updateSizes() {
	fl := footerMaxLines
	callBar := 0
	if m.callBarActive() {
		callBar = callBarHeight
	}
	m.height = max(0, m.termHeight-fl-footerMarginTop-callBar)

	// The dragged height is the textarea's floor, set before SetWidth
	// recomputes its height.
	if m.inputHeightOverride > 0 {
		h := clamp(m.inputHeightOverride, 1, m.inputHeightMaxDrag())
		m.inputHeightOverride = h
		m.input.MinHeight = h
		m.input.MaxHeight = max(inputMaxHeight, h)
	} else {
		m.input.MinHeight = 1
		m.input.MaxHeight = inputMaxHeight
		if !m.editingMsg.empty() {
			// A message being edited is usually long: show more of it.
			h := m.editMaxHeight
			if h <= 0 {
				h = m.expandedComposeHeight()
			}
			m.input.MaxHeight = clamp(max(inputMaxHeight, h), 1, max(inputMaxHeight, m.inputHeightMaxDrag()))
		}
	}

	m.input.SetWidth(m.inputFieldWidth())
	ih := m.inputAreaHeight()

	m.chats.SetHeight(m.chatListHeight())
	m.chats.SetWidth(max(0, m.sidebarContentWidth()-m.scrollbarWidth()))

	// Kept at the bottom if it was: a row taken by the reply hint or a
	// growing compose box would otherwise hide the newest line, and the
	// viewport no longer at the bottom stops following new messages.
	place := m.viewPlace()
	atBottom := m.viewport.TotalLineCount() > 0 && m.viewport.AtBottom()
	m.viewport.SetHeight(max(0, m.height-ih-chatStatusHeight))
	// No width is a chat not shown: it stays as it is for when it's back.
	width := m.messageAreaWidth()
	rewrap := width > 0 && (width != m.viewport.Width() || m.renderedFor.address != "" && width != m.renderedFor.width)
	switch {
	case rewrap:
		m.viewport.SetWidth(width)
		m.refreshViewportAt(place)
	case atBottom:
		m.viewport.GotoBottom()
	}
	_, h := m.modalArea()
	m.modals.SetSize(m.chatAreaWidth(), h)
}

// modalArea is where in the chat area modals show: from row top, height
// rows. A dialog leaves the chat's top row; a screen takes it for its own
// "‹ Title" row, as what it's about replaces the chat.
func (m Model) modalArea() (top, height int) {
	if m.modals.Screen() {
		return 0, m.popupAreaHeight() + chatStatusHeight
	}
	return chatStatusHeight, m.popupAreaHeight()
}

// sizeModals fits the modals to their area where it changed, as it does
// when a screen opens or closes.
func (m *Model) sizeModals() {
	_, h := m.modalArea()
	if w0, h0 := m.modals.Size(); w0 != m.chatAreaWidth() || h0 != h {
		m.modals.SetSize(m.chatAreaWidth(), h)
	}
}

// buttonGap is the blank column separating the attach and send buttons —
// otherwise they render flush against each other, which reads as one
// double-wide button rather than two separate targets.
const buttonGap = 1

// inputFieldWidth is the text field's width, beside the box's padding and
// buttons, for sizing it and laying out its row alike.
func (m Model) inputFieldWidth() int {
	w := m.chatAreaWidth() - 2 // -2 for Padding(0,1) on the input box
	if m.mouseEnabled {
		w -= attachButtonWidth(m.icons) + buttonGap + sendButtonWidth
	}
	return max(0, w)
}

const sidebarMinWidth = 20

// narrowWidth is the width below which the layout is one pane, the list or
// the chat.
const narrowWidth = 60

func (m Model) narrow() bool { return m.width < narrowWidth }

// narrowShowChat reports, in narrow mode, whether the single visible pane
// should be the chat (true) or the chat list (false). Meaningless outside
// narrow mode, where both panes can be shown together.
func (m Model) narrowShowChat() bool {
	return m.selectedView == viewChat || m.modals.Open()
}

// sidebarPeeking reports whether a hidden sidebar shows anyway because the
// list or accounts is focused, without unhiding it.
func (m Model) sidebarPeeking() bool {
	if m.narrow() || !m.sidebarHidden {
		return false
	}
	return m.selectedView == viewChats || m.selectedView == viewAccounts
}

// sidebarMaxWidth caps how wide a user-drag can push the sidebar, leaving
// at least this much room for the chat area.
func (m Model) sidebarMaxWidth() int {
	return max(sidebarMinWidth, m.width-20)
}

func (m Model) sidebarWidth() int {
	if m.narrow() {
		if m.narrowShowChat() {
			return 0
		}
		return m.width
	}
	if m.sidebarHidden && !m.sidebarPeeking() {
		return 0
	}
	if m.sidebarWidthOverride > 0 {
		return min(max(m.sidebarWidthOverride, sidebarMinWidth), m.sidebarMaxWidth())
	}
	const maxWidth = 36
	w := m.width / 4
	if w < sidebarMinWidth {
		w = sidebarMinWidth
	}
	if w > maxWidth {
		w = maxWidth
	}
	return min(w, m.width)
}

// toggleSidebar shows or hides the chat list, saving it; when narrow, it
// switches the pane shown, not saved.
func (m Model) toggleSidebar() (Model, Cmd) {
	if m.narrow() {
		if m.selectedView == viewChat {
			m.setSelectedView(viewChats)
			return m, nil
		}
		model, cmd := m.openCurrentChat()
		return model.(Model), cmd
	}
	m.sidebarHidden = !m.sidebarHidden
	// The chat list's width is only set there.
	m.updateSizes()
	if err := m.daemon.SaveState(SidebarHidden(m.sidebarHidden)); err != nil {
		return m, m.showNotification("saving chat list visibility: " + err.Error())
	}
	return m, nil
}

func (m Model) chatAreaWidth() int {
	if m.narrow() {
		if m.narrowShowChat() {
			return m.width
		}
		return 0
	}
	if m.sidebarHidden && !m.sidebarPeeking() {
		return m.width
	}
	// sidebarWidth includes its border.
	return m.width - m.sidebarWidth()
}

// popupAreaHeight is the height of the chat area a popup replaces the
// message viewport in: everything between the chat status line and the
// compose box.
func (m Model) popupAreaHeight() int {
	return max(0, m.height-m.inputAreaHeight()-chatStatusHeight)
}

// sidebarContentWidth is the sidebar's width inside its border; wider
// content would wrap every line.
func (m Model) sidebarContentWidth() int { return max(0, m.sidebarWidth()-1) }

// inputMaxHeight is how tall the compose box grows before scrolling; a drag
// goes up to inputHeightMaxDrag.
const inputMaxHeight = 6

// composeMaxContentHeight caps the compose box's lines; unset, the textarea
// refuses newlines past MaxHeight. Never reached: past it, the textarea
// cuts an insert down a line at a time, re-wrapping all of it each time,
// which freezes on a long draft and silently drops its end. The textarea's
// own limit of logical lines applies anyway.
const composeMaxContentHeight = 1 << 30

// inputPrompt is the compose box's textarea.Prompt, shared with the
// click-to-position-cursor math in mouse.go (positionInputCursorAt) which
// needs to know how many screen columns the prompt occupies on every line.
const inputPrompt = "› "

// clamp restricts v to [lo, hi]. hi < lo (a degenerate/negative available
// space) collapses to lo, same as min/max composed the naive way would.
func clamp(v, lo, hi int) int {
	return max(lo, min(v, max(lo, hi)))
}

// inputHeightMaxDrag caps how tall a user can drag the compose box's top
// border — leaves at least a couple of rows for the viewport above it so
// the chat pane never disappears entirely behind the input.
func (m Model) inputHeightMaxDrag() int {
	return max(1, m.height-chatStatusHeight-3)
}

// expandedComposeHeight is about half the chat pane, up to
// inputHeightMaxDrag.
func (m Model) expandedComposeHeight() int {
	return clamp(m.height/2-1, 1, m.inputHeightMaxDrag())
}

// toggleComposeExpand grows the compose box to expandedComposeHeight, or
// back to its height before; not saved.
func (m Model) toggleComposeExpand() Model {
	if m.composeExpanded {
		m.inputHeightOverride = m.composeHeightBeforeExpand
		m.composeExpanded = false
	} else {
		m.composeHeightBeforeExpand = m.inputHeightOverride
		m.inputHeightOverride = m.expandedComposeHeight()
		m.composeExpanded = true
	}
	m.updateSizes()
	return m
}

// composeMultiline reports whether the text spans several rows, wrapped or
// not, for up/down to move in it. Not Height(): a dragged box is taller.
func (m Model) composeMultiline() bool {
	return m.selectedView == viewChat && m.input != nil &&
		(m.input.LineCount() > 1 || m.input.LineInfo().Height > 1)
}

// fixStuckComposeCursorDown works around the editor's CursorDown never
// leaving a wrapped row that exactly fills the width without spaces: it
// clamps one rune short. A cursor at len(line), on the row boundary, is
// reported on the next row.
func (m *Model) fixStuckComposeCursorDown() {
	lines := strings.Split(m.input.Value(), "\n")
	row := m.input.Line()
	if row < 0 || row >= len(lines) {
		return
	}
	m.input.SetCursorColumn(len([]rune(lines[row])))
}

// moveComposeRows moves the compose cursor n rows down (up when
// negative), wrapped rows counted, reporting whether it moved at all.
func (m *Model) moveComposeRows(n int) bool {
	moved := false
	for range max(n, -n) {
		line, col := m.input.Line(), m.input.Column()
		if n < 0 {
			m.input.CursorUp()
		} else {
			m.input.CursorDown()
			if m.input.Line() == line && m.input.Column() == col {
				m.fixStuckComposeCursorDown()
			}
		}
		if m.input.Line() == line && m.input.Column() == col {
			break
		}
		moved = true
	}
	return moved
}

// inputAreaHeight is the edit/reply hint line, if any, and the compose box's
// rows.
func (m Model) inputAreaHeight() int {
	h := 1 + m.input.Height() // top border + input rows
	if m.inputHint() != "" {
		h++ // hint line
	}
	if len(m.pendingAttachments) > 0 {
		h++ // staged-attachments row
	}
	return h
}

// accountBarHeight is the account bar's rows: its one, and one more saying
// what's wrong while the account isn't simply connected.
func (m Model) accountBarHeight() int {
	if m.accountBarTrouble() != "" {
		return 2
	}
	return 1
}

// accountBarTrouble is what the account bar's second row says: why the
// current account isn't simply connected, "" when it is.
func (m Model) accountBarTrouble() string {
	acct, ok := m.settingsAccount()
	if !ok {
		return ""
	}
	switch {
	case acct.Connecting:
		return "connecting…"
	case acct.ConnectError != "":
		return "offline: " + acct.ConnectError
	case acct.SyncingHistory:
		return "syncing history…"
	}
	return ""
}

// chatListHeight is the rows the chat list has, between the account bar
// and the action rows.
func (m Model) chatListHeight() int {
	return max(0, m.height-m.accountBarHeight()-actionRowsHeight)
}

// actionRowsHeight is the sidebar's foot's: New chat and Settings.
const actionRowsHeight = 2
