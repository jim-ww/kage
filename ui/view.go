package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jim-ww/kage/ui/ansi"
	"github.com/jim-ww/kage/ui/runtime"
	"github.com/jim-ww/kage/ui/sty"

	"github.com/jim-ww/kage/ui/cells"
	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/modal"
	"github.com/jim-ww/kage/ui/zone"
)

// lastFrame is Model.lastFrame.
type lastFrame struct {
	grid *draw.Grid
	// images are the frame's previews drawn in pixels; spots, where their
	// markers landed while it was drawn.
	images []runtime.Image
	spots  []imageSpot
	// blits keeps the layout of the texts drawn unchanged frame after
	// frame (the frame's own, the sidebar's).
	blits draw.BlitCache
	// sidebarKey and sidebarBox memoize the sidebar's box around its list.
	sidebarKey string
	sidebarW   int
	sidebarH   int
	sidebarBox string
	// reuse is set by an Update that changed nothing the frame shows, for
	// the frame right after it.
	reuse bool
}

// Frame is the screen as cells: drawn again, or the last frame when the
// Update before changed nothing it shows.
func (m *Model) Frame() *draw.Grid {
	defer logSlowFrame("view", nil, time.Now())
	f := m.lastFrame
	if f == nil {
		return m.drawFrame()
	}
	if f.reuse && f.grid != nil {
		f.reuse = false
		return f.grid
	}
	m.drawFrameOver(f)
	if m.hoverStill() {
		m.drawFrameOver(f)
	}
	return f.grid
}

// drawFrameOver draws the whole screen into f.
func (m Model) drawFrameOver(f *lastFrame) {
	// The last frame's cells are drawn over: the loop only ever shows the
	// latest frame.
	f.spots = f.spots[:0]
	f.grid, f.reuse = m.drawFrameInto(f.grid), false
	f.images = nil
	if len(f.spots) > 0 && m.lock == nil {
		f.images = frameImages(f.grid, f.spots)
	}
}

// View is the screen as lines of styled text.
func (m Model) View() string { return m.Frame().ANSI() }

// sidebarBox is the sidebar's box around its list, as sidebarInner lays
// it out, memoized: the list rarely changes from one frame to the next.
func (m Model) sidebarBox(width, height int, list string) string {
	f := m.lastFrame
	if f == nil {
		return m.styles.sidebarInner(width, height, list)
	}
	if f.sidebarBox == "" || f.sidebarW != width || f.sidebarH != height || f.sidebarKey != list {
		f.sidebarBox = m.styles.sidebarInner(width, height, list)
		f.sidebarKey, f.sidebarW, f.sidebarH = list, width, height
	}
	return f.sidebarBox
}

// drawFrame draws the whole screen.
func (m Model) drawFrame() *draw.Grid { return m.drawFrameInto(nil) }

// drawFrameInto draws the whole screen into g's cells (a new grid if g is
// nil), returning the grid drawn.
func (m Model) drawFrameInto(g *draw.Grid) *draw.Grid {
	var out *draw.Grid
	m.modals.Frame(func() { out = m.drawFrameModals(g) })
	return out
}

