package runtime

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/gdamore/tcell/v3"
	tcolor "github.com/gdamore/tcell/v3/color"

	"github.com/jim-ww/kage/ui/draw"
)

// App is what a Program runs: it keeps its own state, updated message by
// message, and draws it as a Frame.
type App interface {
	// Init is the command to start with.
	Init() Cmd
	// Update applies msg and returns the command it leads to.
	Update(msg Msg) Cmd
	// Frame is what the terminal shows now.
	Frame() Frame
}

// Frame is a screenful, and how the terminal reports input for it.
type Frame struct {
	Grid *draw.Grid
	// Mouse turns mouse reporting on, every motion included.
	Mouse bool
	// Images are pictures to draw over the grid's cells, in pixels, where
	// the terminal can (see SetGraphics).
	Images []Image
}

// kittyFlags are the Kitty keyboard protocol's flags pushed on start:
// disambiguated keys, alternate keys (the PC-101 base key), every key as
// an escape code and the text it types.
const kittyFlags = 1 | 4 | 8 | 16

// frameInterval caps how often a busy program redraws.
const frameInterval = time.Second / 60

// Program runs an App in the terminal.
type Program struct {
	app    App
	queue  *queue
	screen tcell.Screen
	tty    *teeTty
	mouse  bool
	// graphics is how pictures are drawn; gfx, what's drawn.
	graphics Graphics
	gfx      *gfx
	// gfxOut is where pictures are written: the terminal.
	gfxOut io.Writer
	// cellW and cellH are a cell's size in pixels, 0 if unknown.
	cellW, cellH int
	// lastCells is the frame last painted, lastW wide, for the rows a
	// frame changes (see Graphics.Tmux).
	lastCells []draw.Cell
	lastW     int
}

// NewProgram is a program running app.
func NewProgram(app App) *Program {
	return &Program{app: app, queue: newQueue()}
}

// Send posts msg to the program, from any goroutine, without blocking.
func (p *Program) Send(msg Msg) {
	if msg != nil {
		p.queue.push(msg)
	}
}

// Run takes over the terminal and runs the program until it quits, its
// terminal is closed or it's told to end.
func (p *Program) Run() (err error) {
	defer p.quitOnSignal()()
	tty, err := tcell.NewDevTty()
	if err != nil {
		return fmt.Errorf("opening the terminal: %w", err)
	}
	p.tty = newTeeTty(tty)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Read before Init: every byte tcell reads waits for this end of the
	// tee, and Init waits for the terminal's answers to its queries.
	p.Go(func() { p.readInput(ctx) })
	screen, err := tcell.NewTerminfoScreenFromTty(p.tty,
		// The keyboard protocol is set up here (enableKeyboard); input is
		// decoded here too, from the bytes tcell reads.
		tcell.OptKeyboardProtocol(tcell.LegacyKeyboard),
		tcell.OptAltScreen(true))
	if err != nil {
		return fmt.Errorf("opening the screen: %w", err)
	}
	if err := screen.Init(); err != nil {
		return fmt.Errorf("opening the screen: %w", err)
	}
	p.screen = screen
	p.gfxOut = p.tty
	p.gfx = newGfx(func() { p.Send(gfxReadyMsg{}) })
	p.gfx.spawn = p.Go
	p.updateCellSize()
	screen.HideCursor()
	screen.EnablePaste()
	screen.EnableFocus()
	p.enableKeyboard()
	defer func() {
		p.disableKeyboard()
		screen.Fini()
	}()

	p.Go(func() { p.watchScreen(ctx) })

	w, h := screen.Size()
	p.Send(WindowSizeMsg{Width: w, Height: h})
	p.run(p.app.Init())

	// The frame is computed after every update (what's on screen, click
	// zones included, follows every message), and painted when the queue empties or at the frame
	// rate while busy.
	frame := p.app.Frame()
	var lastPaint time.Time
	dirty := true
	for {
		msg, ok := p.queue.pop(dirty)
		if !ok {
			p.paint(frame)
			dirty, lastPaint = false, time.Now()
			continue
		}
		updated, quit := p.handle(msg)
		if quit {
			return nil
		}
		if updated {
			frame = p.app.Frame()
			dirty = true
		}
		if dirty && time.Since(lastPaint) >= frameInterval {
			p.paint(frame)
			dirty, lastPaint = false, time.Now()
		}
	}
}

