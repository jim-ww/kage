package ui

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// linkedKey is a device's OMEMO identity key in an xmpp: link: whoever got
// the link from the device's owner can verify the device with it.
type linkedKey struct {
	protocol string // as OmemoDevice's
	id       uint32 // 0 when the link doesn't say
	key      string // lowercase hex
}

const (
	// omemoSIDParam starts the name of a parameter holding a legacy OMEMO
	// key, the device's ID the rest of it: what Conversations and others
	// put in their links and QR codes. No XEP defines it.
	omemoSIDParam = "omemo-sid-"
	// trustMessageAction starts a Trust Message URI (XEP-0434 §9.1.1): the
	// encryption its keys are for, then the keys.
	trustMessageAction = "trust-message"
	encryptionParam    = "encryption"
	trustParam         = "trust"
	omemo2Encryption   = "urn:xmpp:omemo:2"
	omemo1Encryption   = "eu.siacs.conversations.axolotl"

	// maxLinkedKeys is the most keys taken from a link.
	maxLinkedKeys = 64
	omemoKeyHex   = 64 // digits of a key
)

// linkedKeys are the OMEMO keys in the query parts of an xmpp: link, both
// ways of writing them read.
func linkedKeys(parts []string) []linkedKey {
	var keys []linkedKey
	protocol := "" // of the trust parameters that follow
	for _, p := range parts {
		name, value, _ := strings.Cut(p, "=")
		name = strings.ToLower(name)
		k := linkedKey{protocol: protocol, key: strings.ToLower(value)}
		switch sid, ok := strings.CutPrefix(name, omemoSIDParam); {
		case ok:
			id, err := strconv.ParseUint(sid, 10, 32)
			if err != nil || id == 0 {
				continue
			}
			k.protocol, k.id = "v1", uint32(id)
		case name == encryptionParam:
			protocol = map[string]string{omemo1Encryption: "v1", omemo2Encryption: "v2"}[value]
			continue
		case name != trustParam || protocol == "":
			continue
		}
		if len(k.key) != omemoKeyHex || strings.Trim(k.key, "0123456789abcdef") != "" || slices.Contains(keys, k) {
			continue
		}
		if keys = append(keys, k); len(keys) == maxLinkedKeys {
			break
		}
	}
	return keys
}

// keyLink is the xmpp: link to addr with its devices' keys: legacy OMEMO's
// as other clients read them, OMEMO 2's as in a Trust Message URI, which it
// is when it has no others.
func keyLink(addr string, devices []OmemoDevice) string {
	var v1, v2 []string
	for _, d := range devices {
		key := strings.ReplaceAll(d.Fingerprint, " ", "")
		switch {
		case key == "":
		case d.Protocol == "v1":
			v1 = append(v1, fmt.Sprintf("%s%d=%s", omemoSIDParam, d.ID, key))
		case d.Protocol == "v2":
			v2 = append(v2, trustParam+"="+key)
		}
	}
	if len(v2) > 0 {
		v2 = append([]string{encryptionParam + "=" + omemo2Encryption}, v2...)
		if len(v1) == 0 {
			v2 = append([]string{trustMessageAction}, v2...)
		}
	}
	return xmppLink(addr, strings.Join(append(v1, v2...), ";"))
}

// OwnKeysMsg reports the result of Daemon.OwnKeys.
type OwnKeysMsg struct {
	AccountIdx int
	Devices    []OmemoDevice
	Err        error
}

// copyKeyLink copies the link to account idx with its devices' keys.
func (m *Model) copyKeyLink(idx int) Cmd {
	daemon := m.daemon
	return func() Msg { return daemon.OwnKeys(idx) }
}

func (m *Model) onOwnKeys(msg OwnKeysMsg) Cmd {
	acct, ok := m.accountAt(msg.AccountIdx)
	if !ok {
		return nil
	}
	if msg.Err != nil {
		return m.showNotification("link not copied: " + msg.Err.Error())
	}
	if err := writeClipboardText(keyLink(acct.Name, msg.Devices)); err != nil {
		return m.showNotification("copy failed")
	}
	return m.showNotification("copied your address with your devices' keys: give it to contacts in person, or over a channel you trust")
}

