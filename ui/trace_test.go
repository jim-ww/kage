package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/jim-ww/kage/ui/uitest/grid"
)

// Behaviour traces: scripted interactions, and after each step what the
// daemon was asked and the state the user sees (view, chat, selection,
// compose box, top modal, notice). Captured from the Bubble Tea UI before
// the tcell rewrite (see TCELL_PLAN.md) and compared ever since; written
// only with KAGE_GOLDEN_FROM_OLD=1.

// recordingDaemon logs every call, then hands it to d. Calls may come from
// several goroutines: a timer driver.wait gave up on still fires later.
type recordingDaemon struct {
	d     Daemon
	mu    sync.Mutex
	calls []string
}

func (r *recordingDaemon) record(name string, args ...any) {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = traceArg(a)
	}
	r.mu.Lock()
	r.calls = append(r.calls, name+"("+strings.Join(parts, ", ")+")")
	r.mu.Unlock()
}

// take returns the calls recorded so far and forgets them.
func (r *recordingDaemon) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	calls := r.calls
	r.calls = nil
	return calls
}

func traceArg(a any) string {
	if a == nil {
		return "nil"
	}
	v := reflect.ValueOf(a)
	switch v.Kind() {
	case reflect.String:
		return fmt.Sprintf("%q", a)
	case reflect.Pointer:
		if v.IsNil() {
			return "nil"
		}
		return "&" + traceArg(v.Elem().Interface())
	case reflect.Struct:
		return fmt.Sprintf("%+v", a)
	}
	return fmt.Sprint(a)
}

// traceStep is one scripted action, labelled as it reads in the trace.
type traceStep struct {
	label string
	do    func(d *driver)
}

func tkey(names string) traceStep {
	return traceStep{"key " + names, func(d *driver) { d.keys(names) }}
}

func ttype(s string) traceStep {
	return traceStep{fmt.Sprintf("type %q", s), func(d *driver) { d.typ(s) }}
}

func tpaste(s string) traceStep {
	return traceStep{fmt.Sprintf("paste %q", s), func(d *driver) { d.paste(s) }}
}

func tclick(zone string) traceStep {
	return traceStep{"click " + zone, func(d *driver) { d.clickZone(zone) }}
}

func trightClick(zone string) traceStep {
	return traceStep{"right-click " + zone, func(d *driver) { d.rightClickZone(zone) }}
}

func thover(zone string) traceStep {
	return traceStep{"hover " + zone, func(d *driver) { d.hoverZone(zone) }}
}

func tclickText(text string) traceStep {
	return traceStep{fmt.Sprintf("click %q", text), func(d *driver) { d.clickText(text) }}
}

func tdoubleClickText(text string) traceStep {
	return traceStep{fmt.Sprintf("double-click %q", text), func(d *driver) {
		d.clickText(text)
		d.clickText(text)
	}}
}

func trightClickText(text string) traceStep {
	return traceStep{fmt.Sprintf("right-click %q", text), func(d *driver) { d.rightClickText(text) }}
}

func twheel(down bool, zone string, n int) traceStep {
	dir := "up"
	if down {
		dir = "down"
	}
	return traceStep{fmt.Sprintf("wheel %s ×%d on %s", dir, n, zone), func(d *driver) {
		x, y := d.zoneAt(zone)
		for range n {
			d.wheel(down, x+2, y+1)
		}
	}}
}

func tsend(label string, msg Msg) traceStep {
	return traceStep{"event " + label, func(d *driver) { d.send(msg) }}
}

func tresize(w, h int) traceStep {
	return traceStep{fmt.Sprintf("resize %dx%d", w, h), func(d *driver) { d.resize(w, h) }}
}

func twait(label string, fn func(d *driver)) traceStep {
	return traceStep{"wait " + label, fn}
}

type traceScenario struct {
	name  string
	world func() goldenWorld
	steps []traceStep
}

