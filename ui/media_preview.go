package ui

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Media previews: a message's image or video attachment drawn under its
// name in the same half-block cells as avatars (renderImageBlocks). PNG,
// JPEG and GIF are decoded in process; a video's frame, and the image
// formats the standard library can't read, come from ffmpeg (already on
// PATH for calls), and without it those just get no preview. SVG is
// rasterized in process: ffmpeg is commonly built without librsvg.
//
// Only an attachment in the local cache (attachmentLocalPath) is previewed:
// an own upload, one opened or saved, one the daemon auto-downloaded on
// arrival, or one fetched from the message menu (see media_download.go).
// Rendering never fetches: it covers every loaded message, and downloading
// a peer's upload tells its host that it was looked at.

// mediaPreviewsOn gates the previews; see DisplayOptions.MediaPreviewsDisabled.
var mediaPreviewsOn atomic.Bool

func init() { mediaPreviewsOn.Store(true) }

func setMediaPreviewsEnabled(on bool) { mediaPreviewsOn.Store(on) }

// mediaPreviewNamesShown keeps an attachment's name line while its preview
// is drawn; see DisplayOptions.MediaPreviewNamesShown.
var mediaPreviewNamesShown atomic.Bool

// DefaultMediaPreviewHeight is a preview's height cap in rows: big enough
// to tell what the picture is, small enough that a chat of photos stays a
// chat. Also its resolution, a cell being two pixels tall.
const DefaultMediaPreviewHeight = 10

var mediaPreviewRows atomic.Int32

func init() { mediaPreviewRows.Store(DefaultMediaPreviewHeight) }

// setMediaPreviewHeight applies DisplayOptions.MediaPreviewHeight; <= 0 is
// the default.
func setMediaPreviewHeight(rows int) {
	if rows <= 0 {
		rows = DefaultMediaPreviewHeight
	}
	mediaPreviewRows.Store(int32(rows))
}

// mediaPreviewMaxSize is the box a preview fits in: the configured height,
// and four times that wide, a 2:1 picture's width at that height.
func mediaPreviewMaxSize() (cols, rows int) {
	rows = int(mediaPreviewRows.Load())
	return 4 * rows, rows
}

// mediaThumbEdge is what a decoded image is downscaled to before it's
// kept: the widest preview, and twice its rows in pixels, is all one ever
// samples.
func mediaThumbEdge() int {
	if sixelOn.Load() {
		return sixelThumbEdge()
	}
	cols, rows := mediaPreviewMaxSize()
	return max(cols, 2*rows)
}

// mediaThumb is one cached file's decoded preview, or that it has none.
type mediaThumb struct {
	img           image.Image
	width, height int // source dimensions, for the aspect ratio
	failed        bool
	used          uint64 // previewGen when last looked up
}

// mediaThumbs holds decoded previews by local path. Written only from
// Update (applyMediaThumb), so a row's height can't change between a full
// render and a refreshViewportSelection splice of it; renderers only read,
// and queue what's missing for Update to decode.
var (
	mediaThumbMu      sync.Mutex
	mediaThumbs       = map[string]mediaThumb{}
	mediaThumbPending = map[string]bool{}
	mediaThumbQueue   []string
	// mediaBlockCache is each rendered preview, by path and size: every
	// loaded message is rendered on a refresh, not only those on screen.
	mediaBlockCache = map[mediaBlockKey]string{}
)

type mediaBlockKey struct {
	path       string
	cols, rows int
}

// mediaBlockCacheLimit caps mediaBlockCache; past it it's cleared.
const mediaBlockCacheLimit = 256

// mediaKind is how a file's preview is made.
type mediaKind int

const (
	mediaNone   mediaKind = iota
	mediaImage            // decoded in process
	mediaFFmpeg           // an image format the standard library lacks
	mediaSVG              // rasterized in process
	mediaVideo            // one frame, through ffmpeg
)

func previewKind(name string) mediaKind {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return mediaImage
	case ".webp", ".bmp":
		return mediaFFmpeg
	case ".svg":
		return mediaSVG
	case ".mp4", ".mkv", ".webm", ".mov", ".avi", ".m4v":
		return mediaVideo
	}
	return mediaNone
}

// lookupMediaThumb returns path's preview, queueing it for decoding when it
// hasn't been tried; see takeMediaThumbRequests.
func lookupMediaThumb(path string) (mediaThumb, bool) {
	mediaThumbMu.Lock()
	defer mediaThumbMu.Unlock()
	if t, ok := mediaThumbs[path]; ok {
		t.used = previewGen.Load()
		mediaThumbs[path] = t
		return t, true
	}
	if !mediaThumbPending[path] {
		mediaThumbPending[path] = true
		mediaThumbQueue = append(mediaThumbQueue, path)
	}
	return mediaThumb{}, false
}

