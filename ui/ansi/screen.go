package ansi

import (
	"bytes"
	"image/color"
	"strconv"
	"strings"
)

// Text attributes, as cells carry them.
const (
	AttrBold uint16 = 1 << iota
	AttrFaint
	AttrItalic
	AttrBlink
	AttrRapidBlink
	AttrReverse
	AttrConceal
	AttrStrikethrough
)

// Pen is the colours and attributes text is drawn with.
type Pen struct {
	Fg, Bg, UL color.Color
	Attrs      uint16
	Underline  UnderlineStyle
}

// Cell is one cell of laid-out text. A wide grapheme sits in its first
// cell with its Width; the cells it covers after that have Width 0.
type Cell struct {
	Text  string
	Width int
	Pen   Pen
	URL   string
}

var emptyCell = Cell{Text: " ", Width: 1}

// Param is a CSI parameter: its value, whether it's missing, and whether
// a sub-parameter (':') follows.
type Param struct {
	V       int
	Missing bool
	More    bool
}

// Value is p's value, def when missing.
func (p Param) Value(def int) int {
	if p.Missing {
		return def
	}
	return p.V
}

// csiParams is the parameters, prefix, intermediate and final byte of CSI
// sequence seq, collected as x/ansi's parser does.
func csiParams(seq string) (params []Param, prefix, intermed, final byte) {
	i := 1
	if seq[0] == ESC {
		i = 2
	}
	const maxParams = 32
	cur := Param{Missing: true}
	seen := false
	for ; i < len(seq); i++ {
		c := seq[i]
		switch {
		case c >= '<' && c <= '?':
			prefix = c
		case c >= '0' && c <= '9':
			if len(params) < maxParams {
				if cur.Missing {
					cur.Missing, cur.V = false, 0
				}
				cur.V = cur.V*10 + int(c-'0')
			}
		case c == ';' || c == ':':
			if len(params) < maxParams {
				if c == ':' {
					cur.More = true
				}
				params = append(params, cur)
				cur = Param{Missing: true}
				seen = true
			}
		case c >= ' ' && c <= '/':
			intermed = c
		case c >= '@' && c <= '~':
			final = c
		}
	}
	if len(params) < maxParams && (seen || !cur.Missing) {
		params = append(params, cur)
	}
	return params, prefix, intermed, final
}

// ReadStyle applies SGR parameters to pen.
func ReadStyle(params []Param, pen *Pen) {
	if len(params) == 0 {
		*pen = Pen{}
		return
	}
	get := func(i int) (int, bool, bool) {
		if i >= len(params) {
			return 0, false, false
		}
		return params[i].Value(0), params[i].More, true
	}
	for i := 0; i < len(params); i++ {
		param, more, _ := get(i)
		switch param {
		case 0:
			*pen = Pen{}
		case 1:
			pen.Attrs |= AttrBold
		case 2:
			pen.Attrs |= AttrFaint
		case 3:
			pen.Attrs |= AttrItalic
		case 4:
			next, _, ok := get(i + 1)
			if more && ok {
				if next >= 0 && next <= 5 {
					i++
					pen.Underline = UnderlineStyle(next)
				}
			} else {
				pen.Underline = UnderlineSingle
			}
		case 5:
			pen.Attrs |= AttrBlink
		case 6:
			pen.Attrs |= AttrRapidBlink
		case 7:
			pen.Attrs |= AttrReverse
		case 8:
			pen.Attrs |= AttrConceal
		case 9:
			pen.Attrs |= AttrStrikethrough
		case 22:
			pen.Attrs &^= AttrBold | AttrFaint
		case 23:
			pen.Attrs &^= AttrItalic
		case 24:
			pen.Underline = UnderlineNone
		case 25:
			pen.Attrs &^= AttrBlink | AttrRapidBlink
		case 27:
			pen.Attrs &^= AttrReverse
		case 28:
			pen.Attrs &^= AttrConceal
		case 29:
			pen.Attrs &^= AttrStrikethrough
		case 30, 31, 32, 33, 34, 35, 36, 37:
			pen.Fg = BasicColor(param - 30)
		case 38, 48, 58:
			var c color.Color
			if n := ReadStyleColor(params[i:], &c); n > 0 {
				switch param {
				case 38:
					pen.Fg = c
				case 48:
					pen.Bg = c
				case 58:
					pen.UL = c
				}
				i += n - 1
			}
		case 39:
			pen.Fg = nil
		case 40, 41, 42, 43, 44, 45, 46, 47:
			pen.Bg = BasicColor(param - 40)
		case 49:
			pen.Bg = nil
		case 59:
			pen.UL = nil
		case 90, 91, 92, 93, 94, 95, 96, 97:
			pen.Fg = BasicColor(8 + param - 90)
		case 100, 101, 102, 103, 104, 105, 106, 107:
			pen.Bg = BasicColor(8 + param - 100)
		}
	}
}

