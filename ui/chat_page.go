package ui

import (
	"fmt"
	"strings"

	"github.com/atotto/clipboard"

	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/modal"
	"github.com/jim-ww/kage/ui/sty"
	"github.com/jim-ww/kage/ui/zone"
)

// The chat page: everything about a contact's chat in one place - who they
// are (avatar, address, presence, their profile) over the chat's settings
// with what's set now, laid out as the settings screen is. Reached by
// clicking the chat's name at the top of the chat, and by the chat menu's
// Info and settings. A group chat has its info screen and its menu.

// chatPageBody is the chat page's body: the contact, then a settings page.
type chatPageBody struct {
	info *chatInfoBody
	page *settingsPage

	accountIdx int
	address    string
	// card is the contact's vCard once it's in; cardErr why it isn't.
	card    *VCard
	cardErr error
}

// chatPageCopyKey copies the contact's address.
var chatPageCopyKey = keyname.Key{Code: 'c', Text: "c"}

// chatPageCopy is what the page acts with to copy text.
type chatPageCopy struct{ text string }

func (b *chatPageBody) Update(msg Msg) (Cmd, modal.Outcome) {
	if k, ok := msg.(keyname.Key); ok && matchesLetter(k, 'c') {
		return nil, modal.Act(chatPageCopy{b.address})
	}
	return b.page.Update(msg)
}

// infoRows is how many rows the contact's part takes, the gap under it
// included.
func (b *chatPageBody) infoRows() int {
	return strings.Count(b.info.View(), "\n") + 2
}

func (b *chatPageBody) View() string {
	return b.info.View() + "\n\n" + b.page.View()
}

func (b *chatPageBody) SetSize(width, height int) {
	// As tall as its lines: the screen scrolls the page as a whole.
	b.info.SetSize(width, max(height, len(b.info.Lines)))
	b.page.SetSize(width, height)
}

func (b *chatPageBody) PreferredWidth() int {
	return max(b.info.PreferredWidth(), b.page.PreferredWidth())
}

func (b *chatPageBody) Bind(z *zone.Manager, id string) { b.page.Bind(z, id) }

func (b *chatPageBody) CursorLine() int { return b.infoRows() + b.page.CursorLine() }

func (b *chatPageBody) Hints() []modal.Hint {
	return append(b.page.Hints(), modal.KeyHint(chatPageCopyKey, "copy address"))
}

// openChatPage opens the page of the selected contact's chat and asks for
// their vCard.
func (m *Model) openChatPage(chat Chat) Cmd {
	text := modal.NewText()
	body := &chatPageBody{
		info:       &chatInfoBody{Text: text, address: chat.Address, accountIdx: m.currentAccount},
		page:       newSettingsPage(m.styles),
		accountIdx: m.currentAccount,
		address:    chat.Address,
	}
	md := &modal.Modal[*Model]{
		ID:   chatInfoModalID,
		Fill: true,
		Body: body,
		OnAct: func(m *Model, v any) Cmd {
			switch v := v.(type) {
			case settingsPick:
				if v.run != nil {
					return v.run(m)
				}
			case chatPageCopy:
				return m.copyText(v.text)
			}
			return nil
		},
	}
	m.fillChatPage(md, body, chat)
	open := m.openModal(md)
	daemon, accountIdx, address := m.daemon, m.currentAccount, chat.Address
	return Batch(open, func() Msg { return daemon.ContactVCard(accountIdx, address) })
}

// copyText puts text on the clipboard, saying so.
func (m *Model) copyText(text string) Cmd {
	if err := clipboard.WriteAll(text); err != nil {
		return m.showNotification("copy failed")
	}
	return m.showNotification("copied " + text)
}

// refreshChatPage brings the chat page, if open, up to date, closing it
// once its chat isn't the selected one any more (hidden, say): its rows act
// on the selected chat.
func (m *Model) refreshChatPage() {
	md := m.modals.Find(chatInfoModalID)
	if md == nil {
		return
	}
	body, ok := md.Body.(*chatPageBody)
	if !ok {
		return
	}
	chat, ok := m.currentChat()
	if !ok || m.currentAccount != body.accountIdx || chat.Address != body.address {
		m.modals.Remove(chatInfoModalID)
		return
	}
	m.fillChatPage(md, body, chat)
}

// applyChatPageVCard shows a contact's vCard on their chat page, if it's
// open.
func (m *Model) applyChatPageVCard(msg VCardMsg) bool {
	md := m.modals.Find(chatInfoModalID)
	if md == nil {
		return false
	}
	body, ok := md.Body.(*chatPageBody)
	if !ok {
		return false
	}
	if body.accountIdx == msg.AccountIdx && body.address == msg.JID {
		card := msg.Card
		body.card, body.cardErr = &card, msg.Err
		m.refreshChatPage()
	}
	return true
}

func (m *Model) fillChatPage(md *modal.Modal[*Model], body *chatPageBody, chat Chat) {
	md.Title = chat.Name
	if md.Title == "" {
		md.Title = chat.Address
	}
	body.info.SetLines(chatPageInfo(chat)...)
	body.page.setSections(m.chatSettings(chat, body))
}

