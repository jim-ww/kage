package ui

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/srwiley/rasterx"
	"golang.org/x/image/math/fixed"
)

// withMediaCache points the attachment cache at a fresh dir and forgets
// every preview, for the duration of t.
func withMediaCache(t *testing.T) {
	t.Helper()
	old := AttachmentsDir
	AttachmentsDir = t.TempDir()
	reset := func() {
		mediaThumbMu.Lock()
		mediaThumbs, mediaThumbPending, mediaThumbQueue = map[string]mediaThumb{}, map[string]bool{}, nil
		clear(mediaBlockCache)
		mediaThumbMu.Unlock()
	}
	reset()
	t.Cleanup(func() { AttachmentsDir = old; reset() })
}

func writeMediaPNG(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: uint8(x * 255 / w), G: 80, B: uint8(y * 255 / h), A: 255})
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := encodePNG(f, img); err != nil {
		t.Fatal(err)
	}
}

// TestMediaPreviewDrawsCachedImageOnceDecoded: an image attachment in the
// cache is decoded off the UI goroutine and drawn under its name once that
// lands, growing the row by the picture's height.
func TestMediaPreviewDrawsCachedImageOnceDecoded(t *testing.T) {
	withMediaCache(t)
	const url = "https://upload.example.test/cat.png"
	writeMediaPNG(t, attachmentLocalPath(url, "bob@example.test"), 64, 64)

	m := newTestModelWithMessages([]Message{{ID: "a", Content: url, Attachments: []string{url}}}, &stubDaemon{})
	before := len(m.viewportLines)
	if strings.Contains(strings.Join(m.viewportLines, "\n"), upperHalfBlock) {
		t.Fatal("preview drawn before it was decoded")
	}

	cmd := takeMediaThumbRequests()
	if cmd == nil {
		t.Fatal("render didn't queue the cached image for decoding")
	}
	msg, ok := cmd().(mediaThumbMsg)
	if !ok || msg.thumb.failed {
		t.Fatalf("decode result = %#v", msg)
	}
	next, _ := m.Update(msg)
	m = next.(Model)

	if !strings.Contains(strings.Join(m.viewportLines, "\n"), upperHalfBlock) {
		t.Fatal("decoded preview not drawn")
	}
	// Square picture: 20 columns, 10 rows, the first in place of the name.
	if got := len(m.viewportLines) - before; got != DefaultMediaPreviewHeight-1 {
		t.Fatalf("row grew by %d lines, want %d", got, DefaultMediaPreviewHeight-1)
	}
	if takeMediaThumbRequests() != nil {
		t.Fatal("decoded image queued again")
	}
}

// TestMediaPreviewSkipsNonMedia: only images and videos are previewed, or
// auto-downloaded for it.
func TestMediaPreviewSkipsNonMedia(t *testing.T) {
	withMediaCache(t)
	const doc = "https://upload.example.test/report.pdf"
	writeMediaPNG(t, attachmentLocalPath(doc, "bob@example.test"), 8, 8)
	msgs := []Message{
		{ID: "a", Content: doc, Attachments: []string{doc}},
		{ID: "b", Content: "https://upload.example.test/notes.txt", Attachments: []string{"https://upload.example.test/notes.txt"}},
	}
	_ = newTestModelWithMessages(msgs, &stubDaemon{})
	if takeMediaThumbRequests() != nil {
		t.Fatal("queued work for a non-media attachment")
	}
}

// TestMediaPreviewDisabled: the config switch turns previews off.
func TestMediaPreviewDisabled(t *testing.T) {
	withMediaCache(t)
	const url = "https://upload.example.test/cat.png"
	writeMediaPNG(t, attachmentLocalPath(url, "bob@example.test"), 16, 16)
	m := newTestModelWithMessages(nil, &stubDaemon{})
	setMediaPreviewsEnabled(false) // what New does for MediaPreviewsDisabled
	t.Cleanup(func() { setMediaPreviewsEnabled(true) })
	m.accounts[0].Messages[0] = []Message{{ID: "a", Content: url, Attachments: []string{url}}}
	m.refreshViewport()
	if takeMediaThumbRequests() != nil {
		t.Fatal("previews disabled, yet a decode was queued")
	}
}

