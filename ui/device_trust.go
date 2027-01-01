package ui

import (
	"fmt"
	"strings"

	"github.com/jim-ww/kage/ui/sty"

	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/modal"
)

// deviceTrustModalID finds the open device trust screen, to fill it as the
// daemon answers.
const deviceTrustModalID = "omemo-device-trust"

// deviceTrustBody lists one JID's OMEMO devices with their trust: whether
// messages are encrypted for them. A letter sets the highlighted device's
// trust; picking a device (enter, a click) opens a menu of the same.
type deviceTrustBody struct {
	*modal.Menu
	accountIdx int
	jid        string
	devices    []OmemoDevice
	status     string
	err        string
	styles     *uiStyles
	prints     *fingerprintStyle
	width      int
	height     int
}

// trustKeys are the letters setting the highlighted device's trust, in the
// order the hints and the menu show them.
var trustKeys = []struct {
	key   rune
	trust DeviceTrust
	label string
}{
	{'v', DeviceVerified, "verify"},
	{'t', DeviceTrusted, "trust"},
	{'b', DeviceBlocked, "block"},
	{'u', DeviceUndecided, "undecide"},
}

// deviceTrustSet is what the screen acts with to set the highlighted
// device's trust.
type deviceTrustSet struct{ trust DeviceTrust }

// sessionResetKey replaces the session with the highlighted device.
const sessionResetKey = 'r'

// deviceSessionReset is what the screen acts with to replace the session
// with the highlighted device.
type deviceSessionReset struct{}

// linkVerifyKey verifies the devices with the link on the clipboard.
const linkVerifyKey = 'l'

// deviceLinkVerify is what the screen acts with to verify the devices with
// the link on the clipboard.
type deviceLinkVerify struct{}

func (b *deviceTrustBody) Update(msg Msg) (Cmd, modal.Outcome) {
	if b.Busy() {
		return nil, modal.Continue
	}
	if k, ok := msg.(keyname.Key); ok && matchesLetter(k, linkVerifyKey) {
		return nil, modal.Act(deviceLinkVerify{})
	}
	if k, ok := msg.(keyname.Key); ok && b.highlighted() != nil {
		for _, tk := range trustKeys {
			if matchesLetter(k, tk.key) {
				return nil, modal.Act(deviceTrustSet{tk.trust})
			}
		}
		if matchesLetter(k, sessionResetKey) {
			return nil, modal.Act(deviceSessionReset{})
		}
	}
	if asksWords(msg) && b.highlighted() != nil {
		return nil, modal.Act(wordsToggle{})
	}
	return b.Menu.Update(msg)
}

// highlighted is the device under the cursor, or nil.
func (b *deviceTrustBody) highlighted() *OmemoDevice {
	if c := b.Cursor(); c >= 0 && c < len(b.devices) {
		return &b.devices[c]
	}
	return nil
}

// footer is the highlighted device's fingerprint and the status or error.
func (b *deviceTrustBody) footer() []string {
	var lines []string
	if d := b.highlighted(); d != nil {
		lines = append(lines, "", fmt.Sprintf("Device %d fingerprint:", d.ID))
		lines = append(lines, b.prints.lines(b.width, d.Fingerprint)...)
	}
	switch {
	case b.status != "":
		lines = append(lines, "", b.styles.messageMuted.Render(b.status))
	case b.err != "":
		lines = append(lines, "", b.styles.popupDanger.Render(b.err))
	}
	return lines
}

func (b *deviceTrustBody) View() string {
	return strings.Join(append([]string{b.Menu.View()}, b.footer()...), "\n")
}

func (b *deviceTrustBody) SetSize(width, height int) {
	b.width, b.height = width, height
	b.Menu.SetSize(width, max(1, height-len(b.footer())))
}

func (b *deviceTrustBody) PreferredWidth() int { return b.prints.width(48) }

// Busy keeps the screen still while the daemon is busy with it.
func (b *deviceTrustBody) Busy() bool { return b.status != "" }

