package ui

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

// runCmds runs cmd's commands once each and returns what they produced. A
// command still running after a moment (a notification's timer) is left to
// itself.
func runCmds(cmd tea.Cmd) []tea.Msg {
	if cmd == nil || isTimerCmd(cmd) {
		return nil
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		batch, ok := msg.(tea.BatchMsg)
		if !ok {
			return []tea.Msg{msg}
		}
		var out []tea.Msg
		for _, sub := range batch {
			out = append(out, runCmds(sub)...)
		}
		return out
	case <-time.After(200 * time.Millisecond):
		return nil
	}
}

// settleSends runs cmd's commands, applies every textSentMsg to m, and
// returns m, the rest of what the commands produced, and what applying the
// textSentMsgs returned.
func settleSends(t *testing.T, m Model, cmd tea.Cmd) (Model, []tea.Msg, tea.Cmd) {
	t.Helper()
	var others []tea.Msg
	var applied []tea.Cmd
	for _, msg := range runCmds(cmd) {
		sent, ok := msg.(textSentMsg)
		if !ok {
			others = append(others, msg)
			continue
		}
		next, cmd, _ := m.handleEventMsg(sent)
		m = next
		applied = append(applied, cmd)
	}
	return m, others, tea.Batch(applied...)
}

// modelWithChat is a model with bob's chat open, sending through d.
func modelWithChat(d Daemon) Model {
	m := newTestModelWithSender(d, nil)
	chat := Chat{Address: "bob@example.test", EncryptionMode: "omemo-v1"}
	m.accounts = []Account{{Chats: []list.Item{chat}, Messages: map[int][]Message{}}}
	if cmd := m.chats.SetItems([]list.Item{chat}); cmd != nil {
		_ = cmd()
	}
	m.chats.Select(0)
	return m
}

func TestSendQueueRunsOneAtATimeInPushOrder(t *testing.T) {
	var q sendQueue
	var mu sync.Mutex
	var order []int
	running, most := 0, 0
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Add(1)
		q.push(func() {
			defer wg.Done()
			mu.Lock()
			running++
			most = max(most, running)
			mu.Unlock()
			// The earliest sleeps longest: run alongside, it would finish last.
			time.Sleep(time.Duration(5-i) * 5 * time.Millisecond)
			mu.Lock()
			running--
			order = append(order, i)
			mu.Unlock()
		})
	}
	wg.Wait()
	if most != 1 {
		t.Errorf("%d jobs ran at once, want 1", most)
	}
	for i, got := range order {
		if got != i {
			t.Fatalf("ran in order %v, want 0..4", order)
		}
	}
}

// blockingSender holds every Send until release is closed.
type blockingSender struct {
	fakeSuccessSender
	release chan struct{}
}

func (b *blockingSender) Send(int, string, string, SendOptions) (string, error) {
	<-b.release
	return "msg-id", nil
}

func TestSendTextDoesNotWaitForTheDaemon(t *testing.T) {
	sender := &blockingSender{release: make(chan struct{})}
	m := modelWithChat(sender)
	m.input.SetValue("hello")

	returned := make(chan tea.Cmd, 1)
	go func() { returned <- m.sendCurrentInput() }()
	var cmd tea.Cmd
	select {
	case cmd = <-returned:
	case <-time.After(2 * time.Second):
		close(sender.release)
		t.Fatal("sending waited for the daemon's answer")
	}

	msgs := m.currentMessages()
	if len(msgs) != 1 || msgs[0].Content != "hello" || msgs[0].ID != "" {
		t.Fatalf("echo before the answer = %+v, want the text without an ID", msgs)
	}

	close(sender.release)
	m, _, _ = settleSends(t, m, cmd)
	if got := m.currentMessages()[0]; got.ID != "msg-id" || got.Failed || got.Pending {
		t.Fatalf("after the answer: %+v, want ID msg-id, neither failed nor pending", got)
	}
}

// orderSender records the bodies Send is called with; the first call is
// slow.
type orderSender struct {
	fakeSuccessSender
	mu     sync.Mutex
	bodies []string
}

