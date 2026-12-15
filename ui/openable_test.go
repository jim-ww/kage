package ui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jim-ww/kage/crypto/aesgcm"
)

// TestOpenableItemsDedupesOwnUpload guards against a real bug: SendFile puts
// the uploaded file's URL in both Message.Attachments and (since the whole
// message body is just that URL) Message.Content, so urlPattern matches it a
// second time — without deduping, the open/save picker showed the same
// upload twice as separate numbered entries.
func TestOpenableItemsDedupesOwnUpload(t *testing.T) {
	msg := Message{
		Content:     "https://upload.example.com/abc/file.txt",
		Attachments: []string{"https://upload.example.com/abc/file.txt"},
	}
	got := openableItems(msg)
	want := []string{"https://upload.example.com/abc/file.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("openableItems = %v, want %v", got, want)
	}
}

// TestOpenableItemsKeepsDistinctLinks checks the dedup logic doesn't
// over-collapse: an attachment plus a genuinely different link in the body
// (e.g. someone shares a file and comments with a URL) must both survive.
func TestOpenableItemsKeepsDistinctLinks(t *testing.T) {
	msg := Message{
		Content:     "check this out too: https://example.com/other",
		Attachments: []string{"https://upload.example.com/abc/file.txt"},
	}
	got := openableItems(msg)
	want := []string{"https://upload.example.com/abc/file.txt", "https://example.com/other"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("openableItems = %v, want %v", got, want)
	}
}

// TestAttachmentLocalPathUsesCacheDirRegardlessOfEncryption guards the
// invariant that Ctrl+O always lands a real attachment in AttachmentsDir
// (see downloadAndOpen) whether it's an aesgcm:// (OMEMO) upload or a plain
// http(s):// one — attachmentLocalPath must agree, or the "(downloaded)"
// indicator and Ctrl+O's own re-download check disagree with reality.
func TestAttachmentLocalPathUsesCacheDirRegardlessOfEncryption(t *testing.T) {
	dir := t.TempDir()
	old := AttachmentsDir
	AttachmentsDir = dir
	defer func() { AttachmentsDir = old }()

	plain := attachmentLocalPath("https://upload.example.com/abc/file.txt", "alice@example.com")
	if plain == "" {
		t.Fatal("attachmentLocalPath returned empty for a plain http attachment")
	}
	if !strings.HasPrefix(plain, filepath.Join(dir, "alice@example.com")+string(filepath.Separator)) {
		t.Fatalf("plain http attachment path = %q, want it under %q (AttachmentsDir), not the downloads dir", plain, filepath.Join(dir, "alice@example.com"))
	}

	anchor := strings.Repeat("ab", 12) + strings.Repeat("cd", 32) // 12-byte IV + 32-byte key, hex-encoded
	encrypted := attachmentLocalPath("aesgcm://upload.example.com/abc/file.txt#"+anchor, "alice@example.com")
	if !strings.HasPrefix(encrypted, filepath.Join(dir, "alice@example.com")+string(filepath.Separator)) {
		t.Fatalf("aesgcm attachment path = %q, want it under %q (AttachmentsDir)", encrypted, filepath.Join(dir, "alice@example.com"))
	}
}

// serveTLS serves handler, and is the client and cache downloads use for the
// test.
func serveTLS(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	prevClient, prevDir := http.DefaultClient, AttachmentsDir
	http.DefaultClient, AttachmentsDir = srv.Client(), t.TempDir()
	t.Cleanup(func() { http.DefaultClient, AttachmentsDir = prevClient, prevDir })
	return srv
}

func withStallTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	prev := downloadStallTimeout
	downloadStallTimeout = d
	t.Cleanup(func() { downloadStallTimeout = prev })
}

// trickle writes n bytes, one every gap.
func trickle(w http.ResponseWriter, n int, gap time.Duration) {
	for range n {
		w.Write([]byte("x"))
		w.(http.Flusher).Flush()
		time.Sleep(gap)
	}
}

func TestDownloadOutlastingTheStallTimeoutWhileDataFlows(t *testing.T) {
	withStallTimeout(t, 150*time.Millisecond)
	srv := serveTLS(t, func(w http.ResponseWriter, _ *http.Request) { trickle(w, 10, 50*time.Millisecond) })

	dest := filepath.Join(t.TempDir(), "slow.bin")
	msg := downloadToDest(srv.URL+"/slow.bin", dest, "bob@example.test", make(chan tea.Msg, 64)).(saveResultMsg)
	if msg.err != nil {
		t.Fatalf("a slow but steady download failed: %v", msg.err)
	}
	if got, _ := os.ReadFile(dest); string(got) != strings.Repeat("x", 10) {
		t.Fatalf("saved %q", got)
	}
}