// TestMediaPreviewUndecodable: a broken file just shows no picture, and
// isn't retried on every render.
func TestMediaPreviewUndecodable(t *testing.T) {
	withMediaCache(t)
	const url = "https://upload.example.test/broken.png"
	path := attachmentLocalPath(url, "bob@example.test")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a png"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newTestModelWithMessages([]Message{{ID: "a", Content: url, Attachments: []string{url}}}, &stubDaemon{})
	msg := takeMediaThumbRequests()().(mediaThumbMsg)
	if !msg.thumb.failed {
		t.Fatal("broken file decoded")
	}
	next, _ := m.Update(msg)
	m = next.(Model)
	m.refreshViewport()
	if takeMediaThumbRequests() != nil {
		t.Fatal("failed decode retried on render")
	}
}

// TestMediaPreviewVideoFrame: a cached video's preview is a frame ffmpeg
// pulls from it, at the video's aspect ratio - including one too short to
// seek a second into.
func TestMediaPreviewVideoFrame(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skipf("no ffmpeg: %v", err)
	}
	for _, duration := range []string{"2", "0.2"} {
		t.Run(duration+"s", func(t *testing.T) {
			withMediaCache(t)
			const url = "https://upload.example.test/clip.mp4"
			path := attachmentLocalPath(url, "bob@example.test")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin",
				"-f", "lavfi", "-i", "testsrc=size=320x180:rate=10:duration="+duration,
				"-pix_fmt", "yuv420p", path).CombinedOutput()
			if err != nil {
				t.Skipf("ffmpeg can't make a test clip: %v: %s", err, out)
			}
			m := newTestModelWithMessages([]Message{{ID: "a", Content: url, Attachments: []string{url}}}, &stubDaemon{})
			msg := takeMediaThumbRequests()().(mediaThumbMsg)
			if msg.thumb.failed {
				t.Fatal("no frame from the video")
			}
			if d := msg.thumb.width*9 - msg.thumb.height*16; d < -16 || d > 16 {
				t.Fatalf("frame is %d×%d, not the video's 16:9", msg.thumb.width, msg.thumb.height)
			}
			next, _ := m.Update(msg)
			if !strings.Contains(strings.Join(next.(Model).viewportLines, "\n"), upperHalfBlock) {
				t.Fatal("video preview not drawn")
			}
		})
	}
}

// TestMediaPreviewHeightSetting: media_preview_height caps the picture.
func TestMediaPreviewHeightSetting(t *testing.T) {
	withMediaCache(t)
	const url = "https://upload.example.test/cat.png"
	writeMediaPNG(t, attachmentLocalPath(url, "bob@example.test"), 128, 64)
	m := newTestModelWithMessages(nil, &stubDaemon{})
	setMediaPreviewHeight(4)
	t.Cleanup(func() { setMediaPreviewHeight(0) })
	before := len(m.viewportLines)
	m.accounts[0].Messages[0] = []Message{{ID: "a", Content: url, Attachments: []string{url}}}
	m.refreshViewport()
	withoutPicture := len(m.viewportLines)
	next, _ := m.Update(takeMediaThumbRequests()().(mediaThumbMsg))
	m = next.(Model)
	// 4 rows, the first in place of the name.
	if got := len(m.viewportLines) - withoutPicture; got != 3 {
		t.Fatalf("row grew by %d lines, want 3 (before=%d)", got, before)
	}
}