// handle acts on msg: the runtime's own messages here, the rest the
// app's (updated).
func (p *Program) handle(msg Msg) (updated, quit bool) {
	switch m := msg.(type) {
	case QuitMsg:
		return false, true
	case panicMsg:
		panic(string(m))
	case gfxReadyMsg:
		// A picture's encoding is ready: drawn at the next paint.
		return true, false
	case resizeMsg:
		// The screen is drawn again from scratch: so are its pictures.
		p.gfx.forget(p.screen)
		p.screen.Sync()
		p.updateCellSize()
		p.run(p.app.Update(WindowSizeMsg{Width: m.w, Height: m.h}))
		return true, false
	case BatchMsg:
		go p.runBatch(m)
		return false, false
	case execMsg:
		p.exec(m)
		return false, false
	}
	if cmds, ok := SequenceOf(msg); ok {
		go p.runSequence(cmds)
		return false, false
	}
	p.run(p.app.Update(msg))
	return true, false
}

// run runs cmd off the loop and posts its message.
func (p *Program) run(cmd Cmd) {
	if cmd == nil {
		return
	}
	go func() { p.Send(Guard(cmd)) }()
}

// runBatch runs cmds concurrently, each message acted on as it comes: a
// batch or sequence one in turn, others posted.
func (p *Program) runBatch(cmds []Cmd) {
	var wg sync.WaitGroup
	for _, cmd := range cmds {
		if cmd == nil {
			continue
		}
		wg.Go(func() { p.result(Guard(cmd)) })
	}
	wg.Wait()
}

// runSequence runs cmds one after another, in order.
func (p *Program) runSequence(cmds []Cmd) {
	for _, cmd := range cmds {
		if cmd != nil {
			p.result(Guard(cmd))
		}
	}
}

func (p *Program) result(msg Msg) {
	switch m := msg.(type) {
	case BatchMsg:
		p.runBatch(m)
		return
	}
	if cmds, ok := SequenceOf(msg); ok {
		p.runSequence(cmds)
		return
	}
	p.Send(msg)
}

// paint shows f.
func (p *Program) paint(f Frame) {
	if f.Mouse != p.mouse {
		if f.Mouse {
			p.screen.EnableMouse(tcell.MouseMotionEvents | tcell.MouseDragEvents | tcell.MouseButtonEvents)
		} else {
			p.screen.DisableMouse()
		}
		p.mouse = f.Mouse
	}
	g := f.Grid
	sw, sh := p.screen.Size()
	var ready map[placement][]byte
	var gfxOut bytes.Buffer
	if p.graphics.Sixel && p.gfx != nil {
		if p.cellSizeChanged() {
			// Pictures drawn for the old size are the wrong size now.
			p.gfx.forget(p.screen)
			p.screen.Sync()
		}
		var waiting []Image
		ready, waiting = p.gfx.plan(f.Images, p.cellW, p.cellH, sw, sh)
		p.gfx.keepReplaced(ready, waiting)
		var stale map[int]bool
		if p.graphics.Tmux {
			stale = p.changedRows(g)
		}
		p.gfx.unplaceGone(p.screen, ready, stale, &gfxOut)
	}
	// Pictures erased or drawn: the frame shown at once with them, never
	// a step in between (blank cells before a picture is drawn over
	// them, a picture before the text around it moved). tcell ends the
	// update it draws in; that end is held back until the pictures are
	// written.
	hold := gfxOut.Len() > 0 || p.gfx != nil && p.gfx.hasNew(ready)
	if hold {
		p.writeGfx(syncBegin, gfxOut.Bytes())
		gfxOut.Reset()
		if p.tty != nil {
			p.tty.holdSyncEnd(true)
		}
	}
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; {
			if g == nil || x >= g.W || y >= g.H || len(ready) > 0 && covers(ready, x, y) {
				// Off the grid, or under a picture: blank, which is what
				// shows of a picture's cells past its last band of pixels.
				p.screen.Put(x, y, " ", tcell.StyleDefault)
				x++
				continue
			}
			c := g.At(x, y)
			if c.Width == 0 {
				x++
				continue
			}
			p.screen.Put(x, y, c.Text, tcellStyle(c.Style))
			x += max(1, c.Width)
		}
	}
	p.screen.Show()
	if hold {
		if p.tty != nil {
			p.tty.holdSyncEnd(false)
		}
		if p.graphics.Tmux {
			// tmux holds a synchronized update's lines back until it
			// ends, then writes them out with erases over whatever's
			// drawn there - pictures too, which it passes on at once.
			// Ended first, so the pictures land on top.
			p.writeGfx(syncEnd, nil)
			p.gfx.placeNew(p.screen, &gfxOut, ready)
		} else {
			p.gfx.placeNew(p.screen, &gfxOut, ready)
			gfxOut.WriteString(syncEnd)
		}
		p.writeGfx("", gfxOut.Bytes())
	}
}

// changedRows are the rows of g that differ from the frame painted last,
// all of them when its size changed.
func (p *Program) changedRows(g *draw.Grid) map[int]bool {
	changed := map[int]bool{}
	if g == nil {
		p.lastCells = nil
		return changed
	}
	same := len(p.lastCells) == len(g.Cells) && p.lastW == g.W
	for y := range g.H {
		row := g.Cells[y*g.W : (y+1)*g.W]
		if !same || !slices.Equal(row, p.lastCells[y*g.W:(y+1)*g.W]) {
			changed[y] = true
		}
	}
	p.lastCells = append(p.lastCells[:0], g.Cells...)
	p.lastW = g.W
	return changed
}

