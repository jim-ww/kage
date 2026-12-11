package xmpp

import (
	"strings"
	"testing"
	"unicode/utf8"

	"mellium.im/xmpp/jid"
)

// TestStripReplyFallbackCodePoints pins XEP-0426 counting: XEP-0428's
// start/end are Unicode code points, not bytes. Slicing the body by them
// directly happens to work for ASCII (where the two coincide) and silently
// corrupts anything else - either leaving quote text behind or cutting a
// multi-byte character in half, which is what makes a reply from a
// spec-compliant client render as mojibake.
func TestStripReplyFallbackCodePoints(t *testing.T) {
	for _, tc := range []struct {
		name  string
		quote string
		reply string
	}{
		{name: "ascii", quote: "> bob: are you there?\n", reply: "yes"},
		{name: "cyrillic", quote: "> Иван: ты тут?\n", reply: "да, тут"},
		{name: "japanese", quote: "> たろう: こんにちは世界\n", reply: "やあ"},
		{name: "emoji", quote: "> bob: 🧛🏾 👨‍👨‍👦‍👦 🇺🇳\n", reply: "nice"},
		{name: "mixed", quote: "> Иван: hello 世界 🇺🇳\n", reply: "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.quote + tc.reply
			end := utf8.RuneCountInString(tc.quote)
			fb := []fallbackElem{{For: replyNS, Bodies: []fallbackBodyElem{{End: &end}}}}
			got := stripReplyFallback(body, fb)
			if got != tc.reply {
				t.Errorf("stripReplyFallback() = %q, want %q", got, tc.reply)
			}
			if !utf8.ValidString(got) {
				t.Errorf("stripReplyFallback() produced invalid UTF-8: %q", got)
			}
		})
	}
}

// TestSendReplyFallbackEndIsCodePoints is the other half of the round trip:
// what Send puts on the wire has to be counted the same way a compliant
// receiver will read it, or every non-ASCII reply we send is the one that
// renders wrong on the other end.
func TestSendReplyFallbackEndIsCodePoints(t *testing.T) {
	quote := BuildFallbackQuote("Иван", "ты тут?")
	if utf8.RuneCountInString(quote) == len(quote) {
		t.Fatal("test quote must be non-ASCII for byte/code-point counts to differ")
	}
	body := quote + "да"

	end := utf8.RuneCountInString(quote)
	fb := []fallbackElem{{For: replyNS, Bodies: []fallbackBodyElem{{End: &end}}}}
	if got := stripReplyFallback(body, fb); got != "да" {
		t.Errorf("round trip with code point offset = %q, want %q", got, "да")
	}

	// The byte count this used to send instead overshoots the body's code
	// point length entirely, so a compliant receiver can't even apply it.
	byteEnd := len(quote)
	fbBytes := []fallbackElem{{For: replyNS, Bodies: []fallbackBodyElem{{End: &byteEnd}}}}
	if got := stripReplyFallback(body, fbBytes); got == "да" {
		t.Error("byte offset should not strip cleanly; test no longer distinguishes the two")
	}
}