// takeMediaThumbRequests drains what renders found missing, as one decode
// or link fetch command each.
func takeMediaThumbRequests() Cmd {
	mediaThumbMu.Lock()
	queue := mediaThumbQueue
	mediaThumbQueue = nil
	mediaThumbMu.Unlock()
	cmds := takeLinkPreviewRequests()
	for _, path := range queue {
		cmds = append(cmds, decodeMediaThumbCmd(path))
	}
	if len(cmds) == 0 {
		return nil
	}
	return Batch(cmds...)
}

// mediaThumbMsg is a finished decode, applied by applyMediaThumb.
type mediaThumbMsg struct {
	path  string
	thumb mediaThumb
}

// mediaDecodeSlots bounds concurrent decodes: opening a chat of photos
// asks for all of them at once.
var mediaDecodeSlots = make(chan struct{}, 2)

func decodeMediaThumbCmd(path string) Cmd {
	return func() Msg {
		mediaDecodeSlots <- struct{}{}
		defer func() { <-mediaDecodeSlots }()
		var thumb mediaThumb
		var err error
		avatarFile, isAvatar := strings.CutPrefix(path, avatarThumbPrefix)
		switch kind := previewKind(path); {
		case isAvatar:
			thumb, err = decodeMediaThumb(avatarFile)
		case kind == mediaImage:
			// ffmpeg takes what the standard library refuses: a photo
			// past the pixel cap, or a JPEG it can't parse.
			if thumb, err = decodeMediaThumb(path); err != nil {
				thumb, err = ffmpegThumb(path, false)
			}
		case kind == mediaFFmpeg:
			thumb, err = ffmpegThumb(path, false)
		case kind == mediaSVG:
			thumb, err = svgThumb(path)
		case kind == mediaVideo:
			thumb, err = ffmpegThumb(path, true)
		default:
			err = fmt.Errorf("no preview for %s", filepath.Ext(path))
		}
		if err != nil {
			return mediaThumbMsg{path: path, thumb: mediaThumb{failed: true}}
		}
		return mediaThumbMsg{path: path, thumb: thumb}
	}
}

// decodeMediaThumb decodes path downscaled, refusing from its header alone
// what would be too costly to decode (see avatarPreviewMaxPixels).
func decodeMediaThumb(path string) (mediaThumb, error) {
	f, err := os.Open(path)
	if err != nil {
		return mediaThumb{}, err
	}
	defer f.Close()
	img, cfg, err := decodeImage(f)
	if err != nil {
		return mediaThumb{}, err
	}
	return mediaThumb{img: downscale(img, mediaThumbEdge()), width: cfg.Width, height: cfg.Height}, nil
}

// ffmpegTimeout bounds one ffmpeg run: a file that takes longer isn't
// worth the wait for a thumbnail.
const ffmpegTimeout = 10 * time.Second

// ffmpegThumb has ffmpeg decode path to one PNG frame, already downscaled.
// A video's is taken a second in, past a fade from black, or its first
// frame when it's shorter than that.
func ffmpegThumb(path string, video bool) (mediaThumb, error) {
	frame := func(seek bool) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), ffmpegTimeout)
		defer cancel()
		args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
		if seek {
			args = append(args, "-ss", "1")
		}
		args = append(args, "-i", path, "-frames:v", "1",
			"-vf", fmt.Sprintf("scale='min(%d,iw)':-1", mediaThumbEdge()*2),
			"-f", "image2pipe", "-c:v", "png", "-")
		cmd := exec.CommandContext(ctx, "ffmpeg", args...)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return nil, err
		}
		return out.Bytes(), nil
	}
	data, err := frame(video)
	if video && (err != nil || len(data) == 0) {
		data, err = frame(false)
	}
	if err != nil {
		return mediaThumb{}, err
	}
	if len(data) == 0 {
		return mediaThumb{}, fmt.Errorf("ffmpeg gave no frame for %s", filepath.Base(path))
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return mediaThumb{}, err
	}
	b := img.Bounds()
	return mediaThumb{img: downscale(img, mediaThumbEdge()), width: b.Dx(), height: b.Dy()}, nil
}

// applyMediaThumb stores a finished decode; true when it's a picture the
// chat should be redrawn for.
func applyMediaThumb(msg mediaThumbMsg) bool {
	mediaThumbMu.Lock()
	defer mediaThumbMu.Unlock()
	delete(mediaThumbPending, msg.path)
	mediaThumbs[msg.path] = msg.thumb
	return !msg.thumb.failed
}

// previewBytesKept bounds the decoded previews kept, of files and of links
// each, not counting those shown.
const previewBytesKept = 64 << 20

// previewGen counts the chat's renders. Each looks up every preview of the
// messages loaded, so one last used in an earlier render isn't shown.
var previewGen atomic.Uint64