// writeGfx writes prefix and b to the terminal, in one write.
func (p *Program) writeGfx(prefix string, b []byte) {
	if p.gfxOut == nil {
		return
	}
	buf := make([]byte, 0, len(prefix)+len(b))
	buf = append(append(buf, prefix...), b...)
	_, _ = p.gfxOut.Write(buf)
}

// cellSizeChanged reads a cell's size in pixels again, reporting whether
// it changed: a new scale can change it with no change of rows and
// columns, which tcell reports no resize for.
func (p *Program) cellSizeChanged() bool {
	w, h := p.cellW, p.cellH
	p.updateCellSize()
	return w != p.cellW || h != p.cellH
}

// gfxReadyMsg is a picture's encoding being ready.
type gfxReadyMsg struct{}

// resizeMsg is the terminal's new size, from tcell.
type resizeMsg struct{ w, h int }

// updateCellSize reads a cell's size in pixels from the terminal, else
// takes what it reported at start.
func (p *Program) updateCellSize() {
	p.cellW, p.cellH = p.graphics.CellWidth, p.graphics.CellHeight
	if p.tty == nil {
		return
	}
	if ws, err := p.tty.WindowSize(); err == nil {
		if w, h := ws.CellDimensions(); w > 0 && h > 0 {
			p.cellW, p.cellH = w, h
		}
	}
}

func tcellColor(c draw.Color) tcolor.Color {
	r, g, b, a := c.RGBA()
	switch {
	case c.IsDefault() || a == 0:
		return tcell.ColorDefault
	case c.Palette() >= 0:
		return tcell.PaletteColor(c.Palette())
	}
	return tcell.NewRGBColor(int32(r>>8), int32(g>>8), int32(b>>8))
}

func tcellStyle(st draw.Style) tcell.Style {
	s := tcell.StyleDefault.Foreground(tcellColor(st.Fg)).Background(tcellColor(st.Bg))
	s = s.Bold(st.Attrs&draw.Bold != 0).
		Dim(st.Attrs&draw.Faint != 0).
		Italic(st.Attrs&draw.Italic != 0).
		Blink(st.Attrs&(draw.Blink|draw.RapidBlink) != 0).
		Reverse(st.Attrs&draw.Reverse != 0).
		StrikeThrough(st.Attrs&draw.Strike != 0)
	if st.Underline != draw.UnderlineNone {
		params := []any{tcell.UnderlineStyle(st.Underline)}
		if !st.UL.IsDefault() {
			params = append(params, tcellColor(st.UL))
		}
		s = s.Underline(params...)
	}
	if st.URL != "" {
		s = s.Url(st.URL)
	}
	return s
}

// enableKeyboard asks for the keyboard reporting the UI matches keys
// with: xterm's modifyOtherKeys and the Kitty protocol, both, as
// terminals ignore what they don't support.
func (p *Program) enableKeyboard() {
	// modifyOtherKeys level 2, then push the Kitty flags.
	_, _ = io.WriteString(p.tty, "\x1b[>4;2m"+"\x1b[>"+strconv.Itoa(kittyFlags)+"u")
}

func (p *Program) disableKeyboard() {
	// modifyOtherKeys reset, then pop the Kitty flags pushed.
	_, _ = io.WriteString(p.tty, "\x1b[>4m"+"\x1b[<1u")
}

// readInput decodes what the terminal sends and posts it as the UI's
// events.
func (p *Program) readInput(ctx context.Context) {
	_ = streamInput(ctx, p.tty.input, p.Send)
}

// watchScreen posts the terminal's size changes, and drops tcell's own
// input events (the input is decoded in readInput).
func (p *Program) watchScreen(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-p.screen.EventQ():
			if e, ok := ev.(*tcell.EventResize); ok {
				w, h := e.Size()
				p.Send(resizeMsg{w: w, h: h})
			}
		}
	}
}

// execMsg runs a command with the terminal handed over to it.
type execMsg struct {
	cmd *exec.Cmd
	fn  ExecCallback
}

func (p *Program) exec(m execMsg) {
	p.disableKeyboard()
	if err := p.screen.Suspend(); err != nil {
		p.Send(m.fn(err))
		return
	}
	m.cmd.Stdin, m.cmd.Stdout, m.cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := m.cmd.Run()
	if rerr := p.screen.Resume(); rerr != nil && err == nil {
		err = rerr
	}
	p.enableKeyboard()
	p.gfx.forget(p.screen)
	p.screen.Sync()
	if m.fn != nil {
		p.Send(m.fn(err))
	}
}
