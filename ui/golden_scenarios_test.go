package ui

import (
	"strings"
	"time"
)

// with returns a world builder: base, then each change applied in turn.
func with(base func() goldenWorld, changes ...func(*goldenWorld)) func() goldenWorld {
	return func() goldenWorld {
		w := base()
		for _, c := range changes {
			c(&w)
		}
		return w
	}
}

// bobChat changes the open chat (bob) in a world.
func bobChat(fn func(c *Chat)) func(*goldenWorld) {
	return func(w *goldenWorld) {
		c := w.accounts[0].Chats[0]
		fn(&c)
		w.accounts[0].Chats[0] = c
	}
}

// bobMsgs replaces the open chat's messages.
func bobMsgs(msgs ...Message) func(*goldenWorld) {
	return func(w *goldenWorld) { w.accounts[0].Messages[0] = msgs }
}

func roomWorld() goldenWorld {
	w := defaultWorld()
	w.openChat = "dev@conference.example.test"
	w.inList = false
	room := w.accounts[0].Chats[2]
	room.Occupants = []Occupant{
		{Nick: "alice", JID: "alice@example.test", Affiliation: "owner", Role: "moderator", Presence: PresenceOnline},
		{Nick: "dave", JID: "dave@example.test", Affiliation: "admin", Role: "moderator", Presence: PresenceAway},
		{Nick: "eve", Affiliation: "none", Role: "participant", Presence: PresenceOnline},
		{Nick: "visitor42", Affiliation: "none", Role: "visitor", Presence: PresenceXA},
	}
	room.Moderation = true
	w.accounts[0].Chats[2] = room
	w.accounts[0].Messages[2] = []Message{
		{ID: "r1", StoreID: 31, Author: "dave", Content: "merged the tcell branch", SentAt: ts(14, 9, 58)},
		{ID: "r2", StoreID: 32, Author: "eve", Content: "@alice can you review #42?", SentAt: ts(14, 9, 59)},
		{ID: "r3", StoreID: 33, Author: "alice", IsMe: true, Content: "alice: on it", SentAt: ts(14, 10, 0), ServerAcked: true},
		{ID: "r4", StoreID: 34, Author: "eve", Content: "/me waves", SentAt: ts(14, 10, 1)},
	}
	return w
}

// longText is a message long enough to be collapsed.
var longText = strings.Repeat("This paragraph goes on and on so the message is long enough to collapse. ", 6) +
	"\n\n" + strings.Repeat("line\n", 30) + "the end"

func manyChats(w *goldenWorld) {
	for i := range 40 {
		w.accounts[0].Chats = append(w.accounts[0].Chats, Chat{
			Name:         "Contact " + string(rune('A'+i%26)) + string(rune('a'+i/26)),
			Address:      "c" + string(rune('a'+i%26)) + string(rune('a'+i/26)) + "@example.test",
			LastMessage:  "message number " + strings.Repeat("x", i%7),
			LastActivity: ts(1, 0, i),
			Presence:     Presence(i % 6),
		})
	}
}

func manyMessages(w *goldenWorld) {
	var msgs []Message
	for i := range 80 {
		msgs = append(msgs, Message{
			ID: "m" + string(rune('a'+i%26)) + string(rune('a'+i/26)), StoreID: int64(100 + i),
			Author: "Bob", IsMe: i%3 == 0, Content: "numbered message " + strings.Repeat("·", i%11),
			SentAt: ts(13, 8+i/10, i%60),
		})
		if msgs[i].IsMe {
			msgs[i].Author = "alice@example.test"
			msgs[i].ServerAcked = true
		}
	}
	w.accounts[0].Messages[0] = msgs
}

