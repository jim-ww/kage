package ui

import "strings"

// viewPlace is where the message pane's view is: at the bottom, or into
// lines of a message at its top.
type viewPlace struct {
	otherChat bool // than the one to show now: it has no place in that
	atBottom  bool
	onScreen  []msgRef // the messages in view, from the top
	into      int
}

// viewPlace is where the view is now, by what was last rendered: the chat's
// messages may have changed since.
func (m *Model) viewPlace() viewPlace {
	if m.renderedFor.address == "" || len(m.renderedRefs) == 0 || len(m.renderedRefs) != len(m.msgOffsets) {
		return viewPlace{atBottom: true}
	}
	chat, _ := m.currentChat()
	if m.renderedFor.accountIdx != m.currentAccount || m.renderedFor.address != chat.Address {
		return viewPlace{otherChat: true}
	}
	if m.viewport.AtBottom() {
		return viewPlace{atBottom: true}
	}
	top := m.viewport.YOffset()
	first, last := m.msgIndexAtOffset(top), m.msgIndexAtOffset(top+max(0, m.viewport.Height()-1))
	return viewPlace{onScreen: m.renderedRefs[first : last+1], into: top - m.msgOffsets[first]}
}

// refreshViewport re-renders all messages with the view staying where it is:
// at the bottom, so it goes on following new messages, or with the same
// message at its top, wherever the change was.
func (m *Model) refreshViewport() { m.refreshViewportAt(m.viewPlace()) }

// refreshViewportAt is refreshViewport with the view put at place. If all
// that was in view is gone, it's put on the selected message.
func (m *Model) refreshViewportAt(place viewPlace) {
	m.renderViewport()
	if place.otherChat {
		return
	}
	if place.atBottom {
		m.viewport.GotoBottom()
		return
	}
	msgs := m.currentMessages()
	for k, ref := range place.onScreen {
		i := ref.index(msgs)
		if i < 0 || i >= len(m.msgOffsets) {
			continue
		}
		top := m.msgOffsets[i]
		if k == 0 {
			top += place.into
		}
		if i+1 < len(m.msgOffsets) {
			// The message may have fewer lines now.
			top = min(top, m.msgOffsets[i+1]-1)
		}
		m.viewport.SetYOffset(top)
		return
	}
	m.applyScrollMargin(m.selectedMsg)
}

// renderViewport is refreshViewportAt's rendering alone.
func (m *Model) renderViewport() {
	// Every message-content change routes through here (that's what lets
	// refreshViewportSelection splice single rows into m.viewportLines), so
	// this is the one place the per-row render cache has to be dropped.
	clear(m.rowCache().rows)
	m.renderedFor = viewportStamp{}
	if m.currentChatIndex() < 0 {
		m.msgOffsets = nil
		m.viewportLines = nil
		switch {
		case m.loadingAccounts():
			m.viewport.SetContent(m.styles.plainText.Render("loading chats..."))
		case m.currentAccountConnecting():
			m.viewport.SetContent(m.styles.plainText.Render("connecting..."))
		default:
			m.viewport.SetContent("")
		}
		return
	}
	if len(m.currentMessages()) == 0 && m.currentAccountConnecting() {
		m.msgOffsets = nil
		m.viewportLines = nil
		m.viewport.SetContent(m.styles.plainText.Render("connecting..."))
		return
	}
	content, offsets := m.renderMessagesWithOffsets()
	m.msgOffsets = offsets
	m.viewportLines = strings.Split(content, "\n")
	m.viewport.SetContentLines(m.viewportLines)
	m.renderedFor = m.viewportStamp()
	msgs := m.currentMessages()
	m.renderedRefs = make([]msgRef, len(msgs))
	for i, msg := range msgs {
		m.renderedRefs[i] = refMessage(msg)
	}
}

// viewportStamp identifies what a full refreshViewport rendered: the chat,
// its width and the window of messages loaded. Every change to a shown
// message goes through refreshViewport (or splices a row, see
// refreshViewportSelection), so lines rendered under a stamp still equal
// are current.
type viewportStamp struct {
	accountIdx  int
	address     string
	width       int
	count       int
	first, last msgRef
}

func (m *Model) viewportStamp() viewportStamp {
	chat, ok := m.currentChat()
	if !ok {
		return viewportStamp{}
	}
	msgs := m.currentMessages()
	st := viewportStamp{accountIdx: m.currentAccount, address: chat.Address, width: m.messageAreaWidth(), count: len(msgs)}
	if len(msgs) > 0 {
		st.first, st.last = refMessage(msgs[0]), refMessage(msgs[len(msgs)-1])
	}
	return st
}

