package ui

import (
	"testing"

	"github.com/jim-ww/kage/ui/modal"
)

type wipePasswordDaemon struct {
	stubDaemon
	set []string
}

func (d *wipePasswordDaemon) SetWipePassword(password string) error {
	d.set = append(d.set, password)
	return nil
}

func TestWipePasswordForm(t *testing.T) {
	d := &wipePasswordDaemon{}
	m := newTestModelWithSender(d, nil)
	m.accounts = []Account{{Name: "me"}}
	m = pickSetting(t, m, settingsTabApp, "Wipe password")
	typ := func(s string) {
		for _, r := range s {
			m = updated(t, m, keyText(string(r)))
		}
	}
	typ("burn")
	m = updated(t, m, evKey("tab"))
	typ("bur")
	m = updated(t, m, evKey("enter"))
	if form := m.modals.Find(wipePasswordModalID).Body.(*modal.Form); len(d.set) != 0 || form.Err() != "passwords don't match" {
		t.Fatalf("mismatched passwords set %q, error %q", d.set, form.Err())
	}
	typ("n")
	next, cmd := m.Update(evKey("enter"))
	m = next.(Model)
	msg, ok := findMsg[wipePasswordSetMsg](cmd)
	if !ok || len(d.set) != 1 || d.set[0] != "burn" {
		t.Fatalf("set %q", d.set)
	}
	m = updated(t, m, msg)
	if m.modals.Find(wipePasswordModalID) != nil || m.noticeText != "wipe password saved" {
		t.Errorf("after saving: %q", m.noticeText)
	}
}