func TestDownloadGivesUpWhenDataStops(t *testing.T) {
	withStallTimeout(t, 100*time.Millisecond)
	srv := serveTLS(t, func(w http.ResponseWriter, r *http.Request) {
		trickle(w, 2, 0)
		<-r.Context().Done()
	})

	dir := t.TempDir()
	msg := downloadToDest(srv.URL+"/stuck.bin", filepath.Join(dir, "stuck.bin"), "bob@example.test", make(chan tea.Msg, 64)).(saveResultMsg)
	if msg.err == nil || !strings.Contains(msg.err.Error(), "no data for") {
		t.Fatalf("err = %v, want it to say the download stalled", msg.err)
	}
	assertEmptyDir(t, dir)
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%s holds %v, want nothing left behind", dir, entries)
	}
}

func TestDownloadOfTamperedCiphertextLeavesNothing(t *testing.T) {
	ct, iv, key, err := aesgcm.Encrypt([]byte("attachment body"))
	if err != nil {
		t.Fatal(err)
	}
	ct[0] ^= 1
	srv := serveTLS(t, func(w http.ResponseWriter, _ *http.Request) { w.Write(ct) })
	target, err := aesgcm.BuildAESGCMURL(srv.URL+"/file.txt", iv, key)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	msg := downloadToDest(target, filepath.Join(dir, "file.txt"), "bob@example.test", make(chan tea.Msg, 64)).(saveResultMsg)
	if msg.err == nil {
		t.Fatal("a tampered file was saved")
	}
	assertEmptyDir(t, dir)
	if _, err := os.Stat(attachmentLocalPath(target, "bob@example.test")); !os.IsNotExist(err) {
		t.Fatalf("a tampered file was cached: %v", err)
	}
}

func TestDecryptedCacheIsTheUsersAlone(t *testing.T) {
	plain := []byte("attachment body")
	ct, iv, key, err := aesgcm.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	srv := serveTLS(t, func(w http.ResponseWriter, _ *http.Request) { w.Write(ct) })
	target, err := aesgcm.BuildAESGCMURL(srv.URL+"/file.txt", iv, key)
	if err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "file.txt")
	if msg := downloadToDest(target, dest, "bob@example.test", make(chan tea.Msg, 64)).(saveResultMsg); msg.err != nil {
		t.Fatal(msg.err)
	}
	cached := attachmentLocalPath(target, "bob@example.test")
	for path, want := range map[string]os.FileMode{cached: 0o600, filepath.Dir(cached): 0o700, dest: 0o644} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s: mode %o, want %o", path, got, want)
		}
	}

	// Opening caches it the same way.
	var opened string
	prevOpen := xdgOpen
	xdgOpen = func(path string) error { opened = path; return nil }
	t.Cleanup(func() { xdgOpen = prevOpen })
	os.Remove(cached)
	downloadAndOpen(target, "bob@example.test", make(chan tea.Msg, 64))
	if opened != cached {
		t.Fatalf("opened %q, want the cached file", opened)
	}
	if fi, err := os.Stat(cached); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("opened file cached as %v (%v), want mode 600", fi, err)
	}
	if got, _ := os.ReadFile(cached); string(got) != string(plain) {
		t.Fatalf("cached %q", got)
	}
}

func TestSaveToDownloadsNeverOverwrites(t *testing.T) {
	srv := serveTLS(t, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("new")) })
	downloads := t.TempDir()
	t.Setenv("XDG_DOWNLOAD_DIR", downloads)
	existing := filepath.Join(downloads, "file.txt")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	msg := downloadToDest(srv.URL+"/file.txt", "", "bob@example.test", make(chan tea.Msg, 64)).(saveResultMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	if msg.path == existing {
		t.Fatal("saved over the existing file")
	}
	if got, _ := os.ReadFile(existing); string(got) != "old" {
		t.Fatalf("existing file now holds %q", got)
	}
	if got, _ := os.ReadFile(msg.path); string(got) != "new" {
		t.Fatalf("saved file holds %q", got)
	}
}

