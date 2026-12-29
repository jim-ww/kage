package ui

import (
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// avatarsAnimated applies the config's AvatarsAnimationDisabled: an
// animated GIF avatar plays where it's looked at (shownAvatars) instead of
// showing its first frame. On by default.
var avatarsAnimated atomic.Bool

func init() { avatarsAnimated.Store(true) }

func setAvatarsAnimated(on bool) { avatarsAnimated.Store(on) }

const (
	// avatarMaxFrames bounds what one avatar keeps in memory: frames are
	// stored downscaled (avatarStoredSize), 16 KB each.
	avatarMaxFrames = 200
	// avatarMaxGIFPixels bounds what decoding one takes, at a byte a pixel:
	// enough for all of avatarMaxFrames at 512x512.
	avatarMaxGIFPixels = 64 << 20
	// avatarMinFrameDelay is what a GIF frame with a shorter delay is shown
	// for, as browsers do: 0 and 1 hundredths mean "as fast as you can".
	avatarMinFrameDelay = 100 * time.Millisecond
)

// avatarAnim is an animated avatar's frames, downscaled, and how long each
// is shown; the frame on screen follows the wall clock from start.
type avatarAnim struct {
	frames []image.Image
	delays []time.Duration
	total  time.Duration
	start  time.Time
	shown  int
	// round are the frames cut to a circle, made as they're drawn in
	// the chat list (roundFrame).
	round []image.Image
	id    uint64 // tells its frames from another avatar's (frameName)
}

// frameName names a's frame i to imageFrameMarker.
func (a *avatarAnim) frameName(i int) string { return fmt.Sprintf("%d@f%d", a.id, i) }

// avatarAnims are the animated ones of avatarPictures, under avatarMu.
var avatarAnims = map[string]*avatarAnim{}

// decodeAvatarFile is the image at path, with the frames of an animated
// GIF, as many as the limits above allow (nil frames for anything else).
func decodeAvatarFile(path string) (image.Image, []image.Image, []time.Duration, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, nil, err
	}
	defer f.Close()
	_, format, err := imageHeader(f)
	if err != nil {
		return nil, nil, nil, err
	}
	if format != "gif" {
		img, _, err := decodeImage(f)
		return img, nil, nil, err
	}
	g, err := decodeGIFFrames(f, avatarMaxFrames, avatarMaxGIFPixels)
	if err != nil {
		return nil, nil, nil, err
	}
	frames, delays := gifFrames(g, avatarStoredSize, avatarMaxFrames)
	if len(frames) == 0 {
		return nil, nil, nil, image.ErrFormat
	}
	if len(frames) == 1 {
		return frames[0], nil, nil, nil
	}
	return frames[0], frames, delays, nil
}

