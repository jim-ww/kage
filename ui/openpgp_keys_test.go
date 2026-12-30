package ui

import (
	"strings"
	"testing"
)

// fakeOpenPGPDaemon lists fixed keys and records trust changes.
type fakeOpenPGPDaemon struct {
	stubDaemon
	keys []OpenPGPKey
	set  []string
}

func (f *fakeOpenPGPDaemon) PeerOpenPGPKeys(accountIdx int, jid string) Msg {
	return PeerOpenPGPKeysMsg{AccountIdx: accountIdx, JID: jid, Keys: f.keys}
}

func (f *fakeOpenPGPDaemon) SetOpenPGPKeyTrust(accountIdx int, jid, fingerprint string, trust DeviceTrust) Msg {
	f.set = append(f.set, fingerprint+" "+string(trust))
	return OpenPGPKeyTrustSetMsg{AccountIdx: accountIdx, JID: jid}
}

// TestOwnOpenPGPKeysFromSettings: the settings open the screen for the
// account's own address, and only with gpg on.
func TestOwnOpenPGPKeysFromSettings(t *testing.T) {
	m := settingsModel(t)
	if settingsRowIndex(&m, settingsTabAccount, verifyOwnOpenPGPKeys) >= 0 {
		t.Error("the row is there with gpg off")
	}
	m.useGPG = true
	d := &fakeOpenPGPDaemon{keys: []OpenPGPKey{{Fingerprint: "67819B343B2AB70DED9320872C6464AF2A8E4C02", Announced: true, Trust: DeviceUndecided}}}
	m.daemon = d
	m = pickSetting(t, m, settingsTabAccount, verifyOwnOpenPGPKeys)
	body := m.openPGPKeysOpen(0, "me@example.org")
	if body == nil {
		t.Fatalf("%q is open, want our own keys", modalTitle(m))
	}
	m, _, _ = m.handleEventMsg(d.PeerOpenPGPKeys(0, "me@example.org"))
	if view := plainText(m.modals.View()); !strings.Contains(view, "Your other keys · OpenPGP keys") || !strings.Contains(view, "Key 2C64 64AF 2A8E 4C02 · undecided") {
		t.Errorf("the screen shows:\n%s", view)
	}
}

// TestOpenPGPKeysScreen: keys show their trust and fingerprint; a letter
// sets the highlighted one's trust, verifying only after a question.
func TestOpenPGPKeysScreen(t *testing.T) {
	const fpr = "1357B01865B2503C18453D208CAC2A9678548E35"
	d := &fakeOpenPGPDaemon{keys: []OpenPGPKey{{Fingerprint: fpr, Announced: true, Trust: DeviceUndecided}, {Fingerprint: "67819B343B2AB70DED9320872C6464AF2A8E4C02", Trust: DeviceBlocked}}}
	m := newTestModel(nil)
	m.width, m.height, m.termHeight = 120, 40, 40
	m.accounts = []Account{{}}
	m.updateSizes()
	m.daemon = d
	list, ok := findMsg[PeerOpenPGPKeysMsg](m.openOpenPGPKeys(0, "bob@example.com", "Bob"))
	if !ok {
		t.Fatal("opening the screen didn't fetch the keys")
	}
	m, _, _ = m.handleEventMsg(list)

	view := plainText(m.modals.View())
	for _, want := range []string{"Bob · OpenPGP keys", "Key 8CAC 2A96 7854 8E35 · undecided", "Key 2C64 64AF 2A8E 4C02 · blocked · no longer announced", "1357 B018 65B2 503C 1845"} {
		if !strings.Contains(view, want) {
			t.Fatalf("screen missing %q:\n%s", want, view)
		}
	}

	next, cmd := m.Update(keyText("t"))
	m = next.(Model)
	if _, ok := findMsg[OpenPGPKeyTrustSetMsg](cmd); !ok || len(d.set) != 1 || d.set[0] != fpr+" trusted" {
		t.Fatalf("t set %v, want the key trusted", d.set)
	}
	m, cmd, _ = m.handleEventMsg(DeviceTrustChangedMsg{AccountIdx: 0, JID: "bob@example.com"})
	reload, ok := findMsg[PeerOpenPGPKeysMsg](cmd)
	if !ok {
		t.Fatal("a trust change didn't reload the screen")
	}
	m, _, _ = m.handleEventMsg(reload)

	m = run(t, m, keyText("v"))
	if modalTitle(m) != "Verify key 8CAC 2A96 7854 8E35?" {
		t.Fatalf("v opened %q, want the question", modalTitle(m))
	}
	_, cmd = m.Update(keyText("y"))
	if _, ok := findMsg[OpenPGPKeyTrustSetMsg](cmd); !ok || len(d.set) != 2 || d.set[1] != fpr+" verified" {
		t.Fatalf("confirming set %v, want verified last", d.set)
	}
}
