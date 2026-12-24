package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"image"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// A bare JID arrives off the network and becomes a file name, so anything
// that could escape the cache directory has to be neutralized.
func TestAvatarFileName(t *testing.T) {
	tests := []struct {
		bare string
		want string
	}{
		{"alice@localhost", "alice@localhost.png"},
		{"a.b@example.com", "a.b@example.com.png"},
		{"../../etc/passwd", ".._.._etc_passwd.png"},
		{"a/b@example.com", "a_b@example.com.png"},
		{"", ""},
		{".", ""},
		{"..", ""},
	}
	for _, tt := range tests {
		if got := avatarFileName(tt.bare, ".png"); got != tt.want {
			t.Errorf("avatarFileName(%q) = %q, want %q", tt.bare, got, tt.want)
		}
	}
}

func TestAvatarFileNameStaysInDir(t *testing.T) {
	dir := t.TempDir()
	for _, bare := range []string{"../escape@x", "a/b@x", "..", "sub/../../x@y"} {
		name := avatarFileName(bare, ".png")
		if name == "" {
			continue
		}
		full := filepath.Clean(filepath.Join(dir, name))
		if filepath.Dir(full) != filepath.Clean(dir) {
			t.Errorf("avatarFileName(%q) = %q escapes to %q", bare, name, full)
		}
	}
}

func TestAvatarExt(t *testing.T) {
	tests := []struct {
		mediaType string
		want      string
		wantOK    bool
	}{
		{"image/png", ".png", true},
		{"IMAGE/PNG", ".png", true},
		{" image/jpeg ", ".jpg", true},
		{"image/jpg", ".jpg", true},
		{"", ".png", true}, // unset in the wild; the decoder sniffs anyway
		{"image/gif", ".gif", true},
		{"image/webp", "", false},
		{"text/html", "", false},
	}
	for _, tt := range tests {
		got, ok := avatarExt(tt.mediaType)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("avatarExt(%q) = (%q, %v), want (%q, %v)", tt.mediaType, got, ok, tt.want, tt.wantOK)
		}
	}
}

// The cached file's own SHA-1 is the whole freshness check — it's compared
// straight against the id XEP-0084 publishes.
func TestCachedAvatarHash(t *testing.T) {
	dir := t.TempDir()
	if got := cachedAvatarHash(dir, "nobody@example.com"); got != "" {
		t.Errorf("cachedAvatarHash = %q for an uncached contact, want empty", got)
	}

	data := []byte("pretend png bytes")
	sum := sha1.Sum(data)
	want := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(dir, "alice@localhost.png"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := cachedAvatarHash(dir, "alice@localhost"); got != want {
		t.Errorf("cachedAvatarHash = %q, want %q", got, want)
	}

	// Found under either extension, since a contact may publish JPEG.
	if err := os.WriteFile(filepath.Join(dir, "bob@localhost.jpg"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := cachedAvatarHash(dir, "bob@localhost"); got != want {
		t.Errorf("cachedAvatarHash for a jpg = %q, want %q", got, want)
	}
}

// The TUI reads this directory while the daemon writes it, so a reader must
// never catch a half-written image.
func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "alice@localhost.png")

	if err := writeFileAtomic(path, []byte("first")); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "first" {
		t.Fatalf("read back %q, %v", got, err)
	}

	if err := writeFileAtomic(path, []byte("second")); err != nil {
		t.Fatalf("overwriting: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "second" {
		t.Errorf("read back %q, want %q", got, "second")
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode = %o, want 600", perm)
	}

	// No temp files left behind on success.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("directory holds %v, want just the avatar", names)
	}
}

func TestStoreAvatarReplacesOtherExtension(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)

	const bare = "me@example.com"
	if err := storeAvatar(bare, []byte("png bytes"), "image/png"); err != nil {
		t.Fatalf("storeAvatar png: %v", err)
	}
	path, ok := cachedAvatarPath(bare)
	if !ok || filepath.Ext(path) != ".png" {
		t.Fatalf("cachedAvatarPath = %q, %v, want a .png", path, ok)
	}

	// Switching format must not leave both files behind — LoadAvatarDir
	// would then load whichever it happened to reach last.
	if err := storeAvatar(bare, []byte("jpeg bytes"), "image/jpeg"); err != nil {
		t.Fatalf("storeAvatar jpeg: %v", err)
	}
	path, ok = cachedAvatarPath(bare)
	if !ok || filepath.Ext(path) != ".jpg" {
		t.Fatalf("cachedAvatarPath = %q, %v, want a .jpg", path, ok)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), bare+".png")); !os.IsNotExist(err) {
		t.Error("the old .png was left behind")
	}
}

func TestRemoveCachedAvatar(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)

	const bare = "me@example.com"
	if err := storeAvatar(bare, []byte("png bytes"), "image/png"); err != nil {
		t.Fatal(err)
	}
	removeCachedAvatar(bare)
	if path, ok := cachedAvatarPath(bare); ok {
		t.Errorf("cachedAvatarPath = %q after removal", path)
	}
}

func TestStoreAvatarRejectsUnsupportedType(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := storeAvatar("me@example.com", []byte("webp bytes"), "image/webp"); err == nil {
		t.Error("storeAvatar accepted an unsupported media type")
	}
}

