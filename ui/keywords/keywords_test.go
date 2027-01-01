package keywords

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestOf: the words are those clove shows for the same key. Changing them
// would have two kages of different versions disagree.
func TestOf(t *testing.T) {
	if sum := fmt.Sprintf("%x", sha256.Sum256([]byte(list))); sum != "2f5eed53a4727b4bf8880d8f3f199efc90e58503646d9ff8eff3a2ed3b24dbda" || len(words) != 2048 {
		t.Fatalf("the word list changed: %s, %d words", sum, len(words))
	}
	want := []string{"abandon abandon abandon", "lend zoo zoo", "actress man flash", "hungry report target"}
	for _, in := range []string{"00000000 ffffffff 05a1b2c3 deadbeef", "00000000FFFFFFFF05A1B2C3DEADBEEF"} {
		if got := Of(in); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
	for _, in := range []string{"", "0123", "0123456789", "not a key"} {
		if got := Of(in); got != nil {
			t.Errorf("%q: %q", in, got)
		}
	}
	// As wide as the screens allow for.
	for _, w := range words {
		if len(w) > 8 || w != strings.ToLower(w) {
			t.Errorf("word %q", w)
		}
	}
}
