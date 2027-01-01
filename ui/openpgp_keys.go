package ui

import (
	"fmt"
	"strings"

	"github.com/jim-ww/kage/ui/sty"

	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/modal"
)

// OpenPGPKey is one of a contact's OpenPGP keys, or our own other ones
// (XEP-0373).
type OpenPGPKey struct {
	// Fingerprint is its v4 fingerprint, upper case hex.
	Fingerprint string
	// Announced is whether the contact still announces it; one no longer
	// announced gets no messages.
	Announced bool
	// Trust is whether messages are encrypted to it, as for OMEMO devices.
	Trust DeviceTrust
}

// PeerOpenPGPKeysMsg reports the result of Daemon.PeerOpenPGPKeys.
type PeerOpenPGPKeysMsg struct {
	AccountIdx int
	JID        string
	Keys       []OpenPGPKey
	Err        error
}

// OpenPGPKeyTrustSetMsg reports the result of Daemon.SetOpenPGPKeyTrust;
// every TUI then hears DeviceTrustChangedMsg.
type OpenPGPKeyTrustSetMsg struct {
	AccountIdx int
	JID        string
	Err        error
}

// openPGPKeysModalID finds the open OpenPGP keys screen, to fill it as the
// daemon answers.
const openPGPKeysModalID = "openpgp-keys"

// openPGPKeysBody lists one JID's OpenPGP keys with their trust. A letter
// sets the highlighted key's trust; picking a key (enter, a click) opens a
// menu of the same.
type openPGPKeysBody struct {
	*modal.Menu
	accountIdx int
	jid        string
	keys       []OpenPGPKey
	status     string
	err        string
	styles     *uiStyles
	prints     *fingerprintStyle
	width      int
	height     int
}

func (b *openPGPKeysBody) Update(msg Msg) (Cmd, modal.Outcome) {
	if b.Busy() {
		return nil, modal.Continue
	}
	if k, ok := msg.(keyname.Key); ok && b.highlighted() != nil {
		for _, tk := range trustKeys {
			if matchesLetter(k, tk.key) {
				return nil, modal.Act(deviceTrustSet{tk.trust})
			}
		}
	}
	if asksWords(msg) && b.highlighted() != nil {
		return nil, modal.Act(wordsToggle{})
	}
	return b.Menu.Update(msg)
}

// highlighted is the key under the cursor, or nil.
func (b *openPGPKeysBody) highlighted() *OpenPGPKey {
	if c := b.Cursor(); c >= 0 && c < len(b.keys) {
		return &b.keys[c]
	}
	return nil
}

// footer is the highlighted key's fingerprint and the status or error.
func (b *openPGPKeysBody) footer() []string {
	var lines []string
	if k := b.highlighted(); k != nil {
		lines = append(lines, "", "Fingerprint:")
		lines = append(lines, b.prints.lines(b.width, openPGPFingerprintGroups(k.Fingerprint))...)
	}
	switch {
	case b.status != "":
		lines = append(lines, "", b.styles.messageMuted.Render(b.status))
	case b.err != "":
		lines = append(lines, "", b.styles.popupDanger.Render(b.err))
	}
	return lines
}

func (b *openPGPKeysBody) View() string {
	return strings.Join(append([]string{b.Menu.View()}, b.footer()...), "\n")
}

func (b *openPGPKeysBody) SetSize(width, height int) {
	b.width, b.height = width, height
	b.Menu.SetSize(width, max(1, height-len(b.footer())))
}

func (b *openPGPKeysBody) PreferredWidth() int { return b.prints.width(64) }

// Busy keeps the screen still while the daemon is busy with it.
func (b *openPGPKeysBody) Busy() bool { return b.status != "" }

func (b *openPGPKeysBody) Hints() []modal.Hint {
	if b.Busy() || b.highlighted() == nil {
		return nil
	}
	hints := []modal.Hint{modal.KeyHint(keyname.Key{Code: keyname.KeyEnter}, "actions")}
	for _, tk := range trustKeys {
		hints = append(hints, modal.KeyHint(keyname.Key{Code: tk.key, Text: string(tk.key)}, tk.label))
		if tk.trust == DeviceVerified { // what it's compared for
			hints = append(hints, b.prints.hint())
		}
	}
	return hints
}

// setKeys shows keys, keeping the cursor where it was.
func (b *openPGPKeysBody) setKeys(keys []OpenPGPKey) {
	b.keys = keys
	items := make([]modal.MenuItem, len(keys))
	for i, k := range keys {
		label := fmt.Sprintf("Key %s · %s", shortFingerprint(k.Fingerprint), k.Trust)
		if !k.Announced {
			label += " · no longer announced"
		}
		items[i] = modal.MenuItem{Label: label}
	}
	b.SetItems(items...)
	if b.width > 0 {
		b.SetSize(b.width, b.height)
	}
}

// openPGPFingerprintGroups is fingerprint in groups of four, as gpg shows
// it.
func openPGPFingerprintGroups(fingerprint string) string {
	var groups []string
	for len(fingerprint) > 4 {
		groups, fingerprint = append(groups, fingerprint[:4]), fingerprint[4:]
	}
	return strings.Join(append(groups, fingerprint), " ")
}

// shortFingerprint is a fingerprint's last 16 characters, its long key id.
func shortFingerprint(fingerprint string) string {
	return openPGPFingerprintGroups(fingerprint[max(0, len(fingerprint)-16):])
}

