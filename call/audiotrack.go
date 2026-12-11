package call

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// MimeTypeTelephoneEvent is RFC 4733's telephone events: DTMF digits sent
// as RTP, on the audio stream's SSRC and clock.
const MimeTypeTelephoneEvent = "audio/telephone-event"

// telephoneEventCodec is what we offer for telephone events: at Opus's
// clock, as RFC 4733 §2.1 asks of events sharing a stream with audio.
// Payload type 126 is unused by pion's other codecs, audio or video, which
// share one transport.
var telephoneEventCodec = webrtc.RTPCodecParameters{
	RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: MimeTypeTelephoneEvent, ClockRate: SampleRate, SDPFmtpLine: "0-15"},
	PayloadType:        126,
}

// ErrNoDTMF is returned by SendDTMF when the peer didn't negotiate
// telephone events at our audio clock.
var ErrNoDTMF = errors.New("the other side doesn't take keypad tones")

// audioTrack is the call's outgoing audio: Opus, and RFC 4733 telephone
// events on the same stream, which pion's own tracks can't send since they
// stamp every packet with one payload type.
type audioTrack struct {
	mu       sync.Mutex
	bindings []audioBinding
	seq      uint16
	ts       uint32
	// inEvent holds Opus back while an event is sent; its timestamps
	// still advance.
	inEvent bool
	// dtmf serializes SendDTMF calls.
	dtmf sync.Mutex
}

type audioBinding struct {
	id       string
	ssrc     webrtc.SSRC
	opusPT   webrtc.PayloadType
	eventPT  webrtc.PayloadType
	hasEvent bool
	stream   webrtc.TrackLocalWriter
}

// newAudioTrack starts its sequence numbers and timestamps at random, as
// RFC 3550 §5.1 asks.
func newAudioTrack() *audioTrack {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return &audioTrack{
		seq: binary.BigEndian.Uint16(b[:2]),
		ts:  binary.BigEndian.Uint32(b[2:]),
	}
}

func (t *audioTrack) ID() string                { return "audio" }
func (t *audioTrack) RID() string               { return "" }
func (t *audioTrack) StreamID() string          { return "kage" }
func (t *audioTrack) Kind() webrtc.RTPCodecType { return webrtc.RTPCodecTypeAudio }

// Bind takes Opus, and telephone events at Opus's clock if the peer has
// them.
func (t *audioTrack) Bind(ctx webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	b := audioBinding{id: ctx.ID(), ssrc: ctx.SSRC(), stream: ctx.WriteStream()}
	var opus *webrtc.RTPCodecParameters
	for _, c := range ctx.CodecParameters() {
		switch {
		case opus == nil && strings.EqualFold(c.MimeType, webrtc.MimeTypeOpus):
			opus = &c
		case strings.EqualFold(c.MimeType, MimeTypeTelephoneEvent) && c.ClockRate == SampleRate:
			b.eventPT, b.hasEvent = c.PayloadType, true
		}
	}
	if opus == nil {
		return webrtc.RTPCodecParameters{}, webrtc.ErrUnsupportedCodec
	}
	b.opusPT = opus.PayloadType
	t.mu.Lock()
	t.bindings = append(t.bindings, b)
	t.mu.Unlock()
	return *opus, nil
}

func (t *audioTrack) Unbind(ctx webrtc.TrackLocalContext) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, b := range t.bindings {
		if b.id == ctx.ID() {
			t.bindings = append(t.bindings[:i], t.bindings[i+1:]...)
			return nil
		}
	}
	return webrtc.ErrUnbindFailed
}

// ticks is d in units of the audio clock.
func ticks(d time.Duration) uint32 {
	return uint32(d * SampleRate / time.Second)
}

// WriteSample sends one Opus packet lasting duration, unless an event is
// being sent.
func (t *audioTrack) WriteSample(data []byte, duration time.Duration) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.inEvent {
		t.ts += ticks(duration)
		return nil
	}
	err := t.writeLocked(false, data, func(b audioBinding) (webrtc.PayloadType, bool) { return b.opusPT, true })
	t.ts += ticks(duration)
	return err
}