// refreshViewportFor brings the viewport to the current chat with oldSel
// the selection it was rendered with: only the selected rows when it
// already shows this chat as it is (the chat list's cursor settling on it
// rendered it), else in full.
func (m *Model) refreshViewportFor(oldSel int) {
	if st := m.viewportStamp(); st.address == "" || st != m.renderedFor {
		m.refreshViewport()
		return
	}
	if oldSel != m.selectedMsg {
		m.refreshViewportSelection(oldSel, m.selectedMsg)
	}
}

// refreshViewportSelection re-renders only the messages at oldIdx and newIdx
// (the previous and new selected/hovered message) and patches their lines
// back into the cached viewport content, instead of re-wrapping every
// message. Selection/hover only changes a message's prefix styling, never
// its wrapping (see renderMessagePrefix — both states are 2 cells wide), so
// each message's line range and count stay fixed and can be spliced in
// place. This matters because handleMouseMotion calls this on every mouse
// motion event; a full refreshViewport() there made the highlighted message
// visibly lag behind a fast-moving mouse in chats with many messages.
func (m *Model) refreshViewportSelection(oldIdx, newIdx int) {
	m.refreshViewportSelectionMulti(oldIdx, newIdx)
}

// refreshViewportSelectionMulti is refreshViewportSelection generalized to
// any number of (possibly unrelated) changed indices, so a single mouse
// motion event that flips several independent hover states at once
// (selectedMsg, reply-key hover, react-key hover, expand-button hover,
// reaction-chip hover — see handleMouseMotion) re-renders each distinct row
// once and pays maxSenderNameWidth's cost once,
// instead of once per hover state. Duplicate/invalid indices are silently
// deduped/skipped.
func (m *Model) refreshViewportSelectionMulti(indices ...int) {
	if m.viewportLines == nil || len(m.msgOffsets) == 0 {
		m.refreshViewport()
		return
	}

	cw := m.messageAreaWidth()
	if cw <= 10 {
		m.refreshViewport()
		return
	}
	msgs := m.currentMessages()
	// The shared name column is a property of the message list, not of
	// which row is selected, so it can only have changed via something that
	// already went through a full refresh — reuse what that computed rather
	// than re-measuring every sender name in the chat on every mouse motion
	// event. A width change invalidates it (and every row's wrapping with
	// it), which is a full re-render anyway.
	if m.rowCache().cw != cw {
		m.refreshViewport()
		return
	}
	nameWidth := m.rowCache().nameWidth

	seen := make(map[int]bool, len(indices))
	for _, idx := range indices {
		if idx < 0 || idx >= len(msgs) || idx >= len(m.msgOffsets) || seen[idx] {
			continue
		}
		seen[idx] = true
		start := m.msgOffsets[idx]
		end := len(m.viewportLines)
		if idx+1 < len(m.msgOffsets) {
			end = m.msgOffsets[idx+1]
		}
		if start < 0 || end > len(m.viewportLines) || start > end {
			m.refreshViewport()
			return
		}
		rendered := m.zone.Mark(zoneMessage(idx), m.renderMessageRow(msgs, idx, cw, nameWidth))
		newLines := strings.Split(rendered, "\n")
		if len(newLines) != end-start {
			// Wrapping changed unexpectedly (e.g. width changed mid-flight);
			// fall back to a full re-render rather than corrupt offsets.
			m.refreshViewport()
			return
		}
		copy(m.viewportLines[start:end], newLines)
	}
	if len(seen) == 0 {
		return
	}

	m.viewport.SetContentLines(m.viewportLines)
}

// refreshViewportScrollTo re-renders only the messages at oldIdx and msgIdx
// (like refreshViewportSelection — see its doc comment) and, like vim's
// scrolloff, keeps the selected message at least scrollMargin lines away
// from whichever edge of the viewport it's approaching — once it gets that
// close, the viewport scrolls in lockstep so the message holds that same
// distance from the edge on every subsequent move, instead of sitting still
// until it hits the edge and then snapping back. If the message is already
// further than the margin from both edges, the viewport doesn't move at
// all. Used for keyboard navigation (MsgUp/MsgDown/HalfPageUp/HalfPageDown):
// a full refreshViewport() there made the selection visibly lag behind rapid
// key presses in chats with many messages, the same issue
// refreshViewportSelection already fixed for mouse motion.
func (m *Model) refreshViewportScrollTo(oldIdx, msgIdx int) {
	extra := m.clearStaleMessageHover(oldIdx, msgIdx)
	m.refreshViewportSelection(oldIdx, msgIdx)
	if extra >= 0 {
		m.refreshViewportSelection(extra, extra)
	}
	m.applyScrollMargin(msgIdx)
}

