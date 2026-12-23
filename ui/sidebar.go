package ui

import (
	"image/color"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/zone"
)

// padStyle is how sty paints a style's padding: its colours and
// reverse video, not its text attributes.
func padStyle(st draw.Style) draw.Style {
	st.Attrs &= draw.Reverse
	st.Underline = draw.UnderlineNone
	st.URL = ""
	return st
}

// setZone records zone id over the rect of r at rect (r's coordinates).
func (m Model) setZone(id string, r draw.Region, rect draw.Rect) {
	at := r.Bounds()
	if rect.W <= 0 || rect.H <= 0 {
		return
	}
	m.zone.Set(id, zone.ZoneInfo{StartX: at.X + rect.X, StartY: at.Y + rect.Y, EndX: at.X + rect.X + rect.W - 1, EndY: at.Y + rect.Y + rect.H - 1})
}

func fg(c color.Color) draw.Style { return draw.Style{Fg: draw.FromColor(c)} }

// drawSidebar draws the sidebar into r: the account bar's two rows, body
// (the chat or accounts list, a string until it's drawn natively) below,
// and the border on the right.
func (m Model) drawSidebar(r draw.Region, body string) {
	colors := m.styles.colors
	sw, h := r.Size()
	scw := max(0, sw-1)
	r.Fill(fg(colors.themFg))
	border := colors.borderD
	if m.selectedView == viewChats || m.selectedView == viewAccounts {
		border = colors.borderA
	}
	for y := 0; y < h; y++ {
		r.Set(sw-1, y, "│", 1, fg(border))
	}
	m.setZone(zonePaneSidebar, r, draw.Rect{W: sw, H: h})
	content := r.Sub(draw.Rect{W: scw, H: h})

	// The account bar's name row: the account's name, then its menu
	// button.
	open := m.selectedView == viewAccounts
	hovered := m.isHovered(zoneAccountBarName)
	row := draw.Style{Fg: draw.FromColor(colors.statusFg), Bg: draw.FromColor(colors.panelEdge)}
	switch {
	case open:
		row = draw.Style{Fg: draw.FromColor(colors.borderA), Attrs: draw.Reverse}
	case hovered:
		row.Fg = draw.FromColor(colors.accentCyan)
	}
	btnLabel := " ⋯ "
	if !m.icons {
		btnLabel = " ... "
	}
	btnWidth := draw.Width(btnLabel)
	nameWidth := max(1, scw-btnWidth)
	name, status := m.renderAccountBar(nameWidth, scw, hovered, open)
	nameRow := content.Sub(draw.Rect{W: nameWidth, H: 1})
	nameRow.Fill(padStyle(row))
	nameRow.Sub(draw.Rect{X: 1, W: nameWidth - 2, H: 1}).PrintANSI(0, 0, name, row.With(draw.Bold))
	m.setZone(zoneAccountBarName, content, draw.Rect{W: nameWidth, H: 1})
	btn := row
	if m.isHovered(zoneAccountMenuButton) {
		btn.Fg = draw.FromColor(colors.accentCyan)
		btn = btn.With(draw.Bold)
	}
	btnRegion := content.Sub(draw.Rect{X: nameWidth, W: btnWidth, H: 1})
	btnRegion.Print(0, 0, btnLabel, btn)
	m.setZone(zoneAccountMenuButton, content, draw.Rect{X: nameWidth, W: btnWidth, H: 1})

	// The status row: the storage password button while the accounts panel
	// is open, then the account's status, right-aligned.
	statusX := 0
	if open {
		label := "[k]"
		if m.icons {
			label = "🔑"
		}
		key := draw.Style{Fg: draw.FromColor(colors.themFg), Bg: draw.FromColor(colors.buttonBg)}
		if m.isHovered(zoneStoragePasswordButton) {
			key = key.With(draw.Reverse)
		}
		keyWidth := draw.Width(label) + 2
		content.Sub(draw.Rect{Y: 1, W: keyWidth, H: 1}).Fill(padStyle(key))
		content.Sub(draw.Rect{X: 1, Y: 1, W: keyWidth - 2, H: 1}).Print(0, 0, label, key)
		m.setZone(zoneStoragePasswordButton, content, draw.Rect{Y: 1, W: keyWidth, H: 1})
		statusX = keyWidth
	}
	statusFg := colors.textMuted
	if m.isHovered(zoneAccountBarStatus) {
		statusFg = colors.accentCyan
	}
	statusWidth := max(1, scw-statusX)
	statusRow := content.Sub(draw.Rect{X: statusX, Y: 1, W: statusWidth, H: 1})
	textWidth := min(draw.Width(status), max(0, statusWidth-2))
	statusRow.Sub(draw.Rect{X: max(1, statusWidth-1-textWidth), W: textWidth, H: 1}).PrintANSI(0, 0, status, fg(statusFg).With(draw.Bold))
	m.setZone(zoneAccountBarStatus, content, draw.Rect{X: statusX, Y: 1, W: statusWidth, H: 1})

	// The body, from its string, its zones found where it lands.
	bodyRegion := content.Sub(draw.Rect{Y: sidebarStatusHeight, W: scw, H: max(0, h-sidebarStatusHeight)})
	at := bodyRegion.Bounds()
	if scanned := m.zone.ScanAt(body, at.X, at.Y); m.lastFrame != nil {
		m.lastFrame.blits.Blit(bodyRegion, scanned)
	} else {
		draw.Blit(bodyRegion, scanned)
	}
	if m.selectedView != viewAccounts && len(m.chats.Items()) > 0 {
		m.drawChatListAvatars(bodyRegion)
	}
}

// drawChatStatus draws the chat column's top row: the chat list toggle,
// then the chat's name and status, centred.
func (m Model) drawChatStatus(r draw.Region) {
	w, _ := r.Size()
	accent := draw.FromColor(m.styles.colors.accentCyan)
	icon := " ◧ "
	// In narrow mode the list is hidden whenever the chat shows.
	if m.sidebarHidden || m.narrow() {
		icon = " ◨ "
	}
	btnWidth := draw.Width(icon) + 2
	btn := r.Sub(draw.Rect{W: btnWidth, H: 1})
	btn.Fill(draw.Style{Fg: accent, Attrs: draw.Reverse})
	btn.Print(1, 0, icon, draw.Style{Fg: accent, Attrs: draw.Reverse | draw.Bold})
	m.setZone(zoneToggleSidebar, r, draw.Rect{W: btnWidth, H: 1})

	statusWidth := max(0, w-btnWidth)
	label := m.renderChatStatusBar(statusWidth)
	inner := max(0, statusWidth-2)
	lw := min(draw.Width(label), inner)
	status := r.Sub(draw.Rect{X: btnWidth, W: statusWidth, H: 1})
	status.Sub(draw.Rect{X: 1 + (inner-lw)/2, W: lw, H: 1}).PrintANSI(0, 0, label, draw.Style{Attrs: draw.Bold})
	m.setZone(zoneChatStatusBar, r, draw.Rect{X: btnWidth, W: statusWidth, H: 1})
}
