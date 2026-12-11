package xmpp

import "testing"

// TestCorrectionOfReplyKeepsReply checks a correction of a reply is the
// whole message again: <replace/> beside the <reply/> and its quote
// fallback (XEP-0308 §5).
func TestCorrectionOfReplyKeepsReply(t *testing.T) {
	msg, err := newMessage("bob@example.test", "fixed", SendOptions{
		ReplaceID: "orig", ReplyToID: "target", QuotedAuthor: "bob", QuotedBody: "hi",
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg.Replace == nil || msg.Replace.ID != "orig" {
		t.Errorf("replace = %+v, want orig", msg.Replace)
	}
	if msg.Reply == nil || msg.Reply.ID != "target" || len(msg.Fallbacks) == 0 {
		t.Errorf("reply = %+v, fallback = %+v, want the reply to target with its quote", msg.Reply, msg.Fallbacks)
	}
	if want := BuildFallbackQuote("bob", "hi") + "fixed"; msg.Body != want {
		t.Errorf("body = %q, want %q", msg.Body, want)
	}
}
