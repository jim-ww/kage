package main

import (
	"fmt"
	"io"
	"strconv"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/jim-ww/kage/ui"
)

// recordingModel is a minimal tea.Model that reports every Msg it receives
// on a channel, so the test can observe what actually reached the program.
type recordingModel struct {
	received chan tea.Msg
}

func (m recordingModel) Init() tea.Cmd { return nil }
func (m recordingModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.QuitMsg); ok {
		return m, tea.Quit
	}
	select {
	case m.received <- msg:
	default:
	}
	return m, nil
}
func (m recordingModel) View() tea.View { return tea.NewView("") }

// stallingModel blocks inside Update on the first PresenceMsg until release
// is closed, the way the real Update stalls in a synchronous daemon call,
// and reports the From of every PresenceMsg it receives.
type stallingModel struct {
	stalled  chan struct{}
	release  chan struct{}
	received chan string
}

func (m stallingModel) Init() tea.Cmd { return nil }
func (m stallingModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	pm, ok := msg.(ui.PresenceMsg)
	if !ok {
		return m, nil
	}
	if pm.From == "0" {
		close(m.stalled)
		<-m.release
	}
	m.received <- pm.From
	return m, nil
}
func (m stallingModel) View() tea.View { return tea.NewView("") }

func TestIPCClientKeepsEveryEventWhileUpdateIsBusy(t *testing.T) {
	const n = 300
	model := stallingModel{stalled: make(chan struct{}), release: make(chan struct{}), received: make(chan string, n+1)}
	p := tea.NewProgram(model, tea.WithoutRenderer(), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutSignalHandler())
	go p.Run()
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

// A daemon event that arrives while the TUI is still starting up (between
// ipc.Dial and setProgram in main) reaches the program once it exists;
// nothing would ever resync a presence lost there.
func TestIPCClientDoesNotDropEventsBeforeProgramReady(t *testing.T) {
	c := newIPCClient()
	c.handleEvent(ui.PresenceMsg{AccountIdx: 1, From: "alice@localhost", Presence: ui.PresenceOnline})

	// Roomy enough that bubbletea's own startup traffic can't fill the buffer
	// and get our PresenceMsg dropped by the non-blocking send in Update.
	model := recordingModel{received: make(chan tea.Msg, 64)}
	p := tea.NewProgram(model, tea.WithoutRenderer(), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutSignalHandler())
	go p.Run()
	defer p.Quit()

	c.setProgram(p)

	// bubbletea delivers its own startup messages (color profile, window
	// size, ...) to the model too, and which of those land - and in what
	// order relative to ours - is an implementation detail that changes
	// between versions. What this test is about is only whether the event
	// buffered before setProgram arrives at all, so scan past anything else
	// rather than asserting on whatever happens to be first.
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
