package ui

import (
	"fmt"
	"image"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/jim-ww/kage/ui/ansi"
	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/runtime"
)

// Sixel previews: in a terminal that shows sixel graphics, a media or link
// preview is also drawn in pixels over its half-block cells (see
// runtime.Image). The half-blocks stay the preview's layout, and what
// shows wherever pixels can't be drawn: until the picture is encoded, when
// it's cut by the edge of the messages, or when something is drawn over
// it.
//
// A preview's text starts with an invisible marker (ansi.ImageMarker);
// drawing the messages reports where markers land, and once the frame is
// whole, a preview whose cells are all still its half-blocks is drawn.

// sixelOn is set when previews are drawn in pixels; see
// DisplayOptions.SixelPreviews.
var sixelOn atomic.Bool

// sixelCellW and sixelCellH are a cell's size in pixels as the terminal
// reported it at start (0 if it didn't), for a preview's shape in cells
// and the size it's decoded at.
var sixelCellW, sixelCellH atomic.Int32

// previewSize is the cells a picture srcW by srcH pixels takes, fitting
// maxCols by maxRows: avatarPreviewSize, for the terminal's cell shape
// where it reported it. avatarPreviewSize takes half a cell for a square,
// which a cell 12 by 26 pixels isn't: its picture would come out 8% too
// narrow.
func previewSize(srcW, srcH, maxCols, maxRows int) (cols, rows int) {
	if cw, ch := int(sixelCellW.Load()), int(sixelCellH.Load()); cw > 0 && ch > 0 {
		// In half-cells: a pixel is ch/(2cw) half-cells wide for each
		// one tall.
		srcW, srcH = srcW*ch, srcH*2*cw
	}
	return avatarPreviewSize(srcW, srcH, maxCols, maxRows)
}

// setSixelPreviews turns pixel previews on or off, with the cell size
// previews are decoded for (0 for unknown).
func setSixelPreviews(on bool, cellW, cellH int) {
	sixelOn.Store(on)
	sixelCellW.Store(int32(cellW))
	sixelCellH.Store(int32(cellH))
}

// sixelThumbCell is the cell size assumed for decoding when the terminal
// didn't say: a common one, and big enough that a smaller cell only
// scales the picture down.
const sixelThumbCellW, sixelThumbCellH = 12, 24

// sixelThumbEdge is the longest side a preview is decoded at for pixel
// drawing: the widest preview's width, or its height, in pixels.
func sixelThumbEdge() int {
	cw, ch := int(sixelCellW.Load()), int(sixelCellH.Load())
	if cw <= 0 || ch <= 0 {
		cw, ch = sixelThumbCellW, sixelThumbCellH
	}
	cols, rows := mediaPreviewMaxSize()
	return max(cols*cw, rows*ch)
}

// sixelAvatarPreviewEdge is the longest side a candidate avatar is decoded
// at for pixels: the screen it's previewed on gets up to the whole chat
// area, so a generous size in the terminal's cells.
func sixelAvatarPreviewEdge() int {
	cw, ch := int(sixelCellW.Load()), int(sixelCellH.Load())
	if cw <= 0 || ch <= 0 {
		cw, ch = sixelThumbCellW, sixelThumbCellH
	}
	return min(1024, max(80*cw, 30*ch))
}

// imageMark is a picture a marker stands for.
type imageMark struct {
	src        image.Image
	key        string // names the picture to the runtime
	cols, rows int
	ver        int // counts srcs
}

// Marks by what their picture is of, one each: it's drawn at one size at a
// time. A mark holds on to its picture until forgetImageMarks.
var (
	imageMarksMu  sync.Mutex
	imageMarkIDs  = map[string]int{}
	imageMarks    = map[int]*imageMark{}
	imageMarkLast int // ids aren't used again: text drawn earlier may have one
)

// imageMarker is the marker for src drawn cols by rows under key, which
// names the picture.
func imageMarker(key string, src image.Image, cols, rows int) string {
	return ansi.ImageMarker(imageMarkID(key, src, cols, rows))
}

