package runtime

import (
	"bytes"
	"image"
	"image/draw"
	"strconv"
	"sync"

	xdraw "golang.org/x/image/draw"

	"github.com/mattn/go-sixel"
)

// Image is a picture the frame wants drawn in pixels over a block of its
// cells: Cols by Rows from (X, Y). The cells hold its character rendering,
// which stays on screen until the picture is ready, and wherever it can't
// be drawn.
type Image struct {
	X, Y, Cols, Rows int
	// Key names Src at this size; the same Key is the same picture.
	Key string
	Src image.Image
}

// Graphics is how pictures are drawn: sixel, when the terminal shows it.
type Graphics struct {
	Sixel bool
	// CellWidth and CellHeight are a cell's size in pixels as the terminal
	// reported it, used when the tty doesn't say.
	CellWidth, CellHeight int
	// Tmux is drawing through tmux, which keeps its own copy of each
	// picture but redraws the text of a line on the terminal with erases
	// that wipe a picture there: a picture on a row the frame changes is
	// drawn again.
	Tmux bool
}

// SetGraphics sets how pictures are drawn; before Run.
func (p *Program) SetGraphics(g Graphics) { p.graphics = g }

// sixelBand is the rows of pixels a sixel character covers: an image's
// height is cut to a multiple of it, so no band spills into the row of
// cells below.
const sixelBand = 6

// gfxCacheBytes bounds the encoded pictures kept.
const gfxCacheBytes = 32 << 20

// placement is a picture on screen: drawn over its cells, which are
// locked so tcell doesn't draw over it.
type placement struct {
	x, y, cols, rows int
	key              string
}

// gfx draws a frame's pictures over its cells.
type gfx struct {
	mu sync.Mutex
	// encoded is pictures ready to send, by key and pixel size; pending,
	// those being encoded.
	encoded map[string][]byte
	order   []string
	size    int
	pending map[string]bool
	// failed is pictures that can't be encoded: left to their cells.
	failed map[string]bool
	// placed is what's on screen now.
	placed map[placement]bool
	// encode encodes off the loop and calls done; replaceable in tests.
	encode func(key string, src image.Image, w, h int, done func([]byte))
	// ready is called, from any goroutine, when a picture is encoded.
	ready func()
	// spawn runs a function off the loop.
	spawn func(func())
}

func newGfx(ready func()) *gfx {
	g := &gfx{encoded: map[string][]byte{}, pending: map[string]bool{}, failed: map[string]bool{}, placed: map[placement]bool{}, ready: ready}
	g.spawn = func(f func()) { go f() }
	g.encode = func(_ string, src image.Image, w, h int, done func([]byte)) {
		g.spawn(func() { done(encodeSixel(src, w, h)) })
	}
	return g
}

// sizedKey is a picture's key at a pixel size.
func sizedKey(key string, w, h int) string {
	return key + "@" + strconv.Itoa(w) + "x" + strconv.Itoa(h)
}

// get is the encoded picture, starting its encoding if it isn't yet.
func (g *gfx) get(img Image, w, h int) ([]byte, bool) {
	k := sizedKey(img.Key, w, h)
	g.mu.Lock()
	if b, ok := g.encoded[k]; ok {
		g.mu.Unlock()
		return b, true
	}
	start := !g.pending[k] && !g.failed[k] && img.Src != nil
	if start {
		g.pending[k] = true
	}
	g.mu.Unlock()
	if start {
		g.encode(k, img.Src, w, h, func(b []byte) {
			g.mu.Lock()
			delete(g.pending, k)
			if b != nil {
				g.store(k, b)
			} else {
				g.failed[k] = true
			}
			g.mu.Unlock()
			if b != nil && g.ready != nil {
				g.ready()
			}
		})
		// Done already, if the encoding didn't have to wait.
		g.mu.Lock()
		b, ok := g.encoded[k]
		g.mu.Unlock()
		return b, ok
	}
	return nil, false
}

// store keeps b under k, dropping the oldest pictures past the bound.
func (g *gfx) store(k string, b []byte) {
	g.encoded[k] = b
	g.order = append(g.order, k)
	g.size += len(b)
	for g.size > gfxCacheBytes && len(g.order) > 1 {
		old := g.order[0]
		g.order = g.order[1:]
		g.size -= len(g.encoded[old])
		delete(g.encoded, old)
	}
}