// TestMediaPreviewNames: by default a previewed attachment is its picture
// alone, and one without a preview keeps its name;
// media_preview_names_shown keeps both.
func TestMediaPreviewNames(t *testing.T) {
	withMediaCache(t)
	const shown, missing = "https://upload.example.test/cat.png", "https://upload.example.test/dog.png"
	writeMediaPNG(t, attachmentLocalPath(shown, "bob@example.test"), 32, 32)
	m := newTestModelWithMessages(nil, &stubDaemon{})
	m.accounts[0].Messages[0] = []Message{
		{ID: "a", Content: shown, Attachments: []string{shown}},
		{ID: "b", Content: missing, Attachments: []string{missing}},
	}
	m.refreshViewport()
	if view := plainText(strings.Join(m.viewportLines, "\n")); !strings.Contains(view, "cat.png") {
		t.Fatalf("name hidden before its preview is drawn:\n%s", view)
	}
	next, _ := m.Update(takeMediaThumbRequests()().(mediaThumbMsg))
	view := plainText(strings.Join(next.(Model).viewportLines, "\n"))
	if strings.Contains(view, "cat.png") || !strings.Contains(view, upperHalfBlock) {
		t.Fatalf("previewed attachment still named, or not drawn:\n%s", view)
	}
	if !strings.Contains(view, "dog.png") {
		t.Fatalf("attachment without a preview lost its name:\n%s", view)
	}
	// The picture starts on the sender's line, not under an empty one.
	if lines := next.(Model).viewportLines; len(lines) < 2 || !strings.Contains(lines[1], upperHalfBlock) {
		t.Fatalf("picture doesn't start on the header line:\n%s", view)
	}

	m = next.(Model)
	mediaPreviewNamesShown.Store(true) // what New does for MediaPreviewNamesShown
	t.Cleanup(func() { mediaPreviewNamesShown.Store(false) })
	m.refreshViewport()
	if view := plainText(strings.Join(m.viewportLines, "\n")); !strings.Contains(view, "cat.png") || !strings.Contains(view, upperHalfBlock) {
		t.Fatalf("media_preview_names_shown lost the name or the picture:\n%s", view)
	}
}

// TestMediaPreviewKeepsChatAtBottom: a chat opened at its newest message
// stays there when a picture decoded after the open grows it.
func TestMediaPreviewKeepsChatAtBottom(t *testing.T) {
	withMediaCache(t)
	const url = "https://upload.example.test/cat.png"
	writeMediaPNG(t, attachmentLocalPath(url, "bob@example.test"), 64, 64)
	msgs := make([]Message, 0, 40)
	for i := range 39 {
		msgs = append(msgs, Message{ID: fmt.Sprint(i), Content: fmt.Sprint("line ", i)})
	}
	msgs = append(msgs, Message{ID: "pic", Content: url, Attachments: []string{url}})
	m := newTestModelWithMessages(msgs, &stubDaemon{})
	m.viewport.SetHeight(10)
	m.viewport.GotoBottom()
	next, _ := m.Update(takeMediaThumbRequests()().(mediaThumbMsg))
	m = next.(Model)
	if !strings.Contains(strings.Join(m.viewportLines, "\n"), upperHalfBlock) {
		t.Fatal("preview not drawn")
	}
	if !m.viewport.AtBottom() {
		t.Fatalf("left at offset %d of %d lines, not at the bottom", m.viewport.YOffset(), m.viewport.TotalLineCount())
	}
}