// linkVerifiedMsg is how verifying jid's devices with a link went.
type linkVerifiedMsg struct {
	jid      string
	verified int // devices verified, now or before
	differs  int // devices whose key isn't the link's
	blocked  int // devices left blocked
	err      error
}

// confirmLinkedKeys asks whether to verify jid's devices with keys, from a
// link: it's only worth what the way it came is.
func (m *Model) confirmLinkedKeys(accountIdx int, jid string, keys []linkedKey) Cmd {
	if len(keys) == 0 {
		return nil
	}
	daemon := m.daemon
	return m.confirm("Verify "+jid+"'s devices?",
		"The link has keys to verify them with. Only do it if "+jid+" gave you the link in person, or over another channel you trust: anyone else could have put their own keys in it.",
		func(*Model) Cmd {
			return func() Msg { return verifyLinkedKeys(daemon, accountIdx, jid, keys) }
		})
}

// verifyLinkedKeys verifies jid's devices that have one of keys.
func verifyLinkedKeys(daemon Daemon, accountIdx int, jid string, keys []linkedKey) linkVerifiedMsg {
	res := linkVerifiedMsg{jid: jid}
	list, ok := daemon.PeerDevices(accountIdx, jid).(PeerDevicesMsg)
	if !ok {
		res.err = errors.New("no answer")
		return res
	}
	if list.Err != nil {
		res.err = list.Err
		return res
	}
	for _, d := range list.Devices {
		key := strings.ReplaceAll(d.Fingerprint, " ", "")
		if key == "" {
			continue
		}
		matches, differs := false, false
		for _, k := range keys {
			if k.protocol != d.Protocol || k.id != 0 && k.id != d.ID {
				continue
			}
			if k.key == key {
				matches = true
			} else if k.id != 0 {
				differs = true
			}
		}
		switch {
		case !matches && differs:
			res.differs++
		case !matches:
		case d.Trust == DeviceBlocked:
			res.blocked++
		case d.Trust == DeviceVerified:
			res.verified++
		default:
			if set, ok := daemon.SetDeviceTrust(accountIdx, jid, d, DeviceVerified).(DeviceTrustSetMsg); ok && set.Err != nil {
				res.err = set.Err
				return res
			}
			res.verified++
		}
	}
	return res
}

func (m *Model) onLinkVerified(msg linkVerifiedMsg) Cmd {
	var parts []string
	if msg.verified > 0 {
		parts = append(parts, fmt.Sprintf("%d device(s) of %s verified", msg.verified, msg.jid))
	}
	if msg.differs > 0 {
		parts = append(parts, fmt.Sprintf("%d of %s's devices have another key than the link says: not verified, ask them", msg.differs, msg.jid))
	}
	if msg.blocked > 0 {
		parts = append(parts, fmt.Sprintf("%d left blocked", msg.blocked))
	}
	if msg.err != nil {
		parts = append(parts, "verifying "+msg.jid+"'s devices: "+msg.err.Error())
	}
	if len(parts) == 0 {
		return m.showNotification("none of " + msg.jid + "'s devices has a key from the link: nothing verified")
	}
	return m.showNotification(strings.Join(parts, "; "))
}

// actionVerifyByLink verifies the selected chat's contact's devices with
// the link on the clipboard.
func (m *Model) actionVerifyByLink() Cmd {
	chat, ok := m.currentChat()
	if !ok || chat.Room || chat.PrivateRoom != "" {
		return m.showNotification("no contact chat selected")
	}
	return m.verifyByClipboard(m.currentAccount, chat.Address)
}

// verifyByClipboard verifies jid's devices with the link on the clipboard.
func (m *Model) verifyByClipboard(accountIdx int, jid string) Cmd {
	text, err := readClipboardText()
	if err != nil {
		return m.showNotification("reading the clipboard: " + err.Error())
	}
	u := parseAddress(text)
	addr, _, _ := strings.Cut(u.addr, "/")
	switch {
	case len(u.keys) == 0:
		return m.showNotification("copy their link with their keys first: there's none on the clipboard")
	case !strings.EqualFold(addr, jid):
		return m.showNotification("the link on the clipboard is " + addr + "'s, not " + jid + "'s")
	}
	return m.confirmLinkedKeys(accountIdx, jid, u.keys)
}
