package ui

import (
	"errors"
	"testing"
)

// TestMessageDuringHistoryLoad: a message that comes while the latest ones
// load, from older ones, is shown with them, once, though the load missed it.
func TestMessageDuringHistoryLoad(t *testing.T) {
	d, e, f := stored("d", 4), stored("e", 5), stored("f", 6)
	loads := map[string]func(*Model) Cmd{
		"jumping to the latest": (*Model).jumpToLatestMessage,
		"paging down":           (*Model).maybeLoadNewerHistory,
	}
	arrivals := map[string]Msg{
		"live":   IncomingMessageMsg{From: previewed, Message: f},
		"synced": HistorySyncedMsg{From: previewed, Messages: []Message{f}},
	}
	for how, load := range loads {
		for arrival, msg := range arrivals {
			for name, window := range map[string]HistoryWindowMsg{"missed": historyNow(d, e), "had": historyNow(d, e, f)} {
				t.Run(how+", "+arrival+", "+name, func(t *testing.T) {
					m := page(t, unsentModel(t), oldest)
					m.daemon = &replayLoader{fakeSuccessSender: &fakeSuccessSender{}, reply: window}
					cmd := load(&m)
					m = run(t, m, msg)
					wantLoaded(t, m, "ab")
					m = answered(t, m, cmd)
					wantLoaded(t, m, "def")
					if got := previewedChat(t, m); got.LastMessage != "f" || got.HistoryAfter != 0 {
						t.Errorf("previewed %q, %d newer counted", got.LastMessage, got.HistoryAfter)
					}
				})
			}
		}
	}
}

// TestMessageDuringLoadOfOlder: one that comes while older messages load
// isn't put among them, nor kept for a later load, which has it or knows it
// deleted.
func TestMessageDuringLoadOfOlder(t *testing.T) {
	for name, answer := range map[string]HistoryWindowMsg{
		"loaded": oldest,
		"failed": {From: previewed, Err: errors.New("no daemon")},
	} {
		t.Run(name, func(t *testing.T) {
			m := page(t, unsentModel(t), middle)
			loader := &replayLoader{fakeSuccessSender: &fakeSuccessSender{}, reply: answer}
			m.daemon = loader
			cmd := m.maybeLoadOlderHistory()
			m = run(t, m, IncomingMessageMsg{From: previewed, Message: stored("f", 6)})
			m = answered(t, m, cmd)
			want := "ab"
			if name == "failed" {
				want = "bd"
			}
			wantLoaded(t, m, want)
			loader.reply = latest
			m = answered(t, m, m.jumpToLatestMessage())
			wantLoaded(t, m, "de")
		})
	}
}

// TestMessageDuringLoadLeftBehind: the answer to a load started before
// switching to another account has what came meanwhile too.
func TestMessageDuringLoadLeftBehind(t *testing.T) {
	m := page(t, unsentModel(t), oldest)
	m.accounts = append(m.accounts, Account{Name: "other@example.test"})
	m.daemon = &replayLoader{fakeSuccessSender: &fakeSuccessSender{}, reply: latest}
	cmd := m.jumpToLatestMessage()
	m.switchAccount(1)
	m = run(t, m, IncomingMessageMsg{From: previewed, Message: stored("f", 6)})
	m = answered(t, m, cmd)
	wantLoaded(t, m, "def")
}
