package ui

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

// fakeTypingDaemon records the typing states and messages it's sent, a
// state only once release, if set, lets it go; stuck then says one waits.
type fakeTypingDaemon struct {
	fakeSuccessSender
	stuck, release chan struct{}

	mu  sync.Mutex
	err error
	got []string
}

func (f *fakeTypingDaemon) SetTyping(_ int, to string, typing Typing) error {
	if f.release != nil {
		f.stuck <- struct{}{}
		<-f.release
	}
	name := map[Typing]string{TypingComposing: "composing", TypingPaused: "paused", TypingStopped: "stopped"}[typing]
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, fmt.Sprintf("%s %s", to, name))
	return f.err
}

func (f *fakeTypingDaemon) Send(_ int, to, body string, _ SendOptions) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, fmt.Sprintf("%s says %s", to, body))
	return "id", nil
}

func (f *fakeTypingDaemon) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

func (f *fakeTypingDaemon) check(t *testing.T, want ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.got, want) {
		t.Fatalf("the daemon got %q, want %q", f.got, want)
	}
}

// waitSent waits for what's queued to addrs.
func waitSent(t *testing.T, m Model, addrs ...string) {
	t.Helper()
	for _, addr := range addrs {
		select {
		case <-m.sends.chat(m.currentAccount, addr).after():
		case <-time.After(5 * time.Second):
			t.Fatalf("the queue to %s never emptied", addr)
		}
	}
}

// updateAtOnce applies msg, failing if Update waits for the daemon.
func updateAtOnce(t *testing.T, m Model, msg Msg) (Model, Cmd) {
	t.Helper()
	type result struct {
		m   Model
		cmd Cmd
	}
	done := make(chan result, 1)
	go func() {
		next, cmd := m.Update(msg)
		done <- result{next.(Model), cmd}
	}()
	select {
	case r := <-done:
		return r.m, r.cmd
	case <-time.After(5 * time.Second):
		t.Fatalf("Update(%T) waited for the daemon", msg)
		return m, nil
	}
}

func newStuckTypingDaemon() *fakeTypingDaemon {
	return &fakeTypingDaemon{stuck: make(chan struct{}, 10), release: make(chan struct{})}
}

const bobAddr, carolAddr = "bob@example.test", "carol@example.test"

func newTypingModel(d *fakeTypingDaemon) Model {
	m := newTestModelWithMessages(nil, d)
	m.input.Focus()
	return m
}

// TestTypingStates: typing is composing, a draft left alone paused, typing
// again composing, an emptied box stopped, and a sent message needs no
// stop of its own (XEP-0085 §5.2, §5.3).
func TestTypingStates(t *testing.T) {
	d := &fakeTypingDaemon{}
	m := newTypingModel(d)
	step := func(msg Msg) {
		m = run(t, m, msg)
		waitSent(t, m, bobAddr)
	}
	step(keyText("h"))
	step(keyText("i"))
	step(typingPauseMsg{addr: bobAddr, gen: m.typingGen})
	step(keyText("!"))
	for range 3 {
		step(evKey("backspace"))
	}
	step(keyText("x"))
	step(evKey("enter"))
	if m.composeValue() != "" {
		t.Fatalf("enter left %q unsent", m.composeValue())
	}
	d.check(t, bobAddr+" composing", bobAddr+" paused", bobAddr+" composing", bobAddr+" stopped",
		bobAddr+" composing", bobAddr+" says x")
}

// TestTypingToldWithoutKeystroke: the compose box changing by something else
// than typing, with no message sent to say so, tells the contact too.
func TestTypingToldWithoutKeystroke(t *testing.T) {
	const composing, paused, stopped = bobAddr + " composing", bobAddr + " paused", bobAddr + " stopped"
	edit := []Msg{evKey("ctrl+e"), keyText("!")}
	unedit := append(slices.Clone(edit), evKey("backspace"))
	for name, tc := range map[string]struct {
		keys []Msg
		want []string
	}{
		"edit confirmed unchanged":         {append(slices.Clone(unedit), evKey("enter")), []string{composing, stopped}},
		"edit confirmed unchanged, paused": {append(slices.Clone(unedit), typingPauseMsg{addr: bobAddr, gen: 2}, evKey("enter")), []string{composing, paused, stopped}},
		"edit confirmed":                   {append(slices.Clone(edit), evKey("enter")), []string{composing, bobAddr + " says mine!"}},
		"edit left":                        {append(slices.Clone(edit), evKey("esc")), []string{composing, stopped}},
		"edit left for a draft":            {append(append([]Msg{keyText("x")}, edit...), evKey("esc")), []string{composing, paused}},
		"undone":                           {[]Msg{keyText("x"), ctrlZKey()}, []string{composing, stopped}},
		"undone and redone":                {[]Msg{keyText("x"), ctrlZKey(), ctrlShiftZKey()}, []string{composing, stopped, composing}},
	} {
		t.Run(name, func(t *testing.T) {
			d := &fakeTypingDaemon{}
			m := newTestModelWithMessages([]Message{{ID: "1", Content: "mine", IsMe: true}}, d)
			m.input.Focus()
			for _, key := range tc.keys {
				m = run(t, m, key)
				waitSent(t, m, bobAddr)
			}
			d.check(t, tc.want...)
		})
	}
}

