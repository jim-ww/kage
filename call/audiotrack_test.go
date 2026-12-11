package call

import (
	"sync"
	"testing"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

type sentPacket struct {
	header  rtp.Header
	payload []byte
}

// fakeTrackContext is a binding that records what's written to it.
type fakeTrackContext struct {
	codecs []webrtc.RTPCodecParameters
	mu     sync.Mutex
	sent   []sentPacket
}

func (f *fakeTrackContext) CodecParameters() []webrtc.RTPCodecParameters { return f.codecs }
func (f *fakeTrackContext) HeaderExtensions() []webrtc.RTPHeaderExtensionParameter {
	return nil
}
func (f *fakeTrackContext) SSRC() webrtc.SSRC                       { return 1234 }
func (f *fakeTrackContext) SSRCRetransmission() webrtc.SSRC         { return 0 }
func (f *fakeTrackContext) SSRCForwardErrorCorrection() webrtc.SSRC { return 0 }
func (f *fakeTrackContext) WriteStream() webrtc.TrackLocalWriter    { return f }
func (f *fakeTrackContext) ID() string                              { return "ctx" }
func (f *fakeTrackContext) RTCPReader() interceptor.RTCPReader      { return nil }
func (f *fakeTrackContext) Write(b []byte) (int, error)             { return len(b), nil }
func (f *fakeTrackContext) WriteRTP(h *rtp.Header, payload []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentPacket{*h, append([]byte(nil), payload...)})
	return len(payload), nil
}

var opusCodec = webrtc.RTPCodecParameters{
	RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: SampleRate, Channels: 2},
	PayloadType:        111,
}

func TestAudioTrackDTMF(t *testing.T) {
	event := telephoneEventCodec
	event.PayloadType = 101
	ctx := &fakeTrackContext{codecs: []webrtc.RTPCodecParameters{opusCodec, event}}
	track := newAudioTrack()
	if _, err := track.Bind(ctx); err != nil {
		t.Fatal(err)
	}
	if err := track.WriteSample([]byte{1}, 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := track.sendDTMF("5"); err != nil {
		t.Fatal(err)
	}
	if err := track.WriteSample([]byte{2}, 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}

	sent := ctx.sent
	first, last := sent[0], sent[len(sent)-1]
	if first.header.PayloadType != 111 || last.header.PayloadType != 111 {
		t.Fatalf("audio payload types %d, %d", first.header.PayloadType, last.header.PayloadType)
	}
	events := sent[1 : len(sent)-1]
	if len(events) != 7+3 {
		t.Fatalf("%d event packets, want 10", len(events))
	}
	for i, p := range events {
		if p.header.PayloadType != 101 || p.header.SSRC != 1234 {
			t.Errorf("event %d: pt %d ssrc %d", i, p.header.PayloadType, p.header.SSRC)
		}
		if p.header.Timestamp != first.header.Timestamp+960 {
			t.Errorf("event %d: timestamp %d, want the event's start %d", i, p.header.Timestamp, first.header.Timestamp+960)
		}
		if p.header.Marker != (i == 0) {
			t.Errorf("event %d: marker %v", i, p.header.Marker)
		}
		end := p.payload[1]&0x80 != 0
		if p.payload[0] != 5 || end != (i >= 7) || p.payload[1]&0x3f != dtmfVolume {
			t.Errorf("event %d: payload %v", i, p.payload)
		}
	}
	if d := uint32(events[9].payload[2])<<8 | uint32(events[9].payload[3]); d != ticks(dtmfTone) {
		t.Errorf("end duration %d, want %d", d, ticks(dtmfTone))
	}
	for i := 1; i < len(sent); i++ {
		if sent[i].header.SequenceNumber != sent[i-1].header.SequenceNumber+1 {
			t.Fatalf("sequence breaks at %d", i)
		}
	}
	if last.header.Timestamp < first.header.Timestamp+960+ticks(dtmfTone) {
		t.Errorf("audio after the event at %d, inside it", last.header.Timestamp)
	}
}

func TestAudioTrackNoDTMF(t *testing.T) {
	ctx := &fakeTrackContext{codecs: []webrtc.RTPCodecParameters{opusCodec}}
	track := newAudioTrack()
	if _, err := track.Bind(ctx); err != nil {
		t.Fatal(err)
	}
	if err := track.sendDTMF("1"); err != ErrNoDTMF {
		t.Errorf("err %v, want ErrNoDTMF", err)
	}
	if err := track.sendDTMF("1x"); err == nil {
		t.Error("sent a key that isn't on a keypad")
	}
}