// openOpenPGPKeys opens the OpenPGP keys screen for jid's keys on
// accountIdx, titled after who they are, and asks the daemon for them.
func (m *Model) openOpenPGPKeys(accountIdx int, jid, who string) Cmd {
	if accountIdx < 0 || accountIdx >= len(m.accounts) {
		return nil
	}
	if m.accounts[accountIdx].Connecting {
		return m.showNotification("account is still connecting, try again shortly")
	}
	menu := modal.NewMenu()
	menu.ActOnPick = true
	menu.Empty = "no keys announced"
	menu.MatchKey = matchesLetter
	menu.Styles.Cursor = onAccent(m.styles.colors.accentCyan)
	menu.Styles.Hover = sty.NewStyle().Foreground(m.styles.colors.accentCyan)
	body := &openPGPKeysBody{Menu: menu, accountIdx: accountIdx, jid: jid, status: "loading…", styles: m.styles, prints: m.prints}
	cmd := m.openModal(&modal.Modal[*Model]{
		ID:    openPGPKeysModalID,
		Title: who + " · OpenPGP keys",
		Body:  body,
		OnAct: func(m *Model, v any) Cmd {
			k := body.highlighted()
			if k == nil {
				return nil
			}
			switch v := v.(type) {
			case wordsToggle:
				m.toggleFingerprintWords()
			case int:
				m.openContextMenu("Key "+shortFingerprint(k.Fingerprint), m.openPGPKeyMenuItems(body, *k))
			case deviceTrustSet:
				return m.setOpenPGPKeyTrust(body, *k, v.trust)
			}
			return nil
		},
	})
	return Batch(cmd, m.fetchOpenPGPKeys(body))
}

// actionChatOpenPGPKeys opens the OpenPGP keys screen for the selected
// chat's contact.
func (m *Model) actionChatOpenPGPKeys() Cmd {
	chat, ok := m.currentChat()
	if !ok || chat.Room || chat.PrivateRoom != "" {
		return m.showNotification("no contact chat selected")
	}
	return m.openOpenPGPKeys(m.currentAccount, chat.Address, chat.Name)
}

// openPGPKeyMenuItems are the trusts k can be set to, from the screen.
func (m *Model) openPGPKeyMenuItems(body *openPGPKeysBody, k OpenPGPKey) []contextMenuItem {
	var items []contextMenuItem
	for _, tk := range trustKeys {
		if tk.trust == k.Trust {
			continue
		}
		label := strings.ToUpper(tk.label[:1]) + tk.label[1:]
		items = append(items, contextMenuItem{label: label, key: tk.key, run: func(m *Model) Cmd {
			return m.setOpenPGPKeyTrust(body, k, tk.trust)
		}})
	}
	return append(items, body.prints.menuItem())
}

// fetchOpenPGPKeys asks the daemon for body's keys.
func (m *Model) fetchOpenPGPKeys(body *openPGPKeysBody) Cmd {
	body.status, body.err = "loading…", ""
	daemon, accountIdx, jid := m.daemon, body.accountIdx, body.jid
	return func() Msg { return daemon.PeerOpenPGPKeys(accountIdx, jid) }
}

// setOpenPGPKeyTrust sets k's trust - verifying only once the user
// confirms the fingerprint matches the one the client using it has.
func (m *Model) setOpenPGPKeyTrust(body *openPGPKeysBody, k OpenPGPKey, trust DeviceTrust) Cmd {
	set := func(m *Model) Cmd {
		body.status, body.err = "saving…", ""
		daemon, accountIdx, jid := m.daemon, body.accountIdx, body.jid
		return func() Msg { return daemon.SetOpenPGPKeyTrust(accountIdx, jid, k.Fingerprint, trust) }
	}
	if trust != DeviceVerified {
		return set(m)
	}
	detail := "Only if the client using it shows this fingerprint:\n" + m.inQuestion(openPGPFingerprintGroups(k.Fingerprint))
	return m.confirm("Verify key "+shortFingerprint(k.Fingerprint)+"?", detail, set)
}

// openPGPKeysOpen is the open OpenPGP keys screen for jid on accountIdx,
// or nil.
func (m *Model) openPGPKeysOpen(accountIdx int, jid string) *openPGPKeysBody {
	md := m.modals.Find(openPGPKeysModalID)
	if md == nil {
		return nil
	}
	body := md.Body.(*openPGPKeysBody)
	if body.accountIdx != accountIdx || body.jid != jid {
		return nil
	}
	return body
}

// openPGPKeysUpdate applies the daemon's OpenPGP key messages to the open
// screen.
func (m *Model) openPGPKeysUpdate(msg Msg) Cmd {
	switch msg := msg.(type) {
	case PeerOpenPGPKeysMsg:
		if body := m.openPGPKeysOpen(msg.AccountIdx, msg.JID); body != nil {
			body.status = ""
			if msg.Err != nil {
				body.err = msg.Err.Error()
				return nil
			}
			body.setKeys(msg.Keys)
		}
	case OpenPGPKeyTrustSetMsg:
		if body := m.openPGPKeysOpen(msg.AccountIdx, msg.JID); body != nil && msg.Err != nil {
			body.status, body.err = "", msg.Err.Error()
		}
	case DeviceTrustChangedMsg:
		if body := m.openPGPKeysOpen(msg.AccountIdx, msg.JID); body != nil {
			return m.fetchOpenPGPKeys(body)
		}
	}
	return nil
}
