package ui

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

var (
	key1 = strings.ReplaceAll(bobKey, " ", "")
	key2 = strings.Repeat("0123abcd", 8)
)

func TestLinkedKeys(t *testing.T) {
	for link, want := range map[string]struct {
		action string
		keys   []linkedKey
	}{
		// Conversations and others.
		"xmpp:bob@example.com?omemo-sid-12=" + key1 + ";omemo-sid-34=" + strings.ToUpper(key2): {
			keys: []linkedKey{{"v1", 12, key1}, {"v1", 34, key2}}},
		"xmpp:bob@example.com?roster;name=Bob;omemo-sid-12=" + key1: {
			action: "roster", keys: []linkedKey{{"v1", 12, key1}}},
		// XEP-0434.
		"xmpp:bob@example.com?trust-message;encryption=urn:xmpp:omemo:2;trust=" + key1 + ";distrust=" + key2 + ";trust=" + key2: {
			action: "trust-message", keys: []linkedKey{{"v2", 0, key1}, {"v2", 0, key2}}},
		"xmpp:bob@example.com?trust-message;encryption=eu.siacs.conversations.axolotl;trust=" + key1: {
			action: "trust-message", keys: []linkedKey{{"v1", 0, key1}}},
		// No key kage can check.
		"xmpp:bob@example.com?trust-message;encryption=urn:xmpp:openpgp:0;trust=" + key1: {action: "trust-message"},
		"xmpp:bob@example.com?trust-message;trust=" + key1:                               {action: "trust-message"},
		"xmpp:bob@example.com?omemo-sid-0=" + key1 + ";omemo-sid-x=" + key1:              {},
		"xmpp:bob@example.com?omemo-sid-1=" + key1[1:] + ";omemo-sid-2=g" + key1[1:]:     {},
		"xmpp:bob@example.com?message;body=omemo-sid-1":                                  {action: "message"},
	} {
		got := parseAddress(link)
		if got.addr != "bob@example.com" || got.action != want.action || !reflect.DeepEqual(got.keys, want.keys) {
			t.Errorf("%s\n got %q %+v\nwant %q %+v", link, got.action, got.keys, want.action, want.keys)
		}
	}
	many := "xmpp:bob@example.com?trust-message;encryption=urn:xmpp:omemo:2"
	for i := range 200 {
		many += ";trust=" + strings.Repeat("0", 62) + string("0123456789abcdef"[i/16]) + string("0123456789abcdef"[i%16])
	}
	if got := len(parseAddress(many).keys); got != maxLinkedKeys {
		t.Errorf("%d keys taken from a link, want %d", got, maxLinkedKeys)
	}
}

func TestKeyLink(t *testing.T) {
	v1 := OmemoDevice{Protocol: "v1", ID: 12, Fingerprint: bobKey, Key: key1}
	v2 := OmemoDevice{Protocol: "v2", ID: 34, Fingerprint: "another form", Key: key1}
	unknown := OmemoDevice{Protocol: "v1", ID: 56}
	for _, tc := range []struct {
		devices []OmemoDevice
		want    string
		keys    []linkedKey
	}{
		{[]OmemoDevice{v2, v1, unknown}, "xmpp:me@example.com?omemo-sid-12=" + key1 + ";encryption=urn:xmpp:omemo:2;trust=" + key1,
			[]linkedKey{{"v1", 12, key1}, {"v2", 0, key1}}},
		{[]OmemoDevice{v2}, "xmpp:me@example.com?trust-message;encryption=urn:xmpp:omemo:2;trust=" + key1,
			[]linkedKey{{"v2", 0, key1}}},
		{nil, "xmpp:me@example.com", nil},
	} {
		got := keyLink("me@example.com", tc.devices)
		if got != tc.want {
			t.Errorf("link %q, want %q", got, tc.want)
		}
		if keys := parseAddress(got).keys; !reflect.DeepEqual(keys, tc.keys) {
			t.Errorf("%s read back as %+v", got, keys)
		}
	}
}

