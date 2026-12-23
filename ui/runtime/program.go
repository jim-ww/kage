package runtime

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/gdamore/tcell/v3"
	tcolor "github.com/gdamore/tcell/v3/color"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/keyname"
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

// Run takes over the terminal and runs the program until it quits.
func (p *Program) Run() (err error) {
	tty, err := tcell.NewDevTty()
	if err != nil {
		return fmt.Errorf("opening the terminal: %w", err)
	}
	p.tty = newTeeTty(tty)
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
	screen.HideCursor()
	screen.EnablePaste()
	screen.EnableFocus()
	p.enableKeyboard()
	defer func() {
		p.disableKeyboard()
		screen.Fini()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.readInput(ctx)
	go p.watchScreen(ctx)

	w, h := screen.Size()
	p.Send(tea.WindowSizeMsg{Width: w, Height: h})
	p.run(p.app.Init())

	// The frame is computed after every update, as Bubble Tea viewed the
	// model after each (what's on screen, click zones included, follows
	// every message), and painted when the queue empties or at the frame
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
	case BatchMsg:
		go p.runBatch(m)
		return false, false
	case execMsg:
		p.exec(m)
		return false, false
	}
	if cmds, ok := sequenceOf(msg); ok {
		go p.runSequence(cmds)
		return false, false
	}
	p.run(p.app.Update(msg))
	return true, false
}

// run runs cmd off the loop and posts its message, as Bubble Tea does.
func (p *Program) run(cmd Cmd) {
	if cmd == nil {
		return
	}
	go func() { p.Send(cmd()) }()
}

// runBatch runs cmds concurrently, each message acted on as it comes: a
// batch or sequence one in turn, others posted.
func (p *Program) runBatch(cmds []Cmd) {
	var wg sync.WaitGroup
	for _, cmd := range cmds {
		if cmd == nil {
			continue
		}
		wg.Go(func() { p.result(cmd()) })
	}
	wg.Wait()
}

// runSequence runs cmds one after another, in order.
func (p *Program) runSequence(cmds []Cmd) {
	for _, cmd := range cmds {
		if cmd != nil {
			p.result(cmd())
		}
	}
}

func (p *Program) result(msg Msg) {
	switch m := msg.(type) {
	case BatchMsg:
		p.runBatch(m)
		return
	}
	if cmds, ok := sequenceOf(msg); ok {
		p.runSequence(cmds)
		return
	}
	p.Send(msg)
}

// sequenceOf is the commands of a Sequence message: ours, or Bubble Tea's
// (unexported) from the Bubbles widgets.
func sequenceOf(msg Msg) ([]Cmd, bool) {
	switch msg.(type) {
	case BatchMsg, nil:
		return nil, false
	}
	v := reflect.ValueOf(msg)
	if v.Kind() != reflect.Slice || v.Type().Elem() != reflect.TypeFor[Cmd]() {
		return nil, false
	}
	cmds := make([]Cmd, v.Len())
	for i := range cmds {
		cmds[i] = v.Index(i).Interface().(Cmd)
	}
	return cmds, true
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
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; {
			if g == nil || x >= g.W || y >= g.H {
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
	_, _ = io.WriteString(p.tty, ansi.SetModifyOtherKeys2+ansi.PushKittyKeyboard(kittyFlags))
}

func (p *Program) disableKeyboard() {
	_, _ = io.WriteString(p.tty, ansi.ResetModifyOtherKeys+ansi.PopKittyKeyboard(1))
}

// readInput decodes what the terminal sends, as Bubble Tea did, and posts
// it as the UI's events.
func (p *Program) readInput(ctx context.Context) {
	term := os.Getenv("TERM")
	events := make(chan uv.Event, 64)
	r := uv.NewTerminalReader(p.tty.input, term)
	go func() { _ = r.StreamEvents(ctx, events) }()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-events:
			if msg := translate(ev); msg != nil {
				p.Send(msg)
			}
		}
	}
}

// translate is a decoded terminal event as the message the UI gets.
func translate(ev uv.Event) Msg {
	switch e := ev.(type) {
	case uv.KeyPressEvent:
		return keyname.FromTea(tea.KeyPressMsg(e)).Tea()
	case uv.MouseClickEvent:
		return event.FromTea(tea.MouseClickMsg(e))
	case uv.MouseReleaseEvent:
		return event.FromTea(tea.MouseReleaseMsg(e))
	case uv.MouseMotionEvent:
		return event.FromTea(tea.MouseMotionMsg(e))
	case uv.MouseWheelEvent:
		return event.FromTea(tea.MouseWheelMsg(e))
	case uv.PasteEvent:
		return event.Paste{Content: e.Content}
	case uv.FocusEvent:
		return tea.FocusMsg{}
	case uv.BlurEvent:
		return tea.BlurMsg{}
	}
	return nil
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
				p.screen.Sync()
				p.Send(tea.WindowSizeMsg{Width: w, Height: h})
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
	p.screen.Sync()
	if m.fn != nil {
		p.Send(m.fn(err))
	}
}