// clearStaleMessageHover drops a mouse-hover left over on some other message
// row before a keyboard-driven selection change - selection moving via the
// keyboard never itself moves the pointer, so without this a message the
// mouse is still physically sitting over keeps showing its hover-only
// affordances (the underlined header, the reply button) even after the
// keyboard selection has moved on to a different row entirely. Returns the
// index of that other row if it needs its own re-render (it isn't already
// covered by refreshViewportScrollTo's oldIdx/msgIdx patch), or -1.
func (m *Model) clearStaleMessageHover(oldIdx, newIdx int) int {
	if m.hover == nil || m.hover.id == "" {
		return -1
	}
	hoveredIdx, ok := messageIndexFromZone(m.hover.id)
	if !ok {
		return -1
	}
	m.hover.id = ""
	m.hover.replyKeyIdx = -1
	m.hover.reactKeyIdx = -1
	m.hover.expandBtnIdx = -1
	m.hover.reactionMsgIdx = -1
	m.hover.reactionIdx = -1
	if hoveredIdx == oldIdx || hoveredIdx == newIdx {
		return -1
	}
	return hoveredIdx
}

// refreshViewportFullScrollTo is refreshViewportScrollTo's full-re-render
// counterpart, for callers where every message's offset may have shifted but
// the viewport's scroll position is still meaningful relative to the new
// content (e.g. expanding/collapsing a long message, or jumping to a reply
// still inside the currently loaded window) so the incremental
// refreshViewportSelection patch — which assumes only oldIdx/msgIdx's own
// lines changed — cannot be used.
func (m *Model) refreshViewportFullScrollTo(msgIdx int) {
	m.refreshViewport()
	m.applyScrollMargin(msgIdx)
}

// refreshViewportFullScrollToCentered is refreshViewportFullScrollTo's
// counterpart for a HistoryWindowMsg reload, where the entire loaded window
// is replaced by an unrelated one anchored elsewhere in history —
// applyScrollMargin's "top" (the viewport's pre-reload YOffset) carries no
// relationship to the new content, so reusing it as a scroll-off margin
// check landed the anchor at an arbitrary position (observed: right at the
// bottom edge after paging up to load older history), which in turn made
// scrolledPastFirstPage flicker as the button's show/hide condition was
// evaluated against that arbitrary landing spot. Centering the anchor
// instead is independent of any pre-reload state, so it's deterministic.
func (m *Model) refreshViewportFullScrollToCentered(msgIdx int) {
	m.refreshViewport()
	if msgIdx < 0 || msgIdx >= len(m.msgOffsets) {
		return
	}
	height := m.viewport.Height()
	if height <= 0 {
		return
	}
	start := m.msgOffsets[msgIdx]
	m.viewport.SetYOffset(max(0, start-height/2))
}

// applyScrollMargin is the scrolloff logic shared by
// refreshViewportScrollTo/refreshViewportFullScrollTo — see
// refreshViewportScrollTo's doc comment.
func (m *Model) applyScrollMargin(msgIdx int) {
	if msgIdx < 0 || msgIdx >= len(m.msgOffsets) {
		return
	}

	start := m.msgOffsets[msgIdx]
	end := len(m.viewportLines) - 1
	if msgIdx+1 < len(m.msgOffsets) {
		end = m.msgOffsets[msgIdx+1] - 1
	}

	height := m.viewport.Height()
	if height <= 0 {
		return
	}
	margin := min(height/3, (height-1)/2)
	top := m.viewport.YOffset()

	switch {
	case start < top+margin:
		m.viewport.SetYOffset(max(0, start-margin))
	case end > top+height-1-margin:
		m.viewport.SetYOffset(end - height + 1 + margin)
	}
}

// msgIndexAtOffset returns the index of the topmost message at or above the
// given viewport line offset, used to keep message selection in sync after
// free-scrolling (paging) through the viewport.
func (m Model) msgIndexAtOffset(yOffset int) int {
	idx := 0
	for i, off := range m.msgOffsets {
		if off > yOffset {
			break
		}
		idx = i
	}
	return idx
}

// visibleMessageCount returns how many messages currently have at least one
// line on screen, given the viewport's current scroll position — used to
// size a "half page" jump in message-count terms rather than raw line count.
// Sizing by lines instead would jump by however many messages happen to fit
// in half the pane's height, which balloons on chats with multi-line
// messages (attachments, replies, reactions) until it feels like a full-page
// jump instead of a half one.
func (m Model) visibleMessageCount() int {
	height := m.viewport.Height()
	if len(m.msgOffsets) == 0 || height <= 0 {
		return 0
	}
	top := m.viewport.YOffset()
	bottom := top + height - 1
	return m.msgIndexAtOffset(bottom) - m.msgIndexAtOffset(top) + 1
}
