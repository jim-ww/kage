package modal

import (
	"strings"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/zone"
)

// Draw draws the top modal into r, the space modals are shown in, centred
// in it as View lays it out. Its body is laid out from View's lines, each
// starting in base: what unstyled text at the start of a line has.
func (s *Stack[H]) Draw(r draw.Region, base draw.Style) {
	top := s.Top()
	if top == nil {
		return
	}
	st := s.styles()
	width := top.width
	cols, _ := s.chrome()
	inner := max(1, width-cols)

	var body []string
	if view := top.Body.View(); view != "" {
		body = strings.Split(view, "\n")
	}
	if len(body) > s.bodyHeight() {
		end := min(len(body), top.scroll+s.bodyHeight())
		body = body[top.scroll:end]
	}
	for top.Fill && len(body) < s.bodyHeight() {
		body = append(body, "")
	}
	title := st.Title.Render(truncate(top.Title, max(1, inner-2)))
	hintList, kept := s.hints(top)
	hintWidth := inner
	if s.bordered() {
		hintWidth = inner - 2
	}
	hints := s.hintRow(hintList, kept, max(1, hintWidth))

	height := len(body) + 2
	// Centred in the stack's size as lipgloss.Place does, at the corner
	// when it doesn't fit.
	x0, y0 := max(0, (s.width-width)/2), max(0, (s.height-height)/2)
	frame := r.Sub(draw.Rect{X: x0, Y: y0, W: width, H: height})
	at := frame.Bounds()
	if s.Zone != nil {
		s.Zone.Set(s.frameID(), zone.ZoneInfo{StartX: at.X, StartY: at.Y, EndX: at.X + width - 1, EndY: at.Y + height - 1})
	}
	// line blits a rendered line at row y, from column x, its zones found
	// where it lands.
	line := func(x, y int, s0 string) int {
		w := draw.Width(s0)
		lr := frame.Sub(draw.Rect{X: x, Y: y, W: w, H: 1})
		lb := lr.Bounds()
		if s.Zone != nil {
			s0 = s.Zone.ScanAt(s0, lb.X, lb.Y)
		}
		if x == 0 {
			s0 = draw.SGR(base) + s0
		}
		draw.Blit(lr, s0)
		return w
	}
	if s.bordered() {
		border := draw.FromLipgloss(st.Border)
		edge := func(y int, left, text, right string) {
			x := frame.Print(0, y, left+"─ ", border)
			x += line(x, y, text)
			fill := max(0, width-draw.Width(text)-5)
			frame.Print(x, y, " "+strings.Repeat("─", fill)+right, border)
		}
		edge(0, "╭", title, "╮")
		for i, l := range body {
			x := frame.Print(0, i+1, "│ ", border)
			line(x, i+1, padTo(l, inner))
			frame.Print(x+inner, i+1, " │", border)
		}
		edge(height-1, "╰", hints, "╯")
		return
	}
	line(0, 0, padTo(title, inner))
	for i, l := range body {
		line(0, i+1, padTo(l, inner))
	}
	line(0, height-1, padTo(hints, inner))
}
