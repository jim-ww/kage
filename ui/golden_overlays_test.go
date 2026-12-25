package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// inBobMenu opens the chat menu on Bob from the list.
func inBobMenu(d *driver) { d.key("m") }

// inRoomMenu opens the room's chat menu from the list.
func inRoomMenu(d *driver) {
	d.key("esc")
	d.key("m")
}

// settingsItem picks label on the settings screen's tab, by keyboard: at
// small sizes the row may be scrolled out of sight.
func settingsItem(tab int, label string) func(d *driver) {
	return func(d *driver) {
		d.key("ctrl+a")
		for range tab {
			d.key("tab")
		}
		i := settingsRowIndex(&d.m, tab, label)
		if i < 0 {
			d.t.Fatalf("no %q on settings tab %d", label, tab)
		}
		for range i {
			d.key("down")
		}
		d.key("enter")
	}
}

// newChatItem picks key in the New chat menu, from the chat list.
func newChatItem(key string) func(d *driver) {
	return func(d *driver) {
		d.key("n")
		d.key(key)
	}
}

func callState(state string, change ...func(*CallStateMsg)) CallStateMsg {
	c := CallStateMsg{Peer: "bob@example.test", SID: "sid1", State: state, Quality: "good"}
	for _, f := range change {
		f(&c)
	}
	return c
}

const imageURL = "https://upload.example.test/abc/holiday.png"

func withImage(w *goldenWorld) {
	w.before = func(t testing.TB) { downloaded(t, imageURL, "bob@example.test", goldenImage(120, 80)) }
}

func withAvatar(w *goldenWorld) {
	w.before = func(testing.TB) { SetAvatarImage("bob@example.test", goldenImage(64, 64)) }
}

func connected(d *driver) {
	d.send(callState("connected", func(c *CallStateMsg) { c.StartedAt = goldenNow.Add(-83 * time.Second) }))
}