// imageFrameMarker is imageMarker for one frame of an animation: one mark
// for all of them, each frame (frame names it, among all ever drawn under
// key) its own picture to the runtime, which keeps it encoded for when it
// comes round again. Called on every render, as its mark only stands for
// the frame last asked for.
func imageFrameMarker(key, frame string, src image.Image, cols, rows int) string {
	id := imageMarkID(key, src, cols, rows)
	imageMarksMu.Lock()
	imageMarks[id].key = fmt.Sprintf("%s#%dx%d@%s", key, cols, rows, frame)
	imageMarksMu.Unlock()
	return ansi.ImageMarker(id)
}

// imageMarkID is the mark for src drawn cols by rows under key.
func imageMarkID(key string, src image.Image, cols, rows int) int {
	imageMarksMu.Lock()
	defer imageMarksMu.Unlock()
	id, ok := imageMarkIDs[key]
	if !ok {
		imageMarkLast++
		id = imageMarkLast
		imageMarkIDs[key], imageMarks[id] = id, &imageMark{}
	}
	mk := imageMarks[id]
	if mk.src == src && mk.cols == cols && mk.rows == rows {
		return id
	}
	if mk.src != src {
		// Another picture in the same place (the info screen showing
		// someone else), or decoded again: not to be drawn from the last
		// one's encoding.
		mk.ver++
	}
	mk.src, mk.cols, mk.rows = src, cols, rows
	mk.key = fmt.Sprintf("%s#%dx%d/%d.%d", key, cols, rows, id, mk.ver)
	return id
}

// forgetImageMarks lets go of the pictures marked under keys.
func forgetImageMarks(keys ...string) {
	imageMarksMu.Lock()
	defer imageMarksMu.Unlock()
	for _, key := range keys {
		delete(imageMarks, imageMarkIDs[key])
		delete(imageMarkIDs, key)
	}
}

// Avatars in pixels: the picture decoded again from the
// avatar's file at full size (avatars are kept at avatarStoredSize, a
// blur at the info screen's size in pixels), through the media preview
// queue. The chat list's rows draw the kept copy: plenty at their size.
// Until it's decoded, the kept copy is drawn. An avatar that's playing
// stays half-blocks: every frame would be a new picture to encode.

// avatarThumbPrefix marks an avatar file's path in the media preview
// queue: decoded as an image whatever its name.
const avatarThumbPrefix = "avatar\x00"

// avatarThumbsKept bounds the avatars kept decoded at full size: the info
// screen and the avatar menu show one each, and a few are looked at again.
const avatarThumbsKept = 4

var avatarThumbOrder []string

// avatarPixelSource is the picture of address's avatar to draw in pixels
// (the chat's info screen, the avatar menu); false when it's
// drawn in half-blocks only.
func avatarPixelSource(address string) (image.Image, bool) {
	if !sixelOn.Load() {
		return nil, false
	}
	key := strings.ToLower(address)
	avatarMu.RLock()
	img, path, anim := avatarPictures[key], avatarFiles[key], avatarAnims[key] != nil
	avatarMu.RUnlock()
	if img == nil {
		return nil, false
	}
	if anim {
		// Still at full size from its file, the first frame until then:
		// it plays only in half-blocks (see shownAvatars).
		img = firstAvatarFrame(key, img)
	}
	if path != "" {
		mediaThumbMu.Lock()
		t, ok := mediaThumbs[avatarThumbPrefix+path]
		mediaThumbMu.Unlock()
		if ok && !t.failed && t.img != nil {
			return t.img, true
		}
	}
	return img, true
}

// requestAvatarFile queues address's avatar file for decoding at full
// size, if it's drawn in pixels and isn't decoded yet; past
// avatarThumbsKept, the longest unused is dropped.
func requestAvatarFile(address string) {
	if !sixelOn.Load() {
		return
	}
	avatarMu.RLock()
	path := avatarFiles[strings.ToLower(address)]
	avatarMu.RUnlock()
	if path == "" {
		return
	}
	k := avatarThumbPrefix + path
	if i := slices.Index(avatarThumbOrder, k); i >= 0 {
		avatarThumbOrder = append(slices.Delete(avatarThumbOrder, i, i+1), k)
	} else {
		avatarThumbOrder = append(avatarThumbOrder, k)
	}
	if len(avatarThumbOrder) > avatarThumbsKept {
		mediaThumbMu.Lock()
		for _, old := range avatarThumbOrder[:len(avatarThumbOrder)-avatarThumbsKept] {
			delete(mediaThumbs, old)
		}
		mediaThumbMu.Unlock()
		avatarThumbOrder = slices.Clone(avatarThumbOrder[len(avatarThumbOrder)-avatarThumbsKept:])
	}
	lookupMediaThumb(k)
}