func (b *deviceTrustBody) Hints() []modal.Hint {
	if b.Busy() {
		return nil
	}
	byLink := modal.KeyHint(keyname.Key{Code: linkVerifyKey, Text: string(linkVerifyKey)}, "verify by link")
	if b.highlighted() == nil {
		return []modal.Hint{byLink}
	}
	hints := []modal.Hint{modal.KeyHint(keyname.Key{Code: keyname.KeyEnter}, "actions")}
	for _, tk := range trustKeys {
		hints = append(hints, modal.KeyHint(keyname.Key{Code: tk.key, Text: string(tk.key)}, tk.label))
		if tk.trust == DeviceVerified { // what it's compared for
			hints = append(hints, b.prints.hint())
		}
	}
	hints = append(hints, modal.KeyHint(keyname.Key{Code: sessionResetKey, Text: string(sessionResetKey)}, "reset session"), byLink)
	return hints
}

// setDevices shows devices, keeping the cursor where it was.
func (b *deviceTrustBody) setDevices(devices []OmemoDevice) {
	b.devices = devices
	items := make([]modal.MenuItem, len(devices))
	for i, d := range devices {
		trust := string(d.Trust)
		if trust == "" {
			trust = "key unknown"
		}
		items[i] = modal.MenuItem{Label: fmt.Sprintf("Device %d (%s) · %s", d.ID, d.Protocol, trust)}
	}
	b.SetItems(items...)
	if b.width > 0 {
		b.SetSize(b.width, b.height)
	}
}

// openDeviceTrust opens the device trust screen for jid's devices on
// accountIdx, titled after who they are, and asks the daemon for them.
func (m *Model) openDeviceTrust(accountIdx int, jid, who string) Cmd {
	if accountIdx < 0 || accountIdx >= len(m.accounts) {
		return nil
	}
	if m.accounts[accountIdx].Connecting {
		return m.showNotification("account is still connecting, try again shortly")
	}
	menu := modal.NewMenu()
	menu.ActOnPick = true
	menu.Empty = "no devices"
	menu.MatchKey = matchesLetter
	menu.Styles.Cursor = onAccent(m.styles.colors.accentCyan)
	menu.Styles.Hover = sty.NewStyle().Foreground(m.styles.colors.accentCyan)
	body := &deviceTrustBody{Menu: menu, accountIdx: accountIdx, jid: jid, status: "loading…", styles: m.styles, prints: m.prints}
	cmd := m.openModal(&modal.Modal[*Model]{
		ID:    deviceTrustModalID,
		Title: who + " · OMEMO devices",
		Body:  body,
		OnAct: func(m *Model, v any) Cmd {
			if _, ok := v.(deviceLinkVerify); ok {
				return m.verifyByClipboard(body.accountIdx, body.jid)
			}
			d := body.highlighted()
			if d == nil {
				return nil
			}
			switch v := v.(type) {
			case wordsToggle:
				m.toggleFingerprintWords()
			case int:
				m.openContextMenu(fmt.Sprintf("Device %d", d.ID), m.deviceTrustMenuItems(body, *d))
			case deviceTrustSet:
				return m.setDeviceTrust(body, *d, v.trust)
			case deviceSessionReset:
				return m.resetSession(body, *d)
			}
			return nil
		},
	})
	return Batch(cmd, m.fetchDeviceTrust(body))
}

// actionChatDevices opens the device trust screen for the selected chat's
// contact.
func (m *Model) actionChatDevices() Cmd {
	chat, ok := m.currentChat()
	if !ok || chat.Room || chat.PrivateRoom != "" {
		return m.showNotification("no contact chat selected")
	}
	return m.openDeviceTrust(m.currentAccount, chat.Address, chat.Name)
}