// TestMediaPreviewLargePhoto: a photo past the in-process pixel cap is
// still previewed, through ffmpeg.
func TestMediaPreviewLargePhoto(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skipf("no ffmpeg: %v", err)
	}
	withMediaCache(t)
	const url = "https://upload.example.test/photo.jpg"
	path := attachmentLocalPath(url, "bob@example.test")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-nostdin",
		"-f", "lavfi", "-i", "testsrc=size=6000x4000", "-frames:v", "1", path).CombinedOutput()
	if err != nil {
		t.Skipf("ffmpeg can't make a test photo: %v: %s", err, out)
	}
	if _, err := decodeMediaThumb(path); err == nil {
		t.Fatal("photo is under the pixel cap, test proves nothing")
	}
	m := newTestModelWithMessages([]Message{{ID: "a", Content: url, Attachments: []string{url}}}, &stubDaemon{})
	msg := takeMediaThumbRequests()().(mediaThumbMsg)
	if msg.thumb.failed {
		t.Fatal("large photo not previewed")
	}
	next, _ := m.Update(msg)
	if !strings.Contains(strings.Join(next.(Model).viewportLines, "\n"), upperHalfBlock) {
		t.Fatal("large photo preview not drawn")
	}
}

// TestMediaPreviewSVG: an SVG is rasterized in process at its viewBox's
// aspect ratio, and one the parser can't read just has no preview.
func TestMediaPreviewSVG(t *testing.T) {
	withMediaCache(t)
	const url = "https://upload.example.test/logo.svg"
	path := attachmentLocalPath(url, "bob@example.test")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 100"><rect width="100" height="100" fill="red"/></svg>`
	if err := os.WriteFile(path, []byte(svg), 0o644); err != nil {
		t.Fatal(err)
	}
	m := newTestModelWithMessages([]Message{{ID: "a", Content: url, Attachments: []string{url}}}, &stubDaemon{})
	msg := takeMediaThumbRequests()().(mediaThumbMsg)
	if msg.thumb.failed || msg.thumb.width != 200 || msg.thumb.height != 100 {
		t.Fatalf("decode result = %#v", msg.thumb)
	}
	r, g, b, _ := msg.thumb.img.At(1, 1).RGBA()
	if r>>8 < 200 || g>>8 > 50 || b>>8 > 50 {
		t.Fatalf("left half isn't the red rect: %d,%d,%d", r>>8, g>>8, b>>8)
	}
	next, _ := m.Update(msg)
	m = next.(Model)
	if !strings.Contains(strings.Join(m.viewportLines, "\n"), upperHalfBlock) {
		t.Fatal("SVG preview not drawn")
	}

	if err := os.WriteFile(path, []byte("<svg"), 0o644); err != nil {
		t.Fatal(err)
	}
	if thumb, err := svgThumb(path); err == nil {
		t.Fatalf("broken SVG decoded: %#v", thumb)
	}
}

// TestMediaPreviewSVGHostile: an SVG made to exhaust the stack, the memory or
// the CPU, as a peer can send, has no preview. A failure of the first two
// takes the test binary down, as it would the TUI.
func TestMediaPreviewSVGHostile(t *testing.T) {
	const head = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">`
	doubling := `<g id="d0"><path d="M0 0h1"/></g>`
	for i := range 30 {
		doubling += fmt.Sprintf(`<g id="d%d"><use href="#d%d"/><use href="#d%d"/></g>`, i+1, i, i)
	}
	for name, body := range map[string]string{
		"use of itself":             `<defs><g id="a"><use href="#a"/></g></defs><use href="#a"/>`,
		"uses in a circle":          `<defs><g id="a"><use href="#b"/></g><g id="b"><use href="#a"/></g></defs><use href="#a"/>`,
		"circle with no id":         `<defs><g><use href="#"/></g></defs><use href="#"/>`,
		"circle closed later":       `<defs><g id="a"><use href="#b"/></g></defs><defs><g id="b"><use href="#a"/></g></defs><use href="#a"/>`,
		"circle used in a gradient": `<defs><g id="a"><use href="#a"/></g><g id="b"/><linearGradient><use href="#a"/></linearGradient></defs>`,
		"uses that double":          `<defs>` + doubling + `</defs><use href="#d30"/>`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := renderSVG([]byte(head+body+`</svg>`), time.Now().Add(time.Minute))
			if !errors.Is(err, errSVGUses) {
				t.Fatalf("err = %v, want %v", err, errSVGUses)
			}
		})
	}
}

