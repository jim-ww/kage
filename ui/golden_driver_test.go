package ui

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jim-ww/kage/ui/filepicker"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/uitest/grid"
)

// goldenNow is the fixed clock frames are rendered against.
var goldenNow = time.Date(2026, 3, 14, 15, 9, 26, 0, time.UTC)

// fixClock pins every clock the UI shows time relative to, and the local
// time zone, for the test's duration.
func fixClock(t testing.TB) {
	t.Helper()
	oldNow, oldFP, oldLocal := now, filepicker.Now, time.Local
	now = func() time.Time { return goldenNow }
	filepicker.Now = now
	time.Local = time.UTC
	t.Cleanup(func() { now, filepicker.Now, time.Local = oldNow, oldFP, oldLocal })
}

// driver runs a Model the way the program would, synchronously: each
// message's Update, then the commands it returns, their messages fed back
// in turn. Timer commands (tea.Tick/Every, the cursor blink) aren't run:
// they're kept in ticks, so time only passes when a test says so.
type driver struct {
	t     testing.TB
	m     Model
	ticks []Cmd
	// budget caps the messages one send may cascade into.
	budget int
}

func newDriver(t testing.TB, m Model) *driver {
	t.Helper()
	d := &driver{t: t, m: m, budget: 500}
	d.run(m.Init())
	return d
}

// send delivers msg and everything the commands it returns lead to.
func (d *driver) send(msg Msg) {
	d.t.Helper()
	d.budget = 500
	d.deliver(msg)
}

func (d *driver) deliver(msg Msg) {
	d.t.Helper()
	if d.budget--; d.budget < 0 {
		d.t.Fatalf("message cascade did not settle (last %T)", msg)
	}
	switch msg := msg.(type) {
	case nil:
		return
	case BatchMsg:
		for _, c := range msg {
			d.run(c)
		}
		return
	}
	// tea.Sequence's message is unexported: a []Cmd by another name.
	if v := reflect.ValueOf(msg); v.Kind() == reflect.Slice && v.Type().Elem() == reflect.TypeFor[Cmd]() {
		for i := range v.Len() {
			d.run(v.Index(i).Interface().(Cmd))
		}
		return
	}
	next, cmd := d.m.Update(msg)
	d.m = next.(Model)
	d.run(cmd)
}

// timerCmds are the functions behind commands that wait on a timer.
var timerCmds = []string{
	"charm.land/bubbletea/v2.Tick.",
	"charm.land/bubbletea/v2.Every.",
}

// blinkCmds are the cursor blink's timers, never fired: a frame shows the
// cursor as it is right after the last key.
var blinkCmds = []string{
	"charm.land/bubbles/v2/cursor.(*Model).Blink.",
	"github.com/jim-ww/kage/ui/cursor.(*Model).BlinkCmd.",
}