// drawFrameModals is drawFrameInto, within the modals' frame.
func (m Model) drawFrameModals(g *draw.Grid) *draw.Grid {
	if m.width == 0 {
		g := draw.NewGrid(len("loading..."), 1)
		g.Region().Print(0, 0, "loading...", draw.Style{})
		return g
	}

	if m.lock != nil {
		return m.drawLock(g)
	}

	colors := m.styles.colors
	sw := m.sidebarWidth()
	scw := m.sidebarContentWidth()

	// ── Sidebar: drawn below, into the rows left blank for it ─────────────
	sidebarBody := m.chatListBody()
	switch {
	case m.selectedView == viewAccounts:
		sidebarBody = m.renderAccountsList(scw)
	case m.loadingAccounts():
		sidebarBody = m.styles.accountNormal.Render("loading chats...")
	case len(m.chats.Items()) == 0 && m.currentAccountConnecting():
		sidebarBody = m.styles.accountNormal.Render("connecting...")
	}
	sidebarList := sidebarBody
	if m.selectedView != viewAccounts && !m.scrollbarDisabled {
		sidebarList = m.withChatListScrollbar(sidebarBody)
	}
	// Laid out as the old box did, which wraps a line too long and grows
	// past its height rather than cut anything.
	sidebarInner := m.sidebarBox(scw, max(0, m.height-m.accountBarHeight()), sidebarList)
	sidebarRows := m.accountBarHeight() + strings.Count(sidebarInner, "\n") + 1
	sidebar := ""
	if sw > 0 {
		sidebar = strings.TrimSuffix(strings.Repeat(strings.Repeat(" ", sw)+"\n", sidebarRows), "\n")
	}

	chatArea := ""
	if m.chatAreaWidth() > 0 {
		chatArea = m.renderChatArea(colors)
	}

	mainRow := joinHorizontal(sidebar, chatArea)
	footerLines := []string{""} // one row, drawn below
	rootRows := []string{mainRow}
	if m.callBarActive() {
		// A real, fixed layout row (not the toast overlay below) — only
		// present at all while a call is active, so idle layout is exactly
		// as before this existed. Reserved in updateSizes (callBarHeight).
		rootRows = append(rootRows, "") // drawn below
	}
	// The footer's rows, drawn below.
	rootRows = append(rootRows, "", strings.Repeat("\n", len(footerLines)-1))
	root := m.styles.rootView(joinVertical(rootRows...))

	rendered := m.zone.Scan(root)
	// The frame is cells from here on: what isn't drawn into them natively
	// yet is laid out from its string.
	height := m.termHeight
	if height <= 0 { // no size yet: as tall as the frame
		height = strings.Count(rendered, "\n") + 1
	}
	frame := g
	if frame == nil {
		frame = &draw.Grid{}
	}
	frame.Reset(m.width, height)
	screen := frame.Region()
	if m.lastFrame != nil {
		m.lastFrame.blits.Blit(screen, rendered)
	} else {
		draw.BlitOnBlank(screen, rendered)
	}
	if sw > 0 {
		m.drawSidebar(screen.Sub(draw.Rect{W: sw, H: sidebarRows}), sidebarInner)
	}
	if cw := m.chatAreaWidth(); cw > 0 {
		top, _ := m.modalArea()
		if top > 0 {
			m.drawChatStatus(screen.Sub(draw.Rect{X: sw, W: cw, H: 1}))
		}
		if m.modals.Open() {
			// At the left edge, unstyled text starts in the root's colour,
			// as every line of the frame string did; past the sidebar,
			// its last reset has dropped it.
			var base draw.Style
			if sw == 0 {
				base = fg(colors.themFg)
			}
			rows := strings.Count(m.modals.View(), "\n") + 1
			if f := m.lastFrame; f != nil && sixelOn.Load() {
				m.modals.Mark = func(x, y, id int, frame draw.Rect) {
					f.spots = append(f.spots, imageSpot{x: x, y: y, id: id, area: frame})
				}
			}
			m.modals.Draw(screen.Sub(draw.Rect{X: sw, Y: top, W: cw, H: rows}), base)
			m.modals.Mark = nil
		} else {
			rows := strings.Count(m.viewportFrame(), "\n") + 1
			m.drawViewport(screen.Sub(draw.Rect{X: sw, Y: chatStatusHeight, W: cw, H: rows}))
		}
	}
	frameRows := strings.Count(rendered, "\n") + 1
	footerY := frameRows - len(footerLines)
	m.drawFooter(screen.Sub(draw.Rect{Y: footerY, W: m.width, H: len(footerLines)}))
	if m.callBarActive() {
		m.drawCallBar(screen.Sub(draw.Rect{Y: footerY - footerMarginTop - callBarHeight, W: m.width, H: callBarHeight}))
	}
	var toastLines []string
	if transferLines := m.renderTransferLines(); len(transferLines) > 0 {
		toastLines = transferLines
	} else if m.noticeText != "" {
		toastLines = append(toastLines, m.noticeText)
	}
	if len(toastLines) > 0 {
		toast := m.styles.noticeToast(m.width, strings.Join(toastLines, "\n"))
		// Above the compose box, which a transfer would otherwise cover
		// for as long as it runs.
		bottom := m.height - toastMarginBottom
		if z := m.zone.Get(zonePaneInput); !z.IsZero() {
			bottom = z.StartY
		}
		const marginRight = 2
		w := cells.BlockWidth(toast)
		x := max(0, cells.BlockWidth(rendered)-w-marginRight)
		y := max(0, bottom-strings.Count(toast, "\n")-1)
		blitAt(screen, toast, x, y, w)
	}
	if popup, x, y, ok := m.renderDeviceHoverPopup(); ok {
		blitAt(screen, popup, x, y, cells.BlockWidth(popup))
	}

	return frame
}