// TestMediaPreviewSVGUses: uses that end, in definitions too, are drawn.
func TestMediaPreviewSVGUses(t *testing.T) {
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10">
		<defs><rect id="r" width="10" height="10" fill="red"/><g id="g"><use xlink:href="#r"/></g></defs>
		<use xlink:href="#g"/></svg>`
	thumb, err := renderSVG([]byte(svg), time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, _, _ := thumb.img.At(1, 1).RGBA(); r>>8 < 200 || g>>8 > 50 {
		t.Fatalf("the used rect isn't drawn: %d,%d", r>>8, g>>8)
	}
}

// TestMediaPreviewSVGDeadline: neither parsing nor drawing goes on past the
// deadline.
func TestMediaPreviewSVGDeadline(t *testing.T) {
	past := time.Now().Add(-time.Second)
	if _, err := renderSVG([]byte(`<svg viewBox="0 0 1 1"/>`), past); !errors.Is(err, errSVGTimeout) {
		t.Errorf("parsing: err = %v, want %v", err, errSVGTimeout)
	}
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	s := deadlineScanner{rasterx.NewScannerGV(1, 1, img, img.Bounds()), past}
	for name, call := range map[string]func(){"Line": func() { s.Line(fixed.Point26_6{}) }, "Draw": s.Draw} {
		func() {
			defer func() {
				if r := recover(); r != errSVGTimeout {
					t.Errorf("%s: recovered %v, want %v", name, r, errSVGTimeout)
				}
			}()
			call()
		}()
	}
}

// TestMediaPreviewSVGDash: a dash offset is cut to the same place in the
// pattern, and a pattern that can't be walked cheaply is drawn solid.
func TestMediaPreviewSVGDash(t *testing.T) {
	for _, tc := range []struct {
		name       string
		dash       []float64
		offset     float64
		wantDashes int
		wantOffset float64
	}{
		{"as it is", []float64{2, 1}, 1, 2, 1},
		{"none", nil, 5, 0, 0},
		{"far", []float64{2, 1}, 6e6 + 1, 2, 1},
		{"far, odd", []float64{1}, 1e6 + 1, 1, 1},
		{"back", []float64{2, 1}, -1, 2, -1},
		{"rounded to nothing", []float64{0.001, 0.001}, 1e6, 0, 0},
		{"not numbers", []float64{math.NaN(), math.NaN()}, 1e6, 0, 0},
		{"too many", make([]float64, svgMaxDashes+1), 0, 0, 0},
	} {
		dash, offset := boundedDash(tc.dash, tc.offset)
		if len(dash) != tc.wantDashes || offset != tc.wantOffset {
			t.Errorf("%s: %d dashes from %v, want %d from %v", tc.name, len(dash), offset, tc.wantDashes, tc.wantOffset)
		}
	}
}

// TestPreviewsTrimmed: past the limit, a chat switch drops the decoded
// previews, but not the avatars, which have their own.
func TestPreviewsTrimmed(t *testing.T) {
	mediaThumbMu.Lock()
	old := mediaThumbs
	mediaThumbs = map[string]mediaThumb{avatarThumbPrefix + "a": {}, "p": {}}
	mediaThumbMu.Unlock()
	t.Cleanup(func() {
		mediaThumbMu.Lock()
		mediaThumbs = old
		mediaThumbMu.Unlock()
	})
	trimPreviews()
	if len(mediaThumbs) != 2 {
		t.Fatal("dropped under the limit")
	}
	for i := range mediaThumbsKept {
		mediaThumbs[strconv.Itoa(i)] = mediaThumb{}
	}
	trimPreviews()
	if _, ok := mediaThumbs[avatarThumbPrefix+"a"]; len(mediaThumbs) != 1 || !ok {
		t.Errorf("%d previews left", len(mediaThumbs))
	}
}
