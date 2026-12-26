package xmpp

import (
	"testing"
	"time"
)

func FuzzOpenEnvelope(f *testing.F) {
	payload, err := SealEnvelope(EnvelopeContent{Body: "> hi\nhello", ReplyToID: "1", ReplyFallback: 5, ReplaceID: "2"}, "alice@example.org", "bob@example.org")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(payload)
	f.Add([]byte(`<envelope xmlns="urn:xmpp:sce:1"><content/></envelope><envelope/>`))
	check := EnvelopeCheck{From: "alice@example.org", To: "bob@example.org", SentAt: time.Now()}
	f.Fuzz(func(t *testing.T, payload []byte) {
		if content, err := OpenEnvelope(payload, check); err != nil && content.Body != "" {
			t.Errorf("a refused envelope's body came out: %q", content.Body)
		}
	})
}