// chatPageInfo is the top of the chat page, beside the contact's avatar:
// who they are and whether you see each other.
func chatPageInfo(chat Chat) []modal.Line {
	lines := []modal.Line{{Text: sty.NewStyle().Bold(true).Render(chat.Address)}}
	presence := presenceGlyph(chat.Presence) + " " + presenceLabel(chat.Presence)
	lines = append(lines, modal.Line{Text: presence})
	for _, r := range chat.Resources {
		name := r.Name
		if name == "" {
			name = resourceDisplayName(r.Resource)
		}
		lines = append(lines, modal.Line{Text: fmt.Sprintf("  %s %s (%s)", deviceGlyph(r.Presence), name, r.Resource)})
	}
	subscription := subscriptionLabel(chat)
	switch {
	case chat.Subscription == "both" && !chat.SubscriptionPending:
		subscription = "you see each other's status"
	case subscription == "":
		subscription = "not in your contacts"
	}
	if !chat.SubscriptionRequest { // the page asks it below
		lines = append(lines, modal.Line{Text: subscription})
	}
	if !chat.LastActivity.IsZero() {
		lines = append(lines, modal.Line{Text: "last message " + chat.LastActivity.Local().Format("2006-01-02 15:04")})
	}
	return lines
}

// encryptionModeLabel is how an encryption mode is shown.
func encryptionModeLabel(mode string) string {
	switch mode {
	case "omemo-v1":
		return "OMEMO"
	case "omemo-v2":
		return "OMEMO 2"
	case "gpg":
		return "OpenPGP"
	case "none":
		return "off"
	}
	return mode
}

// chatSettings is a contact chat's page below who they are.
func (m *Model) chatSettings(chat Chat, body *chatPageBody) []settingsSection {
	notifications := "on"
	if chat.Muted {
		notifications = "muted"
	}
	pinned := "no"
	if chat.Pinned {
		pinned = "yes"
	}
	mode := encryptionModeLabel(m.encryptionModeOrDefault(chat.EncryptionMode))
	if chat.EncryptionMode == "" {
		mode += " (default)"
	}
	encryption := []settingsRow{
		{label: "Sent with", value: mode, run: (*Model).actionOpenEncryptionMenu},
		{label: "Verify their devices", run: (*Model).actionChatDevices},
		{label: "Verify by copied link", now: true, run: (*Model).actionVerifyByLink},
	}
	if m.useGPG {
		encryption = append(encryption, settingsRow{label: "Verify their OpenPGP keys", run: (*Model).actionChatOpenPGPKeys})
	}

	var sections []settingsSection
	if chat.SubscriptionRequest {
		// What the chat waits on comes first.
		address := chat.Address
		sections = append(sections, settingsSection{title: "They ask to see your status", rows: []settingsRow{
			{label: "Let them see your status", now: true, run: func(m *Model) Cmd { return m.answerSubscription(address, true) }},
			{label: "Don't let them see your status", now: true, run: func(m *Model) Cmd { return m.answerSubscription(address, false) }},
		}})
	}
	sections = append(sections,
		settingsSection{title: "Chat", rows: []settingsRow{
			{label: "Name", value: chat.Name, run: (*Model).actionRenameChat},
			{label: "Notifications", value: notifications, now: true, run: (*Model).actionToggleMuteChat},
			{label: "Pinned to the top", value: pinned, now: true, run: (*Model).actionTogglePinChat},
		}},
		settingsSection{title: "Encryption", rows: encryption},
	)
	if profile := chatPageProfile(body); len(profile) > 0 {
		sections = append(sections, settingsSection{title: "Their profile", rows: profile})
	}
	block := settingsRow{label: "Block contact", danger: true, run: (*Model).actionToggleBlockChat}
	switch {
	case chat.Blocked || chat.BlockedLocally:
		block = settingsRow{label: "Unblock contact", now: true, run: (*Model).actionToggleBlockChat}
	case chat.BlockedDomain:
		block = settingsRow{label: "Unblock " + chatDomain(chat.Address), now: true, run: (*Model).actionToggleBlockChat}
	}
	return append(sections,
		settingsSection{title: "More", rows: []settingsRow{
			{label: "Send a file directly, device to device", run: (*Model).actionSendFileDirect},
			{label: "Re-sync history from the server", now: true, run: (*Model).actionResyncChat},
		}},
		settingsSection{title: "Danger zone", rows: []settingsRow{
			{label: "Hide chat", now: true, run: (*Model).actionHideChat},
			block,
		}},
	)
}

// chatPageProfile is the contact's vCard as rows: an address, number or
// link copies itself when picked.
func chatPageProfile(body *chatPageBody) []settingsRow {
	if body == nil {
		return nil
	}
	switch {
	case body.cardErr != nil:
		return []settingsRow{{label: body.cardErr.Error()}}
	case body.card == nil:
		return []settingsRow{{label: "loading…"}}
	}
	var rows []settingsRow
	for _, l := range vcardLines(*body.card) {
		label, value, ok := strings.Cut(l.Text, ": ")
		if !ok {
			label, value = l.Text, ""
		}
		row := settingsRow{label: label, value: value}
		if v, ok := l.Value.(string); ok && v != "" {
			row.now = true
			row.run = func(m *Model) Cmd { return m.copyText(v) }
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return []settingsRow{{label: "nothing shared"}}
	}
	return rows
}