func (o *orderSender) Send(_ int, _ string, body string, _ SendOptions) (string, error) {
	o.mu.Lock()
	first := len(o.bodies) == 0
	o.mu.Unlock()
	if first {
		time.Sleep(50 * time.Millisecond)
	}
	o.mu.Lock()
	o.bodies = append(o.bodies, body)
	o.mu.Unlock()
	return "id-" + body, nil
}

func TestSendTextKeepsTypedOrder(t *testing.T) {
	sender := &orderSender{}
	m := modelWithChat(sender)
	m.input.SetValue("first")
	first := m.sendCurrentInput()
	m.input.SetValue("second")
	second := m.sendCurrentInput()

	// Commands run in no particular order; the later one starts first here.
	var wg sync.WaitGroup
	for _, c := range []tea.Cmd{second, first} {
		wg.Go(func() { runCmds(c) })
	}
	wg.Wait()

	if len(sender.bodies) != 2 || sender.bodies[0] != "first" || sender.bodies[1] != "second" {
		t.Fatalf("sent %v, want [first second]", sender.bodies)
	}
}

// TestASendingMessageCantBeChangedYet: until the daemon answers, an edit,
// delete or reaction would stay local while the message goes out as typed.
func TestASendingMessageCantBeChangedYet(t *testing.T) {
	sender := &blockingSender{release: make(chan struct{})}
	m := modelWithChat(sender)
	m.input.SetValue("hello")
	cmd := m.sendCurrentInput()
	m.selectedMsg = 0

	for name, act := range map[string]func(*Model) tea.Cmd{
		"edit":           (*Model).actionEditMessage,
		"delete":         (*Model).actionDeleteMessage,
		"confirm delete": (*Model).deleteSelectedMessage,
		"react":          (*Model).actionReactMessage,
	} {
		m.noticeText = ""
		act(&m)
		if m.noticeText != stillSending {
			t.Errorf("%s: notice %q, want %q", name, m.noticeText, stillSending)
		}
	}
	if !m.editingMsg.empty() || m.modals.Open() {
		t.Fatal("an edit or a dialog was opened for a message still sending")
	}
	if msgs := m.currentMessages(); len(msgs) != 1 || msgs[0].Retracted {
		t.Fatalf("messages = %+v, want it untouched", msgs)
	}

	close(sender.release)
	m, _, _ = settleSends(t, m, cmd)
	m.noticeText = ""
	m.actionEditMessage()
	if m.editingMsg.empty() {
		t.Fatalf("can't edit once sent: notice %q", m.noticeText)
	}
}

func TestSentEchoGivesWayToItsStoredCopy(t *testing.T) {
	m := modelWithChat(&fakeSuccessSender{})
	m.input.SetValue("hello")
	cmd := m.sendCurrentInput()
	echo := m.currentMessages()[0]

	// The stored copy arrives first, stamped a moment before the echo.
	m = updated(t, m, HistoryWindowMsg{AccountIdx: 0, From: "bob@example.test", Messages: []Message{
		{ID: "msg-id", Content: "hello", IsMe: true, SentAt: echo.SentAt.Add(-time.Second)},
	}})
	m, _, _ = settleSends(t, m, cmd)

	msgs := m.currentMessages()
	if len(msgs) != 1 || msgs[0].ID != "msg-id" || msgs[0].LocalID != "" {
		t.Fatalf("messages = %+v, want only the stored copy", msgs)
	}
}

func TestASlowChatHoldsBackNoOther(t *testing.T) {
	var qs sendQueues
	release := make(chan struct{})
	defer close(release)
	qs.chat(0, "slow@example.test").push(func() { <-release })
	select {
	case <-qs.chat(0, "other@example.test").after():
	case <-time.After(2 * time.Second):
		t.Fatal("a send to another chat waited for the slow one")
	}
	if qs.chat(0, "slow@example.test") != qs.chat(0, "slow@example.test") {
		t.Fatal("a chat got a second queue")
	}
}

// gatedSender holds every Send until release is closed, records each, and
// fails them with err.
type gatedSender struct {
	fakeSuccessSender
	release chan struct{}
	err     error
	mu      sync.Mutex
	sent    []SendOptions
	bodies  []string
}

func (g *gatedSender) Send(_ int, _ string, body string, opts SendOptions) (string, error) {
	<-g.release
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sent, g.bodies = append(g.sent, opts), append(g.bodies, body)
	if g.err != nil {
		return "", g.err
	}
	return "new-id", nil
}