// TestStripReplyFallbackIgnoresUnrelated covers the guards: a fallback for a
// different feature (e.g. XEP-0424 retraction), or offsets that don't
// address the body, must leave the body completely alone rather than
// mangling it.
func TestStripReplyFallbackIgnoresUnrelated(t *testing.T) {
	body := "> Иван: ты тут?\nда"
	past := 9999
	negative := -1
	zero := 0

	for _, tc := range []struct {
		name string
		fb   []fallbackElem
	}{
		{name: "nil", fb: nil},
		{name: "other feature", fb: []fallbackElem{{For: "urn:xmpp:message-retract:1", Bodies: []fallbackBodyElem{{End: &zero}}}}},
		{name: "only a subject range", fb: []fallbackElem{{For: replyNS, Subjects: []fallbackBodyElem{{}}}}},
		{name: "end past body", fb: []fallbackElem{{For: replyNS, Bodies: []fallbackBodyElem{{End: &past}}}}},
		{name: "negative start", fb: []fallbackElem{{For: replyNS, Bodies: []fallbackBodyElem{{Start: &negative, End: &zero}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripReplyFallback(body, tc.fb); got != body {
				t.Errorf("stripReplyFallback() = %q, want it unchanged (%q)", got, body)
			}
		})
	}
}

// TestStripReplyFallbackWholeBody is the no-start/no-end form Send uses for
// retractions, and the start-only form: an absent end means "to the end of
// the body".
func TestStripReplyFallbackWholeBody(t *testing.T) {
	body := "> Иван: ты тут?\nда"
	start := utf8.RuneCountInString("> Иван: ты тут?\n")
	fb := []fallbackElem{{For: replyNS, Bodies: []fallbackBodyElem{{Start: &start}}}}
	if got := stripReplyFallback(body, fb); got != "> Иван: ты тут?\n" {
		t.Errorf("stripReplyFallback() = %q, want the trailing range removed", got)
	}
}

// TestStripReplyFallbackRanges checks every range of every reply fallback
// is stripped, and only those: a message may carry a fallback per feature,
// each with several ranges (XEP-0428 §3).
func TestStripReplyFallbackRanges(t *testing.T) {
	body := "> Иван: ты тут?\nда\n> Иван: а ты?\nтоже"
	at := func(s string) *int { n := utf8.RuneCountInString(body[:strings.Index(body, s)]); return &n }
	fbs := []fallbackElem{
		{For: "urn:example:other", Bodies: []fallbackBodyElem{{Start: at("да"), End: at("> Иван: а")}}},
		{For: replyNS, Bodies: []fallbackBodyElem{{End: at("да")}, {Start: at("> Иван: а"), End: at("тоже")}}},
	}
	if got := stripReplyFallback(body, fbs); got != "да\nтоже" {
		t.Errorf("stripReplyFallback() = %q, want both quotes gone", got)
	}
}

// TestStripReplyFallbackNoRanges checks a fallback naming no body or
// subject marks the whole body (XEP-0428 §3).
func TestStripReplyFallbackNoRanges(t *testing.T) {
	if got := stripReplyFallback("> Иван: ты тут?", []fallbackElem{{For: replyNS}}); got != "" {
		t.Errorf("stripReplyFallback() = %q, want the whole body gone", got)
	}
}

// TestDispatchArchiveResultReplyNonASCII is TestDispatchArchiveResultReply's
// non-ASCII counterpart, guarding the MAM path against the same byte/code
// point confusion now that it shares stripReplyFallback with the live path.
func TestDispatchArchiveResultReplyNonASCII(t *testing.T) {
	quote := "> Иван: ты тут?\n"
	end := utf8.RuneCountInString(quote)
	msg := messageBody{
		Body:      quote + "да, тут",
		Reply:     &replyElem{ID: "orig1"},
		Fallbacks: []fallbackElem{{For: replyNS, Bodies: []fallbackBodyElem{{End: &end}}}},
	}

	c := &Client{}
	ch := make(chan ArchivedMessage, 1)
	c.mamWaiters = map[string]mamWaiter{"q1": {ch: ch}}
	c.dispatchArchiveResult(&mamResultElem{
		QueryID:   "q1",
		ID:        "arch1",
		Forwarded: mamForwarded{Message: msg},
	}, jid.JID{})

	select {
	case am := <-ch:
		if am.ReplyToID != "orig1" {
			t.Errorf("ReplyToID = %q, want %q", am.ReplyToID, "orig1")
		}
		if am.Body != "да, тут" {
			t.Errorf("Body = %q, want %q", am.Body, "да, тут")
		}
		if strings.Contains(am.Body, "�") {
			t.Errorf("Body contains a replacement character: %q", am.Body)
		}
	default:
		t.Fatal("dispatchArchiveResult did not deliver to waiter")
	}
}
