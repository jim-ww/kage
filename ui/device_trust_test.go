package ui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// fakeTrustDaemon lists fixed devices and records trust changes.
type fakeTrustDaemon struct {
	stubDaemon
	devices []OmemoDevice
	set     []DeviceTrust
	reset   []uint32
}

func (f *fakeTrustDaemon) PeerDevices(accountIdx int, jid string) tea.Msg {
	return PeerDevicesMsg{AccountIdx: accountIdx, JID: jid, Devices: f.devices}
}

func (f *fakeTrustDaemon) ResetOmemoSession(accountIdx int, jid string, d OmemoDevice) tea.Msg {
	f.reset = append(f.reset, d.ID)
	return OmemoSessionResetMsg{AccountIdx: accountIdx, JID: jid, Device: d}
}

func (f *fakeTrustDaemon) SetDeviceTrust(accountIdx int, jid string, d OmemoDevice, trust DeviceTrust) tea.Msg {
	f.set = append(f.set, trust)
	return DeviceTrustSetMsg{AccountIdx: accountIdx, JID: jid}
}

const bobKey = "aaaaaaaa bbbbbbbb cccccccc dddddddd eeeeeeee ffffffff 00000000 99999999"

func openTrust(t *testing.T, d *fakeTrustDaemon) Model {
	t.Helper()
	m := newTestModel(nil)
	m.width, m.height, m.termHeight = 120, 40, 40
	m.accounts = []Account{{}}
	m.updateSizes()
	m.daemon = d
	list, ok := findMsg[PeerDevicesMsg](m.openDeviceTrust(0, "bob@example.com", "Bob"))
	if !ok {
		t.Fatal("opening the screen didn't fetch the devices")
	}
	m, _, _ = m.handleEventMsg(list)
	return m
}

// TestDeviceTrustScreen: devices show their trust and fingerprint; a letter
// sets the highlighted one's trust, verifying only after a question.
func TestDeviceTrustScreen(t *testing.T) {
	d := &fakeTrustDaemon{devices: []OmemoDevice{{Protocol: "v2", ID: 7, Fingerprint: bobKey, Trust: DeviceUndecided}}}
	m := openTrust(t, d)
	view := ansi.Strip(m.modals.View())
	for _, want := range []string{"Device 7 (v2) · undecided", "aaaaaaaa bbbbbbbb cccccccc dddddddd"} {
		if !strings.Contains(view, want) {
			t.Fatalf("screen missing %q:\n%s", want, view)
		}
	}

	next, cmd := m.Update(keyText("t"))
	m = next.(Model)
	if _, ok := findMsg[DeviceTrustSetMsg](cmd); !ok || len(d.set) != 1 || d.set[0] != DeviceTrusted {
		t.Fatalf("t set %v, want trusted", d.set)
	}
	m, cmd, _ = m.handleEventMsg(DeviceTrustChangedMsg{AccountIdx: 0, JID: "bob@example.com"})
	reload, ok := findMsg[PeerDevicesMsg](cmd)
	if !ok {
		t.Fatal("a trust change didn't reload the screen")
	}
	m, _, _ = m.handleEventMsg(reload)

	m = run(t, m, keyText("v"))
	if modalTitle(m) != "Verify device 7?" {
		t.Fatalf("v opened %q, want the question", modalTitle(m))
	}
	_, cmd = m.Update(keyText("y"))
	if _, ok := findMsg[DeviceTrustSetMsg](cmd); !ok || len(d.set) != 2 || d.set[1] != DeviceVerified {
		t.Fatalf("confirming set %v, want verified last", d.set)
	}
}

// TestDeviceSessionReset: r replaces the session with the highlighted
// device once confirmed, as its menu's item does (XEP-0384 §6).
func TestDeviceSessionReset(t *testing.T) {
	d := &fakeTrustDaemon{devices: []OmemoDevice{{Protocol: "v2", ID: 7, Fingerprint: bobKey, Trust: DeviceTrusted}}}
	m := openTrust(t, d)
	hinted := false
	for _, h := range m.deviceTrustOpen(0, "bob@example.com").Hints() {
		hinted = hinted || h.Key.Text == "r" && h.Label == "reset session"
	}
	if !hinted {
		t.Error("no hint for r")
	}
	m = run(t, m, keyText("r"))
	if modalTitle(m) != "Reset the session with device 7?" {
		t.Fatalf("r opened %q, want the question", modalTitle(m))
	}
	_, cmd := m.Update(keyText("y"))
	if _, ok := findMsg[OmemoSessionResetMsg](cmd); !ok || len(d.reset) != 1 || d.reset[0] != 7 {
		t.Fatalf("confirming reset %v, want device 7", d.reset)
	}

	items := m.deviceTrustMenuItems(m.deviceTrustOpen(0, "bob@example.com"), d.devices[0])
	if last := items[len(items)-1]; last.label != "Reset session" || last.key != 'r' {
		t.Errorf("device menu ends with %q (%c), want Reset session (r)", last.label, last.key)
	}
}
