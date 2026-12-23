package ui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing")

// goldenImage is a fixed picture: a gradient with a disc, so averaging and
// half-block colours are exercised.
func goldenImage(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	cx, cy, r := w/2, h/2, min(w, h)/3
	for y := range h {
		for x := range w {
			c := color.RGBA{R: uint8(x * 255 / max(1, w-1)), G: uint8(y * 255 / max(1, h-1)), B: 128, A: 255}
			if (x-cx)*(x-cx)+(y-cy)*(y-cy) < r*r {
				c = color.RGBA{R: 250, G: 220, B: 40, A: 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

// resetRenderGlobals empties the package-level caches renders read, so no
// scenario sees another's pictures.
func resetRenderGlobals(t testing.TB) {
	t.Helper()
	ClearAvatarImages()
	mediaThumbMu.Lock()
	mediaThumbs = map[string]mediaThumb{}
	mediaThumbPending = map[string]bool{}
	mediaThumbQueue = nil
	mediaBlockCache = map[mediaBlockKey]string{}
	mediaThumbMu.Unlock()
	linkPreviewMu.Lock()
	linkPreviews = map[string]linkPagePreview{}
	linkPreviewPending = map[string]bool{}
	linkPreviewQueue = nil
	linkPreviewMu.Unlock()
	old := AttachmentsDir
	AttachmentsDir = filepath.Join(goldenHome, ".cache", "attachments")
	t.Cleanup(func() { AttachmentsDir = old })
}

// downloaded puts img where target's download is kept for jid's chat.
func downloaded(t testing.TB, target, jid string, img image.Image) {
	t.Helper()
	path := attachmentLocalPath(target, jid)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// linkPreviewed records a fetched card for link.
func linkPreviewed(link, site, title, desc string, img image.Image) {
	p := linkPagePreview{site: site, title: title, description: desc}
	if img != nil {
		b := img.Bounds()
		p.thumb = mediaThumb{img: img, width: b.Dx(), height: b.Dy()}
	}
	applyLinkPreview(linkPreviewMsg{link: link, preview: p})
}

// settleRender runs the decodes and fetches a render queued, as the
// Update after it would, until a render queues none.
func (d *driver) settleRender() {
	d.t.Helper()
	for range 5 {
		_ = d.m.View()
		cmd := takeMediaThumbRequests()
		if cmd == nil {
			return
		}
		d.budget = 500
		d.run(cmd)
	}
}

