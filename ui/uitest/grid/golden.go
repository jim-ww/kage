package grid

import (
	"os"
	"path/filepath"
	"testing"
)

// FromOldEnv must be set to "1" for Golden to write files: goldens are
// captured once from the pre-rewrite code and never regenerated from the
// new renderer.
const FromOldEnv = "KAGE_GOLDEN_FROM_OLD"

// Golden compares got with the golden file at path, writing it instead
// when KAGE_GOLDEN_FROM_OLD=1.
func Golden(t testing.TB, path string, got Grid, masks ...Mask) {
	t.Helper()
	if os.Getenv(FromOldEnv) == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(Encode(got)), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("golden %s: %v", path, err)
	}
	want, err := Decode(string(data))
	if err != nil {
		t.Fatalf("golden %s: %v", path, err)
	}
	if d := Diff(want, got, masks...); d != "" {
		t.Errorf("%s:\n%s", path, d)
	}
}