// gifFrames is g's frames as they're seen, each drawn over what the ones
// before left (per their disposal) and downscaled to edge, at most
// maxFrames of them, and how long each stays.
func gifFrames(g *gif.GIF, edge, maxFrames int) ([]image.Image, []time.Duration) {
	bounds := image.Rect(0, 0, g.Config.Width, g.Config.Height)
	if bounds.Empty() && len(g.Image) > 0 {
		bounds = g.Image[0].Bounds()
	}
	canvas := image.NewRGBA(bounds)
	var frames []image.Image
	var delays []time.Duration
	for i, p := range g.Image {
		if i == maxFrames {
			break
		}
		var previous *image.RGBA
		disposal := byte(0)
		if i < len(g.Disposal) {
			disposal = g.Disposal[i]
		}
		if disposal == gif.DisposalPrevious {
			previous = image.NewRGBA(bounds)
			draw.Draw(previous, bounds, canvas, bounds.Min, draw.Src)
		}
		draw.Draw(canvas, p.Bounds(), p, p.Bounds().Min, draw.Over)
		frame := downscale(canvas, edge)
		if frame == image.Image(canvas) {
			// Small enough as it is: a copy, as the canvas is drawn on.
			c := image.NewRGBA(bounds)
			copy(c.Pix, canvas.Pix)
			frame = c
		}
		frames = append(frames, frame)
		delay := avatarMinFrameDelay
		if i < len(g.Delay) {
			delay = max(time.Duration(g.Delay[i])*10*time.Millisecond, avatarMinFrameDelay)
		}
		delays = append(delays, delay)
		switch disposal {
		case gif.DisposalBackground:
			draw.Draw(canvas, p.Bounds(), image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			canvas = previous
		}
	}
	return frames, delays
}

// setAvatarFrames records an animated avatar: its first frame as the
// picture, the rest to play.
func setAvatarFrames(jid string, frames []image.Image, delays []time.Duration) {
	key := strings.ToLower(jid)
	a := &avatarAnim{frames: frames, delays: delays, start: time.Now()}
	for _, d := range delays {
		a.total += d
	}
	avatarMu.Lock()
	defer avatarMu.Unlock()
	avatarPictures[key] = frames[0]
	avatarAnims[key] = a
	delete(avatarFiles, key)
	avatarGen++
	a.id = avatarGen
}

// advanceAvatars shows the frame due now of each of addresses' animated
// avatars, and says how long until the next one is due; false when none of
// them is animated.
func advanceAvatars(addresses []string, now time.Time) (time.Duration, bool) {
	avatarMu.Lock()
	defer avatarMu.Unlock()
	var next time.Duration
	animating := false
	for _, address := range addresses {
		key := strings.ToLower(address)
		a, ok := avatarAnims[key]
		if !ok || a.total <= 0 {
			continue
		}
		at := now.Sub(a.start) % a.total
		i := 0
		for ; at >= a.delays[i]; i++ {
			at -= a.delays[i]
		}
		if i != a.shown {
			a.shown = i
			avatarPictures[key] = a.frames[i]
			avatarGen++
		}
		if left := a.delays[i] - at; !animating || left < next {
			next = left
		}
		animating = true
	}
	return next, animating
}

// avatarFrameMsg is the tick showing animated avatars' next frames.
type avatarFrameMsg struct{}

// shownAvatars are whose avatars are on screen and play: the selected
// row's while the chat list or account switcher has focus, and drawn in half-blocks, the
// open info screen's and the avatar menu's (in sixel those show the
// picture still, at full size: frames are kept small).
func (m Model) shownAvatars() []string {
	var shown []string
	if address, ok := m.playingRowAvatar(); ok {
		shown = append(shown, address)
	}
	if sixelOn.Load() {
		return shown
	}
	return append(shown, m.overlayAvatars()...)
}

// overlayAvatars are whose avatars the open info screen and avatar menu
// show.
func (m Model) overlayAvatars() []string {
	var shown []string
	if md := m.modals.Find(chatInfoModalID); md != nil {
		switch b := md.Body.(type) {
		case *chatInfoBody:
			shown = append(shown, b.address)
		case *chatPageBody:
			shown = append(shown, b.address)
		}
	}
	if md := m.modals.Find(menuModalID); md != nil {
		if b, ok := md.Body.(*contextMenuBody); ok {
			if h, ok := b.header.(*ownAvatarHeader); ok {
				shown = append(shown, h.jid)
			}
		}
	}
	return shown
}

// animateAvatars shows the avatars on screen at their current frames and
// keeps one tick pending while any of them plays; nothing plays while
// nobody's looking (idle, or the terminal without focus).
func (m *Model) animateAvatars() Cmd {
	if m.avatarTicking || !avatarsAnimated.Load() || !m.focused || m.idle {
		return nil
	}
	next, animating := advanceAvatars(m.shownAvatars(), time.Now())
	if !animating {
		return nil
	}
	m.avatarTicking = true
	return Tick(next, func(time.Time) Msg { return avatarFrameMsg{} })
}
