package ui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Animated GIFs in the chat play while their message is the selected one,
// and show their first frame otherwise: one animation at a time, where
// the user is looking. Only the selected message's frames are kept, and
// nothing plays while nobody's looking (idle, or the terminal without
// focus), as with avatars.

// gifFrameBudget bounds the bytes one GIF's frames take, decoded at the
// preview's size; a longer one plays its first frames, as many as fit.
const gifFrameBudget = 64 << 20

// gifMaxPixels bounds what decoding those frames takes meanwhile, at a byte
// a pixel: some 250 of them at 1920x1080.
const gifMaxPixels = 512 << 20

// gifAnim is a GIF's frames at the preview's size, and how long each is
// shown; the frame on screen follows the wall clock from start.
type gifAnim struct {
	path   string
	frames []image.Image
	delays []time.Duration
	total  time.Duration
	start  time.Time
	shown  int
	// drawn says its row shows it: a new one is drawn once over the still
	// preview, frame or no frame change.
	drawn         bool
	width, height int
	// blocks are the frames' half-blocks, by frame and size.
	blocks map[gifBlockKey]string
}

type gifBlockKey struct{ frame, cols, rows int }

var (
	gifMu sync.Mutex
	// gifPlaying is the selected message's GIF, decoded; nil for none.
	gifPlaying *gifAnim
	// gifDecoding is the path being decoded, "" for none; gifFailed the
	// paths that couldn't be, not tried again.
	gifDecoding string
	gifFailed   = map[string]bool{}
)

// gifFrameMsg is the tick showing the playing GIF's next frame.
type gifFrameMsg struct{}

// gifDecodedMsg is a decoded GIF, nil anim if it can't play.
type gifDecodedMsg struct {
	path string
	anim *gifAnim
}

// selectedGIF is the local file of the selected message's first animated
// GIF attachment there's a preview of; "" for none.
func (m Model) selectedGIF() (string, int) {
	if m.selectedView != viewChat || !mediaPreviewsOn.Load() {
		return "", -1
	}
	msgs := m.currentMessages()
	idx := m.selectedMsg
	if idx < 0 || idx >= len(msgs) || msgs[idx].Retracted {
		return "", -1
	}
	chat, _ := m.currentChat()
	for _, a := range msgs[idx].Attachments {
		if !strings.EqualFold(filepath.Ext(attachmentDisplayName(a)), ".gif") {
			continue
		}
		path := attachmentLocalPath(a, chat.Address)
		if path == "" {
			continue
		}
		if t, ok := peekMediaThumb(path); ok && !t.failed && t.img != nil {
			return path, idx
		}
	}
	return "", -1
}

// peekMediaThumb is path's decoded preview, without queueing it.
func peekMediaThumb(path string) (mediaThumb, bool) {
	mediaThumbMu.Lock()
	defer mediaThumbMu.Unlock()
	t, ok := mediaThumbs[path]
	return t, ok
}

// animateGIF plays the selected message's GIF: decodes it when it isn't
// yet, shows the frame due now (re-rendering its row) and keeps one tick
// pending while it plays. With no GIF selected, the frames are dropped.
func (m *Model) animateGIF() Cmd {
	path, idx := m.selectedGIF()
	gifMu.Lock()
	playing := gifPlaying
	if playing != nil && playing.path != path {
		gifPlaying, playing = nil, nil
	}
	if path == "" {
		gifMu.Unlock()
		return nil
	}
	if playing == nil {
		var cmd Cmd
		if gifDecoding == "" && !gifFailed[path] {
			gifDecoding = path
			cmd = decodeGIFCmd(path, mediaThumbEdge())
		}
		gifMu.Unlock()
		return cmd
	}
	if !m.focused || m.idle {
		gifMu.Unlock()
		return nil
	}
	now := time.Now()
	at := now.Sub(playing.start) % playing.total
	i := 0
	for ; at >= playing.delays[i]; i++ {
		at -= playing.delays[i]
	}
	changed := i != playing.shown || !playing.drawn
	playing.shown, playing.drawn = i, true
	next := playing.delays[i] - at
	gifMu.Unlock()
	if changed {
		m.refreshViewportSelectionMulti(idx)
	}
	if m.gifTicking {
		return nil
	}
	m.gifTicking = true
	return Tick(next, func(time.Time) Msg { return gifFrameMsg{} })
}

