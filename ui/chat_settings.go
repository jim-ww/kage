package ui

import (
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/modal"
)

// The chat settings screen: a contact chat's settings with what's set now
// - its name, notifications, pin, encryption - and what else is done to
// the chat as a whole, laid out as the settings screen is. Reached by the
// chat bar's gear, the chat menu's Settings and the chat info screen. A
// group chat's are its menu's.

// chatSettingsModalID finds the open chat settings screen.
const chatSettingsModalID = "chat-settings"

// chatSettingsBody is the chat settings screen's body: a settings page
// about one chat.
type chatSettingsBody struct {
	*settingsPage
	accountIdx int
	address    string
}

// actionChatSettings opens the selected chat's settings, or a group chat's
// menu, which has them.
func (m *Model) actionChatSettings() Cmd {
	idx := m.currentChatIndex()
	chat, ok := m.listChat(idx)
	if !ok {
		return m.showNotification("no chat selected")
	}
	if chat.Room || chat.PrivateRoom != "" {
		m.openContextMenu(chatMenuTitle(m.listChats(), idx), m.chatItemContextMenuItems(idx))
		return nil
	}
	body := &chatSettingsBody{settingsPage: newSettingsPage(m.styles), accountIdx: m.currentAccount, address: chat.Address}
	md := &modal.Modal[*Model]{
		ID:   chatSettingsModalID,
		Fill: true,
		Body: body,
		OnAct: func(m *Model, v any) Cmd {
			if pick, ok := v.(settingsPick); ok && pick.run != nil {
				return pick.run(m)
			}
			return nil
		},
	}
	m.fillChatSettings(md, body, chat)
	return m.openModal(md)
}

// refreshChatSettings brings the chat settings screen, if open, up to date,
// closing it once its chat isn't the selected one any more (hidden, say):
// its rows act on the selected chat.
func (m *Model) refreshChatSettings() {
	md := m.modals.Find(chatSettingsModalID)
	if md == nil {
		return
	}
	body, ok := md.Body.(*chatSettingsBody)
	if !ok {
		return
	}
	chat, ok := m.currentChat()
	if !ok || m.currentAccount != body.accountIdx || chat.Address != body.address {
		m.modals.Remove(chatSettingsModalID)
		return
	}
	m.fillChatSettings(md, body, chat)
}

func (m *Model) fillChatSettings(md *modal.Modal[*Model], body *chatSettingsBody, chat Chat) {
	name := chat.Name
	if name == "" {
		name = chat.Address
	}
	md.Title = name + " · Settings"
	body.setSections(m.chatSettings(chat))
}

// chatSettings is a contact chat's settings screen.
func (m *Model) chatSettings(chat Chat) []settingsSection {
	notifications := "on"
	if chat.Muted {
		notifications = "muted"
	}
	pinned := "no"
	if chat.Pinned {
		pinned = "yes"
	}
	mode := m.encryptionModeOrDefault(chat.EncryptionMode)
	if chat.EncryptionMode == "" {
		mode += " (default)"
	}
	encryption := []settingsRow{
		{label: "Messages are sent with", value: mode, run: (*Model).actionOpenEncryptionMenu},
		{label: "Their OMEMO devices", run: (*Model).actionChatDevices},
	}
	if m.useGPG {
		encryption = append(encryption, settingsRow{label: "Their OpenPGP keys", run: (*Model).actionChatOpenPGPKeys})
	}

	var sections []settingsSection
	if chat.SubscriptionRequest {
		// What the chat waits on comes first.
		address := chat.Address
		sections = append(sections, settingsSection{title: "They ask to see your status", rows: []settingsRow{
			{label: "Let them see your status", run: func(m *Model) Cmd { return m.answerSubscription(address, true) }},
			{label: "Don't let them see your status", run: func(m *Model) Cmd { return m.answerSubscription(address, false) }},
		}})
	}
	sections = append(sections,
		settingsSection{rows: []settingsRow{
			{label: "Name", value: chat.Name, run: (*Model).actionRenameChat},
			{label: "Notifications", value: notifications, run: (*Model).actionToggleMuteChat},
			{label: "Pinned to the top", value: pinned, run: (*Model).actionTogglePinChat},
		}},
		settingsSection{title: "Encryption", rows: encryption},
	)
	block := settingsRow{label: "Block contact", value: "they see you offline", danger: true, run: (*Model).actionToggleBlockChat}
	switch {
	case chat.Blocked || chat.BlockedLocally:
		block = settingsRow{label: "Unblock contact", run: (*Model).actionToggleBlockChat}
	case chat.BlockedDomain:
		block = settingsRow{label: "Unblock " + chatDomain(chat.Address), run: (*Model).actionToggleBlockChat}
	}
	return append(sections,
		settingsSection{title: "More", rows: []settingsRow{
			{label: "Info and profile", run: (*Model).actionChatInfo},
			{label: "Send a file directly", value: "device to device", run: (*Model).actionSendFileDirect},
			{label: "Re-sync history", value: "from the server's archive", run: (*Model).actionResyncChat},
		}},
		settingsSection{title: "Danger zone", rows: []settingsRow{
			{label: "Hide chat", value: "nothing is deleted", run: (*Model).actionHideChat},
			block,
		}},
	)
}

// chatInfoSettings is what the chat info screen acts with to open the
// chat's settings.
type chatInfoSettings struct{}

// chatInfoSettingsKey opens a contact's settings from their info screen.
var chatInfoSettingsKey = keyname.Key{Code: 's', Text: "s"}

func (b *chatInfoBody) Update(msg Msg) (Cmd, modal.Outcome) {
	if k, ok := msg.(keyname.Key); ok && b.contact && matchesLetter(k, 's') {
		return nil, modal.Act(chatInfoSettings{})
	}
	return b.Text.Update(msg)
}

func (b *chatInfoBody) Hints() []modal.Hint {
	hints := b.Text.Hints()
	if b.contact {
		hints = append(hints, modal.KeyHint(chatInfoSettingsKey, "settings"))
	}
	return hints
}
