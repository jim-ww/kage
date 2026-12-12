package main

import "testing"

// TestFileName: an offered file is saved under its last path element
// only, never hidden or nameless (XEP-0234 §12).
func TestFileName(t *testing.T) {
	for offered, want := range map[string]string{
		"photo.jpg":          "photo.jpg",
		"../../.ssh/id_rsa":  "id_rsa",
		`..\..\boot.ini`:     "boot.ini",
		".bashrc":            "bashrc",
		"..":                 "file",
		"":                   "file",
		"a\x00b\nc.txt":      "abc.txt",
		"dir/":               "file",
		"report (final).pdf": "report (final).pdf",
	} {
		if got := fileName(offered); got != want {
			t.Errorf("fileName(%q) = %q, want %q", offered, got, want)
		}
	}
}