// chatListCacheEntry memoizes m.chats.View()'s output against a key built
// from its inputs — see chatListBody.
type chatListCacheEntry struct {
	key  string
	body string
}

// chatListBody returns the rendered chat list, reusing the previous frame's
// when nothing it draws from changed, so renderSidebar's cache doesn't need
// it rendered. The key is the Chat fields, cheaper than the rendered rows,
// compared in full (see TestChatListKeyCoversEverythingRendered).
func (m Model) chatListBody() string {
	c := m.chatListViewCache
	if c == nil {
		return m.chats.View()
	}
	key := m.chatListViewKey()
	if c.key == key {
		return c.body
	}
	body := m.chats.View()
	c.key, c.body = key, body
	return body
}

// chatListViewKey encodes everything the chat list's rendering varies on:
// the list's own geometry/cursor/paging/filter state, which row the
// pointer is over (zoneChatListDelegate.Render reads it), and the fields
// of each visible Chat that Title/Description are derived from.
func (m Model) chatListViewKey() string {
	var sb strings.Builder
	items := m.chats.VisibleItems()
	sb.Grow(64 * (len(items) + 1))
	// The hovered chat row, not the hover ID, which changes over messages.
	hoveredChat := -1
	if i, ok := chatIndexFromZone(m.hover.id); ok {
		hoveredChat = i
	}
	fmt.Fprintf(&sb, "%d|%d|%d|%d|%d|%d|%s|%d\x00",
		m.chats.Width(), m.chats.Height(), m.chats.Index(),
		m.chats.Paginator.Page, m.chats.Paginator.TotalPages,
		m.chats.FilterState(), m.chats.FilterValue(), hoveredChat)
	for _, it := range items {
		chat, ok := it.(Chat)
		if !ok {
			// Not a Chat, so its rendering isn't described by the fields
			// below — fall back to a key that never matches.
			fmt.Fprintf(&sb, "?%s\x00", it.FilterValue())
			continue
		}
		fmt.Fprintf(&sb, "%s\x01%s\x01%s\x01%d\x01%d\x01%t\x01%t\x01%t\x01%t\x01%t\x01%t\x01%t\x01%s\x01%t\x00",
			chat.Name, chat.Address, chat.LastMessage, chat.Presence, chat.Unread, chat.Pinned, chat.Muted, chat.Blocked, chat.BlockedLocally, chat.BlockedDomain,
			chat.Room, chat.Joined, chat.JoinError, chat.SubscriptionRequest)
	}
	return sb.String()
}

// viewportFrameCacheEntry is every input of the framed message viewport
// (see renderViewportFrame), compared like sidebarCacheEntry.
type viewportFrameCacheEntry struct {
	width, height int
	content       string
	rendered      string
}

// renderViewportFrame frames rendered viewport content, reusing the previous
// frame's when its inputs are the same.
func (m Model) renderViewportFrame(want viewportFrameCacheEntry) string {
	c := m.viewportFrameCache
	if c.width == want.width && c.height == want.height && c.content == want.content {
		return c.rendered
	}
	// The viewport already sizes its view; when that's the frame's size,
	// sty's sizing passes would only re-scan it unchanged (see
	// TestViewportFramePresizedMatchesSizedRender).
	if m.viewport.Width() == want.width && m.viewport.Height() == want.height {
		want.rendered = m.styles.viewportFramePresized(want.content)
	} else {
		want.rendered = m.styles.viewportFrame(want.width, want.height, m.styles.viewportContent(want.width, want.height, want.content))
	}
	*c = want
	return want.rendered
}