// applyGIFDecoded keeps a finished decode if its GIF is still the one
// selected.
func (m *Model) applyGIFDecoded(msg gifDecodedMsg) {
	gifMu.Lock()
	defer gifMu.Unlock()
	if gifDecoding == msg.path {
		gifDecoding = ""
	}
	if msg.anim == nil {
		gifFailed[msg.path] = true
		return
	}
	if path, _ := m.selectedGIF(); path == msg.path {
		msg.anim.start = time.Now()
		gifPlaying = msg.anim
	}
}

// decodeGIFCmd decodes path's frames downscaled to edge, off the loop.
func decodeGIFCmd(path string, edge int) Cmd {
	return func() Msg {
		mediaDecodeSlots <- struct{}{}
		defer func() { <-mediaDecodeSlots }()
		anim, err := decodeGIF(path, edge)
		if err != nil {
			return gifDecodedMsg{path: path}
		}
		return gifDecodedMsg{path: path, anim: anim}
	}
}

// decodeGIF is path's frames downscaled to edge, as many as
// gifFrameBudget holds; an error for a still GIF or one too big to
// decode (see avatarPreviewMaxPixels).
func decodeGIF(path string, edge int) (*gifAnim, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cfg, _, err := imageHeader(f)
	if err != nil {
		return nil, err
	}
	// Frames at the preview's size: each is width x height x 4 bytes.
	w, h := cfg.Width, cfg.Height
	if long := max(w, h); long > edge {
		w, h = max(1, w*edge/long), max(1, h*edge/long)
	}
	maxFrames := max(2, gifFrameBudget/max(1, w*h*4))
	g, err := decodeGIFFrames(f, maxFrames, gifMaxPixels)
	if err != nil {
		return nil, err
	}
	frames, delays := gifFrames(g, edge, maxFrames)
	if len(frames) < 2 {
		return nil, fmt.Errorf("%s isn't animated", filepath.Base(path))
	}
	a := &gifAnim{path: path, frames: frames, delays: delays, width: cfg.Width, height: cfg.Height, blocks: map[gifBlockKey]string{}}
	for _, d := range delays {
		a.total += d
	}
	return a, nil
}

// gifMarkKey names path's GIF playing, apart from its still preview.
func gifMarkKey(path string) string { return "gif:" + path }

// renderGIFFrame is the playing GIF's current frame as path's preview, at
// most maxCols wide; false when path isn't the one playing.
func renderGIFFrame(path string, maxCols int) (string, bool) {
	gifMu.Lock()
	defer gifMu.Unlock()
	a := gifPlaying
	if a == nil || a.path != path {
		return "", false
	}
	boxCols, boxRows := mediaPreviewMaxSize()
	cols, rows := previewSize(a.width, a.height, min(maxCols, boxCols), boxRows)
	if cols <= 0 {
		return "", true
	}
	src := a.frames[a.shown]
	k := gifBlockKey{a.shown, cols, rows}
	block, ok := a.blocks[k]
	if !ok {
		block = renderImageBlocks(src, cols, rows)
		a.blocks[k] = block
	}
	if sixelOn.Load() && block != "" {
		// One mark for every frame, each its own picture to the runtime,
		// which keeps them encoded for the next time round.
		block = imageFrameMarker(gifMarkKey(path), "f"+strconv.Itoa(a.shown), src, cols, rows) + block
	}
	return block, true
}

// gifFrameShown is the playing GIF's frame on screen, -1 for none: part
// of the selected row's cache key.
func gifFrameShown() int {
	gifMu.Lock()
	defer gifMu.Unlock()
	if gifPlaying == nil {
		return -1
	}
	return gifPlaying.shown
}