// traceState is what the user sees of the model, one line per aspect.
func traceState(m Model) string {
	var sb strings.Builder
	view := map[selectedView]string{viewAccounts: "accounts", viewChats: "chats", viewChat: "chat"}[m.selectedView]
	chat := "-"
	if c, ok := m.currentChat(); ok {
		chat = c.Address
	}
	msgs := m.currentMessages()
	fmt.Fprintf(&sb, "  view=%s account=%d chat=%s list=%d msg=%d/%d\n", view, m.currentAccount, chat, m.chats.Index(), m.selectedMsg, len(msgs))
	fmt.Fprintf(&sb, "  compose=%q line=%d col=%d", m.input.Value(), m.input.Line(), m.input.Column())
	if m.editingMsg != (msgRef{}) {
		fmt.Fprintf(&sb, " editing=%s", traceRef(m.editingMsg))
	}
	if m.replyTo != (msgRef{}) {
		fmt.Fprintf(&sb, " reply=%s", traceRef(m.replyTo))
	}
	for _, a := range m.pendingAttachments {
		fmt.Fprintf(&sb, " attach=%s", filepath.Base(a.path))
	}
	sb.WriteString("\n")
	if top := m.modals.Top(); top != nil {
		fmt.Fprintf(&sb, "  modal=%q\n", top.Title)
	}
	if m.noticeText != "" {
		fmt.Fprintf(&sb, "  notice=%q\n", m.noticeText)
	}
	fmt.Fprintf(&sb, "  scroll=%d sidebar=%d hidden=%t input=%d\n", m.viewport.YOffset(), m.sidebarWidth(), m.sidebarHidden, m.input.Height())
	return sb.String()
}

func traceRef(r msgRef) string {
	switch {
	case r.id != "":
		return r.id
	case r.localID != "":
		return "local"
	}
	return fmt.Sprint(r.storeID)
}

// runTrace plays sc at 100x30, returning the trace text.
func runTrace(t *testing.T, sc traceScenario) string {
	t.Helper()
	fixClock(t)
	w := sc.world()
	rec := &recordingDaemon{d: goldenDaemon{}}
	w.daemon = rec
	d := w.start(t, 100, 30)
	var sb strings.Builder
	flush := func(label string) {
		fmt.Fprintf(&sb, "> %s\n", label)
		for _, c := range rec.take() {
			fmt.Fprintf(&sb, "  call %s\n", c)
		}
		sb.WriteString(traceState(d.m))
	}
	flush("start")
	for _, st := range sc.steps {
		st.do(d)
		flush(st.label)
	}
	return normalizeTrace(sb.String())
}

// Values made of the wall clock or a process-wide counter, normalized so a
// trace doesn't depend on when or after what it ran.
var (
	localIDRe   = regexp.MustCompile(`local-\d+-\d+`)
	pasteFileRe = regexp.MustCompile(`kage-(paste|clipboard)-\d{8}-\d{6}\.\d{3}`)
)

func normalizeTrace(s string) string {
	s = showGoldenHome(s)
	s = localIDRe.ReplaceAllString(s, "local-ID")
	return pasteFileRe.ReplaceAllString(s, "kage-$1-TIME")
}

func TestBehaviourTraces(t *testing.T) {
	for _, sc := range traceScenarios {
		t.Run(sc.name, func(t *testing.T) {
			got := runTrace(t, sc)
			path := filepath.Join("testdata", "trace", sc.name+".txt")
			if os.Getenv(grid.FromOldEnv) == "1" {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("%s differs:\n%s", path, lineDiff(string(want), got))
			}
		})
	}
}

// lineDiff shows the first lines where want and got part.
func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var sb strings.Builder
	shown := 0
	for i := 0; i < max(len(w), len(g)) && shown < 12; i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			fmt.Fprintf(&sb, "line %d\n  want %s\n  got  %s\n", i+1, wl, gl)
			shown++
		}
	}
	return sb.String()
}