// renderChatArea builds the chat column: status bar, messages, input.
// Only called when chatAreaWidth() > 0.
func (m Model) renderChatArea(colors uiColors) string {
	// ── Input box ──────────────────────────────────────────────────────────
	inputBorder := colors.borderD
	if m.selectedView == viewChat {
		inputBorder = colors.accentCyan
	}

	inputWidth := m.chatAreaWidth() - 2
	inputLine := m.styles.inputInnerBox(m.inputFieldWidth(), m.zone.Mark(zoneInputTextarea, m.input.View()))
	if m.mouseEnabled {
		attachBtn := m.zone.Mark(zoneAttachButton, m.styles.renderAttachButton(m.icons, m.isHovered(zoneAttachButton)))
		sendBtn := m.zone.Mark(zoneSendButton, m.styles.renderSendButton(m.isHovered(zoneSendButton)))
		inputLine = joinHorizontal(inputLine, attachBtn, strings.Repeat(" ", buttonGap), sendBtn)
	}
	var inputRows []string
	if hint := m.inputHint(); hint != "" {
		inputRows = append(inputRows, m.styles.inputInnerBox(inputWidth, hint))
	}
	if row := m.renderPendingAttachments(inputWidth); row != "" {
		inputRows = append(inputRows, m.styles.inputInnerBox(inputWidth, row))
	}
	inputRows = append(inputRows, inputLine)
	inputInner := strings.Join(inputRows, "\n")

	inputBox := m.zone.Mark(zonePaneInput, m.styles.inputContainer(inputBorder, inputInner))

	// ── Viewport / popup ───────────────────────────────────────────────────
	var viewportArea string
	switch {
	case m.modals.Open():
		// Drawn later (modals.Draw), into a block the size its string took.
		viewportArea = blankBlock(m.modals.View())
	default:
		// Drawn later (drawViewport), into its rows left blank here.
		frame := m.viewportFrame()
		rows := strings.Count(frame, "\n") + 1
		// As wide as the frame came out; see drawViewport.
		line := strings.Repeat(" ", max(m.messageAreaWidth(), cells.BlockWidth(frame))+m.scrollbarWidth())
		viewportArea = strings.TrimSuffix(strings.Repeat(line+"\n", rows), "\n")
	}

	if top, _ := m.modalArea(); top == 0 {
		// A screen takes the status row.
		return joinVertical(viewportArea, inputBox)
	}
	// The status row, drawn later (drawChatStatus).
	return joinVertical(strings.Repeat(" ", m.chatAreaWidth()), viewportArea, inputBox)
}

// drawCallBar draws the call bar's one row: status, then buttons, the
// least important dropped when narrow (fitCallBarButtons) - the menu last.
func (m Model) drawCallBar(r draw.Region) {
	if m.call == nil {
		return
	}
	width, _ := r.Size()
	accent := draw.FromColor(m.styles.colors.accentCyan)
	// The padding either side isn't bold; what's between is.
	r.Fill(draw.Style{Fg: accent, Attrs: draw.Reverse})
	bar := draw.Style{Fg: accent, Attrs: draw.Reverse | draw.Bold}
	inner := max(0, width-2) // the bar's own horizontal padding
	buttonsWidth := func(bs []callBarButton) int {
		w := 0
		for i, b := range bs {
			if i > 0 {
				w++
			}
			w += draw.Width("[" + b.label + "]")
		}
		return w
	}
	buttons := fitCallBarButtons(m.callBarButtons(), inner, buttonsWidth)
	btnsWidth := buttonsWidth(buttons)
	room := inner
	if btnsWidth > 0 {
		room -= btnsWidth + 1
	}
	status := ansi.Truncate(m.callStatus(), max(0, room), "…")
	content := r.Sub(draw.Rect{X: 1, W: inner, H: 1})
	content.Fill(bar)
	content.Print(0, 0, status, bar)
	x := max(draw.Width(status), inner-btnsWidth)
	at := r.Bounds()
	for i, b := range buttons {
		if i > 0 {
			x++
		}
		st := bar
		if m.isHovered(b.zone) {
			st.Attrs &^= draw.Reverse
		}
		w := content.Print(x, 0, "["+b.label+"]", st)
		if w > 0 {
			m.zone.Set(b.zone, zone.ZoneInfo{StartX: at.X + 1 + x, StartY: at.Y, EndX: at.X + x + w, EndY: at.Y})
		}
		x += w
	}
}

