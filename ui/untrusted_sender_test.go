package ui

import (
	"strings"
	"testing"
)

// TestUntrustedSenderBadge: a message from a device waiting for the user's
// trust says so, in the chat and its info, until that device is trusted.
func TestUntrustedSenderBadge(t *testing.T) {
	const key, badge = "bob@example.com aa", "unconfirmed device"
	m := newTestModelWithMessages([]Message{
		{ID: "1", Author: "bob", Content: "from the phone you know", Encrypted: true},
		{ID: "2", Author: "bob", Content: "from a new phone", Encrypted: true, UntrustedKey: key},
		{ID: "3", Author: "bob", Content: "from another new phone", Encrypted: true, UntrustedKey: "bob@example.com bb"},
	}, stubDaemon{})
	marked := func() (out []bool) {
		msgs := m.currentMessages()
		for i := range msgs {
			out = append(out, strings.Contains(plainText(m.renderMessageRow(msgs, i, 100, 10)), badge))
		}
		return out
	}
	check := func(when string, want ...bool) {
		t.Helper()
		got := marked()
		for i := range want {
			if len(got) != len(want) || got[i] != want[i] {
				t.Fatalf("%s: marked %v, want %v", when, got, want)
			}
		}
	}
	check("at first", false, true, true)
	m.selectedMsg = 1
	var info []string
	for _, l := range m.infoLines() {
		info = append(info, l.Text)
	}
	if !strings.Contains(strings.Join(info, "\n"), "waiting for you to trust it") {
		t.Errorf("the message's info doesn't say so: %q", info)
	}

	m, _, _ = m.handleEventMsg(DeviceTrustChangedMsg{JID: "bob@example.com"})
	check("another trust change", false, true, true)
	m, _, _ = m.handleEventMsg(DeviceTrustChangedMsg{JID: "bob@example.com", TrustedKey: key})
	check("the device trusted", false, false, true)

	chat, _ := m.currentChat()
	m, _, _ = m.handleEventMsg(MessageCorrectedMsg{From: chat.Address, ReplaceID: "1", NewContent: "changed", Encrypted: true, UntrustedKey: key})
	check("corrected from a new device", true, false, true)
}

// TestOwnUntrustedNamesTheSettings: a message from another device or key of
// ours names the settings row to decide on it, which is there.
func TestOwnUntrustedNamesTheSettings(t *testing.T) {
	for method, row := range map[string]string{"omemo": "Verify your other devices", "gpg": "Verify your other OpenPGP keys"} {
		t.Run(method, func(t *testing.T) {
			_, info := untrustedSender(Message{IsMe: true, EncMethod: method, UntrustedKey: "me@example.org aa"})
			if !strings.Contains(info, row+" in the settings") {
				t.Errorf("the message's info is %q, want it to name %q", info, row)
			}
			m := settingsModel(t)
			m.useGPG = true
			if settingsRowIndex(&m, settingsTabAccount, row) < 0 {
				t.Errorf("the settings have no %q", row)
			}
		})
	}
}

// TestUntrustedOpenPGPSenderBadge: one signed by an OpenPGP key waiting for
// the user's trust speaks of the key and where to decide on it.
func TestUntrustedOpenPGPSenderBadge(t *testing.T) {
	m := newTestModelWithMessages([]Message{
		{ID: "1", Author: "bob", Content: "hello", Encrypted: true, EncMethod: "gpg", UntrustedKey: "bob@example.com openpgp:AA"},
	}, stubDaemon{})
	row := plainText(m.renderMessageRow(m.currentMessages(), 0, 100, 10))
	if !strings.Contains(row, "unconfirmed key") || strings.Contains(row, "device") {
		t.Errorf("the row doesn't say its key is unconfirmed: %q", row)
	}
	m.selectedMsg = 0
	var info []string
	for _, l := range m.infoLines() {
		info = append(info, l.Text)
	}
	if !strings.Contains(strings.Join(info, "\n"), "Verify their OpenPGP keys") {
		t.Errorf("the message's info doesn't say where to trust the key: %q", info)
	}
}