var baseScenarios = []goldenScenario{
	// ── Startup
	{name: "startup/no-accounts", world: func() goldenWorld { return goldenWorld{display: goldenDisplay()} }},
	{name: "startup/loading", world: func() goldenWorld { return goldenWorld{display: goldenDisplay(), loading: true} }},
	{name: "startup/connecting", world: with(defaultWorld, func(w *goldenWorld) {
		w.accounts[0].Connecting = true
		w.accounts[0].Chats = nil
		w.accounts[0].Messages = nil
	})},
	{name: "startup/snapshot-error", world: func() goldenWorld { return goldenWorld{display: goldenDisplay()} },
		steps: func(d *driver) {
			d.send(AccountsSnapshotMsg{Err: "daemon: storage locked"})
		}},
	{name: "startup/register-mode", world: func() goldenWorld { return goldenWorld{display: goldenDisplay()} },
		steps: func(d *driver) { d.key("ctrl+r") }},
	{name: "startup/add-account-typed", world: func() goldenWorld { return goldenWorld{display: goldenDisplay()} },
		steps: func(d *driver) {
			d.typ("alice@example.test")
			d.key("tab")
			d.typ("hunter2")
		}},
	{name: "startup/add-account-error", world: func() goldenWorld { return goldenWorld{display: goldenDisplay()} },
		steps: func(d *driver) {
			d.typ("alice@example.test")
			d.send(AccountAddErrorMsg{Err: errString("connecting: no route to host")})
		}},

	{name: "startup/signup-captcha", world: func() goldenWorld { return goldenWorld{display: goldenDisplay()} }, steps: func(d *driver) {
		d.typ("new@example.test")
		d.send(SignupFormMsg{Form: captchaForm()})
	}},
	{name: "startup/signup-refused", world: func() goldenWorld { return goldenWorld{display: goldenDisplay()} }, steps: func(d *driver) {
		d.typ("new@example.test")
		form := captchaForm()
		form.Picture, form.PictureURL = nil, "https://example.test/captcha/1/image"
		form.Settings = []RoomSetting{{Var: "qa", Kind: "text", Label: "What is the color of a stop light, in English?"}}
		form.Refusal = "The CAPTCHA verification has failed"
		d.send(SignupFormMsg{Form: form})
	}},
	{name: "startup/signup-website", world: func() goldenWorld { return goldenWorld{display: goldenDisplay()} }, steps: func(d *driver) {
		d.typ("new@example.test")
		d.send(SignupFormMsg{Form: SignupForm{WebPage: "https://example.test/register"}})
	}},

	{name: "screen/peer-devices-words", world: defaultWorld, steps: func(d *driver) {
		d.do(func(m *Model) Cmd { return m.openDeviceTrust(0, "bob@example.test", "Bob") })
		d.key("w")
	}},
	{name: "screen/openpgp-keys-words", world: defaultWorld, steps: func(d *driver) {
		d.do(func(m *Model) Cmd { return m.openOpenPGPKeys(0, "bob@example.test", "Bob") })
		d.key("w")
	}},
	{name: "screen/own-devices-words", world: defaultWorld, steps: func(d *driver) {
		d.do(func(m *Model) Cmd { return m.openDeviceListFor(0) })
		d.key("w")
	}},
	{name: "screen/locked", world: defaultWorld, steps: func(d *driver) {
		d.send(LockedMsg{Locked: true})
		d.typ("hunter2")
	}},
	{name: "form/wipe-password", world: defaultWorld, steps: func(d *driver) {
		d.m.openWipePassword()
	}},
	{name: "screen/locked-wrong-password", world: defaultWorld, steps: func(d *driver) {
		d.send(LockedMsg{Locked: true})
		d.send(unlockFailedMsg{errString("wrong password")})
	}},

	// ── Chat list
	{name: "chatlist/default", world: defaultWorld},
	{name: "chatlist/second-selected", world: defaultWorld, steps: func(d *driver) { d.key("down") }},
	{name: "chatlist/hover-row", world: defaultWorld, steps: func(d *driver) { d.hoverZone(zoneChatItem(2)) }, sizes: noTiny},
	{name: "chatlist/filter-typing", world: defaultWorld, steps: func(d *driver) {
		d.key("/")
		d.typ("ca")
	}},
	{name: "chatlist/filter-applied", world: defaultWorld, steps: func(d *driver) {
		d.key("/")
		d.typ("o")
		d.key("enter")
	}},
	{name: "chatlist/scrolled", world: with(defaultWorld, manyChats), steps: func(d *driver) {
		for range 30 {
			d.key("down")
		}
	}},
	{name: "chatlist/paginated", world: with(defaultWorld, manyChats, func(w *goldenWorld) { w.display.ScrollbarDisabled = true }),
		steps: func(d *driver) { d.keys("down down down") }},
	{name: "chatlist/hidden-sidebar", world: with(chatWorld, func(w *goldenWorld) { w.sidebarHidden = true })},
	{name: "chatlist/peeking-sidebar", world: with(chatWorld, func(w *goldenWorld) { w.sidebarHidden = true }),
		steps: func(d *driver) { d.key("ctrl+\\") }},
	{name: "chatlist/toggle-sidebar", world: chatWorld, steps: func(d *driver) { d.key("ctrl+shift+\\") }},
	{name: "chatlist/wide-sidebar", world: with(chatWorld, func(w *goldenWorld) { w.sidebarWidth = 44 })},
	{name: "chatlist/drag-sidebar", world: chatWorld, steps: func(d *driver) {
		x, y := d.textAt("│")
		d.drag(x, y+3, x+6, y+3)
	}, sizes: noTiny},
	{name: "chatlist/chat-menu", world: defaultWorld, steps: func(d *driver) { d.key("m") }},
	{name: "chatlist/chat-menu-right-click", world: defaultWorld, steps: func(d *driver) { d.rightClickZone(zoneChatItem(2)) }, sizes: noTiny},
	{name: "chatlist/rename-prompt", world: defaultWorld, steps: func(d *driver) { d.key("r") }},
	{name: "chatlist/subscription-request", world: defaultWorld, steps: func(d *driver) { d.keys("down down down") }},
	{name: "chatlist/typing", world: with(defaultWorld, bobChat(func(c *Chat) { c.Typing = true }))},
	{name: "chatlist/room-typing", world: defaultWorld, steps: func(d *driver) {
		d.send(TypingMsg{From: "dev@conference.example.test", Nick: "dave", Typing: true})
		d.send(TypingMsg{From: "dev@conference.example.test", Nick: "eve", Typing: true})
	}},
	{name: "chatlist/presences", world: with(defaultWorld, func(w *goldenWorld) {
		for i, p := range []Presence{PresenceChat, PresenceXA, PresenceOffline} {
			w.accounts[0].Chats = append(w.accounts[0].Chats, Chat{Name: "p" + string(rune('0'+i)), Address: "p" + string(rune('0'+i)) + "@example.test", Presence: p, LastActivity: ts(9, 0, i), BlockedLocally: i == 1, BlockedDomain: i == 2})
		}
		w.accounts[0].Chats = append(w.accounts[0].Chats,
			Chat{Name: "lobby", Address: "lobby@conference.example.test", Room: true, JoinError: "not allowed", LastActivity: ts(8, 0, 0)},
			Chat{Name: "joining", Address: "joining@conference.example.test", Room: true, LastActivity: ts(8, 0, 1)},
			Chat{Name: "secret", Address: "secret@conference.example.test", Room: true, Joined: true, Private: true, LastActivity: ts(8, 0, 2)},
			Chat{Name: "dev/eve", Address: "dev@conference.example.test/eve", PrivateRoom: "dev@conference.example.test", LastActivity: ts(8, 0, 3)})
	})},

	// ── Account bar and accounts list
	{name: "accounts/bar-hover", world: defaultWorld, steps: func(d *driver) { d.hoverZone(zoneAccountBarName) }},
	{name: "accounts/settings-button-hover", world: defaultWorld, steps: func(d *driver) { d.hoverZone(zoneSettingsButton) }},
	{name: "accounts/other-unread", world: with(defaultWorld, func(w *goldenWorld) {
		w.accounts[1].Chats = []Chat{{Name: "Zed", Address: "zed@corp.example", Unread: 4, LastMessage: "ping"}, {Name: "Muted", Address: "m@corp.example", Unread: 9, Muted: true}}
	})},
	{name: "accounts/status-hover", world: defaultWorld, steps: func(d *driver) { d.hoverZone(zoneAccountBarStatus) }},
	{name: "accounts/panel", world: defaultWorld, steps: func(d *driver) { d.key("tab") }},
	{name: "accounts/panel-add-hover", world: defaultWorld, steps: func(d *driver) {
		d.key("tab")
		d.hoverZone(zoneAddAccountRow)
	}},
	{name: "accounts/panel-states", world: with(defaultWorld, func(w *goldenWorld) {
		w.accounts = append(w.accounts,
			Account{Name: "carol@slow.example", Connecting: true},
			Account{Name: "dan@down.example", ConnectError: "connection refused"},
			Account{Name: "old@gone.example", Removed: true},
			Account{Name: "sync@example.test", SyncingHistory: true, Status: PresenceDND})
	}), steps: func(d *driver) { d.key("tab") }},
	{name: "accounts/panel-paged", world: with(defaultWorld, manyAccounts), steps: func(d *driver) { d.keys("tab" + strings.Repeat(" down", 11)) }},
	{name: "accounts/second-account", world: with(defaultWorld, func(w *goldenWorld) { w.startAcct = 1 })},
	{name: "accounts/settings", world: defaultWorld, steps: func(d *driver) { d.key("ctrl+a") }},
	{name: "accounts/settings-cursor-moved", world: defaultWorld, steps: func(d *driver) { d.key("ctrl+a"); d.key("down"); d.key("down") }},
	{name: "accounts/settings-app", world: defaultWorld, steps: func(d *driver) { d.key("ctrl+a"); d.key("tab") }},
	{name: "accounts/offline", world: with(defaultWorld, func(w *goldenWorld) { w.accounts[0].ConnectError = "connection refused" })},
	{name: "chatlist/new-chat-menu", world: defaultWorld, steps: func(d *driver) { d.clickZone(zoneNewChatRow) }},
	{name: "chatlist/new-chat-hover", world: defaultWorld, steps: func(d *driver) { d.hoverZone(zoneNewChatRow) }},
	{name: "accounts/status-menu", world: defaultWorld, steps: func(d *driver) { d.clickZone(zoneAccountBarStatus) }},
	{name: "accounts/account-row-menu", world: defaultWorld, steps: func(d *driver) {
		d.key("tab")
		d.rightClickZone(zoneAccountRow(1))
	}},

	// ── Messages
	{name: "chat/open", world: chatWorld},
	{name: "chat/open-wide-time-layout", world: with(chatWorld, func(w *goldenWorld) { w.display.TimeLayout = "2006-01-02 15:04" })},
	{name: "chat/icons-off", world: with(chatWorld, func(w *goldenWorld) { w.display.Icons = false; w.display.ShowEncryptedIcon = true })},
	{name: "chat/encrypted-icon", world: with(chatWorld, func(w *goldenWorld) { w.display.ShowEncryptedIcon = true })},
	{name: "chat/scrollbar-off", world: with(chatWorld, manyMessages, func(w *goldenWorld) { w.display.ScrollbarDisabled = true })},
	{name: "chat/many", world: with(chatWorld, manyMessages)},
	{name: "chat/many-scrolled", world: with(chatWorld, manyMessages), steps: func(d *driver) { d.keys("pgup pgup") }},
	{name: "chat/many-half-page", world: with(chatWorld, manyMessages), steps: func(d *driver) { d.keys("up ctrl+u ctrl+u") }},
	{name: "chat/wheel", world: with(chatWorld, manyMessages), steps: func(d *driver) {
		x, y := d.zoneAt(zonePaneViewport)
		for range 6 {
			d.wheel(false, x+10, y+3)
		}
	}},
	{name: "chat/jump-button-hover", world: with(chatWorld, manyMessages), steps: func(d *driver) {
		d.keys("pgup pgup")
		d.hoverZone(zoneJumpToBottom)
	}},
	{name: "chat/history-window", world: with(chatWorld, manyMessages, bobChat(func(c *Chat) { c.HistoryBefore, c.HistoryAfter = 400, 120 }))},
	{name: "chat/collapsed", world: with(chatWorld, bobMsgs(
		Message{ID: "l1", StoreID: 1, Author: "Bob", Content: longText, SentAt: ts(14, 9, 0)},
		Message{ID: "l2", StoreID: 2, Author: "Bob", Content: "short after", SentAt: ts(14, 9, 1)}))},
	{name: "chat/collapsed-hover-expand", world: with(chatWorld, bobMsgs(
		Message{ID: "l1", StoreID: 1, Author: "Bob", Content: longText, SentAt: ts(14, 9, 0)},
		Message{ID: "l2", StoreID: 2, Author: "Bob", Content: "short after", SentAt: ts(14, 9, 1)})),
		steps: func(d *driver) { d.hoverZone(zoneMessageExpand(0)) }},
	{name: "chat/expanded", world: with(chatWorld, bobMsgs(
		Message{ID: "l1", StoreID: 1, Author: "Bob", Content: longText, SentAt: ts(14, 9, 0)},
		Message{ID: "l2", StoreID: 2, Author: "Bob", Content: "short after", SentAt: ts(14, 9, 1)})),
		steps: func(d *driver) { d.keys("up up ctrl+x") }},
	{name: "chat/special-messages", world: with(chatWorld, bobMsgs(
		Message{ID: "c1", StoreID: 1, Author: "Bob", SentAt: ts(13, 9, 0), CallLog: &CallLogInfo{Direction: "incoming", Outcome: "answered", Duration: 754 * time.Second}},
		Message{ID: "c2", StoreID: 2, Author: "alice@example.test", IsMe: true, SentAt: ts(13, 9, 30), CallLog: &CallLogInfo{Direction: "outgoing", Outcome: "missed"}},
		Message{ID: "c3", StoreID: 3, Author: "Bob", SentAt: ts(13, 10, 0), CallLog: &CallLogInfo{Direction: "incoming", Outcome: "declined"}},
		Message{ID: "t1", StoreID: 4, Author: "Bob", SentAt: ts(14, 9, 0), File: &FileTransferInfo{Name: "photo.jpg", Size: 2 << 20, State: "offered", Encrypted: true}},
		Message{ID: "t2", StoreID: 5, Author: "alice@example.test", IsMe: true, SentAt: ts(14, 9, 1), File: &FileTransferInfo{Name: "notes.txt", Size: 1234, State: "sent", Route: RouteDirect}},
		Message{ID: "t3", StoreID: 6, Author: "Bob", SentAt: ts(14, 9, 2), File: &FileTransferInfo{Name: "big.iso", State: "failed", Reason: "peer went offline"}},
		Message{ID: "d1", StoreID: 7, Author: "Bob", SentAt: ts(14, 9, 3), Content: "message could not be decrypted", DecryptFailed: true},
		Message{ID: "u1", StoreID: 8, Author: "Bob", SentAt: ts(14, 9, 4), Content: "*not styled* `here`", Unstyled: true},
		Message{ID: "q1", StoreID: 9, Author: "Bob", SentAt: ts(14, 9, 5), Content: "replying to something gone", ReplyToID: "gone", QuotedAuthor: "alice", QuotedPreview: "an old message nobody has loaded"},
		Message{ID: "at", StoreID: 10, Author: "Bob", SentAt: ts(14, 9, 6), Content: "https://upload.example.test/x/report.pdf", Attachments: []string{"https://upload.example.test/x/report.pdf"}},
		Message{ID: "me", StoreID: 11, Author: "Bob", SentAt: ts(14, 9, 7), Content: "/me is away for lunch"},
	))},
	{name: "chat/room", world: roomWorld},
	{name: "chat/room-typing", world: roomWorld, steps: func(d *driver) {
		d.send(TypingMsg{From: "dev@conference.example.test", Nick: "dave", Typing: true})
	}},
	{name: "chat/private-room-chat", world: with(defaultWorld, func(w *goldenWorld) {
		w.accounts[0].Chats = append(w.accounts[0].Chats, Chat{Name: "eve", Address: "dev@conference.example.test/eve", PrivateRoom: "dev@conference.example.test", LastActivity: ts(14, 16, 0)})
		w.accounts[0].Messages[len(w.accounts[0].Chats)-1] = []Message{{ID: "p1", StoreID: 1, Author: "eve", Content: "psst", SentAt: ts(14, 16, 0)}}
		w.openChat = "dev@conference.example.test/eve"
		w.inList = false
	})},
	{name: "chat/blocked", world: with(defaultWorld, func(w *goldenWorld) { w.openChat = "frank@example.test"; w.inList = false })},
	{name: "chat/empty", world: with(defaultWorld, func(w *goldenWorld) { w.openChat = "carol@example.test"; w.inList = false })},
	{name: "chat/syncing", world: with(chatWorld, func(w *goldenWorld) { w.accounts[0].SyncingHistory = true })},
	{name: "chat/status-bar-hover", world: chatWorld, steps: func(d *driver) { d.hoverZone(zoneChatStatusBar) }},
	{name: "chat/sidebar-toggle-hover", world: chatWorld, steps: func(d *driver) { d.hoverZone(zoneToggleSidebar) }},
	{name: "chat/peer-typing", world: chatWorld, steps: func(d *driver) {
		d.send(TypingMsg{From: "bob@example.test", Typing: true})
	}},
	{name: "chat/incoming-while-scrolled", world: with(chatWorld, manyMessages), steps: func(d *driver) {
		d.keys("pgup")
		d.send(IncomingMessageMsg{From: "bob@example.test", Message: Message{ID: "new1", StoreID: 999, Author: "Bob", Content: "a new one", SentAt: ts(14, 15, 9)}})
	}},
	{name: "chat/incoming-other-chat", world: chatWorld, steps: func(d *driver) {
		d.send(IncomingMessageMsg{From: "frank@example.test", Message: Message{ID: "new2", StoreID: 998, Author: "Frank", Content: "bumping to the top", SentAt: ts(14, 15, 9)}})
	}},

	// ── Selection
	{name: "select/last", world: chatWorld, steps: func(d *driver) { d.key("up") }},
	{name: "select/reply-target", world: chatWorld, steps: func(d *driver) { d.keys("up up up up up up") }},
	{name: "select/top", world: chatWorld, steps: func(d *driver) {
		for range 12 {
			d.key("up")
		}
	}},
	{name: "select/hover", world: chatWorld, steps: func(d *driver) { d.hoverText("answer below") }, sizes: noTiny},
	{name: "select/hover-reply-key", world: chatWorld, steps: func(d *driver) {
		d.hoverText("answer below")
		d.hoverZone(zoneMessageReplyKey(5))
	}, sizes: noTiny},
	{name: "select/hover-react-key", world: chatWorld, steps: func(d *driver) {
		d.hoverText("answer below")
		d.hoverZone(zoneMessageReactKey(5))
	}, sizes: noTiny},
	{name: "select/hover-reaction", world: chatWorld, steps: func(d *driver) { d.hoverZone(zoneMessageReaction(5, 0)) }, sizes: noTiny},
	{name: "select/flash", world: chatWorld, steps: func(d *driver) {
		d.keys("up up up up up")
		d.do(func(m *Model) Cmd { return m.actionGoToReplied() })
	}},
	{name: "select/message-menu", world: chatWorld, steps: func(d *driver) { d.rightClickText("answer below") }, sizes: noTiny},
	{name: "select/message-menu-own", world: chatWorld, steps: func(d *driver) { d.rightClickText("nice, replying") }, sizes: noTiny},
	{name: "select/message-menu-room-moderator", world: roomWorld, steps: func(d *driver) { d.rightClickText("merged the") }, sizes: noTiny},
	{name: "select/delete-confirm", world: chatWorld, steps: func(d *driver) { d.keys("up up up ctrl+shift+d") }},
	{name: "select/info", world: chatWorld, steps: func(d *driver) { d.keys("up up ctrl+i") }},
	{name: "select/react-prompt", world: chatWorld, steps: func(d *driver) { d.keys("up ctrl+t") }},

	// ── Compose
	{name: "compose/typed", world: chatWorld, steps: func(d *driver) { d.typ("hello there") }},
	{name: "compose/multiline", world: chatWorld, steps: func(d *driver) {
		d.typ("first line")
		d.key("shift+enter")
		d.typ("second line")
		d.key("shift+enter")
		d.typ("third")
	}},
	{name: "compose/wrapped", world: chatWorld, steps: func(d *driver) {
		d.typ(strings.Repeat("wrapping words go on ", 12))
	}},
	{name: "compose/wide-chars", world: chatWorld, steps: func(d *driver) { d.typ("日本語 🇺🇦 ok") }},
	{name: "compose/cursor-middle", world: chatWorld, steps: func(d *driver) {
		d.typ("move the cursor back")
		d.keys("alt+left alt+left left")
	}},
	{name: "compose/pasted", world: chatWorld, steps: func(d *driver) { d.paste("pasted\ntext over\nthree lines") }},
	{name: "compose/expanded", world: chatWorld, steps: func(d *driver) {
		d.typ("big box")
		d.key("ctrl+`")
	}},
	{name: "compose/dragged-height", world: with(chatWorld, func(w *goldenWorld) { w.inputHeight = 5 })},
	{name: "compose/drag-border", world: chatWorld, steps: func(d *driver) {
		x, y := d.zoneAt(zonePaneInput)
		d.drag(x+5, y, x+5, y-4)
	}},
	{name: "compose/edit", world: chatWorld, steps: func(d *driver) { d.key("ctrl+e") }},
	{name: "compose/reply", world: chatWorld, steps: func(d *driver) { d.keys("up up up up ctrl+r") }},
	{name: "compose/reply-cancel-hover", world: chatWorld, steps: func(d *driver) {
		d.keys("up up up up ctrl+r")
		d.hoverZone(zoneReplyHintCancel)
	}},
	{name: "compose/send-hover", world: chatWorld, steps: func(d *driver) { d.hoverZone(zoneSendButton) }},
	{name: "compose/attach-hover", world: chatWorld, steps: func(d *driver) { d.hoverZone(zoneAttachButton) }},
	{name: "compose/mouse-off", world: with(chatWorld, func(w *goldenWorld) { w.mouseOff = true })},
	{name: "compose/draft", world: with(chatWorld, bobChat(func(c *Chat) { c.Draft = "a saved draft" }))},
	{name: "compose/staged-attachments", world: chatWorld, steps: func(d *driver) {
		d.paste(goldenHome + "/photo.png " + goldenHome + "/report.pdf")
	}},
	{name: "compose/staged-attachment-selected", world: chatWorld, steps: func(d *driver) {
		d.paste(goldenHome + "/photo.png " + goldenHome + "/report.pdf")
		d.key("backspace")
	}},
	{name: "compose/nick-completion", world: roomWorld, steps: func(d *driver) {
		d.typ("da")
		d.key("tab")
	}},
	{name: "chat/info-from-status-bar", world: chatWorld, steps: func(d *driver) { d.clickZone(zoneChatStatusBar) }},
}

// noTiny leaves out 30x10, where what a scenario points at isn't shown.
var noTiny = goldenSizes[:3]

type errString string

func (e errString) Error() string { return string(e) }