// encodeSixel is src scaled to fit w by h pixels, its proportions kept,
// as sixel; nil if it can't be encoded. Transparent pixels leave what's
// under them, the picture's blank cells (DECSIXEL P2=1: with P2=0, some
// terminals paint them black), as does what of the box it leaves: the box
// is whole cells, and a picture stretched to fill it would come out
// squeezed.
func encodeSixel(src image.Image, w, h int) []byte {
	if src == nil || w <= 0 || h <= 0 {
		return nil
	}
	w, h = fitSize(src.Bounds().Dx(), src.Bounds().Dy(), w, h)
	if w <= 0 || h <= 0 {
		return nil
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if b := src.Bounds(); b.Dx() == w && b.Dy() == h {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	} else {
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	}
	hardenAlpha(dst)
	var buf bytes.Buffer
	enc := sixel.NewEncoder(&buf)
	enc.Transparent = true
	if err := enc.Encode(dst); err != nil {
		return nil
	}
	return buf.Bytes()
}

// hardenAlpha makes each pixel of img opaque or transparent, as sixel
// draws them: a partly transparent one (a round avatar's scaled edge)
// would be drawn in its premultiplied color, darker.
func hardenAlpha(img *image.RGBA) {
	p := img.Pix
	for i := 0; i+3 < len(p); i += 4 {
		switch a := uint32(p[i+3]); {
		case a == 255:
		case a < 128:
			p[i], p[i+1], p[i+2], p[i+3] = 0, 0, 0, 0
		default:
			p[i] = uint8(min(255, uint32(p[i])*255/a))
			p[i+1] = uint8(min(255, uint32(p[i+1])*255/a))
			p[i+2] = uint8(min(255, uint32(p[i+2])*255/a))
			p[i+3] = 255
		}
	}
}

// fitSize is the largest size of srcW by srcH's proportions within w by
// h, rounded to the nearest pixel.
func fitSize(srcW, srcH, w, h int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return 0, 0
	}
	if fh := (w*srcH*2 + srcW) / (2 * srcW); fh <= h {
		return w, max(1, fh)
	}
	return max(1, (h*srcW*2+srcH)/(2*srcH)), h
}

// screenLocker is the part of tcell's screen pictures need.
type screenLocker interface {
	LockRegion(x, y, w, h int, lock bool)
}

// plan is a frame's pictures that can be drawn now: on screen whole, with
// a known cell size, their encoding ready.
func (g *gfx) plan(images []Image, cw, ch, sw, sh int) (map[placement][]byte, []Image) {
	ready := map[placement][]byte{}
	var waiting []Image
	if cw <= 0 || ch <= 0 {
		return ready, nil
	}
	for _, img := range images {
		// Whole and on screen, above the last row: drawing a picture
		// that reaches the last row would scroll the screen.
		if img.Cols <= 0 || img.Rows <= 0 || img.X < 0 || img.Y < 0 || img.X+img.Cols > sw || img.Y+img.Rows >= sh {
			continue
		}
		w, h := img.Cols*cw, img.Rows*ch/sixelBand*sixelBand
		if h <= 0 {
			continue
		}
		b, ok := g.get(img, w, h)
		if !ok {
			waiting = append(waiting, img)
			continue
		}
		ready[placement{img.X, img.Y, img.Cols, img.Rows, sizedKey(img.Key, w, h)}] = b
	}
	return ready, waiting
}

// keepReplaced keeps each picture on screen that one still encoding is to
// replace in the same cells (an animation's next frame) until it's ready:
// the cells show the old picture meanwhile, not their half-blocks.
func (g *gfx) keepReplaced(ready map[placement][]byte, waiting []Image) {
	for _, img := range waiting {
		for pl := range g.placed {
			if pl.x == img.X && pl.y == img.Y && pl.cols == img.Cols && pl.rows == img.Rows {
				if _, ok := ready[pl]; !ok {
					ready[pl] = nil
				}
			}
		}
	}
}