// bytes is about what t takes in memory.
func (t mediaThumb) bytes() int {
	const entry = 256
	if t.img == nil {
		return entry
	}
	b := t.img.Bounds()
	return entry + 4*b.Dx()*b.Dy()
}

// trimPreviews drops the previews longest unused past previewBytesKept,
// with their pictures. For right after a render: one the chat shows is
// never dropped, as its row's height would change.
func trimPreviews() {
	mediaThumbMu.Lock()
	gone := trimUnused(mediaThumbs, func(path string, t mediaThumb) (uint64, int) {
		if strings.HasPrefix(path, avatarThumbPrefix) {
			return previewGen.Load(), 0 // limited by requestAvatarFile
		}
		return t.used, t.bytes()
	})
	mediaThumbMu.Unlock()
	for _, path := range gone {
		forgetPictures(path, gifMarkKey(path))
	}
	linkPreviewMu.Lock()
	gone = trimUnused(linkPreviews, func(_ string, p linkPagePreview) (uint64, int) {
		return p.thumb.used, p.thumb.bytes() + len(p.site) + len(p.title) + len(p.description)
	})
	linkPreviewMu.Unlock()
	for _, link := range gone {
		forgetPictures(linkMarkKey(link))
	}
}

// forgetPictures drops what was drawn of the pictures named by keys, in
// pixels and in half-blocks.
func forgetPictures(keys ...string) {
	forgetImageMarks(keys...)
	mediaThumbMu.Lock()
	defer mediaThumbMu.Unlock()
	maps.DeleteFunc(mediaBlockCache, func(k mediaBlockKey, _ string) bool { return slices.Contains(keys, k.path) })
}

// trimUnused deletes from previews the ones longest unused until the rest
// take previewBytesKept at most, or are all used by the last render. stat
// is a preview's last use and size.
func trimUnused[P any](previews map[string]P, stat func(name string, p P) (used uint64, bytes int)) (gone []string) {
	type unused struct {
		name  string
		used  uint64
		bytes int
	}
	total := 0
	var candidates []unused
	for name, p := range previews {
		used, bytes := stat(name, p)
		total += bytes
		if used < previewGen.Load() {
			candidates = append(candidates, unused{name, used, bytes})
		}
	}
	if total <= previewBytesKept {
		return nil
	}
	slices.SortFunc(candidates, func(a, b unused) int { return cmp.Compare(a.used, b.used) })
	for _, c := range candidates {
		if total <= previewBytesKept {
			break
		}
		delete(previews, c.name)
		total -= c.bytes
		gone = append(gone, c.name)
	}
	return gone
}

// retryFailedMediaThumbs forgets every failed decode, for after a download
// lands: a render while it was still being written saw a truncated file.
func retryFailedMediaThumbs() {
	mediaThumbMu.Lock()
	defer mediaThumbMu.Unlock()
	for path, t := range mediaThumbs {
		if t.failed {
			delete(mediaThumbs, path)
		}
	}
}

// renderMediaPreview is target's preview at most maxCols wide, "" when
// there's none (yet): previews off, not an image or video, not cached,
// still decoding, or not decodable. On the selected message (selected), a
// GIF playing shows its current frame.
func renderMediaPreview(target, jid string, maxCols int, selected bool) string {
	if !mediaPreviewsOn.Load() || previewKind(attachmentDisplayName(target)) == mediaNone {
		return ""
	}
	path := attachmentLocalPath(target, jid)
	if path == "" {
		return ""
	}
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	thumb, ok := lookupMediaThumb(path)
	if !ok || thumb.failed || thumb.img == nil {
		return ""
	}
	if selected {
		if block, ok := renderGIFFrame(path, maxCols); ok {
			return block
		}
	}
	return renderThumbBlock(path, thumb, maxCols)
}

// renderThumbBlock draws thumb at most maxCols wide and the configured
// height, cached under key. "" when there's no room for it.
func renderThumbBlock(key string, thumb mediaThumb, maxCols int) string {
	boxCols, boxRows := mediaPreviewMaxSize()
	cols, rows := previewSize(thumb.width, thumb.height, min(maxCols, boxCols), boxRows)
	if cols <= 0 {
		return ""
	}
	cacheKey := mediaBlockKey{path: key, cols: cols, rows: rows}
	mediaThumbMu.Lock()
	block, ok := mediaBlockCache[cacheKey]
	mediaThumbMu.Unlock()
	if !ok {
		block = renderImageBlocks(thumb.img, cols, rows)
		mediaThumbMu.Lock()
		if len(mediaBlockCache) >= mediaBlockCacheLimit {
			clear(mediaBlockCache)
		}
		mediaBlockCache[cacheKey] = block
		mediaThumbMu.Unlock()
	}
	if sixelOn.Load() && block != "" {
		return imageMarker(key, thumb.img, cols, rows) + block
	}
	return block
}