func TestPlaceFileRefusesAnExistingFileUnlessOverwriting(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "dest")
	if err := os.WriteFile(dest, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(dir, "tmp")
	if err := os.WriteFile(tmp, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := placeFile(tmp, dest, false); !os.IsExist(err) {
		t.Fatalf("placeFile over an existing file = %v, want it to exist already", err)
	}
	if got, _ := os.ReadFile(dest); string(got) != "old" {
		t.Fatalf("dest now holds %q", got)
	}
	if err := placeFile(tmp, dest, true); err != nil {
		t.Fatalf("placeFile overwriting: %v", err)
	}
	if got, _ := os.ReadFile(dest); string(got) != "new" {
		t.Fatalf("dest holds %q after overwriting", got)
	}
}

// TestDownloadToDest checks a save writes the file - decrypted, for an
// aesgcm:// one - and caches it for opening later.
func TestDownloadToDest(t *testing.T) {
	plain := []byte("attachment body")
	ct, iv, key, err := aesgcm.Encrypt(plain)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/enc/") {
			w.Write(ct)
			return
		}
		w.Write(plain)
	}))
	defer srv.Close()
	prevClient, prevDir := http.DefaultClient, AttachmentsDir
	http.DefaultClient, AttachmentsDir = srv.Client(), t.TempDir()
	t.Cleanup(func() { http.DefaultClient, AttachmentsDir = prevClient, prevDir })

	encURL, err := aesgcm.BuildAESGCMURL(srv.URL+"/enc/file.txt", iv, key)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{srv.URL + "/plain/file.txt", encURL} {
		dest := filepath.Join(t.TempDir(), "saved.txt")
		msg := downloadToDest(target, dest, "bob@example.test", make(chan tea.Msg, 64)).(saveResultMsg)
		if msg.err != nil || msg.path != dest {
			t.Fatalf("%s: path %q err %v", target, msg.path, msg.err)
		}
		for _, path := range []string{dest, attachmentLocalPath(target, "bob@example.test")} {
			if got, err := os.ReadFile(path); err != nil || string(got) != string(plain) {
				t.Fatalf("%s: %s has %q (%v), want %q", target, path, got, err, plain)
			}
		}
	}
}

func TestOpensViaDownload(t *testing.T) {
	cases := []struct {
		target string
		attach bool
		want   bool
	}{
		{"https://x.test/a/clip.mkv", false, true},
		{"https://x.test/a/clip.MKV?x=1", false, true},
		{"https://x.test/page", false, false},
		{"https://x.test/page.html", false, false},
		{"https://x.test/page", true, true},
		{"aesgcm://x.test/f#abc", false, true},
		{"/tmp/clip.mkv", false, false},
	}
	for _, c := range cases {
		if got := opensViaDownload(c.target, c.attach); got != c.want {
			t.Errorf("opensViaDownload(%q, %v) = %v, want %v", c.target, c.attach, got, c.want)
		}
	}
}

// An attachments_dir may be a directory the user shares: none of it changes
// mode.
func TestTightenAttachmentCacheLeavesAttachmentsDir(t *testing.T) {
	AttachmentsDir = t.TempDir()
	t.Cleanup(func() { AttachmentsDir = "" })
	file := filepath.Join(AttachmentsDir, "holiday.jpg")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{AttachmentsDir: 0o755, file: 0o644} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}

	if err := TightenAttachmentCache(); err != nil {
		t.Fatalf("TightenAttachmentCache: %v", err)
	}

	for path, want := range map[string]os.FileMode{AttachmentsDir: 0o755, file: 0o644} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: mode %o, want %o", path, got, want)
		}
	}
}

// A cache left by a release that created it 0755/0644 ends up the user's
// alone; what a symlink in it points at keeps its mode.
func TestTightenAttachmentCache(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", base)
	root := filepath.Join(base, "kage", "attachments")

	chat := filepath.Join(root, "alice_example.com")
	file := filepath.Join(chat, "photo.jpg")
	outside := filepath.Join(base, "shared.txt")
	for _, dir := range []string{root, chat} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{file, outside} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(chat, "link")); err != nil {
		t.Fatal(err)
	}
	// WriteFile and Mkdir are subject to the umask; the test needs the exact modes.
	for path, mode := range map[string]os.FileMode{root: 0o755, chat: 0o755, file: 0o644, outside: 0o644} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}

	if err := TightenAttachmentCache(); err != nil {
		t.Fatalf("TightenAttachmentCache: %v", err)
	}

	for path, want := range map[string]os.FileMode{root: 0o700, chat: 0o700, file: 0o600, outside: 0o644} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s: mode %o, want %o", path, got, want)
		}
	}
}

func TestTightenAttachmentCacheBehindSymlink(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "elsewhere")
	file := filepath.Join(target, "photo.jpg")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", base)
	if err := os.MkdirAll(filepath.Join(base, "kage"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(base, "kage", "attachments")); err != nil {
		t.Fatal(err)
	}

	if err := TightenAttachmentCache(); err != nil {
		t.Fatalf("TightenAttachmentCache: %v", err)
	}

	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("file behind a symlinked cache root: mode %o, want 600", got)
	}
}

func TestTightenAttachmentCacheWithoutCache(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root, err := defaultAttachmentRoot()
	if err != nil {
		t.Fatal(err)
	}
	if err := TightenAttachmentCache(); err != nil {
		t.Fatalf("TightenAttachmentCache on a missing cache: %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("missing cache was created (stat err %v)", err)
	}
}