func lookupImageMark(id int) (imageMark, bool) {
	imageMarksMu.Lock()
	defer imageMarksMu.Unlock()
	mk, ok := imageMarks[id]
	if !ok {
		return imageMark{}, false
	}
	return *mk, true
}

// imageSpot is where a marker landed in the frame, inside the area it was
// drawn in.
type imageSpot struct {
	x, y, id int
	area     draw.Rect
}

// frameImages are the previews of frame g to draw in pixels: those whose
// marker landed with the whole preview inside its area, and whose cells
// are all still half-blocks, nothing drawn over them since.
func frameImages(g *draw.Grid, spots []imageSpot) []runtime.Image {
	var out []runtime.Image
	for _, s := range spots {
		mk, ok := lookupImageMark(s.id)
		if !ok || mk.src == nil {
			continue
		}
		r := draw.Rect{X: s.x, Y: s.y, W: mk.cols, H: mk.rows}
		if r.X < s.area.X || r.Y < s.area.Y || r.X+r.W > s.area.X+s.area.W || r.Y+r.H > s.area.Y+s.area.H ||
			r.X+r.W > g.W || r.Y+r.H > g.H {
			continue
		}
		if !allHalfBlocks(g, r) {
			continue
		}
		out = append(out, runtime.Image{X: r.X, Y: r.Y, Cols: r.W, Rows: r.H, Key: mk.key, Src: mk.src})
	}
	return out
}

// allHalfBlocks reports whether every cell of r in g is a half-block, as
// a preview draws them.
func allHalfBlocks(g *draw.Grid, r draw.Rect) bool {
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			if c := g.At(x, y); c.Width != 1 || c.Text != upperHalfBlock {
				return false
			}
		}
	}
	return true
}

// Avatars in the chat list's rows, and the account switcher's: two rows
// tall, left of the name and the last message (or status), drawn only in
// pixels - at that size half-blocks are a smear of four pixels by four. The
// rows make room for them (see newChatListDelegate, renderAccountsList)
// only when pictures are drawn in pixels at all, and one without an avatar
// has its initial there, so rows line up.

// rowAvatarRows is a row avatar's height: a chat's or account's two rows.
const rowAvatarRows = 2

// rowAvatarCols is a row avatar's width, 0 for none: square in the
// terminal's cells.
func rowAvatarCols() int {
	if !sixelOn.Load() || !avatarsEnabled() {
		return 0
	}
	cw, ch := int(sixelCellW.Load()), int(sixelCellH.Load())
	if cw <= 0 || ch <= 0 {
		return 2 * rowAvatarRows
	}
	return max(2, (rowAvatarRows*ch*2+cw)/(2*cw))
}

// rowAvatarSpace is the columns a row gives its avatar: the avatar
// and a gap after it.
func rowAvatarSpace() int {
	if c := rowAvatarCols(); c > 0 {
		return c + 1
	}
	return 0
}

// rowAvatarSource is the avatar of name at address for its row, round: the
// kept picture (plenty at that size); an animated one's frame on screen
// while it plays (playing), its first frame otherwise, and the frame's name
// ("" for a still avatar); without one, its initial (placeholderAvatar),
// side pixels wide.
func rowAvatarSource(name, address string, side int, playing bool) (image.Image, string) {
	key := strings.ToLower(address)
	avatarMu.Lock()
	img := avatarPictures[key]
	if a := avatarAnims[key]; a != nil && len(a.frames) > 0 {
		frame := 0
		if playing {
			frame = a.shown
		}
		src := roundFrame(a, frame)
		avatarMu.Unlock()
		return src, a.frameName(frame)
	}
	avatarMu.Unlock()
	if img == nil {
		return placeholderAvatar(name, address, side), ""
	}
	return circleAvatar(img), ""
}

// roundFrame is a's frame i cut to a circle (or as it is, with round
// avatars off), kept with a. Called under avatarMu.
func roundFrame(a *avatarAnim, i int) image.Image {
	if !roundAvatars.Load() {
		return a.frames[i]
	}
	if a.round == nil {
		a.round = make([]image.Image, len(a.frames))
	}
	if a.round[i] == nil {
		a.round[i] = cutCircle(a.frames[i])
	}
	return a.round[i]
}

