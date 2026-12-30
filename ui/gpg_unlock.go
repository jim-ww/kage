package ui

import (
	"os/exec"

	"github.com/jim-ww/kage/ui/modal"
)

// SetGPGUnlock sets how a locked gpg key gets unlocked on this terminal:
// cmd runs with the terminal handed over, so a tty pinentry can take the
// whole screen. Without it, GPGLockedMsg is ignored.
func (m *Model) SetGPGUnlock(cmd func(keyID string) *exec.Cmd) {
	m.gpgUnlock = cmd
}

// gpgUnlockedMsg is the unlock command for accountIdx's key finished.
type gpgUnlockedMsg struct {
	accountIdx int
	err        error
}

// gpgRetriedMsg is Daemon.RetryGPGDecrypt finished.
type gpgRetriedMsg struct{ err error }

// askGPGUnlock offers to unlock the key msg reports locked, unless already
// asking or unlocking.
func (m *Model) askGPGUnlock(msg GPGLockedMsg) Cmd {
	if m.gpgUnlock == nil || m.gpgUnlocking || msg.KeyID == "" ||
		msg.AccountIdx < 0 || msg.AccountIdx >= len(m.accounts) {
		return nil
	}
	m.gpgUnlocking = true
	name := m.accounts[msg.AccountIdx].DisplayName()
	c := modal.NewConfirm("gpg messages for " + name + " need key " + msg.KeyID + " unlocked to be read. Unlock it now?")
	c.Yes, c.No, c.Match = m.keys.ConfirmYes, m.keys.ConfirmNo, matchesKey
	return m.openModal(&modal.Modal[*Model]{
		Title: "Unlock gpg key?",
		Body:  c,
		OnSubmit: func(m *Model, _ any) Cmd {
			return execProcess(m.gpgUnlock(msg.KeyID), func(err error) Msg {
				return gpgUnlockedMsg{accountIdx: msg.AccountIdx, err: err}
			})
		},
		OnCancel: func(m *Model) Cmd {
			m.gpgUnlocking = false
			return nil
		},
	})
}

// gpgUnlocked has the daemon read what arrived while the key was locked.
func (m *Model) gpgUnlocked(msg gpgUnlockedMsg) Cmd {
	m.gpgUnlocking = false
	if msg.err != nil {
		return m.showNotification("unlocking gpg key: " + msg.err.Error())
	}
	d := m.daemon
	return func() Msg {
		return gpgRetriedMsg{err: d.RetryGPGDecrypt(msg.accountIdx)}
	}
}

// applyMessageDecrypted replaces a message's ciphertext with what it says.
func (m *Model) applyMessageDecrypted(msg MessageDecryptedMsg) Cmd {
	cmd, _ := m.changeMessage(msg.AccountIdx, msg.From, msgRef{storeID: msg.StoreID}, func(read *Message) {
		read.Content, read.Unstyled = msg.Content, msg.Unstyled
		read.DecryptFailed, read.UntrustedKey = false, msg.UntrustedKey
	})
	return cmd
}
