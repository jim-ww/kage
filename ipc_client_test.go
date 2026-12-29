package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jim-ww/kage/ui"
)

// loop is a program that hands every message to update in turn, from
// one goroutine, as the TUI's runtime does.
type loop struct {
	msgs chan ui.Msg
	done chan struct{}
}

func runLoop(update func(ui.Msg)) *loop {
	l := &loop{msgs: make(chan ui.Msg, 16), done: make(chan struct{})}
	go func() {
		for {
			select {
			case msg := <-l.msgs:
				update(msg)
			case <-l.done:
				return
			}
		}
	}()
	return l
}

func (l *loop) Send(msg ui.Msg) {
	select {
	case l.msgs <- msg:
	case <-l.done:
	}
}

func (l *loop) Quit() { close(l.done) }

// recordingModel reports every Msg it receives on a channel, so the test
// can observe what actually reached the program.
type recordingModel struct {
	received chan ui.Msg
}

func (m recordingModel) Update(msg ui.Msg) {
	select {
	case m.received <- msg:
	default:
	}
}

// stallingModel blocks inside Update on the first PresenceMsg until release
// is closed, the way the real Update stalls in a synchronous daemon call,
// and reports the From of every PresenceMsg it receives.
type stallingModel struct {
	stalled  chan struct{}
	release  chan struct{}
	received chan string
}

func (m stallingModel) Update(msg ui.Msg) {
	pm, ok := msg.(ui.PresenceMsg)
	if !ok {
		return
	}
	if pm.From == "0" {
		close(m.stalled)
		<-m.release
	}
	m.received <- pm.From
}

func TestIPCClientKeepsEveryEventWhileUpdateIsBusy(t *testing.T) {
	const n = 300
	model := stallingModel{stalled: make(chan struct{}), release: make(chan struct{}), received: make(chan string, n+1)}
	p := runLoop(model.Update)
	defer p.Quit()

	c := newIPCClient()
	c.setProgram(p)
	c.handleEvent(ui.PresenceMsg{From: "0"})
	<-model.stalled
	for i := 1; i <= n; i++ {
		c.handleEvent(ui.PresenceMsg{From: strconv.Itoa(i)})
	}
	close(model.release)

	deadline := time.After(5 * time.Second)
	for want := 0; want <= n; want++ {
		select {
		case got := <-model.received:
			if got != strconv.Itoa(want) {
				t.Fatalf("event %d arrived as %q: events were dropped or reordered", want, got)
			}
		case <-deadline:
			t.Fatalf("only %d of %d events reached the program", want, n+1)
		}
	}
}

// Avatars are drawn anew when the program hears of a change, one that can't
// be shown included: it takes the old picture down.
func TestAvatarThatCantBeShownStillRedraws(t *testing.T) {
	received := make(chan ui.Msg, 1)
	p := runLoop(func(msg ui.Msg) { received <- msg })
	defer p.Quit()
	ev := ui.AvatarUpdatedMsg{JID: "alice@localhost", Path: filepath.Join(t.TempDir(), "missing.png")}
	go dispatch(p, ev)
	select {
	case msg := <-received:
		if msg != ui.Msg(ev) {
			t.Fatalf("got %+v, want %+v", msg, ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the program never heard of the avatar's change")
	}
}

// The avatars on disk are loaded with the window up already: it hears of
// each one, the cached ones after the local ones they override.
func TestWindowHearsOfLocalAvatars(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Cleanup(ui.ClearAvatarImages)
	local := t.TempDir()
	t.Setenv("KAGE_AVATAR_DIR", local)
	cache, err := avatarCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	var want []ui.Msg
	for _, path := range []string{filepath.Join(local, "alice@localhost.png"), filepath.Join(cache, "alice@localhost.png")} {
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		want = append(want, ui.AvatarUpdatedMsg{JID: "alice@localhost", Path: path})
	}
	var got sentMsgs
	loadLocalAvatars(&got)
	if !slices.Equal(got, want) {
		t.Errorf("the window heard %+v, want %+v", got, want)
	}
}

// sentMsgs is a program that keeps what it's sent.
type sentMsgs []ui.Msg

func (s *sentMsgs) Send(msg ui.Msg) { *s = append(*s, msg) }

// A daemon event that arrives while the TUI is still starting up (between
// ipc.Dial and setProgram in main) reaches the program once it exists;
// nothing would ever resync a presence lost there.
func TestIPCClientDoesNotDropEventsBeforeProgramReady(t *testing.T) {
	c := newIPCClient()
	c.handleEvent(ui.PresenceMsg{AccountIdx: 1, From: "alice@localhost", Presence: ui.PresenceOnline})

	// Roomy enough that nothing else sent can fill the buffer and get our
	// PresenceMsg dropped by the non-blocking send in Update.
	model := recordingModel{received: make(chan ui.Msg, 64)}
	p := runLoop(model.Update)
	defer p.Quit()

	c.setProgram(p)

	// What this test is about is only whether the event buffered before
	// setProgram arrives at all, so scan past anything else rather than
	// asserting on whatever happens to be first.
	deadline := time.After(3 * time.Second)
	var seen []string
	for {
		select {
		case msg := <-model.received:
			pm, ok := msg.(ui.PresenceMsg)
			if !ok {
				seen = append(seen, fmt.Sprintf("%T", msg))
				continue
			}
			if pm.AccountIdx != 1 || pm.From != "alice@localhost" || pm.Presence != ui.PresenceOnline {
				t.Fatalf("got %+v, want {AccountIdx:1 From:alice@localhost Presence:PresenceOnline}", pm)
			}
			return
		case <-deadline:
			t.Fatalf("PresenceMsg buffered before setProgram was never delivered to the program (saw %v)", seen)
		}
	}
}
