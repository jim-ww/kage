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

// drawSidebar draws the sidebar into r: the account bar, body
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

	// The account bar: the account's presence, which sets its status; its
	// name, which opens the account switcher; the settings button. A
	// second row says what's wrong while the account isn't connected.
	open := m.selectedView == viewAccounts
	row := draw.Style{Fg: draw.FromColor(colors.statusFg), Bg: draw.FromColor(colors.panelEdge)}
	if open {
		row = draw.Style{Fg: draw.FromColor(colors.borderA), Attrs: draw.Reverse}
	}
	bar := content.Sub(draw.Rect{W: scw, H: 1})
	bar.Fill(padStyle(row))

	btnLabel := " ⚙ "
	if !m.icons {
		btnLabel = " [s] "
	}
	btnWidth := draw.Width(btnLabel)
	btn := row
	if m.isHovered(zoneSettingsButton) {
		btn.Fg = draw.FromColor(colors.accentCyan)
		btn = btn.With(draw.Bold)
	}
	bar.Print(max(0, scw-btnWidth), 0, btnLabel, btn)
	m.setZone(zoneSettingsButton, content, draw.Rect{X: max(0, scw-btnWidth), W: btnWidth, H: 1})

	nameX := 1
	if acct, ok := m.settingsAccount(); ok {
		glyph := accountGlyph(acct)
		base := row
		if m.isHovered(zoneAccountBarStatus) {
			base = base.With(draw.Bold)
		}
		bar.PrintANSI(1, 0, glyph, base)
		m.setZone(zoneAccountBarStatus, content, draw.Rect{W: 2, H: 1})
		nameX = 3
	}
	nameWidth := max(0, scw-btnWidth-nameX)
	m.drawAccountBarName(bar.Sub(draw.Rect{X: nameX, W: nameWidth, H: 1}), row, open)
	m.setZone(zoneAccountBarName, content, draw.Rect{X: nameX - 1, W: nameWidth + 1, H: 1})

	if trouble := m.accountBarTrouble(); trouble != "" {
		st := fg(colors.textMuted)
		if m.isHovered(zoneAccountBarTrouble) {
			st = fg(colors.accentCyan)
		}
		content.Sub(draw.Rect{X: 1, Y: 1, W: max(0, scw-2), H: 1}).Print(0, 0, ansi.Truncate(trouble, max(1, scw-2), "…"), st)
		m.setZone(zoneAccountBarTrouble, content, draw.Rect{Y: 1, W: scw, H: 1})
	}

	// The body, from its string, its zones found where it lands.
	barHeight := m.accountBarHeight()
	bodyRegion := content.Sub(draw.Rect{Y: barHeight, W: scw, H: max(0, h-barHeight)})
	at := bodyRegion.Bounds()
	if scanned := m.zone.ScanAt(body, at.X, at.Y); m.lastFrame != nil {
		m.lastFrame.blits.Blit(bodyRegion, scanned)
	} else {
		draw.Blit(bodyRegion, scanned)
	}
	if m.selectedView != viewAccounts {
		m.drawNewChatRow(content.Sub(draw.Rect{Y: h - newChatRowHeight, W: scw, H: newChatRowHeight}))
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
// the switcher's caret, with the other accounts' unread messages counted
// on it: what waits behind the switcher.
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
	count := ""
	if n := m.otherAccountsUnread(); n > 0 {
		count = strconv.Itoa(n)
	}
	tail := draw.Width(count) + draw.Width(caret)
	name := "accounts"
	if acct, ok := m.settingsAccount(); ok {
		name = acct.DisplayName()
	}
	nameSt := row.With(draw.Bold)
	if m.isHovered(zoneAccountBarName) && !open {
		nameSt.Fg = draw.FromColor(m.styles.colors.accentCyan)
	}
	name = ansi.Truncate(name, max(1, w-tail-1), "…")
	r.Print(0, 0, name, nameSt)
	x := max(draw.Width(name)+1, w-tail)
	if count != "" {
		st := row.With(draw.Bold)
		if !open {
			st = draw.Style{Fg: draw.FromColor(m.styles.colors.accentCyan), Attrs: draw.Reverse | draw.Bold}
		}
		x += r.Print(x, 0, count+caret, st)
		return
	}
	r.Print(x, 0, caret, row)
}

// drawNewChatRow draws the chat list's foot: how a chat is started, as the
// account switcher ends with how an account is added.
func (m Model) drawNewChatRow(r draw.Region) {
	if _, ok := m.settingsAccount(); !ok {
		return
	}
	st := fg(m.styles.colors.textMuted)
	if m.isHovered(zoneNewChatRow) {
		st = fg(m.styles.colors.accentCyan)
	}
	w, _ := r.Size()
	r.Fill(draw.Style{})
	r.Print(1, 0, ansi.Truncate("+ New chat", max(1, w-2), "…"), st)
	m.setZone(zoneNewChatRow, r, draw.Rect{W: w, H: 1})
}

// accountGlyph is an account's presence as shown: offline while it isn't
// connected, whatever status it's set to.
func accountGlyph(a Account) string {
	if a.Connecting || a.ConnectError != "" {
		return presenceGlyph(PresenceOffline)
	}
	return presenceGlyph(a.Status)
}