// blankBlock is spaces in the shape of rendered s: as many lines, as wide.
func blankBlock(s string) string {
	line := strings.Repeat(" ", cells.BlockWidth(s))
	return strings.TrimSuffix(strings.Repeat(line+"\n", strings.Count(s, "\n")+1), "\n")
}

// viewportFrame is the messages' visible lines, framed to the message
// area.
func (m Model) viewportFrame() string {
	return m.renderViewportFrame(viewportFrameCacheEntry{
		width:   m.messageAreaWidth(),
		height:  m.popupAreaHeight(),
		content: m.viewport.View(),
	})
}

// drawViewport draws the messages into r: their lines (strings until
// they're drawn natively, their zones scanned where they land), the
// scrollbar right of them, and the jump-to-latest button over them when
// scrolled up.
func (m Model) drawViewport(r draw.Region) {
	w, h := r.Size()
	frame := m.viewportFrame()
	// As wide as the lines came out: the old layout measured a tab as no
	// columns where sty renders four spaces, so tab-indented code
	// widens the frame and pushes the scrollbar out of sight. Kept for
	// now; see TCELL_PLAN.md's known bugs.
	frameWidth := max(m.messageAreaWidth(), cells.BlockWidth(frame))
	lines := r.Sub(draw.Rect{W: frameWidth, H: h})
	at := lines.Bounds()
	if f := m.lastFrame; f != nil && sixelOn.Load() {
		area := r.Bounds()
		draw.BlitMarked(lines, m.zone.ScanAt(frame, at.X, at.Y), func(x, y, id int) {
			f.spots = append(f.spots, imageSpot{x: at.X + x, y: at.Y + y, id: id, area: area})
		})
	} else {
		draw.Blit(lines, m.zone.ScanAt(frame, at.X, at.Y))
	}
	if !m.scrollbarDisabled && frameWidth < w {
		start, end, ok := m.scrollbarThumb(m.popupAreaHeight())
		if d := m.scrollDrag; ok && d != nil && d.pending {
			// Held where it's dragged until that part of history loads.
			size := end - start
			start = clamp(d.row, 0, m.popupAreaHeight()-size)
			end = start + size
		}
		for y := start; ok && y < end; y++ {
			r.Set(frameWidth, y, "┃", 1, fg(m.styles.colors.textMuted))
		}
	}
	// To the scrollbar's column, wherever it fell: scrollbarTrack finds it
	// at the zone's right edge.
	m.setZone(zonePaneViewport, r, draw.Rect{W: frameWidth + m.scrollbarWidth(), H: h})
	if m.currentChatIndex() >= 0 && m.scrolledPastFirstPage() {
		label := "↓ jump to latest"
		if key := caretKey(shortestKey(m.keys.JumpLatest)); key != "" {
			label += " " + key
		}
		st := draw.Style{Fg: draw.FromColor(m.styles.colors.themFg), Bg: draw.FromColor(m.styles.colors.buttonBg), Attrs: draw.Faint}
		if m.isHovered(zoneJumpToBottom) {
			st.Attrs = draw.Reverse
		}
		bw := draw.Width(label) + 2
		// Centred on the frame as wide as it came out.
		btn := r.Sub(draw.Rect{X: max(0, (frameWidth+m.scrollbarWidth()-bw)/2), Y: max(0, h-1-1), W: bw, H: 1})
		btn.Fill(padStyle(st))
		btn.Print(1, 0, label, st)
		at := btn.Bounds()
		m.zone.Set(zoneJumpToBottom, zone.ZoneInfo{StartX: at.X, StartY: at.Y, EndX: at.X + at.W - 1, EndY: at.Y})
	}
}

// toastMarginBottom is how many rows off the bottom of the screen a toast
// ends when there's no compose box to end above.
const toastMarginBottom = 2

// blitAt draws content, width columns wide, over r at (x, y).
func blitAt(r draw.Region, content string, x, y, width int) {
	draw.Blit(r.Sub(draw.Rect{X: x, Y: y, W: width, H: strings.Count(content, "\n") + 1}), content)
}

