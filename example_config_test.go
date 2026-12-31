package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jim-ww/kage/config"
)

// exampleOption is an option commented out in config.example.toml.
var exampleOption = regexp.MustCompile(`^# (\w+) = `)

// TestExampleConfig: config.example.toml loads as it is, and with any one
// of its options uncommented, nothing else touched.
func TestExampleConfig(t *testing.T) {
	data, err := os.ReadFile("config.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	load := func(lines []string) error {
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := config.Load(path)
		return err
	}
	lines := strings.Split(string(data), "\n")
	if err := load(lines); err != nil {
		t.Fatal("as it is:", err)
	}
	inList := false // under a [[list]] header that's commented out
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimPrefix(line, "# "), "[") {
			inList = strings.HasPrefix(line, "# [[")
		}
		if inList || !exampleOption.MatchString(line) {
			continue
		}
		with := append([]string{}, lines...)
		with[i] = strings.TrimPrefix(line, "# ")
		if err := load(with); err != nil {
			t.Errorf("line %d, %s: %v", i+1, with[i], err)
		}
	}
}
