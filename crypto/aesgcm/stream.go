package aesgcm

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"io"
)

// StreamIVSize is the IV size the streams take: GCM's standard 96 bits,
// the one whose counter needs no GHASH of its own.
const StreamIVSize = 12

// maxStreamSize is GCM's limit on what one key and IV encrypt: 2^32-2
// blocks of keystream.
const maxStreamSize = (1<<32 - 2) * aes.BlockSize

// ErrStreamAuth is why an opened stream is refused: it isn't what was
// sealed with that key and IV.
var ErrStreamAuth = errors.New("aesgcm: stream failed authentication")

// stream is AES-GCM over data that isn't all in memory: the same bytes,
// tag and all, as cipher.AEAD's Seal of the whole with no additional data.
type stream struct {
	ctr     cipher.Stream
	tagMask [aes.BlockSize]byte
	ghash   ghash
	partial []byte // ciphertext short of a whole block, not yet hashed
	n       uint64 // ciphertext bytes so far
}

func newStream(key, iv []byte) (*stream, error) {
	if len(iv) != StreamIVSize {
		return nil, errors.New("aesgcm: IV must be 12 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	var h, counter [aes.BlockSize]byte
	block.Encrypt(h[:], h[:])
	copy(counter[:], iv)
	counter[aes.BlockSize-1] = 1
	s := &stream{ghash: newGHASH(h)}
	block.Encrypt(s.tagMask[:], counter[:])
	counter[aes.BlockSize-1] = 2
	// The counter's low 32 bits never wrap under maxStreamSize, so CTR's
	// 128-bit increment is GCM's inc32.
	s.ctr = cipher.NewCTR(block, counter[:])
	return s, nil
}

// hash adds ciphertext to the tag.
func (s *stream) hash(ciphertext []byte) error {
	s.n += uint64(len(ciphertext))
	if s.n > maxStreamSize {
		return errors.New("aesgcm: stream too long")
	}
	if len(s.partial) > 0 {
		k := min(aes.BlockSize-len(s.partial), len(ciphertext))
		s.partial = append(s.partial, ciphertext[:k]...)
		ciphertext = ciphertext[k:]
		if len(s.partial) < aes.BlockSize {
			return nil
		}
		s.ghash.update(s.partial)
		s.partial = s.partial[:0]
	}
	whole := len(ciphertext) &^ (aes.BlockSize - 1)
	s.ghash.update(ciphertext[:whole])
	s.partial = append(s.partial, ciphertext[whole:]...)
	return nil
}

// tag is the tag of the ciphertext hashed.
func (s *stream) tag() [aes.BlockSize]byte {
	if len(s.partial) > 0 {
		var last [aes.BlockSize]byte
		copy(last[:], s.partial)
		s.ghash.update(last[:])
	}
	var lengths [aes.BlockSize]byte
	binary.BigEndian.PutUint64(lengths[8:], s.n*8)
	s.ghash.update(lengths[:])
	t := s.ghash.sum()
	subtle.XORBytes(t[:], t[:], s.tagMask[:])
	return t
}

// sealReader is NewSealReader's reader.
type sealReader struct {
	s    *stream
	r    io.Reader
	tail []byte // what's left of the tag, once r is done
	done bool
}

// NewSealReader is r encrypted with key under iv, its tag after it.
func NewSealReader(key, iv []byte, r io.Reader) (io.Reader, error) {
	s, err := newStream(key, iv)
	if err != nil {
		return nil, err
	}
	return &sealReader{s: s, r: r}, nil
}

func (r *sealReader) Read(p []byte) (int, error) {
	if r.done {
		if len(r.tail) == 0 {
			return 0, io.EOF
		}
		n := copy(p, r.tail)
		r.tail = r.tail[n:]
		return n, nil
	}
	n, err := r.r.Read(p)
	r.s.ctr.XORKeyStream(p[:n], p[:n])
	if herr := r.s.hash(p[:n]); herr != nil {
		return n, herr
	}
	if err == io.EOF {
		r.done = true
		t := r.s.tag()
		r.tail = t[:]
		if n == 0 {
			return r.Read(p)
		}
		return n, nil
	}
	return n, err
}

// openWriter is NewOpenWriter's writer.
type openWriter struct {
	s    *stream
	w    io.Writer
	held []byte // the last bytes written: maybe the tag
}

// NewOpenWriter decrypts what's written to it, sealed with key under iv,
// into w. What's written before Close isn't authenticated yet: Close
// checks the tag, and returns ErrStreamAuth if it doesn't match.
func NewOpenWriter(key, iv []byte, w io.Writer) (io.WriteCloser, error) {
	s, err := newStream(key, iv)
	if err != nil {
		return nil, err
	}
	return &openWriter{s: s, w: w, held: make([]byte, 0, 2*aes.BlockSize)}, nil
}

func (o *openWriter) Write(p []byte) (int, error) {
	written := len(p)
	// Everything but the last TagSize bytes seen is ciphertext.
	buf := append(o.held, p...)
	if len(buf) <= TagSize {
		o.held = buf
		return written, nil
	}
	ciphertext := buf[:len(buf)-TagSize]
	if err := o.s.hash(ciphertext); err != nil {
		return 0, err
	}
	plain := make([]byte, len(ciphertext))
	o.s.ctr.XORKeyStream(plain, ciphertext)
	o.held = append(make([]byte, 0, 2*aes.BlockSize), buf[len(buf)-TagSize:]...)
	if _, err := o.w.Write(plain); err != nil {
		return 0, err
	}
	return written, nil
}

// Close checks the tag of everything written.
func (o *openWriter) Close() error {
	if len(o.held) < TagSize {
		return ErrStreamAuth
	}
	t := o.s.tag()
	if subtle.ConstantTimeCompare(t[:], o.held) != 1 {
		return ErrStreamAuth
	}
	return nil
}

// ghash is GCM's GHASH (NIST SP 800-38D §6.4), with 4-bit tables.
type ghash struct {
	table [16]fieldElement
	y     fieldElement
}

// fieldElement is an element of GF(2^128), high holding its first 64 bits
// as GCM orders them.
type fieldElement struct{ high, low uint64 }

func newGHASH(h [aes.BlockSize]byte) ghash {
	var g ghash
	x := fieldElement{binary.BigEndian.Uint64(h[:8]), binary.BigEndian.Uint64(h[8:])}
	g.table[reverse4(1)] = x
	for i := 2; i < 16; i += 2 {
		g.table[reverse4(i)] = double(g.table[reverse4(i/2)])
		g.table[reverse4(i+1)] = add(g.table[reverse4(i)], x)
	}
	return g
}

// update hashes blocks, whole blocks only.
func (g *ghash) update(blocks []byte) {
	for ; len(blocks) >= aes.BlockSize; blocks = blocks[aes.BlockSize:] {
		g.y.high ^= binary.BigEndian.Uint64(blocks)
		g.y.low ^= binary.BigEndian.Uint64(blocks[8:])
		g.mul()
	}
}

func (g *ghash) sum() [aes.BlockSize]byte {
	var out [aes.BlockSize]byte
	binary.BigEndian.PutUint64(out[:8], g.y.high)
	binary.BigEndian.PutUint64(out[8:], g.y.low)
	return out
}

// reductionTable is what shifting 4 bits off the end of an element adds
// back, by those bits.
var reductionTable = [16]uint16{
	0x0000, 0x1c20, 0x3840, 0x2460, 0x7080, 0x6ca0, 0x48c0, 0x54e0,
	0xe100, 0xfd20, 0xd940, 0xc560, 0x9180, 0x8da0, 0xa9c0, 0xb5e0,
}

// mul sets y to y·H.
func (g *ghash) mul() {
	var z fieldElement
	for i := range 2 {
		word := g.y.low
		if i == 1 {
			word = g.y.high
		}
		for j := 0; j < 64; j += 4 {
			msw := z.low & 0xf
			z.low >>= 4
			z.low |= z.high << 60
			z.high >>= 4
			z.high ^= uint64(reductionTable[msw]) << 48
			t := g.table[word&0xf]
			z.high ^= t.high
			z.low ^= t.low
			word >>= 4
		}
	}
	g.y = z
}

// double is x·2, in GCM's bit order.
func double(x fieldElement) fieldElement {
	d := fieldElement{high: x.high >> 1, low: x.low>>1 | x.high<<63}
	if x.low&1 == 1 {
		d.high ^= 0xe100000000000000
	}
	return d
}

func add(x, y fieldElement) fieldElement {
	return fieldElement{x.high ^ y.high, x.low ^ y.low}
}

// reverse4 reverses i's low 4 bits.
func reverse4(i int) int {
	i = i<<2&0xc | i>>2&0x3
	return i<<1&0xa | i>>1&0x5
}
