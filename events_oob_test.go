package main

import (
	"slices"
	"testing"
)

// TestMessageAttachmentsFileURLs checks only a fetchable URL from an <x
// oob> is taken as a file (XEP-0066 §7).
func TestMessageAttachmentsFileURLs(t *testing.T) {
	for _, tc := range []struct {
		name string
		oob  []string
		want []string
	}{
		{"https", []string{"https://up.example/a.jpg"}, []string{"https://up.example/a.jpg"}},
		{"local file", []string{"file:///home/me/.ssh/id_ed25519"}, nil},
		{"other scheme", []string{"sip:bob@example.com"}, nil},
		{"no host", []string{"https:///a.jpg"}, nil},
		{"mixed", []string{"file:///etc/passwd", "https://up.example/b.png"}, []string{"https://up.example/b.png"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := messageAttachments(tc.oob, "see this"); !slices.Equal(got, tc.want) {
				t.Errorf("messageAttachments(%q) = %q, want %q", tc.oob, got, tc.want)
			}
		})
	}
}
