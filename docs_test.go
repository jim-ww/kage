package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/jim-ww/kage/site"
)

var updateDocs = flag.Bool("update-docs", false, "rewrite docs/ and config.example.toml")

//go:generate go test -run TestDocsUpToDate -update-docs .

// TestDocsUpToDate checks the website in docs/ and config.example.toml are
// what site.Build makes of the code now; go generate rewrites them.
func TestDocsUpToDate(t *testing.T) {
	files, err := site.Build(".", newRootCmd())
	if err != nil {
		t.Fatal(err)
	}
	if *updateDocs {
		if err := os.RemoveAll("docs"); err != nil {
			t.Fatal(err)
		}
		for name, b := range files {
			if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, b, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	for name, want := range files {
		got, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s is out of date: run go generate .", name)
		}
	}
	entries, _ := os.ReadDir("docs")
	for _, e := range entries {
		if _, ok := files[filepath.Join("docs", e.Name())]; !ok {
			t.Errorf("docs/%s isn't generated: run go generate .", e.Name())
		}
	}
}
