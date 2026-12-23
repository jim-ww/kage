package ui

import "github.com/jim-ww/kage/ui/draw"

// drawFooter draws the key hints, one wrapped line per row, a column in
// from each side.
func (m Model) drawFooter(r draw.Region, lines []string) {
	st := draw.Style{Fg: draw.FromColor(m.styles.colors.time)}
	w, _ := r.Size()
	for i, line := range lines {
		r.Sub(draw.Rect{X: 1, Y: i, W: w - 2, H: 1}).Print(0, 0, line, st)
	}
}
