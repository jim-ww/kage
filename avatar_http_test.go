package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/publichttp"
	"github.com/jim-ww/kage/xmpp"
)

func TestFetchHTTPAvatar(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/big" {
			_, _ = w.Write(make([]byte, xmpp.AvatarMaxBytes+1))
			return
		}
		_, _ = w.Write([]byte("png"))
	}))
	defer srv.Close()
	ctx := context.Background()

	if _, err := fetchHTTPAvatar(ctx, nil, srv.URL+"/a.png"); err == nil || !strings.Contains(err.Error(), "not a public address") {
		t.Errorf("loopback fetched: %v", err)
	}
	publichttp.AllowLoopback(true)
	t.Cleanup(func() { publichttp.AllowLoopback(false) })
	if data, err := fetchHTTPAvatar(ctx, nil, srv.URL+"/a.png"); err != nil || string(data) != "png" {
		t.Errorf("fetch = %q, %v", data, err)
	}
	if _, err := fetchHTTPAvatar(ctx, nil, srv.URL+"/big"); err == nil {
		t.Error("an avatar over the limit fetched")
	}
	if _, err := fetchHTTPAvatar(ctx, nil, "file:///etc/passwd"); err == nil {
		t.Error("a file URL fetched")
	}
}

func TestMayFetchHTTPAvatar(t *testing.T) {
	enabled, all := httpAvatarsEnabled.Load(), httpAvatarsAll.Load()
	t.Cleanup(func() { httpAvatarsEnabled.Store(enabled); httpAvatarsAll.Store(all) })
	s := &accountSession{account: config.Account{JID: "me@example.org"}}
	s.roster.Store(&map[string]rosterEntry{"friend@example.org": {Subs: "both"}})
	for _, tc := range []struct {
		mode                  config.HTTPAvatars
		own, friend, stranger bool
	}{
		{config.HTTPAvatarsOff, false, false, false},
		{config.HTTPAvatarsContacts, true, true, false},
		{config.HTTPAvatarsAll, true, true, true},
	} {
		httpAvatarsEnabled.Store(tc.mode != config.HTTPAvatarsOff)
		httpAvatarsAll.Store(tc.mode == config.HTTPAvatarsAll)
		if s.mayFetchHTTPAvatar("me@example.org") != tc.own || s.mayFetchHTTPAvatar("friend@example.org") != tc.friend || s.mayFetchHTTPAvatar("stranger@example.org") != tc.stranger {
			t.Errorf("http_avatars = %q: wrong", tc.mode)
		}
	}
}
