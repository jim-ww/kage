package ui

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// TestMessageRowCacheMatchesFreshRender walks a row through the visual
// states a mouse sweep actually produces and asserts the cached rendering
// is byte-identical to rendering it from scratch. A key that failed to
// capture one of those states would show up here as a row that kept its
// previous state's styling.
func TestMessageRowCacheMatchesFreshRender(t *testing.T) {
	m := newMouseSweepBenchModel(30, 150)
	_ = m.View()
	msgs := m.currentMessages()
	cw := m.chatAreaWidth()
	nameWidth := maxSenderNameWidth(msgs)
	idx := 140

	states := []struct {
		name  string
		apply func(m *Model)
	}{
		{"plain", func(m *Model) { m.selectedMsg = -1; m.hover.id = "" }},
		{"selected", func(m *Model) { m.selectedMsg = idx; m.hover.id = "" }},
		{"hovered", func(m *Model) { m.selectedMsg = -1; m.hover.id = zoneMessage(idx) }},
		{"selected+hovered", func(m *Model) { m.selectedMsg = idx; m.hover.id = zoneMessage(idx) }},
		{"flashed", func(m *Model) { m.selectedMsg = -1; m.hover.id = ""; m.flashMsgIdx = idx }},
		{"plain again", func(m *Model) { m.selectedMsg = -1; m.hover.id = ""; m.flashMsgIdx = -1 }},
	}

	for _, st := range states {
		t.Run(st.name, func(t *testing.T) {
			st.apply(&m)

			// Uncached: same inputs, but with the cache detached so it has
			// to render from scratch.
			bare := m
			bare.msgRowCache = nil
			want := bare.renderMessageRow(msgs, idx, cw, nameWidth)

			// First call populates, second must hit — both must match.
			if got := m.renderMessageRow(msgs, idx, cw, nameWidth); got != want {
				t.Errorf("first (populating) render differs from uncached render")
			}
			if got := m.renderMessageRow(msgs, idx, cw, nameWidth); got != want {
				t.Errorf("cached render differs from uncached render")
			}
		})
	}
}

// mixedModel shows a room of 40 messages, some quoting others, with
// reactions, a mention, a long one, a call and a day's change among them.
func mixedModel(t *testing.T) Model {
	t.Helper()
	msgs := make([]Message, 40)
	for i := range msgs {
		msgs[i] = Message{ID: fmt.Sprint("id", i), Author: "bob", Content: fmt.Sprint("message ", i), SentAt: ts(13, 12, i)}
		if i >= 20 {
			msgs[i].SentAt = ts(14, 12, i)
		}
	}
	msgs[5].ReplyToID = "id3"
	msgs[6].ReplyToID, msgs[6].QuotedAuthor, msgs[6].QuotedPreview = "gone", "ann", "earlier"
	msgs[7].Reactions = []Reaction{{Emoji: "👍", Count: 1}}
	msgs[8].Content = "hi kagey"
	msgs[9].Content = strings.Repeat("line\n", 40)
	msgs[10] = Message{CallLog: &CallLogInfo{Direction: "incoming", Outcome: "answered", Duration: time.Minute}, SentAt: ts(13, 12, 10)}
	msgs[11].IsMe = true
	m := newTestModelWithMessages(msgs, &stubDaemon{})
	setNick(&m, "me")
	m.width, m.termHeight = 100, 40
	m.updateSizes()
	m.selectedMsg = 39
	m.refreshViewport()
	return m
}

// setNick makes the chat shown a room we're in as nick.
func setNick(m *Model, nick string) {
	chat, _ := m.currentChat()
	chat.Room, chat.Nick = true, nick
	m.chats.SetItem(m.currentChatIndex(), chat)
}

// refreshRendering refreshes m, returning how many rows that rendered
// rather than reused.
func refreshRendering(m *Model) int {
	had := map[*byte]bool{}
	for _, row := range m.rowCache().rows {
		had[unsafe.StringData(row.text)] = true
	}
	m.refreshViewport()
	n := 0
	for _, row := range m.rowCache().rows {
		if !had[unsafe.StringData(row.text)] {
			n++
		}
	}
	return n
}

