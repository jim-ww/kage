package ui

import (
	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/sty"
)

// drawFooter draws the key hints on one row, a column in from each side:
// what works in the focused view from the left, as many as fit, and the
// settings and help keys pinned to the right. Each is its label with its
// key accented (see modal.KeyLabel).
func (m Model) drawFooter(r draw.Region) {
	w, _ := r.Size()
	colors := m.styles.colors
	keySt := sty.NewStyle().Foreground(colors.accentCyan).Bold(true)
	labelSt := sty.NewStyle().Foreground(colors.time)
	entries, pinned := m.keys.footerEntries(m.selectedView, len(m.pendingAttachments) > 0, m.sidebarWidth() > 0)
	inner := max(0, w-2)
	right, rw := renderHints(pinned, keySt, labelSt, inner)
	left, _ := renderHints(entries, keySt, labelSt, max(0, inner-rw-len(hintSep)*2))
	row := r.Sub(draw.Rect{X: 1, W: inner, H: 1})
	row.PrintANSI(0, 0, left, draw.Style{})
	row.PrintANSI(max(0, inner-rw), 0, right, draw.Style{})
}