// ReadStyleColor reads the colour of an extended colour SGR parameter
// (38, 48, 58) at params[0]: the parameters it took (0 for none) and the
// colour, in ITU T.416 colon form or the legacy semicolon one.
func ReadStyleColor(params []Param, co *color.Color) int {
	if len(params) < 2 {
		return 0
	}
	s, p := params[0], params[1]
	n := 2
	more := func(i int) bool { return params[i].More }
	val := func(i int) int { return params[i].Value(0) }
	values := func() (p1, p2, p3, p4 int) {
		switch {
		case s.More && p.More && len(params) > 8 && more(2) && more(3) && more(4) && more(5) && more(6) && more(7):
			n += 7
			return val(3), val(4), val(5), val(6)
		case s.More && p.More && len(params) > 7 && more(2) && more(3) && more(4) && more(5) && more(6):
			n += 6
			return val(3), val(4), val(5), val(6)
		case s.More && p.More && len(params) > 6 && more(2) && more(3) && more(4) && more(5):
			n += 5
			return val(3), val(4), val(5), val(6)
		case s.More && p.More && len(params) > 5 && more(2) && more(3) && more(4) && !more(5):
			n += 4
			return val(3), val(4), val(5), -1
		case s.More && p.More && p.Value(0) == 2 && more(2) && more(3) && !more(4):
			fallthrough
		case !s.More && !p.More && p.Value(0) == 2 && !more(2) && !more(3) && !more(4):
			n += 3
			return val(2), val(3), val(4), -1
		}
		return -1, -1, -1, -1
	}
	switch p.Value(0) {
	case 0:
		return 2
	case 1:
		*co = color.Transparent
		return 2
	case 2:
		if len(params) < 5 {
			return 0
		}
		r, g, b, _ := values()
		if r == -1 || g == -1 || b == -1 {
			return 0
		}
		*co = color.RGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 0xff}
		return n
	case 3:
		if len(params) < 5 {
			return 0
		}
		c, m, y, _ := values()
		if c == -1 || m == -1 || y == -1 {
			return 0
		}
		*co = color.CMYK{C: uint8(c), M: uint8(m), Y: uint8(y)}
		return n
	case 4:
		if len(params) < 6 {
			return 0
		}
		c, m, y, k := values()
		if c == -1 || m == -1 || y == -1 || k == -1 {
			return 0
		}
		*co = color.CMYK{C: uint8(c), M: uint8(m), Y: uint8(y), K: uint8(k)}
		return n
	case 5:
		if len(params) < 3 {
			return 0
		}
		switch {
		case s.More && p.More && !more(2):
		case !s.More && !p.More && !more(2):
		default:
			return 0
		}
		*co = IndexedColor(val(2))
		return 3
	case 6:
		if len(params) < 6 {
			return 0
		}
		r, g, b, a := values()
		if r == -1 || g == -1 || b == -1 || a == -1 {
			return 0
		}
		*co = color.RGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: uint8(a)}
		return n
	}
	return 0
}

// oscData is an OSC sequence's data: what's between its introducer and
// terminator.
func oscData(seq string) string {
	i := 1
	if seq[0] == ESC {
		i = 2
	}
	end := len(seq)
	switch {
	case end > i && (seq[end-1] == BEL || seq[end-1] == ST):
		end--
	case end > i+1 && seq[end-2] == ESC && seq[end-1] == '\\':
		end -= 2
	}
	return seq[i:end]
}

// oscCmd is an OSC sequence's command number, -1 if none.
func oscCmd(data string) int {
	cmd := -1
	for i := 0; i < len(data); i++ {
		c := data[i]
		if c < '0' || c > '9' {
			if c != ';' {
				return -1
			}
			break
		}
		if cmd == -1 {
			cmd = 0
		}
		cmd = cmd*10 + int(c-'0')
	}
	return cmd
}