// TestTypingStoppedWithAFile: a file sent with nothing but a space typed
// says we've stopped now, not once it's uploaded.
func TestTypingStoppedWithAFile(t *testing.T) {
	d := &fakeTypingDaemon{}
	m := newTypingModel(d)
	m.pendingAttachments = []pendingAttachment{{path: "/nowhere/a.png", name: "a.png"}}
	m = run(t, m, keyText(" "))
	next, _ := m.Update(evKey("enter"))
	m = next.(Model)
	if len(m.pendingAttachments) > 0 {
		t.Fatal("the file wasn't sent")
	}
	waitSent(t, m, bobAddr)
	d.check(t, bobAddr+" composing", bobAddr+" stopped")
}

// TestTypingStoppedForItsAccount: switching accounts while typing tells the
// contact as the account it was typed from.
func TestTypingStoppedForItsAccount(t *testing.T) {
	d := &fakeTypingDaemon{}
	m := newTypingModel(d)
	m.accounts = append(m.accounts, Account{Chats: []Chat{{Address: carolAddr}}})
	m = run(t, m, keyText("x"))
	typed := m.sends.chat(0, bobAddr)
	m.switchAccount(1)
	<-typed.after()
	d.check(t, bobAddr+" composing", bobAddr+" paused")
	if m.typingActiveTo != "" {
		t.Errorf("still typing to %s", m.typingActiveTo)
	}
}

// TestTypingStoppedForAnEditGivenUp: switching accounts while editing a
// message leaves no draft, so the contact is told we've stopped.
func TestTypingStoppedForAnEditGivenUp(t *testing.T) {
	d := &fakeTypingDaemon{}
	m := newTestModelWithMessages([]Message{{ID: "1", Content: "mine", IsMe: true}}, d)
	m.accounts = append(m.accounts, Account{Chats: []Chat{{Address: carolAddr}}})
	m.input.Focus()
	m = run(t, m, evKey("ctrl+e"))
	m = run(t, m, keyText("!"))
	typed := m.sends.chat(0, bobAddr)
	m.switchAccount(1)
	<-typed.after()
	d.check(t, bobAddr+" composing", bobAddr+" stopped")
}

// TestTypingWaitsForNoDaemon: with the daemon stuck on a typing state the
// UI goes on, the message typed goes after its "composing", and of the
// states that waited only the newest is told.
func TestTypingWaitsForNoDaemon(t *testing.T) {
	d := newStuckTypingDaemon()
	m := newTypingModel(d)
	m, _ = updateAtOnce(t, m, keyText("a"))
	<-d.stuck
	m, _ = updateAtOnce(t, m, evKey("enter"))
	m, _ = updateAtOnce(t, m, keyText("b"))
	m, _ = updateAtOnce(t, m, typingPauseMsg{addr: bobAddr, gen: m.typingGen})
	m, _ = updateAtOnce(t, m, keyText("c"))
	m, _ = updateAtOnce(t, m, evKey("backspace"))
	m, _ = updateAtOnce(t, m, evKey("backspace"))
	if m.composeValue() != "" {
		t.Fatalf("compose box holds %q", m.composeValue())
	}
	d.check(t)
	close(d.release)
	waitSent(t, m, bobAddr)
	d.check(t, bobAddr+" composing", bobAddr+" says a", bobAddr+" stopped")
}

// TestLeavingAChatWhileTypingIsStuck: leaving for another chat waits for
// nothing either, and typing there doesn't lose the first one's "paused".
func TestLeavingAChatWhileTypingIsStuck(t *testing.T) {
	d := newStuckTypingDaemon()
	m := newTypingModel(d)
	carol := Chat{Address: carolAddr}
	m.accounts[0].Chats = append(m.accounts[0].Chats, carol)
	m.chats.SetItems(chatItems(m.accounts[0].Chats))
	m, _ = updateAtOnce(t, m, keyText("a"))
	<-d.stuck
	m, _ = updateAtOnce(t, m, evKey("esc"))
	if m.selectedView != viewChats {
		t.Fatal("esc didn't leave the chat")
	}
	m, _ = updateAtOnce(t, m, evKey("down"))
	m, _ = updateAtOnce(t, m, evKey("enter"))
	if chat, _ := m.currentChat(); chat.Address != carolAddr || m.selectedView != viewChat {
		t.Fatalf("not in carol's chat but %q", chat.Address)
	}
	m, _ = updateAtOnce(t, m, keyText("b"))
	close(d.release)
	waitSent(t, m, bobAddr, carolAddr)
	d.mu.Lock()
	defer d.mu.Unlock()
	var bob, carols []string
	for _, got := range d.got {
		if got == carolAddr+" composing" {
			carols = append(carols, got)
			continue
		}
		bob = append(bob, got)
	}
	if want := []string{bobAddr + " composing", bobAddr + " paused"}; !slices.Equal(bob, want) || len(carols) != 1 {
		t.Fatalf("the daemon got %q", d.got)
	}
}

// TestFailedComposingToldAgain: a "composing" that failed is told again by
// the next keystroke, one that got through isn't.
func TestFailedComposingToldAgain(t *testing.T) {
	d := &fakeTypingDaemon{err: errors.New("not connected")}
	m := newTypingModel(d)
	step := func(text string) {
		t.Helper()
		next, cmd := updateAtOnce(t, m, keyText(text))
		m = next
		for _, msg := range runCmds(cmd) {
			if _, ok := msg.(composingFailedMsg); ok {
				m, _ = updateAtOnce(t, m, msg)
			}
		}
	}
	step("a")
	d.fail(nil)
	step("b")
	step("c")
	d.check(t, bobAddr+" composing", bobAddr+" composing")
}
