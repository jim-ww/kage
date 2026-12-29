package ui

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/jim-ww/kage/ui/sty"
)

// avatarColor is a configured contact tint, plain RGB so it compares.
type avatarColor struct{ R, G, B uint8 }

// avatarsOn gates the chat list's avatars (the info screen and the avatar
// menu show them regardless). Package-level like the store it guards; on
// by default.
var avatarsOn atomic.Bool

func init() { avatarsOn.Store(true) }

// setAvatarsEnabled applies the config's avatar setting; see
// DisplayOptions.AvatarsDisabled.
func setAvatarsEnabled(on bool) { avatarsOn.Store(on) }

// avatarsEnabled reports whether the chat list shows avatars.
func avatarsEnabled() bool { return avatarsOn.Load() }

// avatarPictures maps bare JID to avatar. Package-level: the rendering paths
// reaching it don't have the Model.
var (
	avatarMu       sync.RWMutex
	avatarPictures = map[string]image.Image{}
	// avatarFiles is the file each avatar was loaded from, decoded again
	// at full size to draw it in pixels (avatarPixelSource).
	avatarFiles = map[string]string{}
	// avatarGen is bumped whenever any of the above changes, so render
	// caches can be invalidated without comparing images.
	avatarGen uint64
)

// avatarLoadMu is held from reading an avatar's file to storing what's in
// it, so of two loads the one that read last is stored last.
var avatarLoadMu sync.Mutex

// avatarStoredSize is the edge avatars are downscaled to when stored.
const avatarStoredSize = 64

// SetAvatarImage records the swatch color for one contact's avatar image.
// This is the seam real XEP-0084/XEP-0153 avatar fetching will feed once
// it exists; for now LoadAvatarDir fills it from local files.
func SetAvatarImage(jid string, img image.Image) {
	key := strings.ToLower(jid)
	scaled := downscale(img, avatarStoredSize)

	avatarMu.Lock()
	defer avatarMu.Unlock()
	avatarPictures[key] = scaled
	delete(avatarAnims, key)
	delete(avatarFiles, key)
	avatarGen++
}

// ClearAvatarImages drops every recorded avatar color.
func ClearAvatarImages() {
	avatarMu.Lock()
	defer avatarMu.Unlock()
	avatarPictures = map[string]image.Image{}
	avatarAnims = map[string]*avatarAnim{}
	avatarFiles = map[string]string{}
	avatarGen++
}

// avatarPicture returns the stored image for a contact, if any.
func avatarPicture(address string) (image.Image, bool) {
	avatarMu.RLock()
	defer avatarMu.RUnlock()
	img, ok := avatarPictures[strings.ToLower(address)]
	return img, ok
}

// hasAvatarPicture reports whether a contact has a real avatar image, as
// opposed to only a hashed monogram color. Drives whether the chat header
// grows to picture height — see Model.chatStatusHeight.
func hasAvatarPicture(address string) bool {
	_, ok := avatarPicture(address)
	return ok
}

// downscale box-averages img to fit an edge*edge square, keeping its aspect.
func downscale(img image.Image, edge int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return img
	}
	if w <= edge && h <= edge {
		return img
	}
	dw, dh := edge, edge
	if w > h {
		dh = max(1, h*edge/w)
	} else {
		dw = max(1, w*edge/h)
	}
	out := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			out.Set(x, y, boxAverage(img, b, x, y, dw, dh))
		}
	}
	return out
}

// boxAverage is the mean color of cell (cx, cy) of a cols*rows grid over
// bounds; at avatar sizes nearest-neighbour is noise.
func boxAverage(img image.Image, bounds image.Rectangle, cx, cy, cols, rows int) color.RGBA {
	x0 := bounds.Min.X + cx*bounds.Dx()/cols
	x1 := bounds.Min.X + (cx+1)*bounds.Dx()/cols
	y0 := bounds.Min.Y + cy*bounds.Dy()/rows
	y1 := bounds.Min.Y + (cy+1)*bounds.Dy()/rows
	if x1 <= x0 {
		x1 = x0 + 1
	}
	if y1 <= y0 {
		y1 = y0 + 1
	}
	var r, g, b, n uint64
	// *image.RGBA, what downscale makes, without img.At's per-pixel boxing.
	if rgba, ok := img.(*image.RGBA); ok {
		for y := y0; y < y1; y++ {
			row := rgba.Pix[(y-rgba.Rect.Min.Y)*rgba.Stride:]
			for x := x0; x < x1; x++ {
				i := (x - rgba.Rect.Min.X) * 4
				r, g, b, n = r+uint64(row[i]), g+uint64(row[i+1]), b+uint64(row[i+2]), n+1
			}
		}
	} else {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				pr, pg, pb, _ := img.At(x, y).RGBA()
				r, g, b, n = r+uint64(pr>>8), g+uint64(pg>>8), b+uint64(pb>>8), n+1
			}
		}
	}
	if n == 0 {
		return color.RGBA{A: 255}
	}
	return color.RGBA{R: uint8(r / n), G: uint8(g / n), B: uint8(b / n), A: 255}
}

