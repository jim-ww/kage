package ui

import (
	"bufio"
	"fmt"
	"image"
	"image/gif"
	"io"
)

// imageHeader is r's image's size and format, refusing from its header alone
// what would be too costly to decode (see avatarPreviewMaxPixels). It leaves
// r at its start.
func imageHeader(r io.ReadSeeker) (image.Config, string, error) {
	cfg, format, err := image.DecodeConfig(r)
	if err != nil {
		return image.Config{}, "", err
	}
	if px := int64(cfg.Width) * int64(cfg.Height); px <= 0 || px > avatarPreviewMaxPixels {
		return image.Config{}, "", fmt.Errorf("%d×%d is too large to decode", cfg.Width, cfg.Height)
	}
	_, err = r.Seek(0, io.SeekStart)
	return cfg, format, err
}

// decodeImage is r's image and its size, unless imageHeader refuses it.
func decodeImage(r io.ReadSeeker) (image.Image, image.Config, error) {
	cfg, _, err := imageHeader(r)
	if err != nil {
		return nil, image.Config{}, err
	}
	img, _, err := image.Decode(r)
	return img, cfg, err
}

// decodeGIFFrames decodes r's first frames: at most maxFrames, whose
// canvases have at most maxPixels in all, but always one. gif.DecodeAll
// holds every frame at once, and a small file can have gigabytes of them.
func decodeGIFFrames(r io.ReadSeeker, maxFrames, maxPixels int) (*gif.GIF, error) {
	cfg, _, err := imageHeader(r)
	if err != nil {
		return nil, err
	}
	frames := max(1, min(maxFrames, maxPixels/(cfg.Width*cfg.Height)))
	end, more := gifFramesEnd(r, frames)
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if !more {
		return gif.DecodeAll(r)
	}
	return gif.DecodeAll(io.MultiReader(io.LimitReader(r, end), gifTrailer{}))
}

// The blocks a GIF is made of.
const (
	gifExtension       = 0x21
	gifImageDescriptor = 0x2c
	gifEnd             = 0x3b
)

// gifTrailer reads as the block that ends a GIF.
type gifTrailer struct{}

func (gifTrailer) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = gifEnd
	return 1, io.EOF
}

// gifFramesEnd is where the GIF's first n frames end, and whether another
// follows. It steps over blocks just as image/gif reads them: where that
// would fail, this stops, saying there's no more.
func gifFramesEnd(r io.Reader, n int) (end int64, more bool) {
	b := gifBlocks{r: bufio.NewReader(r)}
	b.skip(10)
	b.skipColorTable(b.byte(), 2)
	for {
		start := b.pos
		switch b.byte() {
		case gifExtension:
			b.skipExtension()
		case gifImageDescriptor:
			if n == 0 {
				return start, b.err == nil
			}
			n--
			b.skip(8)
			b.skipColorTable(b.byte(), 0)
			b.skip(1) // the LZW code size
			b.skipSubBlocks()
		default:
			return 0, false
		}
		if b.err != nil {
			return 0, false
		}
	}
}

// gifBlocks steps over a GIF's blocks, until err.
type gifBlocks struct {
	r   *bufio.Reader
	pos int64
	err error
}

func (b *gifBlocks) byte() byte {
	if b.err != nil {
		return 0
	}
	var c byte
	if c, b.err = b.r.ReadByte(); b.err == nil {
		b.pos++
	}
	return c
}

func (b *gifBlocks) skip(n int) {
	if b.err != nil {
		return
	}
	var skipped int
	skipped, b.err = b.r.Discard(n)
	b.pos += int64(skipped)
}

// skipColorTable skips the color table that fields, a descriptor's flags,
// says there is, and the between bytes ahead of it.
func (b *gifBlocks) skipColorTable(fields byte, between int) {
	b.skip(between)
	if fields&0x80 != 0 {
		b.skip(3 << (1 + fields&7))
	}
}

// skipExtension skips an extension. image/gif takes a text one's header to
// be 13 bytes, and an application one's what it says, whatever follows.
func (b *gifBlocks) skipExtension() {
	const text, application = 0x01, 0xff
	switch b.byte() {
	case text:
		b.skip(13)
	case application:
		b.skip(int(b.byte()))
	}
	b.skipSubBlocks()
}

func (b *gifBlocks) skipSubBlocks() {
	for b.err == nil {
		n := b.byte()
		if n == 0 {
			return
		}
		b.skip(int(n))
	}
}