// TestChangesDoNotWaitForTheDaemon: an edit, a reaction and a retraction
// return before the daemon answers, and go out in that order, after what
// was sent before in the chat.
func TestChangesDoNotWaitForTheDaemon(t *testing.T) {
	sender := &gatedSender{release: make(chan struct{})}
	m := modelWithChat(sender)
	m.setCurrentMessages([]Message{{ID: "m1", Content: "helo", IsMe: true, Author: "me"}})
	m.selectedMsg = 0

	var cmds []tea.Cmd
	acts := []func(){
		func() { m.input.SetValue("earlier"); cmds = append(cmds, m.sendCurrentInput()) },
		func() {
			m.selectedMsg = 0
			m.actionEditMessage()
			m.setComposeValue("hello")
			cmds = append(cmds, m.sendCurrentInput())
		},
		func() { m.selectedMsg = 0; cmds = append(cmds, m.sendReaction(0, []string{"👍"})) },
		func() { m.selectedMsg = 0; cmds = append(cmds, m.deleteSelectedMessage()) },
	}
	for i, act := range acts {
		done := make(chan struct{})
		go func() { act(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			close(sender.release)
			t.Fatalf("action %d waited for the daemon's answer", i)
		}
	}
	if got := m.currentMessages()[0]; got.Content != "hello" || !got.Edited {
		t.Fatalf("the edit isn't shown before the answer: %+v", got)
	}

	close(sender.release)
	var wg sync.WaitGroup
	for _, c := range slices.Backward(cmds) {
		wg.Go(func() { runCmds(c) })
	}
	wg.Wait()
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.sent) != 4 || sender.bodies[0] != "earlier" ||
		sender.sent[1].ReplaceID != "m1" || sender.bodies[1] != "hello" ||
		sender.sent[2].ReactionTargetID != "m1" || sender.sent[3].RetractID != "m1" {
		t.Fatalf("sent %q %+v, want the message, then the edit, reaction and retraction of m1", sender.bodies, sender.sent)
	}
}

func TestAChangeNotDeliveredIsShown(t *testing.T) {
	sender := &gatedSender{release: make(chan struct{}), err: errors.New("no route")}
	close(sender.release)
	m := modelWithChat(sender)
	m.setCurrentMessages([]Message{{ID: "m1", Content: "hi", IsMe: true, Author: "me"}})
	cmd := m.sendReaction(0, []string{"👍"})
	for _, msg := range runCmds(cmd) {
		if _, ok := msg.(changeSentMsg); ok {
			m = updated(t, m, msg)
		}
	}
	if m.noticeText != "reaction not delivered: no route" {
		t.Fatalf("notice %q, want the reaction's failure", m.noticeText)
	}
}

// TestAResendDoesNotWaitForTheDaemon: a failed message resent is sending
// until the daemon answers, and failing again keeps the ID it supersedes.
func TestAResendDoesNotWaitForTheDaemon(t *testing.T) {
	sender := &gatedSender{release: make(chan struct{}), err: errors.New("no route")}
	m := modelWithChat(sender)
	m.setCurrentMessages([]Message{{ID: "old", LocalID: "l1", Content: "hi", IsMe: true, Author: "me", Failed: true}})
	m.selectedMsg = 0

	returned := make(chan tea.Cmd, 1)
	go func() { returned <- m.actionRetryMessage() }()
	var cmd tea.Cmd
	select {
	case cmd = <-returned:
	case <-time.After(2 * time.Second):
		close(sender.release)
		t.Fatal("resending waited for the daemon's answer")
	}
	if got := m.currentMessages()[0]; !got.sending() || !got.Encrypted {
		t.Fatalf("before the answer: %+v, want it sending, encrypted as the chat is", got)
	}

	close(sender.release)
	m, _, _ = settleSends(t, m, cmd)
	got := m.currentMessages()[0]
	if !got.Failed || got.ID != "old" || got.Encrypted {
		t.Fatalf("after failing again: %+v, want it failed under ID old, unencrypted", got)
	}
	if len(sender.sent) != 1 || sender.sent[0].SupersedesID != "old" || sender.sent[0].LocalID != "l1" {
		t.Fatalf("sent %+v, want one resend superseding old under l1", sender.sent)
	}
}