// TestRefreshRendersWhatChanged: after a change, a refresh shows what
// rendering everything afresh would, but renders only the rows the change
// shows in.
func TestRefreshRendersWhatChanged(t *testing.T) {
	fixClock(t)
	for name, tc := range map[string]struct {
		change func(m *Model, msgs []Message)
		most   int // rows to render, all being 40
	}{
		"nothing":            {func(*Model, []Message) {}, 0},
		"edited":             {func(_ *Model, msgs []Message) { msgs[20].Content = "edited" }, 1},
		"edited, and quoted": {func(_ *Model, msgs []Message) { msgs[3].Content = "edited" }, 2},
		"delivered":          {func(_ *Model, msgs []Message) { msgs[11].Delivered = true }, 1},
		"reacted in place":   {func(_ *Model, msgs []Message) { msgs[7].Reactions[0].Count++ }, 1},
		"call, in place":     {func(_ *Model, msgs []Message) { msgs[10].CallLog.Outcome = "missed" }, 1},
		"expanded":           {func(m *Model, _ []Message) { m.expandedMsgs = map[string]bool{"id9": true} }, 1},
		"flashed":            {func(m *Model, _ []Message) { m.flashMsgIdx = 15 }, 1},
		"arrived": {func(m *Model, _ []Message) {
			m.appendAndTrim(0, 0, Message{ID: "n", Author: "bob", SentAt: ts(14, 13, 0)})
		}, 1},
		// The new first message, for its divider, the one arrived, and the
		// four with zones of their own: two quotes, reactions, "show more".
		"arrived at the limit": {func(m *Model, _ []Message) {
			m.maxMessagesPerChat = 40
			m.appendAndTrim(0, 0, Message{ID: "n", Author: "bob", SentAt: ts(14, 13, 0)})
		}, 6},
		"quoted one removed": {func(m *Model, msgs []Message) {
			m.accounts[0].Messages[0] = append(msgs[:3:3], msgs[4:]...)
		}, 5},
		"our nick":    {func(m *Model, _ []Message) { setNick(m, "kagey") }, 40},
		"longer name": {func(_ *Model, msgs []Message) { msgs[20].Author = "bartholomew" }, 40},
		"another year": {func(*Model, []Message) {
			now = func() time.Time { return goldenNow.AddDate(1, 0, 0) }
		}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			fixClock(t)
			m := mixedModel(t)
			was := m.viewportLines
			tc.change(&m, m.accounts[0].Messages[0])
			if n := refreshRendering(&m); n > tc.most {
				t.Errorf("rendered %d rows, want %d at most", n, tc.most)
			}
			afresh := m
			afresh.msgRowCache = nil
			want, _ := afresh.renderMessagesWithOffsets()
			if got := strings.Join(m.viewportLines, "\n"); got != want {
				t.Errorf("shows\n%s\nwant\n%s", plainText(got), plainText(want))
			}
			if name != "nothing" && slices.Equal(m.viewportLines, was) {
				t.Error("test setup: the change isn't shown")
			}
		})
	}
}

// TestRowContentCoversMessage: a change to any field of a message, or of
// what it points at, has its row rendered again.
func TestRowContentCoversMessage(t *testing.T) {
	msg := Message{Attachments: []string{"a"}, PendingAttachmentPaths: []string{"a"}, Reactions: []Reaction{{}}, CallLog: &CallLogInfo{}, File: &FileTransferInfo{}}
	sum := func() uint64 {
		h := rowHash{}
		h.SetSeed(rowSeed)
		h.message(&msg)
		return h.Sum64()
	}
	var check func(name string, v reflect.Value)
	check = func(name string, v reflect.Value) {
		before, old := sum(), reflect.ValueOf(v.Interface())
		switch v.Interface().(type) {
		case time.Time:
			for _, at := range []time.Time{time.Unix(1, 0).UTC(), time.Unix(1, 0).In(time.FixedZone("", 3600))} {
				v.Set(reflect.ValueOf(at))
				if sum() == before {
					t.Errorf("%s isn't in the hash", name)
				}
				before = sum()
			}
			return
		}
		switch v.Kind() {
		case reflect.String:
			v.SetString("changed")
		case reflect.Bool:
			v.SetBool(true)
		case reflect.Int, reflect.Int64:
			v.SetInt(7)
		case reflect.Pointer:
			check(name, v.Elem())
			v.SetZero()
		case reflect.Slice:
			check(name+"[0]", v.Index(0))
			v.SetZero()
		case reflect.Struct:
			for i := range v.NumField() {
				check(name+"."+v.Type().Field(i).Name, v.Field(i))
			}
			return
		default:
			t.Fatalf("%s: a %s, which this test can't change", name, v.Kind())
		}
		if sum() == before {
			t.Errorf("%s isn't in the hash", name)
		}
		v.Set(old)
	}
	check("Message", reflect.ValueOf(&msg).Elem())
}

// TestMessageRowCacheDroppedOnContentChange: a row whose message changed
// must not come back from the cache.
func TestMessageRowCacheDroppedOnContentChange(t *testing.T) {
	m := newMouseSweepBenchModel(30, 150)
	_ = m.View()
	idx := 140

	before := m.renderMessageRow(m.currentMessages(), idx, m.chatAreaWidth(), maxSenderNameWidth(m.currentMessages()))

	msgs := m.accounts[0].Messages[0]
	msgs[idx].Content = "completely different text that must show up"
	m.accounts[0].Messages[0] = msgs
	m.refreshViewport()

	after := m.renderMessageRow(m.currentMessages(), idx, m.chatAreaWidth(), maxSenderNameWidth(m.currentMessages()))
	if before == after {
		t.Error("row came back unchanged after its message content changed — cache outlived refreshViewport")
	}
}

// TestMessageRowCacheDroppedOnWidthChange guards the other invalidation
// axis: every row's wrapping depends on the pane width, so a resize must
// not serve rows wrapped for the old one.
func TestMessageRowCacheDroppedOnWidthChange(t *testing.T) {
	m := newMouseSweepBenchModel(30, 150)
	_ = m.View()
	idx := 140
	msgs := m.currentMessages()
	nameWidth := maxSenderNameWidth(msgs)

	wide := m.renderMessageRow(msgs, idx, m.chatAreaWidth(), nameWidth)
	narrow := m.renderMessageRow(msgs, idx, m.chatAreaWidth()-20, nameWidth)
	if wide == narrow {
		t.Error("row rendered at a narrower width came back identical — cache ignored the width change")
	}
}
