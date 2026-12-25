package ui

import (
	"strings"
	"time"
)

// Interactions that reach the system (clipboard, opening files, xdg-open,
// downloads) aren't traced: their outcome depends on the machine.

func historyWorld() goldenWorld {
	w := chatWorld()
	manyMessages(&w)
	c := w.accounts[0].Chats[0]
	c.HistoryBefore, c.HistoryAfter = 300, 0
	w.accounts[0].Chats[0] = c
	w.accounts[0].HistoryMore = map[int]bool{0: true}
	return w
}

var traceScenarios = []traceScenario{
	{name: "nav/chat-list", world: defaultWorld, steps: []traceStep{
		tkey("j"), tkey("j"), tkey("k"), tkey("down"), tkey("up"), tkey("enter"),
		tkey("esc"), tkey("l"), tkey("esc"), tkey("right"), tkey("esc"),
	}},
	{name: "nav/tab-and-esc", world: chatWorld, steps: []traceStep{
		tkey("tab"), tkey("tab"), tkey("tab"), tkey("esc"), tkey("tab"), tkey("esc"), tkey("esc"),
		tkey("ctrl+\\"), tkey("enter"),
	}},
	{name: "nav/accounts", world: defaultWorld, steps: []traceStep{
		tkey("tab"), tkey("down"), tkey("enter"), tkey("tab"), tkey("tab"), tkey("up"), tkey("enter"), tkey("esc"),
	}},
	{name: "nav/sidebar-toggle", world: chatWorld, steps: []traceStep{
		tkey("ctrl+shift+\\"), tkey("ctrl+\\"), tkey("esc"), tkey("enter"), tkey("ctrl+shift+\\"),
		tclick(zoneToggleSidebar), tclick(zoneToggleSidebar),
	}},
	{name: "nav/messages", world: chatWorld, steps: []traceStep{
		tkey("up"), tkey("up"), tkey("ctrl+k"), tkey("down"), tkey("ctrl+j"), tkey("ctrl+u"), tkey("ctrl+d"),
		tkey("ctrl+end"), tkey("up up up up up up up up up up up up up"), tkey("down"), tkey("esc"),
	}},
	{name: "nav/paging-keys", world: with(chatWorld, manyMessages), steps: []traceStep{
		tkey("pgup"), tkey("pgup"), tkey("pgdown"), tkey("home"), tkey("end"), tkey("ctrl+end"),
	}},
	{name: "nav/filter", world: defaultWorld, steps: []traceStep{
		tkey("/"), ttype("car"), tkey("enter"), tkey("enter"), tkey("esc"), tkey("/"), ttype("zz"), tkey("esc"), tkey("esc"),
	}},
	{name: "nav/narrow", world: chatWorld, steps: []traceStep{
		tresize(50, 20), tkey("esc"), tkey("j"), tkey("enter"), tkey("esc"), tresize(100, 30),
	}},

	{name: "actions/message-keys", world: chatWorld, steps: []traceStep{
		tkey("up up up up up"), tkey("ctrl+r"), tkey("esc"), tkey("ctrl+i"), tkey("esc"), tkey("ctrl+t"), tkey("esc"),
		tkey("ctrl+shift+d"), tkey("n"), tkey("up"), tkey("ctrl+x"), tkey("down down down down"), tkey("ctrl+e"), tkey("esc"),
		tkey("ctrl+shift+t"),
	}},
	{name: "actions/delete-and-retract", world: chatWorld, steps: []traceStep{
		tkey("up up up up up up"), tkey("ctrl+shift+d"), tkey("y"),
		tkey("up up"), tkey("ctrl+shift+d"), tkey("y"),
	}},
	{name: "actions/context-menus", world: chatWorld, steps: []traceStep{
		trightClickText("answer below"), tkey("esc"), trightClickText("nice, replying"), tclickText("Info"), tkey("esc"),
		tkey("esc"), tkey("m"), tkey("esc"), trightClick(zoneChatItem(2)), tkey("p"),
		tkey("m"), tkey("h"),
	}},
	{name: "actions/chat-menu", world: defaultWorld, steps: []traceStep{
		tkey("m"), tkey("i"), tkey("down down down"), tkey("enter"), tkey("down"), tkey("enter"), tkey("esc"),
		tkey("m"), tkey("m"), tkey("r"), ttype("ob"), tkey("enter"),
		tkey("down"), tkey("p"), tkey("h"),
	}},
	{name: "actions/room-menu", world: roomWorld, steps: []traceStep{
		tkey("esc"), tkey("m"), tkey("n"), ttype("2"), tkey("enter"),
		tkey("m"), tkey("s"), ttype(" now"), tkey("enter"),
		tkey("m"), tkey("o"), tkey("down"), tkey("enter"), tkey("esc"), tkey("esc"),
		tkey("m"), tkey("l"), tkey("n"),
	}},
	{name: "actions/settings", world: defaultWorld, steps: []traceStep{
		tkey("ctrl+a"), tkey("enter"), tkey("down"), tkey("enter"),
		tkey("down"), tkey("enter"), tkey("down down"), tkey("enter"),
		tkey("tab"), tkey("esc"),
		tkey("tab"), tkey("u"), tkey("down"), tkey("space"), tkey("enter"), tkey("n"), tkey("esc"),
		tkey("c"), tkey("esc"),
	}},

	{name: "send/plain", world: chatWorld, steps: []traceStep{
		ttype("hello"), tkey("enter"),
		ttype("two"), tclick(zoneSendButton),
	}},
	{name: "send/multiline", world: chatWorld, steps: []traceStep{
		ttype("a"), tkey("shift+enter"), ttype("b"), tkey("alt+enter"), ttype("c"), tkey("enter"),
	}},
	{name: "send/edit", world: chatWorld, steps: []traceStep{
		tkey("ctrl+e"), tkey("ctrl+shift+e"), ttype("fixed text"), tkey("enter"),
		tkey("up up up up up"), tkey("ctrl+e"), ttype("!"), tkey("enter"),
	}},
	{name: "send/reply", world: chatWorld, steps: []traceStep{
		tkey("up up up up up"), tkey("ctrl+r"), ttype("agreed"), tkey("enter"),
		thover(zoneMessage(10)),
		tclick(zoneMessageReplyBtn(10)), tclick(zoneReplyHintCancel),
	}},
	{name: "send/react", world: chatWorld, steps: []traceStep{
		tkey("up up up up up"), tkey("ctrl+t"), tkey("enter"),
		tkey("ctrl+t"), ttype("fire"), tkey("enter"),
		tclick(zoneMessageReaction(5, 0)),
	}},
	{name: "send/attachments", world: chatWorld, steps: []traceStep{
		{"paste files", func(d *driver) { d.paste(goldenHome + "/photo.png " + goldenHome + "/report.pdf") }},
		tkey("tab"), tkey("backspace"), ttype("caption"), tkey("enter"),
	}},
	{name: "send/room", world: roomWorld, steps: []traceStep{
		ttype("da"), tkey("tab"), ttype("hi"), tkey("enter"),
	}},

	{name: "drafts/per-chat", world: chatWorld, steps: []traceStep{
		ttype("draft for bob"), tkey("esc"), tkey("down"), tkey("enter"), ttype("for carol"),
		tkey("esc"), tkey("up"), tkey("enter"),
	}},
	{name: "drafts/undo-redo", world: chatWorld, steps: []traceStep{
		ttype("one"), ttype(" two"), tkey("ctrl+z"), tkey("ctrl+z"), tkey("ctrl+shift+z"), tkey("ctrl+shift+e"), tkey("ctrl+z"),
	}},
	{name: "drafts/editing-keys", world: chatWorld, steps: []traceStep{
		ttype("alpha beta gamma"), tkey("alt+left"), tkey("ctrl+left"), tkey("alt+right"), tkey("ctrl+a"),
		tkey("esc"), tkey("enter"), tkey("ctrl+w"), tkey("ctrl+e"), tkey("esc"), tkey("alt+backspace"), tkey("home"), tkey("ctrl+k"),
	}},
	{name: "drafts/compose-expand", world: chatWorld, steps: []traceStep{
		ttype("x"), tkey("ctrl+`"), tkey("ctrl+`"),
	}},

	{name: "history/paging", world: historyWorld, steps: []traceStep{
		tkey("pgup pgup pgup pgup pgup pgup pgup pgup"), twheel(false, zonePaneViewport, 30), tkey("ctrl+end"),
	}},
	{name: "history/date-jump", world: historyWorld, steps: []traceStep{
		tkey("ctrl+/"), tkey("tab"), tkey("left left"), tkey("enter"),
	}},
	{name: "history/reply-jump", world: chatWorld, steps: []traceStep{
		tkey("up up up up up up"), tclick(zoneMessageReply(4)),
	}},
	{name: "history/search", world: chatWorld, steps: []traceStep{
		tkey("ctrl+/"), ttype("o"), tkey("enter"), tkey("down"), tkey("enter"),
		tkey("ctrl+/"), tkey("tab tab"), tkey("enter"), tkey("esc"),
	}},

	{name: "input/paste", world: chatWorld, steps: []traceStep{
		tpaste("short"), tpaste("\nline two\n"), tpaste(strings.Repeat("long paste ", 400)),
		{"paste missing path", func(d *driver) { d.paste("/nonexistent/kage-golden/file.png") }},
	}},
	{name: "input/mouse-zones", world: chatWorld, steps: []traceStep{
		tclick(zoneAccountBarName), tclick(zoneAccountBarName), tclick(zoneAccountBarStatus), tkey("esc"),
		tclick(zoneSettingsButton), tkey("esc"), tclick(zoneChatStatusBar), tkey("esc"),
		tclickText("answer below"), tdoubleClickText("answer below"),
		tclick(zoneInputTextarea), tclick(zoneAttachButton), tkey("esc"), tclick(zoneChatItem(2)),
	}},
	{name: "input/drags", world: chatWorld, steps: []traceStep{
		{"drag sidebar", func(d *driver) {
			x, y := d.textAt("│")
			d.drag(x, y+3, x+8, y+3)
		}},
		{"drag input", func(d *driver) {
			x, y := d.zoneAt(zonePaneInput)
			d.drag(x+5, y, x+5, y-5)
		}},
		{"drag chat scrollbar", func(d *driver) {
			_ = d.m.View()
			x, y := d.zoneAt(zonePaneViewport)
			d.drag(x+d.m.chatAreaWidth()-1, y+15, x+d.m.chatAreaWidth()-1, y+2)
		}},
	}},
	{name: "input/wheel", world: with(chatWorld, manyMessages, manyChats), steps: []traceStep{
		twheel(false, zonePaneViewport, 5), twheel(true, zonePaneViewport, 2),
		twheel(true, zonePaneSidebar, 6), twheel(false, zonePaneSidebar, 2),
		twheel(true, zonePaneInput, 2),
	}},
	{name: "input/hover-select", world: chatWorld, steps: []traceStep{
		{"hover message", func(d *driver) { d.hoverText("answer below") }},
		thover(zoneSendButton), {"hover reply key", func(d *driver) {
			d.hoverText("answer below")
			d.hoverZone(zoneMessageReplyKey(5))
		}},
	}},
	{name: "input/hover-select-off", world: with(chatWorld, func(w *goldenWorld) { w.display.HoverSelectDisabled = true }), steps: []traceStep{
		{"hover message", func(d *driver) { d.hoverText("answer below") }},
		tclickText("answer below"),
	}},

	{name: "events/incoming", world: with(chatWorld, manyMessages), steps: []traceStep{
		tsend("incoming bob", IncomingMessageMsg{From: "bob@example.test", Message: Message{ID: "n1", StoreID: 900, Author: "Bob", Content: "at the bottom", SentAt: ts(14, 15, 5)}}),
		tkey("pgup"),
		tsend("incoming bob while scrolled", IncomingMessageMsg{From: "bob@example.test", Message: Message{ID: "n2", StoreID: 901, Author: "Bob", Content: "scrolled away", SentAt: ts(14, 15, 6)}}),
		tsend("incoming frank", IncomingMessageMsg{From: "frank@example.test", Message: Message{ID: "n3", StoreID: 902, Author: "Frank", Content: "resort", SentAt: ts(14, 15, 7)}}),
		tsend("incoming carol", IncomingMessageMsg{From: "carol@example.test", Message: Message{ID: "n4", StoreID: 903, Author: "Carol", Content: "me too", SentAt: ts(14, 15, 8)}}),
		tkey("ctrl+end"),
	}},
	{name: "events/receipts", world: chatWorld, steps: []traceStep{
		tsend("delivered", MessageDeliveredMsg{From: "bob@example.test", MessageID: "a2"}),
		tsend("corrected", MessageCorrectedMsg{From: "bob@example.test", ReplaceID: "b2", NewContent: "corrected text"}),
		tsend("retracted", MessageRetractedMsg{From: "bob@example.test", RetractID: "b6"}),
	}},
	{name: "events/focus-idle", world: chatWorld, steps: []traceStep{
		tsend("blur", evBlur()), tsend("focus", evFocus()),
		tkey("esc"), tkey("down"), tkey("enter"),
	}},
	{name: "events/typing", world: chatWorld, steps: []traceStep{
		ttype("abc"), twait("typing pause", func(d *driver) { d.wait(typingPauseTimeout + 300*time.Millisecond) }),
		ttype("d"), tkey("ctrl+shift+e"),
		tsend("peer typing", TypingMsg{From: "bob@example.test", Typing: true}),
		tsend("peer stopped", TypingMsg{From: "bob@example.test", Typing: false}),
	}},
	{name: "events/accounts", world: defaultWorld, steps: []traceStep{
		tsend("account live", AccountLiveMsg{Index: 1}),
		tsend("notice", NoticeMsg{Text: "hello"}),
		tsend("presence", PresenceMsg{AccountIdx: 0, From: "carol@example.test", Presence: PresenceOnline, Resource: "phone"}),
	}},
	{name: "events/call", world: chatWorld, steps: []traceStep{
		tsend("incoming call", IncomingCallMsg{From: "bob@example.test", SID: "sid1", Media: "audio"}),
		tsend("ringing", callState("ringing-local")),
		tkey("ctrl+g"), tkey("esc"),
		tclick(zoneCallAnswer),
		tsend("connected", callState("connected", func(c *CallStateMsg) { c.StartedAt = goldenNow.Add(-time.Minute) })),
		tclick(zoneCallMute), tclick(zoneCallHangup),
		tsend("ended", callState("ended")),
	}},
}