func hasApcPrefix(b string) bool {
	return len(b) > 0 && b[0] == APC || len(b) > 1 && b[0] == ESC && b[1] == '_'
}

func hasSosPrefix(b string) bool {
	return len(b) > 0 && b[0] == SOS || len(b) > 1 && b[0] == ESC && b[1] == 'X'
}

func hasPmPrefix(b string) bool {
	return len(b) > 0 && b[0] == PM || len(b) > 1 && b[0] == ESC && b[1] == '^'
}

func hasCsiPrefix(b string) bool {
	return len(b) > 0 && b[0] == CSI || len(b) > 1 && b[0] == ESC && b[1] == '['
}

// passThrough is a terminated string sequence a terminal passes along with
// the next cell.
func passThrough(seq string) bool {
	if !hasApcPrefix(seq) && !hasDcsPrefix(seq) && !hasSosPrefix(seq) && !hasPmPrefix(seq) {
		return false
	}
	n := len(seq)
	return n >= 2 && seq[n-1] == '\\' && seq[n-2] == ESC
}

// boxWidth is the widths of the box drawing and block elements
// (U+2500-U+259F), as their graphemes measure alone.
var boxWidth = func() (w [0xa0]int8) {
	for i := range w {
		w[i] = int8(dwOptions.String(string(rune(0x2500 + i))))
	}
	return w
}()

// boxRune is the box drawing or block element s starts with, if it does.
func boxRune(s string) (rune, bool) {
	// U+2500-U+259F: E2 94 80 - E2 96 9F.
	if len(s) < 3 || s[0] != 0xe2 || s[1] < 0x94 || s[1] > 0x96 || s[2] < 0x80 || s[2] > 0xbf {
		return 0, false
	}
	r := rune(s[1]-0x94)<<6 | rune(s[2]&0x3f) + 0x2500
	return r, r <= 0x259f
}

// nextCell is DecodeSequence, quicker for what can't join a grapheme with
// what follows: printable ASCII and box drawing or block elements, each
// followed by ASCII or another of those.
func nextCell(str string, state byte) (seq string, width, n int, newState byte) {
	if state == NormalState && len(str) > 0 {
		c := str[0]
		if c > 0x1f && c < 0x7f && (len(str) == 1 || str[1] < 0x80) {
			return str[:1], 1, 1, NormalState
		}
		if r, ok := boxRune(str); ok {
			if len(str) == 3 || str[3] < 0x80 {
				return str[:3], int(boxWidth[r-0x2500]), 3, NormalState
			}
			if _, ok := boxRune(str[3:]); ok {
				return str[:3], int(boxWidth[r-0x2500]), 3, NormalState
			}
		}
	}
	seq, width, n, newState = DecodeSequence(str, state)
	if n == 1 && seq[0] > 0x1f && seq[0] < 0x7f && len(str) > 1 && str[1] >= 0xc0 {
		if cluster, cw := FirstGraphemeCluster(str); len(cluster) > 1 {
			seq, width, n = cluster, cw, len(cluster)
		}
	}
	return seq, width, n, newState
}

// screen is a w×h grid of cells, written as a terminal writes them.
type screen struct {
	w, h  int
	cells []Cell
}

func (s *screen) at(x, y int) *Cell {
	if x < 0 || x >= s.w || y < 0 || y >= s.h {
		return nil
	}
	return &s.cells[y*s.w+x]
}

// set writes c at x, y: a wide cell it covers or overlaps is blanked, as
// is the rest of one cut by the right edge.
func (s *screen) set(x, y int, c *Cell) {
	if y < 0 || y >= s.h || x < 0 || x >= s.w {
		return
	}
	line := s.cells[y*s.w : (y+1)*s.w]
	if prev := line[x]; prev.Width > 1 {
		for j := 0; j < prev.Width && x+j < s.w; j++ {
			p := prev
			p.Text, p.Width = " ", 1
			line[x+j] = p
		}
	} else if prev.Width == 0 {
		for j := 1; x-j >= 0; j++ {
			wide := line[x-j]
			if ww := wide.Width; ww > 1 && j < ww {
				for k := range ww {
					p := wide
					p.Text, p.Width = " ", 1
					line[x-j+k] = p
				}
				break
			}
		}
	}
	if c == nil {
		line[x] = emptyCell
		return
	}
	cell := *c
	line[x] = cell
	if x+cell.Width > s.w {
		for i := 0; i < cell.Width && x+i < s.w; i++ {
			p := cell
			p.Text, p.Width = " ", 1
			line[x+i] = p
		}
		return
	}
	for j := 1; j < cell.Width && x+j < s.w; j++ {
		line[x+j] = Cell{}
	}
}