// renderDeviceHoverPopup builds the hovered chat's online devices box, laid
// over the frame. ok is false with nothing to show, or while a menu, screen
// or prompt is open: laid over everything, it would cover them.
func (m Model) renderDeviceHoverPopup() (popup string, x, y int, ok bool) {
	if m.modals.Open() || m.hover == nil || m.hover.devicesID == "" || m.hover.id != m.hover.devicesID {
		return "", 0, 0, false
	}
	idx, isChatZone := chatIndexFromZone(m.hover.devicesID)
	if !isChatZone {
		return "", 0, 0, false
	}
	chat, isChat := m.listChat(idx)
	if !isChat {
		return "", 0, 0, false
	}

	var lines []string
	switch {
	case len(chat.Resources) > 0:
		lines = make([]string, len(chat.Resources))
		for i, r := range chat.Resources {
			name := r.Name
			if name == "" {
				name = resourceDisplayName(r.Resource)
			}
			lines[i] = deviceGlyph(r.Presence) + " " + name
		}
	case chat.Presence == PresenceOffline:
		lines = []string{deviceGlyph(PresenceOffline) + " offline"}
	default:
		// Roster says this contact is online/away/etc but no per-resource
		// presence has arrived (e.g. a resource-less presence stanza) —
		// fall back to the aggregate presence rather than showing nothing.
		lines = []string{deviceGlyph(chat.Presence) + " " + presenceLabel(chat.Presence)}
	}

	z := m.zone.Get(m.hover.devicesID)
	if z.IsZero() {
		return "", 0, 0, false
	}

	// No background: the styled text inside has none, and would show
	// patches of the terminal's.
	box := sty.NewStyle().
		Border(sty.RoundedBorder()).
		BorderForeground(m.styles.colors.accentCyan).
		Padding(0, 1)
	popup = box.Render(strings.Join(lines, "\n"))

	x = z.EndX + 1
	if popupWidth := cells.BlockWidth(popup); x+popupWidth > m.width {
		x = max(0, m.width-popupWidth)
	}
	y = z.StartY
	if popupHeight := len(lines) + 2; y+popupHeight > m.height {
		y = max(0, m.height-popupHeight)
	}
	return popup, x, y, true
}

// encryptionLabel describes a message's wire-level encryption state for the
// info popup: which mechanism (OMEMO/GPG) encrypted it, or that it went
// unencrypted.
func encryptionLabel(msg Message) string {
	if !msg.Encrypted {
		return "None (plaintext)"
	}
	switch msg.EncMethod {
	case "omemo-v1":
		return "OMEMO (v1)"
	case "omemo-v2":
		return "OMEMO (v2)"
	case "omemo":
		return "OMEMO"
	case "gpg":
		return "GPG"
	default:
		return "Yes"
	}
}

// untrustedSender is what marks a message with an UntrustedKey in the chat,
// and its info's line on it, naming the screen to decide on.
func untrustedSender(msg Message) (badge, info string) {
	theirs, ours := "Verify their devices", verifyOwnDevices
	badge, info = "unconfirmed device", "Device"
	if msg.EncMethod == "gpg" {
		theirs, ours = "Verify their OpenPGP keys", verifyOwnOpenPGPKeys
		badge, info = "unconfirmed key", "Key"
	}
	where := theirs
	if msg.IsMe {
		where = ours + " in the settings"
	}
	return badge, info + ": waiting for you to trust it (see " + where + ")"
}

// infoLines is the message-info modal's content for the selected message:
// each attachment's line copies its URL when acted on.
func (m Model) infoLines() []modal.Line {
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) {
		return nil
	}
	msg := msgs[m.selectedMsg]

	from := msg.Author
	if msg.IsMe {
		from = msg.Author + " (you)"
	}
	lines := []modal.Line{
		{Text: fmt.Sprintf("From:  %s", from)},
		{Text: fmt.Sprintf("Sent:  %s", msg.SentAt.Format("2006-01-02 15:04:05"))},
		{Text: fmt.Sprintf("Length: %d chars", len([]rune(msg.Content)))},
		{Text: fmt.Sprintf("Encryption: %s", encryptionLabel(msg))},
	}
	if msg.UntrustedKey != "" {
		_, info := untrustedSender(msg)
		lines = append(lines, modal.Line{Text: info})
	}
	if replyIdx := messageIndexByID(msgs, msg.ReplyToID); replyIdx >= 0 {
		lines = append(lines, modal.Line{Text: fmt.Sprintf("Reply to: %s", m.replyPreview(replyIdx, msgs))})
	}
	chat, _ := m.currentChat()
	for i, a := range msg.Attachments {
		label := "Attachment:"
		if len(msg.Attachments) > 1 {
			label = fmt.Sprintf("Attachment %d:", i+1)
		}
		lines = append(lines,
			modal.Line{Text: label + " " + a, Value: a},
			modal.Line{Text: "  Size: " + m.attachmentSizeLabel(a, chat.Address)})
	}
	if msg.Retracted {
		// The chat view hides deleted content, but we never actually erase
		// it locally — the info modal is where the original stays visible.
		lines = append(lines, modal.Line{Text: "Deleted: yes (original content below)"}, modal.Line{Text: fmt.Sprintf("Content: %s", msg.Content)})
	}
	return lines
}