// renderImageBlocks renders img as cols x rows half-block cells, shared by
// the contact-avatar path below and the avatar preview (see
// avatar_preview.go). Returns "" for a degenerate size or an empty image.
func renderImageBlocks(img image.Image, cols, rows int) string {
	if img == nil || cols <= 0 || rows <= 0 {
		return ""
	}
	bounds := img.Bounds()
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return ""
	}
	pixelRows := rows * 2
	// SGR written directly, as sty would, without a Render per cell.
	var sb strings.Builder
	sb.Grow(rows * (cols*32 + 4))
	for row := 0; row < rows; row++ {
		if row > 0 {
			sb.WriteByte('\n')
		}
		// Each line starts after a reset, so no color carries into it.
		var lastTop, lastBottom color.RGBA
		var have bool
		for col := 0; col < cols; col++ {
			top := boxAverage(img, bounds, col, row*2, cols, pixelRows)
			bottom := boxAverage(img, bounds, col, row*2+1, cols, pixelRows)
			// Colors repeated only when they change.
			switch {
			case !have || (top != lastTop && bottom != lastBottom):
				writeHalfBlockCell(&sb, top, bottom)
			case top != lastTop:
				writeSGRColor(&sb, 38, top)
				sb.WriteString(upperHalfBlock)
			case bottom != lastBottom:
				writeSGRColor(&sb, 48, bottom)
				sb.WriteString(upperHalfBlock)
			default:
				sb.WriteString(upperHalfBlock)
			}
			lastTop, lastBottom, have = top, bottom, true
		}
		sb.WriteString(ansiReset)
	}
	return sb.String()
}

const ansiReset = "\x1b[m"

// writeHalfBlockCell emits one half-block cell: a truecolor foreground and
// background SGR pair followed by the block itself.
func writeHalfBlockCell(sb *strings.Builder, top, bottom color.RGBA) {
	sb.WriteString("\x1b[38;2;")
	writeRGB(sb, top)
	sb.WriteString(";48;2;")
	writeRGB(sb, bottom)
	sb.WriteByte('m')
	sb.WriteString(upperHalfBlock)
}

// writeSGRColor emits just one of the pair — 38 for foreground, 48 for
// background — when the other is unchanged from the previous cell.
func writeSGRColor(sb *strings.Builder, param int, c color.RGBA) {
	if param == 38 {
		sb.WriteString("\x1b[38;2;")
	} else {
		sb.WriteString("\x1b[48;2;")
	}
	writeRGB(sb, c)
	sb.WriteByte('m')
}

func writeRGB(sb *strings.Builder, c color.RGBA) {
	writeUint8(sb, c.R)
	sb.WriteByte(';')
	writeUint8(sb, c.G)
	sb.WriteByte(';')
	writeUint8(sb, c.B)
}

func writeUint8(sb *strings.Builder, v uint8) {
	if v >= 100 {
		sb.WriteByte('0' + v/100)
	}
	if v >= 10 {
		sb.WriteByte('0' + v/10%10)
	}
	sb.WriteByte('0' + v%10)
}

// upperHalfBlock is U+2580. Foreground colors its upper half, background
// the lower.
const upperHalfBlock = "\u2580"

// LoadAvatarDir loads every PNG/JPEG/GIF in dir as the avatar of the JID it's
// named for, returning how many, and calls loaded after each. A missing dir
// is fine, and a file that can't be shown doesn't keep the others from
// loading. Avatars may change meanwhile: the last change stays.
func LoadAvatarDir(dir string, loaded func(jid, path string)) (int, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".png", ".jpg", ".jpeg", ".gif":
		default:
			continue
		}
		jid := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		path := filepath.Join(dir, e.Name())
		ok, err := loadListedAvatar(jid, path)
		if err != nil {
			errs = append(errs, fmt.Errorf("reading avatar %s: %w", e.Name(), err))
		}
		if ok {
			n++
			loaded(jid, path)
		}
	}
	return n, errors.Join(errs...)
}