// Render lays styled text out on a w×h grid as a terminal would, from the
// corner, row-major: SGR colours and attributes, OSC 8 links, newlines;
// what falls past the right or bottom edge is dropped.
func Render(str string, w, h int) []Cell {
	s := &screen{w: w, h: h, cells: make([]Cell, w*h)}
	for i := range s.cells {
		s.cells[i] = emptyCell
	}
	if w <= 0 || h <= 0 {
		return s.cells
	}
	str = string(bytes.ReplaceAll([]byte(str), []byte("\r\n"), []byte("\n")))
	var (
		pen          Pen
		url          string
		state        byte
		x, y         int
		lastX, lastY = -1, -1
		pending      []byte
	)
	for len(str) > 0 {
		seq, width, n, newState := nextCell(str, state)
		switch {
		case width > 0:
			c := Cell{Text: seq, Width: width, Pen: pen, URL: url}
			if len(pending) > 0 {
				c.Text = string(append(pending, c.Text...))
				pending = pending[:0]
			}
			if x >= 0 && x < w && y >= 0 && y < h {
				s.set(x, y, &c)
				lastX, lastY = x, y
			}
			x += width
		case hasCsiPrefix(seq):
			if params, prefix, intermed, final := csiParams(seq); final == 'm' && prefix == 0 && intermed == 0 {
				ReadStyle(params, &pen)
			}
		case hasOscPrefix(seq):
			if data := oscData(seq); oscCmd(data) == 8 {
				parts := bytes.SplitN([]byte(data), []byte{';'}, 3)
				if len(parts) == 3 {
					url = string(parts[2])
				}
			}
		case seq == "\n":
			y++
			x = 0
		case seq == "\r":
			x = 0
		case len(seq) > 0 && seq[0] >= 0xc0:
			if lastX >= 0 {
				if prev := s.at(lastX, lastY); prev != nil {
					folded := *prev
					folded.Text += seq
					s.set(lastX, lastY, &folded)
				}
			}
		case passThrough(seq):
			pending = append(pending, seq...)
		}
		state = newState
		str = str[n:]
		if y >= h {
			break
		}
	}
	if len(pending) > 0 && lastX >= 0 {
		if prev := s.at(lastX, lastY); prev != nil {
			folded := *prev
			folded.Text += string(pending)
			s.set(lastX, lastY, &folded)
		}
	}
	return s.cells
}

// IsZero reports whether p is the terminal's default.
func (p Pen) IsZero() bool { return p == Pen{} }

// SGR is the sequence setting what p sets, on top of what's set already.
func (p Pen) SGR() string {
	var s Style
	for _, a := range []struct {
		bit  uint16
		code string
	}{{AttrBold, "1"}, {AttrFaint, "2"}, {AttrItalic, "3"}, {AttrBlink, "5"}, {AttrRapidBlink, "6"},
		{AttrReverse, "7"}, {AttrConceal, "8"}, {AttrStrikethrough, "9"}} {
		if p.Attrs&a.bit != 0 {
			s = append(s, a.code)
		}
	}
	if p.Underline != UnderlineNone {
		s = s.UnderlineStyle(p.Underline)
	}
	if p.Fg != nil {
		s = s.ForegroundColor(p.Fg)
	}
	if p.Bg != nil {
		s = s.BackgroundColor(p.Bg)
	}
	if p.UL != nil {
		s = s.UnderlineColor(p.UL)
	}
	return s.String()
}

// Tracker follows the pen and link styled text leaves open.
type Tracker struct {
	Pen Pen
	URL string
}

