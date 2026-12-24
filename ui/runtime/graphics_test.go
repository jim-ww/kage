package runtime

import (
	"bytes"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/gdamore/tcell/v3/vt"

	"github.com/jim-ww/kage/ui/draw"
)

// gfxProgram is a program on a mock 40x12 terminal drawing sixel, with
// encoding done at once into "<key>" bytes.
func gfxProgram(t *testing.T) (*Program, vt.MockTerm, *bytes.Buffer) {
	t.Helper()
	mt := vt.NewMockTerm(vt.MockOptSize{X: 40, Y: 12})
	scr, err := tcell.NewTerminfoScreenFromTty(mt)
	if err != nil {
		t.Fatal(err)
	}
	if err := scr.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(scr.Fini)
	out := &bytes.Buffer{}
	p := &Program{screen: scr, gfxOut: out, graphics: Graphics{Sixel: true, CellWidth: 10, CellHeight: 20}}
	p.gfx = newGfx(nil)
	p.gfx.encode = func(key string, _ image.Image, _, _ int, done func([]byte)) { done([]byte("<" + key + ">")) }
	return p, mt, out
}

// halfBlocks is a 40x12 frame of dots with a cols by rows block of
// half-blocks at (x, y).
func halfBlocks(x, y, cols, rows int) *draw.Grid {
	g := draw.NewGrid(40, 12)
	g.Region().Fill(draw.Style{})
	for yy := range 12 {
		g.Region().Print(0, yy, strings.Repeat(".", 40), draw.Style{})
	}
	for yy := y; yy < y+rows; yy++ {
		g.Region().Print(x, yy, strings.Repeat("▀", cols), draw.Style{Fg: draw.RGB(1, 2, 3)})
	}
	return g
}

func pic() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.White)
	return img
}

func cellText(mt vt.MockTerm, x, y int) string {
	return mt.GetCell(vt.Coord{X: vt.Col(x), Y: vt.Row(y)}).C
}

func TestPicturesDrawnMovedAndRemoved(t *testing.T) {
	p, mt, out := gfxProgram(t)
	img := Image{X: 2, Y: 1, Cols: 4, Rows: 3, Key: "a", Src: pic()}
	f := Frame{Grid: halfBlocks(2, 1, 4, 3), Images: []Image{img}}

	p.paint(f)
	// 3 rows of 20 pixels, cut to whole sixel bands: 60, already whole;
	// inside the update the frame's drawn in.
	want := syncBegin + "\x1b7\x1b[2;3H<a@40x60>\x1b8" + syncEnd
	if got := out.String(); got != want {
		t.Fatalf("first paint wrote %q, want %q", got, want)
	}
	if c := cellText(mt, 3, 2); c != " " && c != "" {
		t.Errorf("cell under the picture shows %q, want blank", c)
	}

	out.Reset()
	p.paint(f)
	if out.Len() != 0 {
		t.Errorf("an unchanged picture was sent again: %q", out)
	}

	// Moved: the old place erased, drawn at the new one, the old cells
	// drawn again.
	out.Reset()
	moved := Frame{Grid: halfBlocks(10, 4, 4, 3), Images: []Image{{X: 10, Y: 4, Cols: 4, Rows: 3, Key: "a", Src: pic()}}}
	p.paint(moved)
	erase := "\x1b7\x1b[m\x1b[2;3H\x1b[4X\x1b[3;3H\x1b[4X\x1b[4;3H\x1b[4X\x1b8"
	if got, want := out.String(), syncBegin+erase+"\x1b7\x1b[5;11H<a@40x60>\x1b8"+syncEnd; got != want {
		t.Errorf("moved picture wrote %q, want %q", got, want)
	}
	if c := cellText(mt, 3, 2); c != "." {
		t.Errorf("cell the picture left shows %q, want the frame's", c)
	}

	// Gone (covered, scrolled away): erased, its cells show the frame
	// again.
	out.Reset()
	p.paint(Frame{Grid: halfBlocks(10, 4, 4, 3)})
	if got := out.String(); !strings.HasPrefix(got, syncBegin+"\x1b7\x1b[m\x1b[5;11H\x1b[4X") || !strings.HasSuffix(got, syncEnd) || strings.Contains(got, "<a@") {
		t.Errorf("removing a picture wrote %q", got)
	}
	if c := cellText(mt, 11, 5); c != "▀" {
		t.Errorf("cell the picture left shows %q, want its half-block", c)
	}
}

func TestPicturesAfterScreenRedrawn(t *testing.T) {
	p, _, out := gfxProgram(t)
	f := Frame{Grid: halfBlocks(2, 1, 4, 3), Images: []Image{{X: 2, Y: 1, Cols: 4, Rows: 3, Key: "a", Src: pic()}}}
	p.paint(f)
	out.Reset()
	p.gfx.forget(p.screen)
	p.screen.Sync()
	p.paint(f)
	if !strings.Contains(out.String(), "<a@40x60>") {
		t.Errorf("after the screen was drawn again, the picture wasn't: %q", out)
	}
}

