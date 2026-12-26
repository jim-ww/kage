package ui

import (
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/rowlist"
)

// threeChatsModel is a model with chats a, b and c, the one at open being
// written to.
func threeChatsModel(t *testing.T, open int) (Model, *sentRecorder) {
	t.Helper()
	d := &sentRecorder{}
	m := newTestModelWithSender(d, nil)
	chats := []Chat{{Name: "a", Address: "a@x"}, {Name: "b", Address: "b@x"}, {Name: "c", Address: "c@x"}}
	messages := map[int][]Message{}
	for i, c := range chats {
		messages[i] = []Message{{ID: "1" + c.Name, Content: "one", IsMe: true}, {ID: "2" + c.Name, Content: "two", IsMe: true}}
	}
	m.accounts = []Account{{Name: "me@x", Chats: chats, Messages: messages}}
	m.chats.SetItems(chatItems(chats))
	return openTestChat(m, open), d
}

func openTestChat(m Model, visible int) Model {
	m.chats.Select(visible)
	next, _ := m.openCurrentChat()
	return next.(Model)
}

// sentRecorder records what's sent, as "to: body".
type sentRecorder struct {
	stubDaemon
	sent []string
}

func (d *sentRecorder) Send(_ int, to, body string, _ SendOptions) (string, error) {
	d.sent = append(d.sent, to+": "+body)
	return "id", nil
}

func (m Model) sendTyped() { runCmd(m.sendCurrentInput()) }

// TestOtherChatGoneKeepsOpenOne: a chat hidden or removed elsewhere leaves
// the open one open, with what's typed in it.
func TestOtherChatGoneKeepsOpenOne(t *testing.T) {
	for name, gone := range map[string]Msg{
		"removed":         ChatRemovedMsg{Address: "a@x"},
		"contact removed": ContactRemovedMsg{Address: "a@x"},
		"hidden":          ChatSettingMsg{AccountJID: "me@x", ChatAddress: "a@x", Setting: ChatHidden, On: true},
	} {
		t.Run(name, func(t *testing.T) {
			m, d := threeChatsModel(t, 1)
			m.input.SetValue("for b")
			if _, ok := gone.(ContactRemovedMsg); ok {
				m.openContactManager()
			}
			next, _ := m.Update(gone)
			m = next.(Model)
			if len(m.accounts[0].Chats) != 2 {
				t.Fatalf("chats = %v, want a gone", chatAddresses(m))
			}
			if got := m.selectedAddress(); got != "b@x" {
				t.Fatalf("on %s, want still on b", got)
			}
			m.sendTyped()
			if got := strings.Join(d.sent, ","); got != "b@x: for b" {
				t.Errorf("sent %q", got)
			}
		})
	}
}

// TestOpenChatGone: what's typed for a chat that goes isn't sent to the one
// taking its place.
func TestOpenChatGone(t *testing.T) {
	m, d := threeChatsModel(t, 1)
	m.input.SetValue("for b")
	next, _ := m.Update(ChatRemovedMsg{Address: "b@x"})
	m = next.(Model)
	if m.selectedView == viewChat {
		t.Error("still in the chat pane")
	}
	m.sendTyped() // the send button is there in any pane
	if len(d.sent) != 0 {
		t.Errorf("sent %q", d.sent)
	}
}

// TestReplyAndFilesStayWithChat: a reply and files picked in one chat aren't
// taken to the next, and are there when it's opened again.
func TestReplyAndFilesStayWithChat(t *testing.T) {
	m, _ := threeChatsModel(t, 0)
	m.selectedMsg = 0
	m.actionReplyMessage()
	m.stageAttachment("/tmp/for-a")

	m = openTestChat(m, 1)
	if !m.replyTo.empty() || len(m.pendingAttachments) != 0 {
		t.Errorf("in b: replying to %+v with %v", m.replyTo, m.pendingAttachments)
	}
	m = openTestChat(m, 0)
	if m.replyTo.id != "1a" || len(m.pendingAttachments) != 1 {
		t.Errorf("back in a: replying to %+v with %v", m.replyTo, m.pendingAttachments)
	}
}

// TestLeavingEditKeepsDraft: opening another chat while editing gives up the
// edit, not the draft.
func TestLeavingEditKeepsDraft(t *testing.T) {
	m, _ := threeChatsModel(t, 0)
	m.input.SetValue("draft")
	m.selectedMsg = 1
	m.actionEditMessage()
	if m.composeValue() != "two" {
		t.Fatalf("editing %q", m.composeValue())
	}
	m = openTestChat(m, 1)
	if got := m.accounts[0].Chats[0].Draft; got != "draft" {
		t.Errorf("a's draft = %q", got)
	}
	if !m.editingMsg.empty() || m.composeValue() != "" {
		t.Errorf("in b: editing %+v, %q", m.editingMsg, m.composeValue())
	}
}

// TestFilterSurvivesListChanges: with the list filtered, changes to it keep
// the filter, the chat selected and what's shown.
func TestFilterSurvivesListChanges(t *testing.T) {
	m, _ := threeChatsModel(t, 0)
	m.setSelectedView(viewChats)
	for _, k := range []Msg{keyText("/"), keyText("c"), evKey("enter")} {
		next, _ := m.Update(k)
		m = next.(Model)
	}
	check := func(when string) {
		t.Helper()
		if m.chats.FilterState() != rowlist.FilterApplied || len(m.chats.VisibleItems()) != 1 || m.selectedAddress() != "c@x" {
			t.Errorf("%s: %d shown, on %q", when, len(m.chats.VisibleItems()), m.selectedAddress())
		}
	}
	check("filtered")
	next, _ := m.Update(IncomingMessageMsg{From: "b@x", Message: Message{ID: "3", Content: "new", SentAt: goldenNow}})
	m = next.(Model)
	check("after a message")
	next, _ = m.Update(ChatRemovedMsg{Address: "a@x"})
	m = next.(Model)
	check("after a chat went")
}

// TestDeleteAsksAboutOneMessage: the message deleted is the one the question
// was about, whichever is selected by the time it's answered.
func TestDeleteAsksAboutOneMessage(t *testing.T) {
	m, _ := threeChatsModel(t, 0)
	m.autofocus = AutofocusAll
	m.selectedMsg = 0
	m.actionDeleteMessage()
	next, _ := m.Update(IncomingMessageMsg{From: "a@x", Message: Message{ID: "3", Content: "new", SentAt: goldenNow}})
	m = next.(Model)
	m.selectedMsg = 1
	next, _ = m.Update(keyText("y"))
	m = next.(Model)
	for i, msg := range m.currentMessages() {
		if msg.Retracted != (i == 0) {
			t.Errorf("message %d retracted: %v", i, msg.Retracted)
		}
	}
}