// writeLocked sends payload with timestamp t.ts and the next sequence
// number, as the payload type pt gives for each binding, skipping those
// it gives none.
func (t *audioTrack) writeLocked(marker bool, payload []byte, pt func(audioBinding) (webrtc.PayloadType, bool)) error {
	var errs []error
	for _, b := range t.bindings {
		typ, ok := pt(b)
		if !ok {
			continue
		}
		header := rtp.Header{Version: 2, Marker: marker, PayloadType: uint8(typ), SequenceNumber: t.seq, Timestamp: t.ts, SSRC: uint32(b.ssrc)}
		if _, err := b.stream.WriteRTP(&header, payload); err != nil {
			errs = append(errs, err)
		}
	}
	t.seq++
	return errors.Join(errs...)
}

// dtmfEvents are RFC 4733 §3.2's event codes for the keypad's keys.
var dtmfEvents = map[rune]byte{
	'0': 0, '1': 1, '2': 2, '3': 3, '4': 4, '5': 5, '6': 6, '7': 7, '8': 8, '9': 9,
	'*': 10, '#': 11, 'A': 12, 'B': 13, 'C': 14, 'D': 15,
}

// ValidDTMF reports whether every character of digits is a keypad key:
// 0-9, *, # or A-D.
func ValidDTMF(digits string) bool {
	for _, r := range digits {
		if _, ok := dtmfEvents[r]; !ok {
			return false
		}
	}
	return digits != ""
}

// DTMF timing: each tone lasts dtmfTone, updated every dtmfStep, its end
// sent three times (RFC 4733 §2.5.1.4), with dtmfGap of audio before the
// next.
const (
	dtmfTone   = 160 * time.Millisecond
	dtmfStep   = 20 * time.Millisecond
	dtmfGap    = 80 * time.Millisecond
	dtmfVolume = 10 // -10 dBm0
)

// hasDTMF reports whether the peer takes telephone events.
func (t *audioTrack) hasDTMF() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range t.bindings {
		if b.hasEvent {
			return true
		}
	}
	return false
}

// sendDTMF sends digits as telephone events, one after another, blocking
// until they're sent.
func (t *audioTrack) sendDTMF(digits string) error {
	if !ValidDTMF(digits) {
		return fmt.Errorf("not keypad keys: %q", digits)
	}
	t.dtmf.Lock()
	defer t.dtmf.Unlock()
	if !t.hasDTMF() {
		return ErrNoDTMF
	}
	for i, r := range digits {
		if i > 0 {
			time.Sleep(dtmfGap)
		}
		if err := t.sendEvent(dtmfEvents[r]); err != nil {
			return err
		}
	}
	return nil
}

// sendEvent sends one telephone event: updates every dtmfStep for
// dtmfTone, all stamped with when it started.
func (t *audioTrack) sendEvent(code byte) error {
	t.mu.Lock()
	t.inEvent = true
	start := t.ts
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		// Audio resumes after the event, whether or not it went on
		// advancing the clock meanwhile.
		if end := start + ticks(dtmfTone); int32(end-t.ts) > 0 {
			t.ts = end
		}
		t.inEvent = false
		t.mu.Unlock()
	}()

	eventPT := func(b audioBinding) (webrtc.PayloadType, bool) { return b.eventPT, b.hasEvent }
	send := func(first, end bool, d time.Duration) error {
		t.mu.Lock()
		defer t.mu.Unlock()
		now := t.ts
		t.ts = start
		err := t.writeLocked(first, eventPayload(code, end, ticks(d)), eventPT)
		t.ts = now
		return err
	}
	for d := dtmfStep; d < dtmfTone; d += dtmfStep {
		if err := send(d == dtmfStep, false, d); err != nil {
			return err
		}
		time.Sleep(dtmfStep)
	}
	for range 3 {
		if err := send(false, true, dtmfTone); err != nil {
			return err
		}
		time.Sleep(dtmfStep)
	}
	return nil
}

// eventPayload is an RFC 4733 §2.3 telephone event payload.
func eventPayload(code byte, end bool, duration uint32) []byte {
	flags := byte(dtmfVolume)
	if end {
		flags |= 0x80
	}
	return []byte{code, flags, byte(duration >> 8), byte(duration)}
}