// deviceTrustMenuItems are the trusts d can be set to, from the screen.
func (m *Model) deviceTrustMenuItems(body *deviceTrustBody, d OmemoDevice) []contextMenuItem {
	var items []contextMenuItem
	for _, tk := range trustKeys {
		if tk.trust == d.Trust {
			continue
		}
		label := strings.ToUpper(tk.label[:1]) + tk.label[1:]
		items = append(items, contextMenuItem{label: label, key: tk.key, run: func(m *Model) Cmd {
			return m.setDeviceTrust(body, d, tk.trust)
		}})
	}
	return append(items, body.prints.menuItem(),
		contextMenuItem{label: "Verify by copied link", key: linkVerifyKey, run: func(m *Model) Cmd {
			return m.verifyByClipboard(body.accountIdx, body.jid)
		}},
		contextMenuItem{label: "Reset session", key: sessionResetKey, run: func(m *Model) Cmd {
			return m.resetSession(body, d)
		}})
}

// fetchDeviceTrust asks the daemon for body's devices.
func (m *Model) fetchDeviceTrust(body *deviceTrustBody) Cmd {
	body.status, body.err = "loading…", ""
	daemon, accountIdx, jid := m.daemon, body.accountIdx, body.jid
	return func() Msg { return daemon.PeerDevices(accountIdx, jid) }
}

// setDeviceTrust sets d's trust - verifying only once the user confirms
// the fingerprint matches the device's own.
func (m *Model) setDeviceTrust(body *deviceTrustBody, d OmemoDevice, trust DeviceTrust) Cmd {
	if d.Fingerprint == "" {
		return m.showNotification("this device's key is unknown")
	}
	set := func(m *Model) Cmd {
		body.status, body.err = "saving…", ""
		daemon, accountIdx, jid := m.daemon, body.accountIdx, body.jid
		return func() Msg { return daemon.SetDeviceTrust(accountIdx, jid, d, trust) }
	}
	if trust != DeviceVerified {
		return set(m)
	}
	detail := "Only if the device itself shows this fingerprint:\n" + m.inQuestion(d.Fingerprint)
	return m.confirm(fmt.Sprintf("Verify device %d?", d.ID), detail, set)
}

// resetSession replaces the OMEMO session with d by a new one, once the
// user confirms (XEP-0384 §6).
func (m *Model) resetSession(body *deviceTrustBody, d OmemoDevice) Cmd {
	return m.confirm(fmt.Sprintf("Reset the session with device %d?", d.ID),
		"For when messages from or to it can't be decrypted. A new session is built and the device told of it.",
		func(m *Model) Cmd {
			body.status, body.err = "resetting…", ""
			daemon, accountIdx, jid := m.daemon, body.accountIdx, body.jid
			return func() Msg { return daemon.ResetOmemoSession(accountIdx, jid, d) }
		})
}

// deviceTrustOpen is the open device trust screen for jid on accountIdx,
// or nil.
func (m *Model) deviceTrustOpen(accountIdx int, jid string) *deviceTrustBody {
	md := m.modals.Find(deviceTrustModalID)
	if md == nil {
		return nil
	}
	body := md.Body.(*deviceTrustBody)
	if body.accountIdx != accountIdx || body.jid != jid {
		return nil
	}
	return body
}

// deviceTrustUpdate applies the daemon's device trust messages to the open
// screen.
func (m *Model) deviceTrustUpdate(msg Msg) Cmd {
	switch msg := msg.(type) {
	case PeerDevicesMsg:
		if body := m.deviceTrustOpen(msg.AccountIdx, msg.JID); body != nil {
			body.status = ""
			if msg.Err != nil {
				body.err = msg.Err.Error()
				return nil
			}
			body.setDevices(msg.Devices)
		}
	case DeviceTrustSetMsg:
		if body := m.deviceTrustOpen(msg.AccountIdx, msg.JID); body != nil && msg.Err != nil {
			body.status, body.err = "", msg.Err.Error()
		}
	case DeviceTrustChangedMsg:
		if body := m.deviceTrustOpen(msg.AccountIdx, msg.JID); body != nil {
			return m.fetchDeviceTrust(body)
		}
	case OmemoSessionResetMsg:
		if body := m.deviceTrustOpen(msg.AccountIdx, msg.JID); body != nil {
			body.status = ""
			if msg.Err != nil {
				body.err = msg.Err.Error()
				return nil
			}
		}
		if msg.Err == nil {
			return m.showNotification(fmt.Sprintf("new session with device %d", msg.Device.ID))
		}
	}
	return nil
}