func TestPicturesNotDrawn(t *testing.T) {
	for name, tc := range map[string]struct {
		img          Image
		cellW, cellH int
		sixel        bool
	}{
		"reaching the last row":  {Image{X: 0, Y: 9, Cols: 4, Rows: 3, Key: "a"}, 10, 20, true},
		"past the right edge":    {Image{X: 38, Y: 0, Cols: 4, Rows: 3, Key: "a"}, 10, 20, true},
		"off the top":            {Image{X: 0, Y: -1, Cols: 4, Rows: 3, Key: "a"}, 10, 20, true},
		"unknown cell size":      {Image{X: 0, Y: 0, Cols: 4, Rows: 3, Key: "a"}, 0, 0, true},
		"under a band of pixels": {Image{X: 0, Y: 0, Cols: 4, Rows: 1, Key: "a"}, 10, 5, true},
		"sixel off":              {Image{X: 0, Y: 0, Cols: 4, Rows: 3, Key: "a"}, 10, 20, false},
	} {
		t.Run(name, func(t *testing.T) {
			p, _, out := gfxProgram(t)
			p.graphics.CellWidth, p.graphics.CellHeight, p.graphics.Sixel = tc.cellW, tc.cellH, tc.sixel
			tc.img.Src = pic()
			p.paint(Frame{Grid: halfBlocks(0, 0, 4, 3), Images: []Image{tc.img}})
			if out.Len() != 0 {
				t.Errorf("wrote %q", out)
			}
		})
	}
}

// TestPictureWaitsForEncoding: until a picture is encoded its cells show
// the frame's; once it is, the next paint draws it, and a picture that
// can't be encoded isn't tried again.
func TestPictureWaitsForEncoding(t *testing.T) {
	p, mt, out := gfxProgram(t)
	var done func([]byte)
	calls := 0
	p.gfx.encode = func(_ string, _ image.Image, _, _ int, d func([]byte)) { calls++; done = d }
	f := Frame{Grid: halfBlocks(2, 1, 4, 3), Images: []Image{{X: 2, Y: 1, Cols: 4, Rows: 3, Key: "a", Src: pic()}}}
	p.paint(f)
	p.paint(f)
	if out.Len() != 0 || calls != 1 {
		t.Fatalf("before encoding: wrote %q, %d encodes", out, calls)
	}
	if c := cellText(mt, 3, 2); c != "▀" {
		t.Errorf("cell shows %q before the picture is ready, want its half-block", c)
	}
	done([]byte("<pix>"))
	p.paint(f)
	if !strings.Contains(out.String(), "<pix>") {
		t.Errorf("after encoding wrote %q", out)
	}

	p2, _, out2 := gfxProgram(t)
	calls = 0
	p2.gfx.encode = func(_ string, _ image.Image, _, _ int, d func([]byte)) { calls++; d(nil) }
	p2.paint(f)
	p2.paint(f)
	if out2.Len() != 0 || calls != 1 {
		t.Errorf("failed encoding: wrote %q, %d encodes", out2, calls)
	}
}

func TestEncodeSixel(t *testing.T) {
	b := encodeSixel(pic(), 20, 12)
	if !bytes.HasPrefix(b, []byte("\x1bP")) || !bytes.HasSuffix(b, []byte("\x1b\\")) {
		t.Fatalf("not a sixel: %q", b)
	}
	if encodeSixel(nil, 20, 12) != nil || encodeSixel(pic(), 0, 12) != nil {
		t.Error("encoded nothing into something")
	}
}

func TestGfxCacheBounded(t *testing.T) {
	g := newGfx(nil)
	big := make([]byte, gfxCacheBytes/3)
	for _, k := range []string{"a", "b", "c", "d"} {
		g.store(k, big)
	}
	if _, ok := g.encoded["a"]; ok || g.size > gfxCacheBytes {
		t.Errorf("cache holds %d bytes, oldest kept: %v", g.size, ok)
	}
}

// TestCellSizeChange: a new cell size with the same rows and columns (a
// new scale) draws the pictures again, at the new size.
func TestCellSizeChange(t *testing.T) {
	p, _, out := gfxProgram(t)
	f := Frame{Grid: halfBlocks(2, 1, 4, 3), Images: []Image{{X: 2, Y: 1, Cols: 4, Rows: 3, Key: "a", Src: pic()}}}
	p.paint(f)
	out.Reset()
	p.graphics.CellWidth, p.graphics.CellHeight = 20, 40
	p.paint(f)
	if got := out.String(); !strings.Contains(got, "<a@80x120>") {
		t.Errorf("after the cell size changed wrote %q", got)
	}
}