// TestVerifyLinkedKeys: only the devices whose key is the link's get
// verified, and none that's blocked.
func TestVerifyLinkedKeys(t *testing.T) {
	const other = "11111111 11111111 11111111 11111111 11111111 11111111 11111111 11111111"
	d := &fakeTrustDaemon{devices: []OmemoDevice{
		{Protocol: "v1", ID: 1, Fingerprint: bobKey, Key: key1, Trust: DeviceTrusted},
		{Protocol: "v1", ID: 2, Fingerprint: other, Key: strings.ReplaceAll(other, " ", ""), Trust: DeviceTrusted},
		{Protocol: "v1", ID: 3, Fingerprint: bobKey, Key: key1, Trust: DeviceBlocked},
		{Protocol: "v1", ID: 4, Fingerprint: bobKey, Key: key1, Trust: DeviceVerified},
		{Protocol: "v1", ID: 5, Fingerprint: other, Key: strings.ReplaceAll(other, " ", "")},
		{Protocol: "v1", ID: 6},
		{Protocol: "v2", ID: 1, Fingerprint: bobKey, Key: key1},
	}}
	keys := []linkedKey{{"v1", 1, key1}, {"v1", 2, key1}, {"v1", 3, key1}, {"v1", 4, key1}, {"v1", 6, key1}}
	got := verifyLinkedKeys(d, 0, "bob@example.com", keys)
	if want := (linkVerifiedMsg{jid: "bob@example.com", verified: 2, differs: 1, blocked: 1}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if len(d.set) != 1 || d.set[0] != DeviceVerified {
		t.Errorf("trust set %v, want one device verified", d.set)
	}

	d.set = nil
	if got := verifyLinkedKeys(d, 0, "bob@example.com", []linkedKey{{"v2", 0, key1}}); got.verified != 1 || len(d.set) != 1 {
		t.Errorf("by key alone: %+v, set %v", got, d.set)
	}
}

// TestOpenKeyLink: opening a link with keys opens the chat and verifies
// only once confirmed.
func TestOpenKeyLink(t *testing.T) {
	d := &fakeTrustDaemon{devices: []OmemoDevice{{Protocol: "v1", ID: 12, Fingerprint: bobKey, Key: key1}}}
	m := newTestModelWithMessages(nil, d)
	m.accounts[0].Name = "me@example.test"
	m.openXMPPLink("xmpp:carol@example.com?omemo-sid-12=" + key1)
	if chat, ok := m.currentChat(); !ok || chat.Address != "carol@example.com" {
		t.Fatalf("current chat = %+v", chat)
	}
	if modalTitle(m) != "Verify carol@example.com's devices?" || len(d.set) != 0 {
		t.Fatalf("asks %q, trust set %v", modalTitle(m), d.set)
	}
	next, cmd := m.Update(keyText("y"))
	msg, ok := findMsg[linkVerifiedMsg](cmd)
	if !ok || msg.verified != 1 {
		t.Fatalf("confirmed: %+v", msg)
	}
	m, _, _ = next.(Model).handleEventMsg(msg)
	if !strings.Contains(m.noticeText, "1 device(s) of carol@example.com verified") {
		t.Errorf("notice %q", m.noticeText)
	}
}

// TestVerifyByCopiedLink: the device screen takes the link on the
// clipboard, if it's that contact's and has keys.
func TestVerifyByCopiedLink(t *testing.T) {
	was := readClipboardText
	t.Cleanup(func() { readClipboardText = was })
	for clip, wantAsked := range map[string]bool{
		"xmpp:bob@example.com?omemo-sid-7=" + key1:   true,
		"xmpp:carol@example.com?omemo-sid-7=" + key1: false,
		"xmpp:bob@example.com":                       false,
	} {
		readClipboardText = func() (string, error) { return clip, nil }
		m := openTrust(t, &fakeTrustDaemon{})
		m = run(t, m, keyText("l"))
		if asked := modalTitle(m) == "Verify bob@example.com's devices?"; asked != wantAsked || asked == (m.noticeText != "") {
			t.Errorf("%s: asked %v, notice %q", clip, asked, m.noticeText)
		}
	}
}

func TestCopyKeyLink(t *testing.T) {
	was := writeClipboardText
	t.Cleanup(func() { writeClipboardText = was })
	copied := ""
	writeClipboardText = func(s string) error { copied = s; return nil }
	m := newTestModel(nil)
	m.accounts = []Account{{Name: "me@example.com"}}
	m.handleEventMsg(OwnKeysMsg{Err: errors.New("no")})
	if copied != "" {
		t.Errorf("copied %q on an error", copied)
	}
	m.handleEventMsg(OwnKeysMsg{Devices: []OmemoDevice{{Protocol: "v1", ID: 12, Fingerprint: bobKey, Key: key1}}})
	if want := "xmpp:me@example.com?omemo-sid-12=" + key1; copied != want {
		t.Errorf("copied %q, want %q", copied, want)
	}
}