// infoModalID finds the open message-info modal, to refresh it as the
// attachment sizes it shows arrive.
const infoModalID = "msg-info"

// openHelp lists every keybinding by view, in as many columns as fit.
func (m *Model) openHelp() Cmd {
	var sections []modal.Section
	for _, section := range m.keys.helpSections() {
		var lines []string
		for _, e := range section.Entries {
			if key := shortestKey(e.binding); key != "" {
				lines = append(lines, fmt.Sprintf("%-11s %s", caretKey(key), e.desc))
			}
		}
		sections = append(sections, modal.Section{Title: section.Title, Lines: lines})
	}
	body := modal.NewColumns(sections...)
	body.TitleStyle = sty.NewStyle().Bold(true).Foreground(m.styles.colors.accentCyan)
	// As wide as its columns, however many the height makes - not capped
	// at a dialog's width.
	return m.openModal(&modal.Modal[*Model]{Title: "Help", Body: body, MaxWidth: 1 << 16})
}

// renderAccountsList is the account switcher, shown in the chat list's
// place: two rows per account like a chat's - its name, then its unread
// messages and status - and a row to add one. With no room for all of them
// it's a page, saying which. The highlighted row has the chat list's bar;
// the account in use is bold.
func (m Model) renderAccountsList(width int) string {
	colors := m.styles.colors
	barStyle := sty.NewStyle().Foreground(colors.borderA)
	title := sty.NewStyle().Foreground(colors.themFg)
	desc := sty.NewStyle().Foreground(colors.textMuted)
	unread := sty.NewStyle().Foreground(colors.accentCyan).Bold(true)
	hover := sty.NewStyle().Foreground(colors.accentCyan)
	// Room for the avatars, drawn over it (drawAccountAvatars).
	avatar := strings.Repeat(" ", rowAvatarSpace())
	textWidth := max(1, width-3-len(avatar)) // the bar or a space, the glyph, a space
	edge := func(highlighted bool) string {
		if highlighted {
			return barStyle.Render("│")
		}
		return " "
	}

	var rows []string
	page, before := m.accountPage()
	for _, i := range page {
		account := m.accounts[i]
		e := edge(i == m.accountCursor)
		nameStyle := title
		if i == m.currentAccount {
			nameStyle = nameStyle.Bold(true)
		}
		if m.isHovered(zoneAccountRow(i)) {
			nameStyle = hover.Bold(i == m.currentAccount)
		}
		name := ansi.Truncate(account.NameWithJID(), textWidth, "…")
		status := account.StatusText()
		if account.ConnectError != "" {
			status += ": " + account.ConnectError
		}
		line2 := desc.Render(ansi.Truncate(status, textWidth, "…"))
		if n := m.accountUnread(i); n > 0 {
			count := "(" + strconv.Itoa(n) + ") "
			line2 = unread.Render(count) + desc.Render(ansi.Truncate(status, max(1, textWidth-cells.BlockWidth(count)), "…"))
		}
		row := e + avatar + accountGlyph(account) + " " + nameStyle.Render(name) + "\n" + e + avatar + "  " + line2
		rows = append(rows, m.zone.Mark(zoneAccountRow(i), padLinesToWidth(row, width)))
	}
	addStyle := desc
	if m.accountCursor >= len(m.accounts) || m.isHovered(zoneAddAccountRow) {
		addStyle = hover
	}
	add := edge(m.accountCursor >= len(m.accounts)) + addStyle.Render(ansi.Truncate("+ Add account", max(1, width-1), "…"))
	if all := len(m.activeAccounts()); len(page) < all {
		rows = append(rows, desc.Render(ansi.Truncate(fmt.Sprintf(" %d-%d of %d", before+1, before+len(page), all), width, "…")))
	} else if all*rowAvatarRows+1 < m.chatListHeight() {
		rows = append(rows, "")
	}
	rows = append(rows, m.zone.Mark(zoneAddAccountRow, padLinesToWidth(add, width)))
	return strings.Join(rows, "\n")
}

