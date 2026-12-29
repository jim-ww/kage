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

	// The account bar: the account's presence, which sets its status, and
	// its name, which opens the account switcher. A second row says what's
	// wrong while the account isn't connected.
	open := m.selectedView == viewAccounts
	rest := draw.Style{Fg: draw.FromColor(colors.statusFg), Bg: draw.FromColor(colors.panelEdge)}
	row := rest
	if open {
		row = draw.Style{Fg: draw.FromColor(colors.borderA), Attrs: draw.Reverse}
	}
	bar := content.Sub(draw.Rect{W: scw, H: 1})
	bar.Fill(padStyle(row))

	nameX := 1
	if acct, ok := m.settingsAccount(); ok {
		glyph := accountGlyph(acct)
		// Never reversed with the bar: the glyph's colour is its meaning.
		base := rest
		bar.Sub(draw.Rect{W: 2, H: 1}).Fill(padStyle(base))
		if m.isHovered(zoneAccountBarStatus) {
			base = base.With(draw.Bold)
		}
		bar.PrintANSI(1, 0, glyph, base)
		m.setZone(zoneAccountBarStatus, content, draw.Rect{W: 2, H: 1})
		nameX = 3
	}
	nameWidth := max(0, scw-1-nameX)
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
	m.drawActionRows(content.Sub(draw.Rect{Y: h - actionRowsHeight, W: scw, H: actionRowsHeight}))
	switch {
	case m.selectedView == viewAccounts:
		// Above the action rows, which cover a list too long.
		m.drawAccountAvatars(content.Sub(draw.Rect{Y: barHeight, W: scw, H: max(0, h-barHeight-actionRowsHeight)}))
	case len(m.chats.Items()) > 0:
		m.drawChatListAvatars(bodyRegion)
	}
}

// drawChatStatus draws the chat column's top row: the chat list toggle,
// then the chat's name and status, centred, which open its page.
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
	base := draw.Style{Attrs: draw.Bold}
	if m.isHovered(zoneChatStatusBar) {
		// It opens the chat's page.
		base.Underline = draw.UnderlineSingle
	}
	status.Sub(draw.Rect{X: 1 + (inner-lw)/2, W: lw, H: 1}).PrintANSI(0, 0, label, base)
	m.setZone(zoneChatStatusBar, r, draw.Rect{X: btnWidth + 1 + (inner-lw)/2, W: lw, H: 1})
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
		text := "no accounts"
		if m.loadingAccounts() {
			text = "loading..."
		}
		r.Print(0, 0, ansi.Truncate(text, w, "…"), row.With(draw.Bold))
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

// drawActionRows draws the sidebar's foot, under the chat list: + New chat
// and ⚙ Settings, one row each, label left and key right as a menu shows
// them - the one place each is offered. New chat's row is blank in the
// account switcher, which ends with Add account.
func (m Model) drawActionRows(r draw.Region) {
	colors := m.styles.colors
	w, _ := r.Size()
	r.Fill(draw.Style{})
	keySt := fg(colors.accentCyan).With(draw.Bold)
	row := func(y int, zoneID, label, key string) {
		st := fg(colors.textMuted)
		if m.isHovered(zoneID) {
			st = fg(colors.accentCyan)
		}
		inner := max(0, w-2)
		keyW := draw.Width(key)
		text := ansi.Truncate(label, max(1, inner-keyW-1), "…")
		line := r.Sub(draw.Rect{X: 1, Y: y, W: inner, H: 1})
		line.Print(0, 0, text, st)
		line.Print(max(0, inner-keyW), 0, key, keySt)
		m.setZone(zoneID, r, draw.Rect{Y: y, W: w, H: 1})
	}
	gear := "⚙ "
	if !m.icons {
		gear = ""
	}
	if _, ok := m.settingsAccount(); ok && m.selectedView != viewAccounts {
		row(0, zoneNewChatRow, "+ New chat", caretKey(shortestKey(m.keys.NewChat)))
	}
	row(1, zoneSettingsButton, gear+"Settings", caretKey(shortestKey(m.keys.AccountMenu)))
}

// accountGlyph is an account's presence as shown: offline while it isn't
// connected, whatever status it's set to.
func accountGlyph(a Account) string {
	if a.Connecting || a.ConnectError != "" {
		return presenceGlyph(PresenceOffline)
	}
	return presenceGlyph(a.Status)
}