var overlayScenarios = []goldenScenario{
	// ── Menus
	{name: "menu/chat", world: defaultWorld, steps: inBobMenu},
	{name: "screen/chat-page-vcard", world: chatWorld, steps: func(d *driver) {
		d.clickZone(zoneChatStatusBar)
		d.send(VCardMsg{AccountIdx: 0, JID: "bob@example.test", Card: VCard{FullName: "Bob Builder", Emails: []string{"bob@mail.test"}}})
	}},
	{name: "screen/chat-page-subscription", world: defaultWorld, steps: func(d *driver) {
		d.key("down")
		d.key("down")
		d.key("m")
		d.key("i")
	}},
	{name: "menu/chat-hover-item", world: defaultWorld, steps: func(d *driver) {
		inBobMenu(d)
		d.hoverText("Pin chat")
	}, sizes: goldenSizes[:2]},
	{name: "menu/chat-cursor-moved", world: defaultWorld, steps: func(d *driver) {
		inBobMenu(d)
		d.keys("down down down")
	}},
	{name: "menu/room", world: roomWorld, steps: inRoomMenu},
	{name: "menu/encryption", world: defaultWorld, steps: func(d *driver) { d.keys("m e") }},
	{name: "menu/subscription-request", world: defaultWorld, steps: func(d *driver) { d.keys("down down down m") }},
	{name: "menu/call-idle", world: chatWorld, steps: func(d *driver) { d.key("ctrl+g") }},
	{name: "menu/call-connected", world: chatWorld, steps: func(d *driver) {
		connected(d)
		d.key("ctrl+g")
	}},
	{name: "menu/audio-devices", world: chatWorld, steps: func(d *driver) {
		connected(d)
		d.key("ctrl+g")
		d.clickText("Audio devices")
	}, sizes: noTiny},
	{name: "menu/avatar", world: defaultWorld, steps: func(d *driver) { d.keys("tab v") }},
	{name: "menu/occupant", world: roomWorld, steps: func(d *driver) {
		inRoomMenu(d)
		d.keys("o down enter")
	}},

	// ── Prompts and confirms
	{name: "prompt/rename", world: defaultWorld, steps: func(d *driver) {
		d.key("r")
		d.typ(" (work)")
	}},
	{name: "prompt/search", world: chatWorld, steps: func(d *driver) {
		d.key("ctrl+/")
		d.typ("bold")
	}},
	{name: "prompt/date", world: chatWorld, steps: func(d *driver) {
		d.key("ctrl+/")
		d.key("tab")
	}},
	{name: "prompt/date-moved", world: chatWorld, steps: func(d *driver) {
		d.key("ctrl+/")
		d.keys("tab left left up")
	}},
	{name: "prompt/files-filter", world: chatWorld, steps: func(d *driver) {
		d.key("ctrl+/")
		d.keys("tab tab")
	}},
	{name: "prompt/confirm-hover-yes", world: chatWorld, steps: func(d *driver) {
		d.keys("up up up ctrl+shift+d")
		d.hoverText("yes  no")
	}},
	{name: "prompt/change-nick", world: roomWorld, steps: func(d *driver) {
		inRoomMenu(d)
		d.key("n")
	}},
	{name: "prompt/subject", world: roomWorld, steps: func(d *driver) {
		inRoomMenu(d)
		d.key("s")
	}},
	{name: "prompt/leave-room", world: roomWorld, steps: func(d *driver) {
		inRoomMenu(d)
		d.key("l")
	}},

	// ── Forms
	{name: "form/storage-password", world: defaultWorld, steps: settingsItem(settingsTabApp, "Storage password")},
	{name: "form/storage-password-mismatch", world: defaultWorld, steps: func(d *driver) {
		settingsItem(settingsTabApp, "Storage password")(d)
		d.typ("one")
		d.key("tab")
		d.typ("two")
		d.key("enter")
	}},
	{name: "form/account-password", world: defaultWorld, steps: settingsItem(settingsTabAccount, "Change password")},
	{name: "form/profile", world: defaultWorld, steps: settingsItem(settingsTabAccount, "Profile")},
	{name: "form/join-room", world: defaultWorld, steps: newChatItem("j")},
	{name: "form/create-room", world: defaultWorld, steps: newChatItem("c")},
	{name: "form/create-room-scrolled", world: defaultWorld, steps: func(d *driver) {
		newChatItem("c")(d)
		d.keys("tab tab tab tab tab tab")
	}},
	{name: "form/room-settings", world: roomWorld, steps: func(d *driver) {
		inRoomMenu(d)
		d.key("t")
	}},
	{name: "form/room-registration", world: with(roomWorld, func(w *goldenWorld) {
		room := w.accounts[0].Chats[2]
		room.Occupants[0].Affiliation = "none"
		w.accounts[0].Chats[2] = room
	}), steps: func(d *driver) {
		inRoomMenu(d)
		d.key("g")
	}},
	{name: "form/add-account-from-panel", world: defaultWorld, steps: func(d *driver) { d.keys("tab a") }},

	// ── Screens
	{name: "screen/help", world: chatWorld, steps: func(d *driver) { d.key("ctrl+h") }},
	{name: "screen/help-scrolled", world: chatWorld, steps: func(d *driver) { d.keys("ctrl+h pgdown") }},
	{name: "screen/message-info", world: chatWorld, steps: func(d *driver) { d.keys("up up up up up ctrl+i") }},
	{name: "screen/chat-page", world: defaultWorld, steps: func(d *driver) { d.keys("m i") }},
	{name: "screen/room-info", world: roomWorld, steps: func(d *driver) {
		inRoomMenu(d)
		d.key("i")
	}},
	{name: "screen/search-results", world: chatWorld, steps: func(d *driver) {
		d.key("ctrl+/")
		d.typ("o")
		d.key("enter")
	}},
	{name: "screen/search-results-moved", world: chatWorld, steps: func(d *driver) {
		d.key("ctrl+/")
		d.typ("o")
		d.keys("enter down")
	}},
	{name: "screen/chat-files", world: chatWorld, steps: func(d *driver) {
		d.key("ctrl+/")
		d.keys("tab tab enter")
	}},
	{name: "screen/file-picker", world: chatWorld, steps: func(d *driver) { d.key("ctrl+f") }},
	{name: "screen/file-picker-sorted", world: chatWorld, steps: func(d *driver) { d.keys("ctrl+f ctrl+s") }},
	{name: "screen/file-picker-filter", world: chatWorld, steps: func(d *driver) {
		d.key("ctrl+f")
		d.typ("re")
	}},
	{name: "screen/file-picker-hover", world: chatWorld, steps: func(d *driver) {
		d.key("ctrl+f")
		d.hoverText("notes.txt")
	}},
	{name: "screen/file-picker-subdir", world: chatWorld, steps: func(d *driver) {
		d.key("ctrl+f")
		d.clickText("Documents")
		d.clickText("Documents")
	}},
	{name: "screen/emoji-picker", world: chatWorld, steps: func(d *driver) { d.keys("up up up up up ctrl+t") }},
	{name: "screen/emoji-picker-query", world: chatWorld, steps: func(d *driver) {
		d.keys("up up up up up ctrl+t")
		d.typ("heart")
	}},
	{name: "screen/emoji-picker-picked", world: chatWorld, steps: func(d *driver) {
		d.keys("up up up up up ctrl+t right tab right right tab")
	}},
	{name: "screen/emoji-picker-hover", world: chatWorld, steps: func(d *driver) {
		d.keys("up up up up up ctrl+t")
		d.hoverText("🔥")
	}},
	{name: "screen/contacts", world: defaultWorld, steps: func(d *driver) { d.keys("tab c") }},
	{name: "screen/own-devices", world: defaultWorld, steps: func(d *driver) { d.keys("tab u") }},
	{name: "screen/own-devices-marked", world: defaultWorld, steps: func(d *driver) { d.keys("tab u down space down space") }},
	{name: "screen/device-trust", world: defaultWorld, steps: func(d *driver) { d.keys("m d") }},
	{name: "screen/device-trust-menu", world: defaultWorld, steps: func(d *driver) { d.keys("m d enter") }},
	{name: "screen/openpgp-keys", world: defaultWorld, steps: func(d *driver) { d.keys("m k") }},
	{name: "screen/participants", world: roomWorld, steps: func(d *driver) {
		inRoomMenu(d)
		d.key("o")
	}},
	{name: "screen/affiliations", world: roomWorld, steps: func(d *driver) {
		inRoomMenu(d)
		d.key("b")
	}},
	{name: "screen/desktop-volume", world: chatWorld, steps: func(d *driver) {
		d.send(callState("connected", func(c *CallStateMsg) {
			c.StartedAt = goldenNow.Add(-5 * time.Second)
			c.Video, c.Sharing, c.DesktopAudio, c.DesktopAudioEnabled, c.DesktopAudioVolume = "screen", true, true, true, 70
		}))
		d.do(func(m *Model) Cmd { return m.openDesktopVolume() })
	}},
	{name: "screen/xmpp-link-join", world: chatWorld, steps: func(d *driver) {
		d.do(func(m *Model) Cmd { return m.openXMPPLink("xmpp:lounge@conference.example.test?join") })
	}},

	// ── Floating
	{name: "float/notice", world: chatWorld, steps: func(d *driver) { d.send(NoticeMsg{Text: "copied"}) }},
	{name: "float/notice-wrapped", world: chatWorld, steps: func(d *driver) {
		d.send(NoticeMsg{Text: "a much longer notice that has to wrap over more than one line of the toast at narrow sizes"})
	}},
	{name: "float/transfer-progress", world: chatWorld, steps: func(d *driver) {
		d.send(FileTransferProgressMsg{ID: "up1", Label: "uploading holiday.jpg", Sent: 3 << 20, Total: 8 << 20})
	}},
	{name: "float/device-hover", world: with(defaultWorld, bobChat(func(c *Chat) {
		c.Resources = []ResourcePresence{{Resource: "phone", Presence: PresenceOnline, Name: "Conversations"}, {Resource: "kage-aB3d", Presence: PresenceAway}}
	})), steps: func(d *driver) {
		d.hoverZone(zoneChatItem(1))
		d.wait(1200 * time.Millisecond)
	}},

	// ── Call bar
	{name: "call/incoming", world: chatWorld, steps: func(d *driver) {
		d.send(IncomingCallMsg{From: "bob@example.test", SID: "sid1", Media: "audio"})
		d.send(callState("ringing-local"))
	}},
	{name: "call/outgoing", world: chatWorld, steps: func(d *driver) { d.send(callState("ringing-remote")) }},
	{name: "call/negotiating", world: chatWorld, steps: func(d *driver) { d.send(callState("negotiating")) }},
	{name: "call/connected", world: chatWorld, steps: connected},
	{name: "call/connected-muted-held", world: chatWorld, steps: func(d *driver) {
		d.send(callState("connected", func(c *CallStateMsg) {
			c.StartedAt = goldenNow.Add(-3725 * time.Second)
			c.Muted, c.PeerMuted, c.Held, c.Quality = true, true, true, "poor"
		}))
	}},
	{name: "call/screen-share", world: chatWorld, steps: func(d *driver) {
		d.send(callState("connected", func(c *CallStateMsg) {
			c.StartedAt = goldenNow.Add(-5 * time.Second)
			c.Video, c.Sharing, c.DesktopAudio, c.DesktopAudioEnabled, c.RemoteVideo = "screen", true, true, true, true
		}))
	}},
	{name: "call/hangup-hover", world: chatWorld, steps: func(d *driver) {
		connected(d)
		d.hoverZone(zoneCallHangup)
	}},
	{name: "call/ended", world: chatWorld, steps: func(d *driver) {
		connected(d)
		d.send(callState("ended", func(c *CallStateMsg) { c.Reason = "success" }))
	}},
	{name: "call/failed", world: chatWorld, steps: func(d *driver) {
		d.send(callState("failed", func(c *CallStateMsg) { c.Reason = "connectivity-error" }))
	}},

	// ── Pictures
	{name: "media/image", world: with(chatWorld, bobMsgs(
		Message{ID: "i1", StoreID: 1, Author: "Bob", SentAt: ts(14, 9, 0), Content: imageURL, Attachments: []string{imageURL}},
		Message{ID: "i2", StoreID: 2, Author: "alice@example.test", IsMe: true, SentAt: ts(14, 9, 1), Content: "nice photo", ServerAcked: true},
	), withImage)},
	{name: "media/image-selected", world: with(chatWorld, bobMsgs(
		Message{ID: "i1", StoreID: 1, Author: "Bob", SentAt: ts(14, 9, 0), Content: imageURL, Attachments: []string{imageURL}},
		Message{ID: "i2", StoreID: 2, Author: "alice@example.test", IsMe: true, SentAt: ts(14, 9, 1), Content: "nice photo", ServerAcked: true},
	), withImage), steps: func(d *driver) { d.keys("up up") }},
	{name: "media/image-names-shown", world: with(chatWorld, bobMsgs(
		Message{ID: "i1", StoreID: 1, Author: "Bob", SentAt: ts(14, 9, 0), Content: imageURL, Attachments: []string{imageURL}},
	), withImage, func(w *goldenWorld) { w.display.MediaPreviewNamesShown = true })},
	{name: "media/image-previews-off", world: with(chatWorld, bobMsgs(
		Message{ID: "i1", StoreID: 1, Author: "Bob", SentAt: ts(14, 9, 0), Content: imageURL, Attachments: []string{imageURL}},
	), withImage, func(w *goldenWorld) { w.display.MediaPreviewsDisabled = true })},
	{name: "media/link-card", world: with(chatWorld, bobMsgs(
		Message{ID: "k1", StoreID: 1, Author: "Bob", SentAt: ts(14, 9, 0), Content: "read this https://news.example.org/story"},
		Message{ID: "k2", StoreID: 2, Author: "Bob", SentAt: ts(14, 9, 1), Content: "and https://plain.example.org/"},
	), func(w *goldenWorld) {
		w.display.LinkPreviews = true
		w.before = func(testing.TB) {
			linkPreviewed("https://news.example.org/story", "Example News", "Something happened today",
				"A longer description of what happened, long enough to be cut off at narrow widths.", goldenImage(64, 40))
			linkPreviewed("https://plain.example.org/", "", "", "", nil)
		}
	})},
	{name: "avatar/chat-header", world: with(chatWorld, withAvatar)},
	{name: "avatar/chat-info", world: with(defaultWorld, withAvatar), steps: func(d *driver) { d.keys("m i") }},
	{name: "avatar/preview", world: defaultWorld, steps: func(d *driver) {
		path := filepath.Join(goldenHome, "avatar.png")
		f, err := os.Create(path)
		if err != nil {
			d.t.Fatal(err)
		}
		if err := png.Encode(f, goldenImage(96, 96)); err != nil {
			d.t.Fatal(err)
		}
		f.Close()
		d.do(func(m *Model) Cmd { return m.startAvatarPreview(0, path) })
	}},

	// ── Themes
	{name: "theme/tokyo-night", world: with(chatWorld, func(w *goldenWorld) {
		t := TokyoNightTheme()
		w.theme = &t
	})},
	{name: "theme/tokyo-night-list-menu", world: with(defaultWorld, func(w *goldenWorld) {
		t := TokyoNightTheme()
		w.theme = &t
	}), steps: inBobMenu},
}