// inputHint renders the line shown above the input box while editing a
// message or replying to one; empty otherwise. Clickable to cancel (see
// zoneReplyHintCancel in mouse.go).
func (m Model) inputHint() string {
	msgs := m.currentMessages()
	if !m.editingMsg.empty() {
		if idx := m.editingMsg.index(msgs); idx >= 0 {
			hint := m.styles.renderEditHint(previewText(MessagePreviewContent(msgs[idx]), previewLen))
			return m.zone.Mark(zoneReplyHintCancel, hint)
		}
	}
	if !m.replyTo.empty() {
		if idx := m.replyTo.index(msgs); idx >= 0 {
			orig := msgs[idx]
			hint := m.styles.renderReplyHint(orig.Author, previewText(MessagePreviewContent(orig), previewLen))
			return m.zone.Mark(zoneReplyHintCancel, hint)
		}
		if m.replyTo.id != "" {
			hint := m.styles.renderReplyHint(m.replyQuote.author, previewText(m.replyQuote.preview, previewLen))
			return m.zone.Mark(zoneReplyHintCancel, hint)
		}
	}
	return ""
}

// renderPendingAttachments renders the staged files, each removed by a
// click; the selected one bracketed.
func (m Model) renderPendingAttachments(width int) string {
	if len(m.pendingAttachments) == 0 {
		return ""
	}
	chips := make([]string, len(m.pendingAttachments))
	for i, a := range m.pendingAttachments {
		icon := attachmentIcon(a.name, m.icons)
		chip := m.styles.renderAttachmentChip(icon, a.name, i == m.selectedAttachment, m.isHovered(zoneAttachmentRemove(i)))
		chips[i] = m.zone.Mark(zoneAttachmentRemove(i), chip)
	}
	return ansi.Truncate(strings.Join(chips, "  "), max(1, width), "…")
}

// chatStatusLabel is the status bar's headline text: who the chat is with,
// plus whatever transient state (typing, history sync) is worth saying
// alongside it.
func (m Model) chatStatusLabel(chat Chat) string {
	label := chat.Name
	switch {
	case chat.Address != "" && chat.Address != chat.Name:
		label = fmt.Sprintf("%s <%s>", chat.Name, chat.Address)
	case chat.Address != "":
		label = chat.Address
	case strings.HasPrefix(chat.Name, "#"):
		label = chat.Name
	}
	switch {
	case chat.Blocked:
		label += " · blocked"
	case chat.BlockedLocally:
		label += " · blocked in kage only"
	case chat.BlockedDomain:
		label += " · " + chatDomain(chat.Address) + " blocked"
	}
	if chat.SubscriptionRequest {
		hint := "chat menu"
		if keys := m.keys.ChatMenu.Keys(); len(keys) > 0 {
			hint += ": " + keys[0]
		}
		label += " · " + subscriptionRequestLabel + " (" + hint + ")"
	}
	if chat.Room {
		label += " · " + roomStatus(chat)
	}
	if chat.PrivateRoom != "" {
		label += " · " + m.privateStatus(chat)
	}
	if chat.Typing {
		label += " · typing..."
	}
	if typing := typingLabel(chat.TypingNicks); typing != "" {
		label += " · " + typing
	}
	if m.currentAccount >= 0 && m.currentAccount < len(m.accounts) && m.accounts[m.currentAccount].SyncingHistory {
		label += " · syncing history..."
	}
	return label
}

func (m Model) renderChatStatusBar(width int) string {
	chat, ok := m.currentChat()
	if !ok {
		return ""
	}

	label := m.chatStatusLabel(chat)
	// Colored here: the glyph's reset would cut off an outer color.
	label = m.styles.messageNickMe.Render(label)

	return ansi.Truncate(label, max(1, width-2), "…")
}
