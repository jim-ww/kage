package ui

import "testing"

func TestStripLinkTrackers(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com/a?utm_source=x&id=7&UTM_Medium=y#part":        "https://example.com/a?id=7#part",
		"https://example.com/?fbclid=IwAR_":                                "https://example.com/",
		"look: https://youtu.be/abc?si=XyZ&t=42, and more":                 "look: https://youtu.be/abc?t=42, and more",
		"(https://www.youtube.com/watch?v=abc&feature=shared)":             "(https://www.youtube.com/watch?v=abc)",
		"*https://example.com/?gclid=1*":                                   "*https://example.com/*",
		"https://x.com/a/status/1?s=20&t=abc":                              "https://x.com/a/status/1",
		"https://a.example/?fbclid=1 and\nhttps://b.example/?q=1&igsh=2":   "https://a.example/ and\nhttps://b.example/?q=1",
		"`https://a.example/?fbclid=1` https://b.example/?fbclid=1":        "`https://a.example/?fbclid=1` https://b.example/",
		"```\nhttps://a.example/?gclid=1\n```\nhttps://b.example/?gclid=1": "```\nhttps://a.example/?gclid=1\n```\nhttps://b.example/",
		"HTTPS://Open.Spotify.com/track/1?si=2":                            "HTTPS://Open.Spotify.com/track/1",
	} {
		got, found := stripLinkTrackers(in)
		if got != want || !found {
			t.Errorf("%q\n got %q (%v)\nwant %q", in, got, found, want)
		}
	}
	for _, in := range []string{
		"no links, utm_source=x",
		"https://example.com/?s=search&t=1&si=2&feature=x",
		"https://notyoutube.com/?si=1",
		"https://example.com/?q=a%20b&empty&&x=%zz",
		"https://example.com/wiki/A_(b)?x=(1).",
		"https://example.com/#?utm_source=x",
		"https://example.com?",
		"aesgcm://example.com/a.jpg?utm_source=x#00",
		"xmpp:a@example.com?message;body=utm_source",
	} {
		if got, found := stripLinkTrackers(in); got != in || found {
			t.Errorf("%q became %q (%v)", in, got, found)
		}
	}
}

// TestSendWithoutLinkTrackers: a message and an edit go out, and show,
// without trackers, with a notice; as typed when that's turned off.
func TestSendWithoutLinkTrackers(t *testing.T) {
	const typed, clean = "https://example.com/?id=1&utm_source=x", "https://example.com/?id=1"
	for _, kept := range []bool{false, true} {
		for _, edit := range []bool{false, true} {
			sender := &fakeFileSender{sendIDs: []string{"sent"}}
			m := newEditTestModel(t, sender)
			m.linkTrackersKept = kept
			if edit {
				_ = m.actionEditMessage()
			}
			m.input.SetValue(typed)
			runCmds(m.sendCurrentInput())

			want := clean
			if kept {
				want = typed
			}
			if len(sender.sendCalls) != 1 || sender.sendCalls[0].body != want {
				t.Fatalf("kept %v, edit %v: sent %+v, want %q", kept, edit, sender.sendCalls, want)
			}
			msgs := m.currentMessages()
			if got := msgs[len(msgs)-1].Content; got != want {
				t.Errorf("kept %v, edit %v: shows %q, want %q", kept, edit, got, want)
			}
			if (m.noticeText != "") == kept {
				t.Errorf("kept %v, edit %v: notice %q", kept, edit, m.noticeText)
			}
		}
	}
}