// unplaceGone unlocks the cells of pictures no longer drawn where they
// were, so tcell draws them again, and writes to out what erases them
// from the terminal first: whatever tcell then leaves out, no picture
// stays behind over it.
//
// Erased with ECH: tmux keeps its own copy of every picture and drops one
// only when it's erased (text written over it doesn't), and then drops
// every picture on the erased line, not just those cells. So a picture
// still shown that shares a row with an erased one is taken as gone too,
// and drawn again with the new ones.
//
// A picture still drawn where it was, on one of stale's rows, is drawn
// again over itself (see Graphics.Tmux). Only its stale rows are erased,
// which tmux wipes on the terminal anyway: enough for tmux to drop its
// copy (it keeps 20 pictures, so copies would push out others still on
// screen) without blanking the rest of it, or the pictures on its other
// rows, until it's drawn again.
func (g *gfx) unplaceGone(s screenLocker, ready map[placement][]byte, stale map[int]bool, out *bytes.Buffer) {
	erased := map[int]bool{}
	for pl := range g.placed {
		if _, ok := ready[pl]; ok {
			if onRows(pl, stale) {
				// Its cells stay locked: placeNew draws it again.
				delete(g.placed, pl)
				out.WriteString("\x1b7\x1b[m")
				for y := pl.y; y < pl.y+pl.rows; y++ {
					if stale[y] {
						erased[y] = true
						writeECH(out, pl, y)
					}
				}
				out.WriteString("\x1b8")
			}
			continue
		}
		s.LockRegion(pl.x, pl.y, pl.cols, pl.rows, false)
		delete(g.placed, pl)
		// Saved and restored around it: the cursor, and the colours
		// erased cells take.
		out.WriteString("\x1b7\x1b[m")
		for y := pl.y; y < pl.y+pl.rows; y++ {
			erased[y] = true
			writeECH(out, pl, y)
		}
		out.WriteString("\x1b8")
	}
	if len(erased) == 0 {
		return
	}
	for pl := range g.placed {
		if onRows(pl, erased) {
			// Drawn again by placeNew, over its cells blanked again.
			s.LockRegion(pl.x, pl.y, pl.cols, pl.rows, false)
			delete(g.placed, pl)
		}
	}
}

// writeECH writes what erases pl's cells on row y.
func writeECH(out *bytes.Buffer, pl placement, y int) {
	out.WriteString("\x1b[")
	out.WriteString(strconv.Itoa(y + 1))
	out.WriteByte(';')
	out.WriteString(strconv.Itoa(pl.x + 1))
	out.WriteString("H\x1b[")
	out.WriteString(strconv.Itoa(pl.cols))
	out.WriteByte('X')
}

// onRows reports whether pl covers any of rows.
func onRows(pl placement, rows map[int]bool) bool {
	if len(rows) == 0 {
		return false
	}
	for y := pl.y; y < pl.y+pl.rows; y++ {
		if rows[y] {
			return true
		}
	}
	return false
}

// hasNew reports whether ready holds a picture not on screen yet.
func (g *gfx) hasNew(ready map[placement][]byte) bool {
	for pl := range ready {
		if !g.placed[pl] {
			return true
		}
	}
	return false
}

// placeNew writes to out the pictures not on screen yet, over their cells
// (blank by now), and locks those cells. The cursor is saved and restored
// around each: tcell keeps track of where it left it.
func (g *gfx) placeNew(s screenLocker, out *bytes.Buffer, ready map[placement][]byte) {
	for pl, b := range ready {
		if g.placed[pl] {
			continue
		}
		s.LockRegion(pl.x, pl.y, pl.cols, pl.rows, true)
		g.placed[pl] = true
		out.WriteString("\x1b7\x1b[")
		out.WriteString(strconv.Itoa(pl.y + 1))
		out.WriteByte(';')
		out.WriteString(strconv.Itoa(pl.x + 1))
		out.WriteByte('H')
		out.Write(b)
		out.WriteString("\x1b8")
	}
}

// Synchronized output (mode 2026): a terminal that knows it shows what's
// written between these at once.
const (
	syncBegin = "\x1b[?2026h"
	syncEnd   = "\x1b[?2026l"
)

// forget drops what's on screen, after the screen was cleared and drawn
// again (resize, coming back from another program): every picture is
// drawn again.
func (g *gfx) forget(s screenLocker) {
	for pl := range g.placed {
		s.LockRegion(pl.x, pl.y, pl.cols, pl.rows, false)
	}
	clear(g.placed)
}

// covers reports whether a picture ready to draw covers cell (x, y).
func covers(ready map[placement][]byte, x, y int) bool {
	for pl := range ready {
		if x >= pl.x && x < pl.x+pl.cols && y >= pl.y && y < pl.y+pl.rows {
			return true
		}
	}
	return false
}