func isBlinkCommand(c Cmd) bool {
	name := cmdName(c)
	for _, p := range blinkCmds {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func cmdName(c Cmd) string { return runtime.FuncForPC(reflect.ValueOf(c).Pointer()).Name() }

func isTimerCommand(c Cmd) bool {
	name := cmdName(c)
	for _, p := range timerCmds {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func (d *driver) run(c Cmd) {
	d.t.Helper()
	if c == nil {
		return
	}
	if isBlinkCommand(c) {
		return
	}
	if isTimerCommand(c) {
		d.ticks = append(d.ticks, c)
		return
	}
	done := make(chan Msg, 1)
	go func() { done <- c() }()
	select {
	case msg := <-done:
		d.deliver(msg)
	case <-time.After(5 * time.Second):
		d.t.Fatalf("command %s blocked", runtime.FuncForPC(reflect.ValueOf(c).Pointer()).Name())
	}
}

// wait lets the pending timers due within dur fire, delivering what they
// send in the order they fire; the rest are dropped, as are timers armed
// meanwhile.
func (d *driver) wait(dur time.Duration) {
	d.t.Helper()
	ticks := d.ticks
	d.ticks = nil
	fired := make(chan Msg, len(ticks))
	for _, c := range ticks {
		go func() { fired <- c() }()
	}
	deadline := time.After(dur)
	var msgs []Msg
	for len(msgs) < len(ticks) {
		select {
		case msg := <-fired:
			msgs = append(msgs, msg)
			continue
		case <-deadline:
		}
		break
	}
	d.budget = 500
	for _, msg := range msgs {
		d.deliver(msg)
	}
}

func (d *driver) resize(w, h int) { d.send(tea.WindowSizeMsg{Width: w, Height: h}) }

// key presses the binding-style key name (as in config.toml), e.g.
// "ctrl+e", "enter", "j", "shift+tab".
func (d *driver) key(name string) {
	d.t.Helper()
	d.send(parseKey(d.t, name))
}

// keys presses each space-separated key name in turn.
func (d *driver) keys(names string) {
	d.t.Helper()
	for _, n := range strings.Fields(names) {
		d.key(n)
	}
}

// typ types s, one key per rune.
func (d *driver) typ(s string) {
	d.t.Helper()
	for _, r := range s {
		if r == ' ' {
			d.send(evText(" "))
			continue
		}
		d.send(evText(string(r)))
	}
}

func (d *driver) paste(s string) { d.send(tea.PasteMsg{Content: s}) }

func (d *driver) mouse(m tea.Mouse, kind string) {
	switch kind {
	case "press":
		d.send(tea.MouseClickMsg(m))
	case "release":
		d.send(tea.MouseReleaseMsg(m))
	case "motion":
		d.send(tea.MouseMotionMsg(m))
	case "wheel":
		d.send(tea.MouseWheelMsg(m))
	}
}

func (d *driver) click(x, y int) {
	d.mouse(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}, "press")
	d.mouse(tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}, "release")
}

func (d *driver) rightClick(x, y int) {
	d.mouse(tea.Mouse{X: x, Y: y, Button: tea.MouseRight}, "press")
	d.mouse(tea.Mouse{X: x, Y: y, Button: tea.MouseRight}, "release")
}

func (d *driver) hover(x, y int) { d.mouse(tea.Mouse{X: x, Y: y}, "motion") }

func (d *driver) wheel(down bool, x, y int) {
	b := tea.MouseWheelUp
	if down {
		b = tea.MouseWheelDown
	}
	d.mouse(tea.Mouse{X: x, Y: y, Button: b}, "wheel")
}

func (d *driver) drag(x0, y0, x1, y1 int) {
	d.mouse(tea.Mouse{X: x0, Y: y0, Button: tea.MouseLeft}, "press")
	d.mouse(tea.Mouse{X: x1, Y: y1, Button: tea.MouseLeft}, "motion")
	d.mouse(tea.Mouse{X: x1, Y: y1, Button: tea.MouseLeft}, "release")
}

// screen is the current frame as a grid of the terminal's size.
func (d *driver) screen() grid.Grid {
	d.settleRender()
	return grid.FromANSI(d.m.View().Content, d.m.width, d.m.termHeight)
}

// parseKey turns a binding-style key name into the key press a terminal
// with the Kitty protocol would deliver for it.
func parseKey(t testing.TB, name string) keyname.Key {
	t.Helper()
	parts := strings.Split(name, "+")
	base := parts[len(parts)-1]
	if base == "" { // "ctrl++"
		base = "+"
	}
	var mod keyname.Mod
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "ctrl":
			mod |= keyname.ModCtrl
		case "alt":
			mod |= keyname.ModAlt
		case "shift":
			mod |= keyname.ModShift
		case "super":
			mod |= keyname.ModSuper
		case "":
		default:
			t.Fatalf("key %q: unknown modifier %q", name, p)
		}
	}
	special := map[string]rune{
		"enter": keyname.KeyEnter, "esc": keyname.KeyEscape, "tab": keyname.KeyTab,
		"backspace": keyname.KeyBackspace, "delete": keyname.KeyDelete, "space": keyname.KeySpace,
		"up": keyname.KeyUp, "down": keyname.KeyDown, "left": keyname.KeyLeft, "right": keyname.KeyRight,
		"home": keyname.KeyHome, "end": keyname.KeyEnd, "pgup": keyname.KeyPgUp, "pgdown": keyname.KeyPgDown,
		"insert": keyname.KeyInsert,
		"f1":     keyname.KeyF1, "f2": keyname.KeyF2, "f3": keyname.KeyF3, "f4": keyname.KeyF4, "f5": keyname.KeyF5,
		"f6": keyname.KeyF6, "f7": keyname.KeyF7, "f8": keyname.KeyF8, "f9": keyname.KeyF9, "f10": keyname.KeyF10,
		"f11": keyname.KeyF11, "f12": keyname.KeyF12,
	}
	k := keyname.Key{Mod: mod}
	if c, ok := special[base]; ok {
		k.Code = c
		if base == "space" && mod&^keyname.ModShift == 0 {
			k.Text = " "
		}
	} else {
		r := []rune(base)
		if len(r) != 1 {
			t.Fatalf("key %q: unknown key %q", name, base)
		}
		k.Code = r[0]
		if mod&^keyname.ModShift == 0 {
			k.Text = base
			if mod&keyname.ModShift != 0 {
				k.Text = strings.ToUpper(base)
			}
		}
	}
	if got := k.String(); got != name && !(name == "space" && got == " ") {
		t.Fatalf("key %q parsed to %q", name, got)
	}
	return k
}

// goldenPath is where a scenario's grid at a size is kept.
func goldenPath(scenario string, w, h int) string {
	return fmt.Sprintf("testdata/golden/%s/%dx%d.grid", scenario, w, h)
}

// do runs fn on the model, as an Update would, and the command it returns.
func (d *driver) do(fn func(m *Model) Cmd) {
	d.t.Helper()
	d.budget = 500
	cmd := fn(&d.m)
	d.run(cmd)
}

// zoneAt is the first cell of the zone named id in the current frame.
func (d *driver) zoneAt(id string) (int, int) {
	d.t.Helper()
	_ = d.m.View()
	z := d.m.zone.Get(id)
	if z == nil || z.IsZero() {
		d.t.Fatalf("zone %q not in the frame", id)
	}
	return z.StartX, z.StartY
}

func (d *driver) clickZone(id string)      { d.click(d.zoneAt(id)) }
func (d *driver) rightClickZone(id string) { d.rightClick(d.zoneAt(id)) }
func (d *driver) hoverZone(id string)      { d.hover(d.zoneAt(id)) }

// textAt is where text first shows on screen.
func (d *driver) textAt(text string) (int, int) {
	d.t.Helper()
	g := d.screen()
	for y := 0; y < g.H; y++ {
		row := ""
		var cols []int
		for x := 0; x < g.W; x++ {
			c := g.At(x, y)
			if c.Width == 0 {
				continue
			}
			for range len(c.Text) {
				cols = append(cols, x)
			}
			row += c.Text
		}
		if i := strings.Index(row, text); i >= 0 {
			return cols[i], y
		}
	}
	d.t.Fatalf("%q not on screen:\n%s", text, g.Text())
	return 0, 0
}

func (d *driver) clickText(text string)      { d.click(d.textAt(text)) }
func (d *driver) rightClickText(text string) { d.rightClick(d.textAt(text)) }
func (d *driver) hoverText(text string)      { d.hover(d.textAt(text)) }
