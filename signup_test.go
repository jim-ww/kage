package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/jim-ww/kage/config"
)

// captchaServer has o's server ask for a CAPTCHA to register, "code" and how
// many it has given so far being the answer. It drops the connection of one
// answered "drop".
func captchaServer(o *onlineAccount) {
	given := 0
	o.srv.setRegister(func(iq fakeStanza) string {
		if iq.Type == "get" {
			given++
			return iq.result(fmt.Sprintf(`<query xmlns='jabber:iq:register'><x xmlns='jabber:x:data' type='form'><instructions>Prove it</instructions>
				<field type='hidden' var='challenge'><value>c%d</value></field>
				<field var='username'><required/></field><field var='password' type='text-private'><required/></field>
				<field var='ocr' label='Text'><required/><media xmlns='urn:xmpp:media-element'><uri type='image/png'>cid:sha1+1@bob.xmpp.org</uri></media></field></x>
				<data xmlns='urn:xmpp:bob' cid='sha1+1@bob.xmpp.org' type='image/png'>cGlj</data></query>`, given))
		}
		has := func(name, value string) bool {
			return strings.Contains(iq.Inner, `<field var="`+name+`"><value>`+value+`</value>`)
		}
		switch {
		case has("ocr", "drop"):
			return ""
		case has("ocr", "taken"):
			return iq.fail("conflict")
		case has("challenge", fmt.Sprint("c", given)) && has("ocr", fmt.Sprint("code", given)) && has("username", "alice") && has("password", "pw"):
			return iq.result("")
		}
		return iq.fail("not-acceptable")
	})
}

func signupAccount(t *testing.T) *onlineAccount {
	t.Helper()
	keyring.MockInit()
	o := newOnlineAccount(t)
	o.a.queries, o.a.sessions = o.db, nil
	captchaServer(o)
	return o
}

// TestSignUpWithCaptcha: a wrong answer, and a connection lost while
// answering, have the user asked again; the right one adds the account.
func TestSignUpWithCaptcha(t *testing.T) {
	o := signupAccount(t)
	_, form, err := o.a.SignUp(1, fakeUser, "pw", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ answer, refusal string }{
		{"wrong", "the server didn't accept that, try again"},
		{"drop", "the server closed the connection meanwhile, try again"},
	} {
		if form == nil || form.Instructions != "Prove it" || string(form.Picture) != "pic" || len(form.Settings) != 1 || form.Settings[0].Var != "ocr" {
			t.Fatalf("asked %+v", form)
		}
		if _, form, err = o.a.AnswerSignUp(1, map[string]string{"ocr": tc.answer}); err != nil {
			t.Fatal(err)
		}
		if form == nil || form.Refusal != tc.refusal {
			t.Fatalf("after %q, asked %+v, want it refused with %q", tc.answer, form, tc.refusal)
		}
	}
	acct, form, err := o.a.AnswerSignUp(1, map[string]string{"ocr": "code3"})
	if err != nil || form != nil || acct.Name != fakeUser {
		t.Fatalf("the right answer: account %q, form %+v, %v", acct.Name, form, err)
	}
	t.Cleanup(func() {
		if err := o.a.RemoveAccount(0); err != nil {
			t.Error(err)
		}
	})
	if there, err := config.AccountExists(o.a.cfgPath, fakeUser); err != nil || !there {
		t.Errorf("in the config: %v, %v", there, err)
	}
}

// TestSignUpEnds: a name that's taken isn't asked about again, and a signup
// given up is over, adding nothing.
func TestSignUpEnds(t *testing.T) {
	o := signupAccount(t)
	if _, form, err := o.a.SignUp(1, fakeUser, "pw", ""); err != nil || form == nil {
		t.Fatalf("asked %+v, %v", form, err)
	}
	if _, form, err := o.a.AnswerSignUp(1, map[string]string{"ocr": "taken"}); form != nil || err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Errorf("a taken name: asked %+v, %v", form, err)
	}
	if _, form, err := o.a.SignUp(1, fakeUser, "pw", ""); err != nil || form == nil {
		t.Fatalf("asked %+v, %v", form, err)
	}
	if _, _, err := o.a.AnswerSignUp(2, map[string]string{"ocr": "code3"}); err != errNoSignup {
		t.Errorf("another window's answer: %v", err)
	}
	o.a.CancelSignUp(1)
	if _, _, err := o.a.AnswerSignUp(1, map[string]string{"ocr": "code3"}); err != errNoSignup {
		t.Errorf("answering one given up: %v", err)
	}
	if there, err := config.AccountExists(o.a.cfgPath, fakeUser); err != nil || there {
		t.Errorf("in the config: %v, %v", there, err)
	}
}

// TestSignUpOnWebsite: a server registering on its website only says where.
func TestSignUpOnWebsite(t *testing.T) {
	o := signupAccount(t)
	o.srv.setRegister(func(iq fakeStanza) string {
		return iq.result(`<query xmlns='jabber:iq:register'><instructions>Visit us</instructions><x xmlns='jabber:x:oob'><url>https://kage.test/new</url></x></query>`)
	})
	_, form, err := o.a.SignUp(1, fakeUser, "pw", "")
	if err != nil || form == nil || form.WebPage != "https://kage.test/new" || form.Instructions != "Visit us" {
		t.Errorf("asked %+v, %v", form, err)
	}
}