// recordTty records what's written to it.
type recordTty struct {
	tcell.Tty
	got bytes.Buffer
}

func (r *recordTty) Write(p []byte) (int, error) { return r.got.Write(p) }

// TestSyncEndHeld: while pictures are being drawn, tcell's end of the
// synchronized update is held back; anything else goes through.
func TestSyncEndHeld(t *testing.T) {
	rec := &recordTty{}
	tty := newTeeTty(rec)
	tty.holdSyncEnd(true)
	for _, w := range []string{syncBegin + "frame", syncEnd, "x"} {
		if n, err := tty.Write([]byte(w)); n != len(w) || err != nil {
			t.Fatalf("write %q: %d, %v", w, n, err)
		}
	}
	tty.holdSyncEnd(false)
	_, _ = tty.Write([]byte(syncEnd))
	if got, want := rec.got.String(), syncBegin+"framex"+syncEnd; got != want {
		t.Errorf("terminal got %q, want %q", got, want)
	}
}

func TestFitSize(t *testing.T) {
	for _, tc := range []struct{ sw, sh, w, h, ww, wh int }{
		{240, 160, 180, 126, 180, 120}, // 3:2 in a box a little too tall
		{240, 160, 200, 120, 180, 120}, // too wide
		{100, 100, 50, 50, 50, 50},
		{1000, 10, 50, 50, 50, 1}, // never 0 tall
		{0, 10, 50, 50, 0, 0},
	} {
		if w, h := fitSize(tc.sw, tc.sh, tc.w, tc.h); w != tc.ww || h != tc.wh {
			t.Errorf("fitSize(%d, %d, %d, %d) = %d, %d; want %d, %d", tc.sw, tc.sh, tc.w, tc.h, w, h, tc.ww, tc.wh)
		}
	}
}

// TestEncodeSixelKeepsProportions: a 2:1 picture in a 100x30 box is drawn
// 60x30, not stretched to the box.
func TestEncodeSixelKeepsProportions(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 80, 40))
	b := encodeSixel(src, 100, 30)
	if !bytes.Contains(b, []byte(`"1;1;60;30`)) {
		t.Errorf("raster attributes: %q", b[:min(len(b), 24)])
	}
}

// TestPicturesSharingRowsRedrawn: erasing a picture erases, in tmux,
// every picture on its rows; one still shown there is drawn again, and
// one on other rows isn't.
func TestPicturesSharingRowsRedrawn(t *testing.T) {
	p, _, out := gfxProgram(t)
	g := halfBlocks(2, 1, 4, 3)
	for y := 1; y < 4; y++ {
		g.Region().Print(20, y, strings.Repeat("▀", 4), draw.Style{})
	}
	for y := 6; y < 9; y++ {
		g.Region().Print(30, y, strings.Repeat("▀", 4), draw.Style{})
	}
	a := Image{X: 2, Y: 1, Cols: 4, Rows: 3, Key: "a", Src: pic()}
	b := Image{X: 20, Y: 1, Cols: 4, Rows: 3, Key: "b", Src: pic()}
	c := Image{X: 30, Y: 6, Cols: 4, Rows: 3, Key: "c", Src: pic()}
	p.paint(Frame{Grid: g, Images: []Image{a, b, c}})
	out.Reset()
	// a goes: b, on its rows, is drawn again; c isn't.
	p.paint(Frame{Grid: g, Images: []Image{b, c}})
	got := out.String()
	if !strings.Contains(got, "\x1b[2;3H\x1b[4X") || !strings.Contains(got, "\x1b7\x1b[2;21H<b@40x60>\x1b8") || strings.Contains(got, "<c@") || strings.Contains(got, "<a@") {
		t.Errorf("wrote %q", got)
	}
	// Nothing changed: nothing drawn.
	out.Reset()
	p.paint(Frame{Grid: g, Images: []Image{b, c}})
	if out.Len() != 0 {
		t.Errorf("unchanged frame wrote %q", out)
	}
}

