package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type signupDaemon struct {
	stubDaemon
	answers  []map[string]string
	canceled int
}

func (d *signupDaemon) AnswerSignup(answers map[string]string) Msg {
	d.answers = append(d.answers, answers)
	return AccountAddedMsg{Account: Account{Name: "new@example.test"}}
}

func (d *signupDaemon) CancelSignup() { d.canceled++ }

// captchaPicture is a picture with stripes, for a CAPTCHA.
func captchaPicture(w, h int) []byte {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x/10%2 == 0 {
				img.SetGray(x, y, color.Gray{Y: 220})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func captchaForm() SignupForm {
	return SignupForm{
		Instructions: "Choose a username and password to register with this server",
		Settings: []RoomSetting{
			{Var: "ocr", Kind: "text", Label: "Enter the text you see", Required: true},
			{Var: "email", Kind: "text", Label: "Email"},
		},
		Picture: captchaPicture(140, 60),
	}
}

func signupOf(m Model) *signupBody {
	if md := m.modals.Find(signupModalID); md != nil {
		return md.Body.(*signupBody)
	}
	return nil
}

func TestSignupForm(t *testing.T) {
	var opened []string
	old := xdgOpen
	xdgOpen = func(path string) error { opened = append(opened, path); return nil }
	t.Cleanup(func() { xdgOpen = old })
	t.Setenv("TMPDIR", t.TempDir())
	d := &signupDaemon{}
	m := newTestModelWithSender(d, nil).OpenAddAccountForm()
	add := addAccountOf(m)
	add.setRegister(true)
	add.SetBusy("registering…")
	m = updated(t, m, SignupFormMsg{Form: captchaForm()})
	if view := signupOf(m).View(); !strings.Contains(view, "Choose a username") || !strings.Contains(view, upperHalfBlock) {
		t.Fatalf("no instructions or no picture:\n%s", view)
	}

	// The picture opens outside, and its file goes with the form.
	next, cmd := m.Update(evKey("ctrl+o"))
	m = next.(Model)
	if _, ok := findMsg[openResultMsg](cmd); !ok || len(opened) != 1 || filepath.Ext(opened[0]) != ".png" {
		t.Fatalf("opened %q", opened)
	}
	if got, err := os.ReadFile(opened[0]); err != nil || !bytes.Equal(got, captchaPicture(140, 60)) {
		t.Errorf("the file opened isn't the picture: %v", err)
	}

	m = updated(t, m, evKey("enter"))
	if len(d.answers) != 0 || signupOf(m).Err() != "Enter the text you see: required" {
		t.Fatalf("answered %v, error %q", d.answers, signupOf(m).Err())
	}
	// Refused: asked again, in place of the form there was.
	again := captchaForm()
	again.Refusal = "wrong"
	m = updated(t, m, SignupFormMsg{Form: again})
	if signupOf(m).Err() != "wrong" {
		t.Errorf("the refusal shown is %q", signupOf(m).Err())
	}
	if _, err := os.Stat(opened[0]); err == nil {
		t.Error("the last picture's file is left")
	}
	for _, r := range "7nHL3" {
		m = updated(t, m, keyText(string(r)))
	}
	next, cmd = m.Update(evKey("enter"))
	m = next.(Model)
	msg, ok := findMsg[AccountAddedMsg](cmd)
	if !ok || len(d.answers) != 1 || !maps.Equal(d.answers[0], map[string]string{"ocr": "7nHL3"}) {
		t.Fatalf("answered %v", d.answers)
	}
	m = updated(t, m, msg)
	if m.modals.Open() || d.canceled != 0 {
		t.Errorf("forms still open: %v; canceled %d times", m.modals.Open(), d.canceled)
	}
}

// TestSignupFormClosed: esc gives the registration up, back at the
// add-account form as it was filled in.
func TestSignupFormClosed(t *testing.T) {
	d := &signupDaemon{}
	m := newTestModelWithSender(d, nil).OpenAddAccountForm()
	add := addAccountOf(m)
	add.SetBusy("registering…")
	m = updated(t, m, SignupFormMsg{Form: captchaForm()})
	next, cmd := m.Update(evKey("esc"))
	m = next.(Model)
	findMsg[AccountAddedMsg](cmd) // runs it
	if d.canceled != 1 || signupOf(m) != nil || addAccountOf(m) != add || add.Busy() {
		t.Errorf("canceled %d times, signup form open: %v, add-account form busy: %v", d.canceled, signupOf(m) != nil, add.Busy())
	}
}

// TestSignupOnWebsite: a server that registers on its website has it opened,
// if the user wants, and the form log in.
func TestSignupOnWebsite(t *testing.T) {
	var opened []string
	old := xdgOpen
	xdgOpen = func(path string) error { opened = append(opened, path); return nil }
	t.Cleanup(func() { xdgOpen = old })
	m := newTestModelWithSender(&signupDaemon{}, nil).OpenAddAccountForm()
	addAccountOf(m).setRegister(true)
	m = updated(t, m, SignupFormMsg{Form: SignupForm{WebPage: "https://example.test/new"}})
	if len(opened) != 0 {
		t.Fatal("opened unasked")
	}
	next, cmd := m.Update(keyText("y"))
	m = next.(Model)
	findMsg[openResultMsg](cmd)
	if len(opened) != 1 || opened[0] != "https://example.test/new" || addAccountOf(m).register {
		t.Errorf("opened %q, still registering: %v", opened, addAccountOf(m).register)
	}
}