// loadListedAvatar is LoadAvatarFile for a file seen in its dir earlier,
// false if it wasn't loaded. One gone since is no error, and doesn't take
// the avatar down: that has changed, and may be loaded from its new file.
func loadListedAvatar(jid, path string) (bool, error) {
	avatarLoadMu.Lock()
	defer avatarLoadMu.Unlock()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return false, nil
	}
	err := loadAvatarFile(jid, path)
	return err == nil, err
}

// contactColors are the configured name tints, by lowercased bare JID.
var (
	contactColorMu sync.RWMutex
	contactColors  = map[string]avatarColor{}
)

// SetContactColors sets the name tints, "#rgb" or "#rrggbb"; others are
// skipped and named in the error.
func SetContactColors(colors map[string]string) error {
	parsed := make(map[string]avatarColor, len(colors))
	var bad []string
	for jid, hex := range colors {
		c, ok := parseHexColor(hex)
		if !ok {
			bad = append(bad, fmt.Sprintf("%s=%q", jid, hex))
			continue
		}
		parsed[strings.ToLower(jid)] = c
	}
	contactColorMu.Lock()
	contactColors = parsed
	contactColorMu.Unlock()

	avatarMu.Lock()
	avatarGen++ // any cached render may have used an old tint
	avatarMu.Unlock()

	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("invalid contact colors: %s", strings.Join(bad, ", "))
	}
	return nil
}

// contactColor is the tint configured for a contact, if any.
func contactColor(address string) (avatarColor, bool) {
	contactColorMu.RLock()
	defer contactColorMu.RUnlock()
	c, ok := contactColors[strings.ToLower(address)]
	return c, ok
}

// parseHexColor accepts "#rgb" and "#rrggbb", with or without the leading
// "#" and in either case.
func parseHexColor(s string) (avatarColor, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	switch len(s) {
	case 3:
		// "#abc" is "#aabbcc" — each digit doubled, not zero-padded.
		var expanded strings.Builder
		for _, r := range s {
			expanded.WriteRune(r)
			expanded.WriteRune(r)
		}
		s = expanded.String()
	case 6:
	default:
		return avatarColor{}, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return avatarColor{}, false
	}
	return avatarColor{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v)}, true
}

// renderTintedName colors a contact's name with the tint configured for
// them, and leaves it alone otherwise. Like presenceGlyph, a tinted result
// ends in its own reset — callers must not wrap it in an outer Foreground.
func renderTintedName(name, address string) string {
	if name == "" {
		return name
	}
	tint, ok := contactColor(address)
	if !ok {
		return name
	}
	return sty.NewStyle().Foreground(sty.Color(tint.hex())).Render(name)
}

func (c avatarColor) hex() string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// encodePNG is png.Encode, named here so the test helper that writes
// fixture avatars doesn't need its own import of image/png alongside this
// file's decoder registration.
var encodePNG = png.Encode

// avatarGeneration is bumped every time any stored avatar changes; render
// caches key on it so they never have to compare images.
func avatarGeneration() uint64 {
	avatarMu.RLock()
	defer avatarMu.RUnlock()
	return avatarGen
}

// LoadAvatarFile loads a contact's avatar from the file the daemon cached.
// One that can't be shown leaves them their monogram: the picture shown so
// far isn't their avatar any more.
func LoadAvatarFile(jid, path string) error {
	avatarLoadMu.Lock()
	defer avatarLoadMu.Unlock()
	return loadAvatarFile(jid, path)
}

// loadAvatarFile is LoadAvatarFile, called under avatarLoadMu.
func loadAvatarFile(jid, path string) error {
	img, frames, delays, err := decodeAvatarFile(path)
	if err != nil {
		removeAvatarImage(jid)
		return err
	}
	if frames != nil {
		setAvatarFrames(jid, frames, delays)
	} else {
		SetAvatarImage(jid, img)
	}
	avatarMu.Lock()
	avatarFiles[strings.ToLower(jid)] = path
	avatarMu.Unlock()
	return nil
}

// RemoveAvatarImage forgets a contact's avatar — they stopped publishing
// one, so they go back to their monogram rather than keeping a picture
// they've taken down.
func RemoveAvatarImage(jid string) {
	avatarLoadMu.Lock()
	defer avatarLoadMu.Unlock()
	removeAvatarImage(jid)
}

func removeAvatarImage(jid string) {
	key := strings.ToLower(jid)
	avatarMu.Lock()
	defer avatarMu.Unlock()
	delete(avatarPictures, key)
	delete(avatarAnims, key)
	delete(avatarFiles, key)
	avatarGen++
}
