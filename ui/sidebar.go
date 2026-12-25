package ui

import (
	"image/color"
	"strconv"

	"github.com/jim-ww/kage/ui/ansi"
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

	// The account bar's name row: the account's name, which opens the
	// account switcher, then the settings button.
	open := m.selectedView == viewAccounts
	hovered := m.isHovered(zoneAccountBarName)
	row := draw.Style{Fg: draw.FromColor(colors.statusFg), Bg: draw.FromColor(colors.panelEdge)}
	switch {
	case open:
		row = draw.Style{Fg: draw.FromColor(colors.borderA), Attrs: draw.Reverse}
	case hovered:
		row.Fg = draw.FromColor(colors.accentCyan)
	}
	btnLabel := " ⚙ "
	if !m.icons {
		btnLabel = " [s] "
	}
	btnWidth := draw.Width(btnLabel)
	nameWidth := max(1, scw-btnWidth)
	nameRow := content.Sub(draw.Rect{W: nameWidth, H: 1})
	nameRow.Fill(padStyle(row))
	m.drawAccountBarName(nameRow.Sub(draw.Rect{X: 1, W: max(0, nameWidth-2), H: 1}), row, open)
	m.setZone(zoneAccountBarName, content, draw.Rect{W: nameWidth, H: 1})
	btn := row
	if m.isHovered(zoneSettingsButton) {
		btn.Fg = draw.FromColor(colors.accentCyan)
		btn = btn.With(draw.Bold)
	}
	btnRegion := content.Sub(draw.Rect{X: nameWidth, W: btnWidth, H: 1})
	btnRegion.Print(0, 0, btnLabel, btn)
	m.setZone(zoneSettingsButton, content, draw.Rect{X: nameWidth, W: btnWidth, H: 1})

	// The status row: the account's status, right-aligned.
	status := m.accountBarStatus(scw)
	statusFg := colors.textMuted
	if m.isHovered(zoneAccountBarStatus) {
		statusFg = colors.accentCyan
	}
	statusRow := content.Sub(draw.Rect{Y: 1, W: scw, H: 1})
	textWidth := min(draw.Width(status), max(0, scw-2))
	statusRow.Sub(draw.Rect{X: max(1, scw-1-textWidth), W: textWidth, H: 1}).PrintANSI(0, 0, status, fg(statusFg).With(draw.Bold))
	m.setZone(zoneAccountBarStatus, content, draw.Rect{Y: 1, W: scw, H: 1})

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
// the chat's name and status, centred, and its settings button.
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

	// The chat's settings button, at the other end.
	gearWidth := 0
	if _, ok := m.currentChat(); ok {
		gear := " ⚙ "
		if !m.icons {
			gear = " [s] "
		}
		gearWidth = draw.Width(gear)
		st := draw.Style{Fg: draw.FromColor(m.styles.colors.textMuted)}
		if m.isHovered(zoneChatSettingsButton) {
			st = draw.Style{Fg: accent, Attrs: draw.Bold}
		}
		r.Print(w-gearWidth, 0, gear, st)
		m.setZone(zoneChatSettingsButton, r, draw.Rect{X: w - gearWidth, W: gearWidth, H: 1})
	}

	statusWidth := max(0, w-btnWidth-gearWidth)
	label := m.renderChatStatusBar(statusWidth)
	inner := max(0, statusWidth-2)
	lw := min(draw.Width(label), inner)
	status := r.Sub(draw.Rect{X: btnWidth, W: statusWidth, H: 1})
	status.Sub(draw.Rect{X: 1 + (inner-lw)/2, W: lw, H: 1}).PrintANSI(0, 0, label, draw.Style{Attrs: draw.Bold})
	m.setZone(zoneChatStatusBar, r, draw.Rect{X: btnWidth, W: statusWidth, H: 1})
}

// drawAccountBarName draws the account's name into r, then, right-aligned,
// how many unread messages the other accounts have and the switcher's
// caret: every part of it opens the switcher.
func (m Model) drawAccountBarName(r draw.Region, row draw.Style, open bool) {
	w, _ := r.Size()
	if w <= 0 {
		return
	}
	if len(m.accounts) == 0 {
		r.Print(0, 0, ansi.Truncate("no accounts", w, "…"), row.With(draw.Bold))
		return
	}
	caret := "▾"
	if open {
		caret = "▴"
	}
	tail := draw.Width(caret)
	badge := ""
	if n := m.otherAccountsUnread(); n > 0 {
		badge = "(" + strconv.Itoa(n) + ")"
		tail += draw.Width(badge) + 1
	}
	name := "accounts"
	if acct, ok := m.settingsAccount(); ok {
		name = acct.DisplayName()
	}
	name = ansi.Truncate(name, max(1, w-tail-1), "…")
	r.Print(0, 0, name, row.With(draw.Bold))
	x := max(draw.Width(name)+1, w-tail)
	if badge != "" {
		st := row.With(draw.Bold)
		if !open {
			st.Fg = draw.FromColor(m.styles.colors.accentCyan)
		}
		x += r.Print(x, 0, badge, st) + 1
	}
	r.Print(x, 0, caret, row)
}

// accountBarStatus is the account bar's status row: the current account's
// status and presence.
func (m Model) accountBarStatus(width int) string {
	acct, ok := m.settingsAccount()
	if !ok {
		return ""
	}
	return ansi.Truncate(acct.StatusText()+" "+presenceGlyph(acct.Status), max(1, width-2), "…")
}
