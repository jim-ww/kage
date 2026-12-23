package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// goldenDaemon answers the calls screens load their content with, with
// fixed data, so golden frames show those screens filled in.
type goldenDaemon struct{ stubDaemon }

var goldenDevices = []OmemoDevice{
	{Protocol: "v1", ID: 1001, Fingerprint: "05a1b2c3 d4e5f607 18293a4b 5c6d7e8f 90a1b2c3 d4e5f607 18293a4b 5c6d7e8f", Trust: DeviceVerified},
	{Protocol: "v1", ID: 2002, Fingerprint: "05ffeedd ccbbaa99 88776655 44332211 00ffeedd ccbbaa99 88776655 44332211", Trust: DeviceTrusted},
	{Protocol: "v2", ID: 3003, Fingerprint: "", Trust: DeviceUndecided},
	{Protocol: "v1", ID: 4004, Fingerprint: "05deadbe efdeadbe efdeadbe efdeadbe efdeadbe efdeadbe efdeadbe efdeadbe", Trust: DeviceBlocked},
}

func (goldenDaemon) FetchOwnDeviceList(idx int) tea.Msg {
	return OmemoDeviceListMsg{AccountIdx: idx, Local: goldenDevices[:1], Devices: goldenDevices}
}

func (goldenDaemon) PeerDevices(idx int, jid string) tea.Msg {
	return PeerDevicesMsg{AccountIdx: idx, JID: jid, Devices: goldenDevices[1:]}
}

func (goldenDaemon) PeerOpenPGPKeys(idx int, jid string) tea.Msg {
	return PeerOpenPGPKeysMsg{AccountIdx: idx, JID: jid, Keys: []OpenPGPKey{
		{Fingerprint: "0123456789ABCDEF0123456789ABCDEF01234567", Announced: true, Trust: DeviceTrusted},
		{Fingerprint: "FEDCBA9876543210FEDCBA9876543210FEDCBA98", Announced: false, Trust: DeviceUndecided},
	}}
}

func (goldenDaemon) ContactVCard(idx int, jid string) tea.Msg {
	return VCardMsg{AccountIdx: idx, JID: jid, Card: VCard{
		FullName: "Bob Builder", Nickname: "bob", Emails: []string{"bob@example.org"},
		URLs: []string{"https://bob.example.org"}, Organization: "Builders Ltd", TimeZone: "Europe/Kyiv",
		Description: "Can we fix it? Yes we can.",
	}}
}

func (goldenDaemon) ChatFiles(idx int, to string) tea.Cmd {
	return func() tea.Msg {
		return ChatFilesMsg{AccountIdx: idx, From: to, Messages: []Message{
			{ID: "f1", StoreID: 21, Author: "Bob", SentAt: ts(10, 9, 0), Attachments: []string{"https://upload.example.test/abc/holiday.jpg"}},
			{ID: "f2", StoreID: 22, Author: "alice@example.test", IsMe: true, SentAt: ts(12, 14, 30), Attachments: []string{"https://upload.example.test/def/report-final-v2.pdf"}},
			{ID: "f3", StoreID: 23, Author: "Bob", SentAt: ts(14, 8, 10), Attachments: []string{"https://upload.example.test/ghi/notes.txt"}},
		}}
	}
}

func (goldenDaemon) SearchHistory(idx int, to, query string) tea.Cmd {
	return func() tea.Msg {
		msgs := bobMessages()
		return HistorySearchResultMsg{AccountIdx: idx, From: to, Query: query, Messages: msgs, Matches: []int{2, 4}}
	}
}

func (goldenDaemon) MessageDays(int, string) ([]time.Time, error) {
	return []time.Time{ts(2, 0, 0), ts(12, 0, 0), ts(13, 0, 0), ts(14, 0, 0)}, nil
}

func (goldenDaemon) ListAudioDevices() tea.Msg {
	return AudioDevicesMsg{
		Inputs:  []AudioDevice{{Name: "Built-in Microphone", Default: true}, {Name: "USB Headset Mic"}},
		Outputs: []AudioDevice{{Name: "Speakers", Default: true}, {Name: "USB Headset"}},
		Input:   "", Output: "USB Headset",
	}
}

func (goldenDaemon) RoomAffiliations(idx int, room string) tea.Msg {
	return RoomAffiliationsMsg{AccountIdx: idx, Room: room, Affiliates: []RoomAffiliate{
		{Address: "alice@example.test", Affiliation: "owner", Nick: "alice"},
		{Address: "dave@example.test", Affiliation: "admin", Nick: "dave"},
		{Address: "eve@example.test", Affiliation: "member"},
		{Address: "mallory@example.test", Affiliation: "outcast", Reason: "spam"},
	}}
}

func (goldenDaemon) RoomSettings(idx int, room string) tea.Msg {
	return RoomSettingsMsg{AccountIdx: idx, Room: room, Settings: []RoomSetting{
		{Var: "muc#roomconfig_roomname", Kind: "text", Label: "Name", Value: "dev"},
		{Var: "muc#roomconfig_roomdesc", Kind: "text", Label: "Description", Value: "kage development"},
		{Var: "muc#roomconfig_persistentroom", Kind: "bool", Label: "Persistent", Value: "1"},
		{Var: "muc#roomconfig_whois", Kind: "choice", Label: "Who can see real JIDs", Value: "moderators",
			Options: []RoomSettingOption{{Value: "moderators", Label: "Moderators"}, {Value: "anyone", Label: "Anyone"}}},
	}}
}

func (goldenDaemon) RoomRegistration(idx int, room string) tea.Msg {
	return RoomRegistrationMsg{AccountIdx: idx, Room: room, Registration: RoomRegistration{
		Instructions: "Pick the nick you'll be known by here.",
		Settings: []RoomSetting{
			{Var: "muc#register_roomnick", Kind: "text", Label: "Nick", Required: true},
			{Var: "muc#register_url", Kind: "text", Label: "Homepage"},
		},
	}}
}