// firstAvatarFrame is the first frame of key's animated avatar, img if
// it has none.
func firstAvatarFrame(key string, img image.Image) image.Image {
	avatarMu.RLock()
	defer avatarMu.RUnlock()
	if a := avatarAnims[key]; a != nil && len(a.frames) > 0 {
		return a.frames[0]
	}
	return img
}

// playingRowAvatar is the address whose row avatar plays: the selected
// row's while the chat list or the account switcher has focus and shows
// avatars.
func (m Model) playingRowAvatar() (string, bool) {
	if !avatarsAnimated.Load() || rowAvatarCols() <= 0 || m.sidebarWidth() <= 0 {
		return "", false
	}
	switch m.selectedView {
	case viewChats:
		chat, ok := m.chats.SelectedItem().(Chat)
		return chat.Address, ok
	case viewAccounts:
		if m.accountCursor >= 0 && m.accountCursor < len(m.accounts) {
			return m.accounts[m.accountCursor].Name, true
		}
	}
	return "", false
}

// rowAvatarPixels is a row avatar's side in pixels: two rows.
func rowAvatarPixels() int {
	if ch := int(sixelCellH.Load()); ch > 0 {
		return rowAvatarRows * ch
	}
	return 48
}

// rowAvatarBlocks caches each row avatar's half-blocks, by picture and
// size.
var rowAvatarBlocks = map[rowAvatarKey]string{}

type rowAvatarKey struct {
	src  image.Image
	cols int
}

// drawChatListAvatars draws the avatar of each chat shown in the list,
// body being the list's area, in the room its rows leave.
func (m Model) drawChatListAvatars(body draw.Region) {
	if rowAvatarCols() <= 0 {
		return
	}
	items, first, top := m.chats.PageItems()
	playing, isPlaying := m.playingRowAvatar()
	for i, item := range items {
		chat, ok := item.(Chat)
		if !ok {
			continue
		}
		m.drawRowAvatar(body, top+i*rowAvatarRows, chat.Name, chat.Address, isPlaying && first+i == m.chats.Index() && chat.Address == playing)
	}
}

// drawAccountAvatars draws the avatar of each account the switcher shows,
// body being the list's area, in the room renderAccountsList leaves.
func (m Model) drawAccountAvatars(body draw.Region) {
	if rowAvatarCols() <= 0 {
		return
	}
	_, isPlaying := m.playingRowAvatar()
	_, h := body.Size()
	page, _ := m.accountPage()
	for row, i := range page {
		if (row+1)*rowAvatarRows > h {
			break
		}
		a := m.accounts[i]
		m.drawRowAvatar(body, row*rowAvatarRows, a.DisplayName(), a.Name, isPlaying && i == m.accountCursor)
	}
}

// drawRowAvatar draws the avatar of name at address in the row of body
// starting at y, right of the selection bar's column.
func (m Model) drawRowAvatar(body draw.Region, y int, name, address string, playing bool) {
	cols := rowAvatarCols()
	src, frame := rowAvatarSource(name, address, rowAvatarPixels(), playing)
	k := rowAvatarKey{src, cols}
	blocks, ok := rowAvatarBlocks[k]
	if !ok {
		if len(rowAvatarBlocks) > 256 {
			clear(rowAvatarBlocks)
		}
		blocks = renderImageBlocks(src, cols, rowAvatarRows)
		rowAvatarBlocks[k] = blocks
	}
	r := body.Sub(draw.Rect{X: 1, Y: y, W: cols, H: rowAvatarRows})
	key := "avatar-row:" + strings.ToLower(address)
	marker := imageMarker(key, src, cols, rowAvatarRows)
	if frame != "" {
		// Each frame its own picture to the runtime, kept encoded.
		marker = imageFrameMarker(key, frame, src, cols, rowAvatarRows)
	}
	text := marker + blocks
	if f := m.lastFrame; f != nil {
		at := r.Bounds()
		draw.BlitMarked(r, text, func(x, y, id int) {
			f.spots = append(f.spots, imageSpot{x: at.X + x, y: at.Y + y, id: id, area: body.Bounds()})
		})
	} else {
		draw.Blit(r, text)
	}
}