// Feed reads seq, as DecodeSequence split it.
func (t *Tracker) Feed(seq string) {
	switch {
	case hasCsiPrefix(seq):
		if params, prefix, intermed, final := csiParams(seq); final == 'm' && prefix == 0 && intermed == 0 {
			ReadStyle(params, &t.Pen)
		}
	case hasOscPrefix(seq):
		if data := oscData(seq); oscCmd(data) == 8 {
			parts := bytes.SplitN([]byte(data), []byte{';'}, 3)
			if len(parts) == 3 {
				t.URL = string(parts[2])
			}
		}
	}
}

// RenderFunc is Render for drawing straight onto a surface: it calls emit
// for each cell, in order, instead of filling a grid. A grapheme folded
// into the cell before it (a combining mark on its own) re-emits that cell;
// a wide grapheme cut by the right edge emits blanks in its style. It's
// Render's result on a surface that writes cells as Render's grid does,
// for text without carriage returns (overwriting what's drawn); with
// them, use Render.
func RenderFunc(str string, w, h int, emit func(x, y int, c Cell, pen int)) {
	RenderMarked(str, w, h, emit, nil)
}

// RenderMarked is RenderFunc, also calling mark with where each image
// marker (ImageMarker) inside the area lands.
func RenderMarked(str string, w, h int, emit func(x, y int, c Cell, pen int), mark func(x, y, id int)) {
	if w <= 0 || h <= 0 {
		return
	}
	var (
		pen          Pen
		url          string
		state        byte
		x, y         int
		last         Cell
		lastX, lastY = -1, -1
		pending      []byte
		// ver numbers pens and links: a cell's pen and URL are those of
		// the cells before it with the same number.
		ver, lastVer int
	)
	put := func(x, y int, c Cell, v int) {
		if x+c.Width > w {
			for i := 0; x+i < w; i++ {
				b := c
				b.Text, b.Width = " ", 1
				emit(x+i, y, b, v)
			}
			return
		}
		emit(x, y, c, v)
	}
	for len(str) > 0 {
		seq, width, n, newState := nextCell(str, state)
		switch {
		case width > 0:
			c := Cell{Text: seq, Width: width, Pen: pen, URL: url}
			if len(pending) > 0 {
				c.Text = string(append(pending, c.Text...))
				pending = pending[:0]
			}
			if x < w && y < h {
				put(x, y, c, ver)
				last, lastX, lastY, lastVer = c, x, y, ver
				if x+c.Width > w {
					// What's left of it is blanks now.
					last.Text, last.Width = " ", 1
				}
			}
			x += width
		case hasCsiPrefix(seq):
			if params, prefix, intermed, final := csiParams(seq); final == 'm' && prefix == 0 && intermed == 0 {
				ReadStyle(params, &pen)
				ver++
			} else if id, ok := parseImageMarker(seq); ok && mark != nil && x < w && y < h {
				mark(x, y, id)
			}
		case hasOscPrefix(seq):
			if data := oscData(seq); oscCmd(data) == 8 {
				parts := bytes.SplitN([]byte(data), []byte{';'}, 3)
				if len(parts) == 3 {
					url = string(parts[2])
					ver++
				}
			}
		case seq == "\n":
			y++
			x = 0
		case len(seq) > 0 && seq[0] >= 0xc0:
			if lastX >= 0 {
				last.Text += seq
				put(lastX, lastY, last, lastVer)
			}
		case passThrough(seq):
			pending = append(pending, seq...)
		}
		state = newState
		str = str[n:]
		if y >= h {
			break
		}
	}
	if len(pending) > 0 && lastX >= 0 {
		last.Text += string(pending)
		put(lastX, lastY, last, lastVer)
	}
}

// ImageMarker is the sequence marking where image id's top left corner is
// in laid-out text: a private CSI (intermediate '#', final 'i') no
// terminal acts on, zero-width wherever text is measured. It never
// reaches the terminal: text is laid out on cells first.
func ImageMarker(id int) string { return "\x1b[" + strconv.Itoa(id) + "#i" }

// parseImageMarker is the id of the image seq marks, if it's a marker.
func parseImageMarker(seq string) (int, bool) {
	if len(seq) < 5 || !strings.HasPrefix(seq, "\x1b[") || !strings.HasSuffix(seq, "#i") {
		return 0, false
	}
	id, err := strconv.Atoi(seq[2 : len(seq)-2])
	return id, err == nil && id >= 0
}
