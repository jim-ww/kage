package modal

import (
	"strings"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/zone"
)

// Drawer is a body drawn into cells, rather than laid out from its View.
type Drawer interface {
	// Rows is how many rows the body takes; its View is never asked for.
	Rows() int
	// Draw draws the body's rows from first on into r.
	Draw(r draw.Region, first int)
}

// drawerOf is body as a Drawer, nil if it's laid out from its View.
func drawerOf(body Component) Drawer {
	switch b := body.(type) {
	case *Menu:
		return menuDrawer{b}
	case *Text:
		return textDrawer{b}
	case *Columns:
		return textDrawer{b.Text}
	case *Tabs:
		return tabsDrawer{b}
	case *Confirm:
		if lines, ok := b.lines(); ok {
			return confirmDrawer{b, lines}
		}
	case Drawer:
		return b
	}
	return nil
}

// Draw draws the top modal into r, the space modals are shown in, centred
// in it as View lays it out. Its body is laid out from View's lines, each
// starting in base: what unstyled text at the start of a line has.
//
// A dialog opened from a screen shows over it: the screen is drawn first.
func (s *Stack[H]) Draw(r draw.Region, base draw.Style) {
	if s.Top() == nil {
		return
	}
	if i := s.screenBelow(); i >= 0 {
		saved, hover := s.modals, s.hoverHint
		s.modals, s.hoverHint = saved[:i+1], -1
		s.sizeTop()
		s.drawTop(r, base)
		// The dialog keeps its size: it's decided when it's shown.
		s.modals, s.hoverHint = saved, hover
	}
	s.drawTop(r, base)
}

// screenBelow is the index of the topmost screen under the top modal, -1
// for none or when the top is one.
func (s *Stack[H]) screenBelow() int {
	if s.screen() {
		return -1
	}
	for i := len(s.modals) - 2; i >= 0; i-- {
		if s.modals[i].Fill {
			return i
		}
	}
	return -1
}

// drawTop draws the top modal.
func (s *Stack[H]) drawTop(r draw.Region, base draw.Style) {
	top := s.Top()
	st := s.styles()
	width := top.width
	cols, _ := s.chrome()
	inner := max(1, width-cols)

	drawer := drawerOf(top.Body)
	native := drawer != nil
	var body []string
	rows := 0
	if native {
		rows = drawer.Rows()
		if rows > s.bodyHeight() {
			rows = max(0, min(rows, top.scroll+s.bodyHeight())-top.scroll)
		}
	} else {
		if view := s.bodyView(top.Body); view != "" {
			body = strings.Split(view, "\n")
		}
		if len(body) > s.bodyHeight() {
			end := min(len(body), top.scroll+s.bodyHeight())
			body = body[top.scroll:end]
		}
		rows = len(body)
	}
	bodyRows := rows
	if top.Fill {
		bodyRows = max(rows, s.bodyHeight())
	}
	title := s.titleRow(top, inner)
	hintList, kept := s.hints(top)
	hintWidth := inner
	if s.bordered() {
		hintWidth = inner - 2
	}
	hints := s.hintRow(hintList, kept, max(1, hintWidth))

	height := bodyRows + 2
	// Centred in the stack's size as sty.Place does, at the corner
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
		if s.Mark != nil {
			draw.BlitMarked(lr, s0, func(mx, my, id int) { s.Mark(lb.X+mx, lb.Y+my, id, at) })
		} else {
			draw.Blit(lr, s0)
		}
		return w
	}
	if s.bordered() {
		border := draw.FromSty(st.Border)
		edge := func(y int, left, text, right string) {
			x := frame.Print(0, y, left+"─ ", border)
			x += line(x, y, text)
			fill := max(0, width-draw.Width(text)-5)
			frame.Print(x, y, " "+strings.Repeat("─", fill)+right, border)
		}
		edge(0, "╭", title, "╮")
		for i := range bodyRows {
			frame.Print(0, i+1, "│ ", border)
			frame.Print(2+inner, i+1, " │", border)
		}
		s.drawBody(frame.Sub(draw.Rect{X: 2, Y: 1, W: inner, H: bodyRows}), top, drawer, body, line, 2)
		edge(height-1, "╰", hints, "╯")
		return
	}
	x := s.margin()
	line(x, 0, padTo(title, inner))
	s.drawBody(frame.Sub(draw.Rect{X: x, Y: 1, W: inner, H: bodyRows}), top, drawer, body, line, x)
	line(x, height-1, padTo(hints, inner))
}

// drawBody draws the body into r: natively, or its lines padded to r's
// width.
func (s *Stack[H]) drawBody(r draw.Region, top *Modal[H], drawer Drawer, body []string, line func(x, y int, s0 string) int, x0 int) {
	w, h := r.Size()
	if drawer != nil {
		first := 0
		if drawer.Rows() > s.bodyHeight() {
			first = top.scroll
		}
		drawer.Draw(r, first)
		return
	}
	for i := range h {
		l := ""
		if i < len(body) {
			l = body[i]
		}
		line(x0, i+1, padTo(l, w))
	}
}