// TestTmuxRowChangeRedraws: through tmux, a change on a picture's rows
// (tmux redraws that line on the terminal with erases) draws the picture
// again; a change on other rows, or outside tmux, doesn't.
func TestTmuxRowChangeRedraws(t *testing.T) {
	for _, tmux := range []bool{true, false} {
		p, _, out := gfxProgram(t)
		p.graphics.Tmux = tmux
		img := Image{X: 2, Y: 1, Cols: 4, Rows: 3, Key: "a", Src: pic()}
		p.paint(Frame{Grid: halfBlocks(2, 1, 4, 3), Images: []Image{img}})

		other := halfBlocks(2, 1, 4, 3)
		other.Region().Print(20, 8, "x", draw.Style{})
		out.Reset()
		p.paint(Frame{Grid: other, Images: []Image{img}})
		if out.Len() != 0 {
			t.Errorf("tmux=%v: a change on another row wrote %q", tmux, out)
		}

		beside := halfBlocks(2, 1, 4, 3)
		beside.Region().Print(20, 8, "x", draw.Style{})
		beside.Region().Print(20, 2, "y", draw.Style{})
		out.Reset()
		p.paint(Frame{Grid: beside, Images: []Image{img}})
		got := out.String()
		if redrawn := strings.Contains(got, "<a@40x60>"); redrawn != tmux {
			t.Errorf("tmux=%v: a change beside the picture wrote %q", tmux, got)
		}
		// Only its changed row erased (for tmux to drop its copy), not
		// the rest of it: that would blank it till drawn again.
		if strings.Contains(got, "\x1b[3;3H\x1b[4X") != tmux || strings.Contains(got, "\x1b[2;3H\x1b[4X") || strings.Contains(got, "\x1b[4;3H") {
			t.Errorf("tmux=%v: a picture drawn again erased %q", tmux, got)
		}
	}
}

// TestTmuxRowChangeLeavesOthers: through tmux, a picture drawn again for
// a change on its rows takes no other picture with it, even one sharing
// those rows.
func TestTmuxRowChangeLeavesOthers(t *testing.T) {
	p, _, out := gfxProgram(t)
	p.graphics.Tmux = true
	big := Image{X: 10, Y: 1, Cols: 6, Rows: 6, Key: "big", Src: pic()}
	small := Image{X: 1, Y: 5, Cols: 2, Rows: 2, Key: "small", Src: pic()}
	grid := func() *draw.Grid {
		g := halfBlocks(10, 1, 6, 6)
		for y := 5; y < 7; y++ {
			g.Region().Print(1, y, "▀▀", draw.Style{})
		}
		return g
	}
	p.paint(Frame{Grid: grid(), Images: []Image{big, small}})
	g := grid()
	g.Region().Print(30, 2, "y", draw.Style{})
	out.Reset()
	p.paint(Frame{Grid: g, Images: []Image{big, small}})
	if got := out.String(); !strings.Contains(got, "<big@") || strings.Contains(got, "<small@") {
		t.Errorf("a change on the big picture's row 2 wrote %q", got)
	}
}

// TestTmuxPicturesAfterSyncEnd: through tmux, pictures follow the end of
// the synchronized update; elsewhere they're inside it.
func TestTmuxPicturesAfterSyncEnd(t *testing.T) {
	for _, tmux := range []bool{true, false} {
		p, _, out := gfxProgram(t)
		p.graphics.Tmux = tmux
		p.paint(Frame{Grid: halfBlocks(2, 1, 4, 3), Images: []Image{{X: 2, Y: 1, Cols: 4, Rows: 3, Key: "a", Src: pic()}}})
		got := out.String()
		end, pic := strings.LastIndex(got, syncEnd), strings.Index(got, "<a@")
		if pic < 0 || end < 0 || (end < pic) != tmux {
			t.Errorf("tmux=%v: wrote %q", tmux, got)
		}
	}
}

// TestReplacedKeptUntilReady: a picture still encoding, to go where one
// is drawn (an animation's next frame), leaves the old one up meanwhile,
// not the cells' half-blocks; drawn once ready.
func TestReplacedKeptUntilReady(t *testing.T) {
	p, mt, out := gfxProgram(t)
	p.paint(Frame{Grid: halfBlocks(2, 1, 4, 3), Images: []Image{{X: 2, Y: 1, Cols: 4, Rows: 3, Key: "f0", Src: pic()}}})
	var finish func([]byte)
	p.gfx.encode = func(key string, _ image.Image, _, _ int, done func([]byte)) {
		finish = func([]byte) { done([]byte("<" + key + ">")) }
	}
	next := Frame{Grid: halfBlocks(2, 1, 4, 3), Images: []Image{{X: 2, Y: 1, Cols: 4, Rows: 3, Key: "f1", Src: pic()}}}
	out.Reset()
	p.paint(next)
	if got := out.String(); strings.Contains(got, "X") {
		t.Errorf("old frame erased before the next was ready: %q", got)
	}
	if c := mt.Backend().GetCell(vt.Coord{X: 3, Y: 2}); string(c.C) == "▀" {
		t.Error("half-blocks drawn under the waiting frame")
	}
	finish(nil)
	out.Reset()
	p.paint(next)
	if got := out.String(); !strings.Contains(got, "<f1@40x60>") {
		t.Errorf("next frame not drawn once ready: %q", got)
	}
}
