package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/socks"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// signupTimeout ends a registration whose user never answers.
const signupTimeout = 30 * time.Minute

var errNoSignup = errors.New("the registration has ended, start it again")

// signup is an account a TUI is registering: xmpp.Register runs on its own
// goroutine, holding its stream open, while the TUI is asked what the server
// wants to know in a call's reply and answers in the next call.
type signup struct {
	jid, password, gpgKeyID string
	proxied                 bool

	ctx     context.Context
	cancel  context.CancelFunc
	forms   chan xmpp.SignupForm
	answers chan map[string]string
	done    chan error
}

// ask is the signup's xmpp.AskSignup.
func (s *signup) ask(ctx context.Context, form xmpp.SignupForm) (map[string]string, error) {
	select {
	case s.forms <- form:
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	select {
	case answers := <-s.answers:
		return answers, nil
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}

// SignUp registers an account on its server (XEP-0077), then adds it
// (AddAccount). A server asking for more than a username and a password has
// it return a form instead, for AnswerSignUp. client has one signup at a
// time: another replaces it.
func (a *adapter) SignUp(client ipc.ClientID, jid, password, gpgKeyID string) (ui.Account, *ui.SignupForm, error) {
	a.CancelSignUp(client)
	// Checked before registering: that would create the account on the
	// server only for saving it to fail afterwards.
	a.addAccountMu.Lock()
	_, err := a.checkNewAccount(jid, gpgKeyID)
	a.addAccountMu.Unlock()
	if err != nil {
		return ui.Account{}, nil, err
	}
	proxy, err := config.DefaultProxy(a.cfgPath)
	if err != nil {
		return ui.Account{}, nil, fmt.Errorf("reading config: %w", err)
	}
	via, err := socks.Parse(proxy)
	if err != nil {
		return ui.Account{}, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), signupTimeout)
	s := &signup{
		jid: jid, password: password, gpgKeyID: gpgKeyID, proxied: via != nil, ctx: ctx, cancel: cancel,
		forms: make(chan xmpp.SignupForm), answers: make(chan map[string]string), done: make(chan error, 1),
	}
	a.signupsMu.Lock()
	if a.signups == nil {
		a.signups = map[ipc.ClientID]*signup{}
	}
	a.signups[client] = s
	a.signupsMu.Unlock()
	go func() { s.done <- xmpp.Register(ctx, jid, password, nil, via.Isolated(jid), s.ask) }()
	return a.signUpStep(client, s, nil)
}

// AnswerSignUp fills in the form client's signup returned, by field. The
// server may ask again, as for a CAPTCHA that was wrong.
func (a *adapter) AnswerSignUp(client ipc.ClientID, answers map[string]string) (ui.Account, *ui.SignupForm, error) {
	a.signupsMu.Lock()
	s := a.signups[client]
	a.signupsMu.Unlock()
	if s == nil {
		return ui.Account{}, nil, errNoSignup
	}
	return a.signUpStep(client, s, answers)
}

// CancelSignUp ends client's signup, if it has one.
func (a *adapter) CancelSignUp(client ipc.ClientID) {
	a.signupsMu.Lock()
	defer a.signupsMu.Unlock()
	if s := a.signups[client]; s != nil {
		s.cancel()
		delete(a.signups, client)
	}
}

// signUpStep hands s answers, if not nil, and waits for what comes next: a
// form, or how it ended, adding the account once it's registered.
func (a *adapter) signUpStep(client ipc.ClientID, s *signup, answers map[string]string) (ui.Account, *ui.SignupForm, error) {
	var give chan map[string]string
	if answers != nil {
		give = s.answers
	}
	var err error
	for waiting := true; waiting; {
		select {
		case give <- answers:
			give = nil
		case form := <-s.forms:
			return ui.Account{}, signupForm(form, s.proxied), nil
		case err = <-s.done:
			waiting = false
		}
	}
	ended := s.ctx.Err() != nil
	s.cancel()
	a.signupsMu.Lock()
	if a.signups[client] == s {
		delete(a.signups, client)
	}
	a.signupsMu.Unlock()

	var elsewhere *xmpp.SignupNeedsMoreError
	switch {
	case errors.As(err, &elsewhere) && elsewhere.URL != "":
		return ui.Account{}, &ui.SignupForm{Instructions: elsewhere.Instructions, WebPage: elsewhere.URL, Proxied: s.proxied}, nil
	case err != nil && ended:
		return ui.Account{}, nil, errNoSignup
	case err != nil:
		return ui.Account{}, nil, fmt.Errorf("registering account: %w", err)
	}
	acct, err := a.AddAccount(s.jid, s.password, s.gpgKeyID)
	if err != nil {
		return ui.Account{}, nil, fmt.Errorf("the account is registered, but couldn't be added, log in instead: %w", err)
	}
	return acct, nil, nil
}

func signupForm(form xmpp.SignupForm, proxied bool) *ui.SignupForm {
	return &ui.SignupForm{
		Instructions: form.Instructions, Settings: roomSettings(form.Fields),
		Picture: form.Picture, PictureURL: form.PictureURL, Refusal: form.Refusal, Proxied: proxied,
	}
}
