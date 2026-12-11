package keyname

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestLayoutsUpToDate fails when layouts.go isn't what go generate writes
// from the xkeyboard-config nix develop provides.
func TestLayoutsUpToDate(t *testing.T) {
	xkb, keysyms := os.Getenv("XKB_CONFIG_ROOT"), os.Getenv("KEYSYMDEF")
	if xkb == "" || keysyms == "" {
		t.Skip("XKB_CONFIG_ROOT/KEYSYMDEF unset (nix develop sets them)")
	}
	out := filepath.Join(t.TempDir(), "layouts.go")
	cmd := exec.Command("go", "run", "./gen", "-xkb", xkb, "-keysyms", keysyms, "-o", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gen: %v\n%s", err, b)
	}
	want, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("layouts.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("layouts.go is stale: run go generate ./ui/keyname in nix develop")
	}
}