func TestHumanBytes(t *testing.T) {
	tests := []struct {
		in   int
		want string
	}{
		{0, "0 bytes"},
		{512, "512 bytes"},
		{2048, "2 KB"},
		{1 << 20, "1.0 MB"},
		{3 << 19, "1.5 MB"},
	}
	for _, tt := range tests {
		if got := humanBytes(tt.in); got != tt.want {
			t.Errorf("humanBytes(%d) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// ui can't import xmpp, so the limit the avatar preview refuses oversized
// files against is a mirror of the wire limit. This is the only place that
// sees both.
func TestAvatarMaxBytesMatchesTheWireLimit(t *testing.T) {
	if ui.AvatarMaxBytes != xmpp.AvatarMaxBytes {
		t.Errorf("ui.AvatarMaxBytes = %d, want xmpp.AvatarMaxBytes (%d)", ui.AvatarMaxBytes, xmpp.AvatarMaxBytes)
	}
}

// staleAvatarFiles picks the avatars of JIDs no account has any more, and
// leaves the kept ones, other extensions of them, and temp files alone.
func TestStaleAvatarFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"bob@x.png", "me@x.jpg", "gone@x.png", "gone@x.jpg", ".avatar-123", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := staleAvatarFiles(dir, map[string]bool{"bob@x": true, "me@x": true})
	slices.Sort(got)
	if want := []string{"gone@x.jpg", "gone@x.png"}; !slices.Equal(got, want) {
		t.Fatalf("stale = %v, want %v", got, want)
	}
}

// A JPEG avatar is published as PNG, which every avatar must be in.
func TestJPEGToPNG(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 5, 3)), nil); err != nil {
		t.Fatal(err)
	}
	out, w, h, err := publishablePNG(buf.Bytes(), "jpeg", avatarPublishBytes)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || format != "png" || cfg.Width != 5 || cfg.Height != 3 || w != 5 || h != 3 {
		t.Errorf("converted = %s %dx%d (said %dx%d), err %v; want png 5x3", format, cfg.Width, cfg.Height, w, h, err)
	}
}

// A large photo is scaled down until it fits in one small stanza, keeping
// its aspect ratio; a small PNG is published as it is.
func TestPublishablePNGShrinks(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range src.Pix {
		src.Pix[i] = byte(rng.Uint32())
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	out, w, h, err := publishablePNG(buf.Bytes(), "png", avatarPublishBytes)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) > avatarPublishBytes {
		t.Errorf("published %d bytes, over %d", len(out), avatarPublishBytes)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(out))
	if err != nil || cfg.Width != w || cfg.Height != h || w > avatarMaxSide || w*2 != h*3 {
		t.Errorf("published %dx%d (said %dx%d), err %v; want 3:2 within %d", cfg.Width, cfg.Height, w, h, err, avatarMaxSide)
	}

	// A server taking smaller stanzas gets a smaller one.
	const budget = 12 << 10
	if out, _, _, err := publishablePNG(buf.Bytes(), "png", budget); err != nil || len(out) > budget {
		t.Errorf("with a %d budget: %d bytes, err %v", budget, len(out), err)
	}

	buf.Reset()
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 64, 64))); err != nil {
		t.Fatal(err)
	}
	small, _, _, err := publishablePNG(buf.Bytes(), "png", avatarPublishBytes)
	if err != nil || !bytes.Equal(small, buf.Bytes()) {
		t.Errorf("small PNG not kept as it is (err %v)", err)
	}
}

// TestPickAvatar: a contact's GIF is taken over the PNG beside it, and a
// format we can show over one we can't.
func TestPickAvatar(t *testing.T) {
	png := xmpp.AvatarInfo{ID: "p", Type: "image/png"}
	gif := xmpp.AvatarInfo{ID: "g", Type: "image/gif"}
	webp := xmpp.AvatarInfo{ID: "w", Type: "image/webp"}
	for _, tc := range []struct {
		infos []xmpp.AvatarInfo
		want  string
	}{{nil, ""}, {[]xmpp.AvatarInfo{webp}, ""}, {[]xmpp.AvatarInfo{png, gif}, "g"}, {[]xmpp.AvatarInfo{webp, png}, "p"}} {
		got, ok := pickAvatar(tc.infos, true)
		if got.ID != tc.want || ok != (tc.want != "") {
			t.Errorf("pickAvatar(%v) = %q, %v; want %q", tc.infos, got.ID, ok, tc.want)
		}
	}
}

// TestPickAvatarOverHTTP: a rendition hosted over HTTP is taken only when
// allowed and none is in the data node.
func TestPickAvatarOverHTTP(t *testing.T) {
	png := xmpp.AvatarInfo{ID: "p", Type: "image/png"}
	webGIF := xmpp.AvatarInfo{ID: "h", Type: "image/gif", URL: "https://example.org/a.gif"}
	if got, _ := pickAvatar([]xmpp.AvatarInfo{webGIF, png}, true); got.ID != "p" {
		t.Errorf("with one in the data node: %q", got.ID)
	}
	if got, ok := pickAvatar([]xmpp.AvatarInfo{webGIF}, false); ok {
		t.Errorf("over HTTP, not allowed: %q", got.ID)
	}
	if got, _ := pickAvatar([]xmpp.AvatarInfo{webGIF}, true); got.ID != "h" {
		t.Errorf("over HTTP, allowed: %q", got.ID)
	}
}

// TestNoteVCardPhoto: only a vCard photo hash not seen from a contact
// before means fetching their avatar again.
func TestNoteVCardPhoto(t *testing.T) {
	var s accountSession
	for i, tc := range []struct {
		hash string
		new  bool
	}{{"aa", true}, {"aa", false}, {"", true}, {"", false}, {"bb", true}} {
		if got := s.noteVCardPhoto("bob@example.test", tc.hash); got != tc.new {
			t.Errorf("%d: noteVCardPhoto(%q) = %v, want %v", i, tc.hash, got, tc.new)
		}
	}
	if hash, known := s.vcardPhoto("bob@example.test"); hash != "bb" || !known {
		t.Errorf("vcardPhoto = %q, %v", hash, known)
	}
	if _, known := s.vcardPhoto("carol@example.test"); known {
		t.Error("a contact who never said has a known vCard photo")
	}
}
