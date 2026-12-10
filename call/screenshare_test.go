package call

import (
	"bytes"
	"encoding/binary"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/call/cmdline"
)

// TestScreenShareRunGroupsNALsIntoFrames verifies that Run buffers SPS/PPS/
// slice NALs belonging to the same picture into a single write() call,
// rather than invoking write once per NAL - see the comment on Run for why
// that distinction matters for how pion packetizes and timestamps the RTP
// stream.
func TestScreenShareRunGroupsNALsIntoFrames(t *testing.T) {
	// splitNextNAL's search for the *next* start code begins 3 bytes into
	// the current NAL's payload (to avoid matching the current NAL's own
	// header as a false start code), so payloads here need to be longer
	// than that to be found correctly.
	sps := []byte{0, 0, 0, 1, 0x67, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa}
	pps := []byte{0, 0, 0, 1, 0x68, 0xbb, 0xbb, 0xbb, 0xbb, 0xbb}
	slice1 := []byte{0, 0, 0, 1, 0x65, 0xcc, 0xcc, 0xcc, 0xcc, 0xcc} // IDR slice, type 5
	slice2 := []byte{0, 0, 0, 1, 0x41, 0xdd, 0xdd, 0xdd, 0xdd, 0xdd} // non-IDR slice, type 1
	trailing := []byte{0, 0, 0, 1, 0x41, 0xee, 0xee, 0xee, 0xee, 0xee}

	var stream []byte
	stream = append(stream, sps...)
	stream = append(stream, pps...)
	stream = append(stream, slice1...)
	stream = append(stream, slice2...)
	// splitNextNAL only emits a NAL once the *next* one's start code has
	// arrived, so a trailing NAL is needed to flush slice2 out of buf.
	stream = append(stream, trailing...)

	pr, pw := io.Pipe()
	go func() {
		pw.Write(stream)
		pw.Close()
	}()

	s := &ScreenShare{&annexBSource{&captureProcess{label: "screen share", stdout: pr, stderr: &syncBuffer{}, done: make(chan struct{})}}}

	var frames [][]byte
	err := s.Run(func(frame []byte, _ time.Duration) error {
		cp := make([]byte, len(frame))
		copy(cp, frame)
		frames = append(frames, cp)
		return nil
	})
	// The stream ending without Stop means the capture process exited on
	// its own - an error, carrying its last stderr line when there is one.
	if err == nil {
		t.Fatal("Run returned nil for a capture stream that ended on its own")
	}

	if len(frames) != 2 {
		t.Fatalf("got %d frames, want 2: %v", len(frames), frames)
	}

	wantFrame1 := append(append([]byte{}, sps...), append(pps, slice1...)...)
	if !bytes.Equal(frames[0], wantFrame1) {
		t.Errorf("frame 0 = %x, want %x (SPS+PPS+slice grouped together)", frames[0], wantFrame1)
	}
	if !bytes.Equal(frames[1], slice2) {
		t.Errorf("frame 1 = %x, want %x", frames[1], slice2)
	}
}

func TestRunReportsCaptureExitReason(t *testing.T) {
	pr, pw := io.Pipe()
	pw.Close()
	stderr := &syncBuffer{}
	stderr.Write([]byte("ffmpeg version 9\n  configuration: ...\n[video4linux2] /dev/video0: No such file or directory\n\n"))
	s := &annexBSource{&captureProcess{label: "camera", stdout: pr, stderr: stderr, done: make(chan struct{})}}
	err := s.Run(func([]byte, time.Duration) error { return nil })
	if err == nil || err.Error() != "[video4linux2] /dev/video0: No such file or directory" {
		t.Fatalf("Run error = %v, want the last stderr line", err)
	}
}

// TestSplitNextNALDoesNotDropMiddleNALs guards against a regression where a
// NAL sandwiched between two others (e.g. PPS between SPS and the first
// slice) was silently discarded: splitNextNAL returned each NAL's own
// leading start code stripped but the *following* NAL's start code
// appended, so the next call's search started past that following NAL's
// header and skipped straight to the one after it.
func TestSplitNextNALDoesNotDropMiddleNALs(t *testing.T) {
	sps := []byte{0, 0, 0, 1, 0x67, 0xaa, 0xaa, 0xaa, 0xaa, 0xaa}
	pps := []byte{0, 0, 0, 1, 0x68, 0xbb, 0xbb, 0xbb, 0xbb, 0xbb}
	slice1 := []byte{0, 0, 0, 1, 0x65, 0xcc, 0xcc, 0xcc, 0xcc, 0xcc}
	trailing := []byte{0, 0, 0, 1, 0x41, 0xdd, 0xdd, 0xdd, 0xdd, 0xdd}

	var buf []byte
	buf = append(buf, sps...)
	buf = append(buf, pps...)
	buf = append(buf, slice1...)
	buf = append(buf, trailing...)

	var got [][]byte
	for {
		nal, rest, ok := splitNextNAL(buf)
		if !ok {
			break
		}
		cp := make([]byte, len(nal))
		copy(cp, nal)
		got = append(got, cp)
		buf = rest
	}

	want := [][]byte{sps, pps, slice1}
	if len(got) != len(want) {
		t.Fatalf("got %d NALs, want %d: %x", len(got), len(want), got)
	}
	for i := range want {
		if !bytes.Equal(got[i], want[i]) {
			t.Errorf("NAL %d = %x, want %x", i, got[i], want[i])
		}
	}
}

func TestIsVCLNAL(t *testing.T) {
	cases := []struct {
		name string
		nal  []byte
		want bool
	}{
		{"sps 4-byte start code", []byte{0, 0, 0, 1, 0x67, 0xaa}, false},
		{"pps 3-byte start code", []byte{0, 0, 1, 0x68, 0xbb}, false},
		{"idr slice", []byte{0, 0, 0, 1, 0x65, 0xcc}, true},
		{"non-idr slice", []byte{0, 0, 1, 0x41, 0xdd}, true},
		{"sei", []byte{0, 0, 0, 1, 0x06, 0xee}, false},
		{"empty", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isVCLNAL(tc.nal); got != tc.want {
				t.Errorf("isVCLNAL(%x) = %v, want %v", tc.nal, got, tc.want)
			}
		})
	}
}

// TestGPUScreenRecorderCmdFollowsQuality verifies the quality preset reaches
// gpu-screen-recorder as both a resolution limit and a CBR bitrate, and that
// it writes raw H.264 to stdout rather than a container Run can't parse.
func TestGPUScreenRecorderCmdFollowsQuality(t *testing.T) {
	args := gpuScreenRecorderCmd(VideoQualityLow.profile(), nil).Args
	want := map[string]string{
		"-c":  "h264",
		"-k":  "h264",
		"-s":  "640x480",
		"-bm": "cbr",
		"-q":  "800",
		"-o":  "/dev/stdout",
	}
	got := map[string]string{}
	for i := 1; i+1 < len(args); i += 2 {
		got[args[i]] = args[i+1]
	}
	for flag, v := range want {
		if got[flag] != v {
			t.Errorf("%s = %q, want %q (args: %v)", flag, got[flag], v, args)
		}
	}
}

func TestScreenRecorderFromString(t *testing.T) {
	for in, want := range map[string]ScreenRecorder{
		"":                    ScreenRecorderGPU,
		"wf-recorder":         ScreenRecorderWF,
		"gpu-screen-recorder": ScreenRecorderGPU,
		"bogus":               ScreenRecorderGPU,
	} {
		if got := ScreenRecorderFromString(in); got != want {
			t.Errorf("ScreenRecorderFromString(%q) = %v, want %v", in, got, want)
		}
	}
}

// ivfStream builds an IVF stream holding frames.
func ivfStream(frames ...[]byte) []byte {
	hdr := make([]byte, 32)
	copy(hdr, "DKIF")
	binary.LittleEndian.PutUint16(hdr[6:], 32)
	copy(hdr[8:], "VP80")
	out := hdr
	for i, f := range frames {
		fh := make([]byte, 12)
		binary.LittleEndian.PutUint32(fh, uint32(len(f)))
		binary.LittleEndian.PutUint64(fh[4:], uint64(i))
		out = append(append(out, fh...), f...)
	}
	return out
}

func TestIVFSourceRunSplitsFrames(t *testing.T) {
	want := [][]byte{{0x10, 1, 2, 3}, {0x11}, {0x11, 4, 5}}
	pr, pw := io.Pipe()
	go func() {
		// Split mid-header, as a pipe may deliver it.
		stream := ivfStream(want...)
		pw.Write(stream[:40])
		pw.Write(stream[40:])
		pw.Close()
	}()
	s := &ivfSource{&captureProcess{label: "camera", stdout: pr, stderr: &syncBuffer{}, done: make(chan struct{})}}
	var got [][]byte
	err := s.Run(func(frame []byte, _ time.Duration) error {
		got = append(got, frame)
		return nil
	})
	if err == nil {
		t.Error("Run returned nil for a capture stream that ended on its own")
	}
	if len(got) != len(want) {
		t.Fatalf("got %d frames, want %d: %x", len(got), len(want), got)
	}
	for i := range want {
		if !bytes.Equal(got[i], want[i]) {
			t.Errorf("frame %d = %x, want %x", i, got[i], want[i])
		}
	}
}

func TestIVFSourceRejectsOtherStreams(t *testing.T) {
	s := &ivfSource{&captureProcess{label: "camera", stdout: io.NopCloser(strings.NewReader(strings.Repeat("x", 64))), stderr: &syncBuffer{}, done: make(chan struct{})}}
	if err := s.Run(func([]byte, time.Duration) error { return nil }); err == nil || !strings.Contains(err.Error(), "IVF") {
		t.Errorf("Run error = %v, want one about IVF", err)
	}
}

// TestVP8TranscodeYieldsKeyframeFirst runs the transcode gpu-screen-recorder's
// H.264 goes through for a VP8 peer, fed by ffmpeg's test source: frames
// come out, a keyframe first.
func TestVP8TranscodeYieldsKeyframeFirst(t *testing.T) {
	if err := exec.Command("ffmpeg", "-hide_banner", "-h", "encoder=libvpx").Run(); err != nil {
		t.Skipf("no ffmpeg with libvpx: %v", err)
	}
	src := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=size=320x240:rate=15", "-t", "2",
		"-pix_fmt", "yuv420p", "-c:v", "libx264", "-profile:v", "baseline", "-tune", "zerolatency",
		"-f", "h264", "-")
	s, err := startSource("screen share", VideoCodecVP8, src, vp8TranscodeCmd(VideoQualityVeryLow.profile(), nil))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	var frames [][]byte
	err = s.Run(func(frame []byte, _ time.Duration) error {
		frames = append(frames, frame)
		return nil
	})
	if len(frames) == 0 {
		t.Fatalf("no frames (Run: %v)", err)
	}
	if frames[0][0]&1 != 0 {
		t.Errorf("first frame isn't a VP8 keyframe")
	}
}

func TestCaptureCommandsFollowCodec(t *testing.T) {
	profile := VideoQualityLow.profile()
	for name, args := range map[string][]string{
		"wf-recorder": wfRecorderCmd(profile, VideoCodecVP8, nil).Args,
		"camera":      cameraCmd("/dev/video0", profile, VideoCodecVP8, nil).Args,
		"transcode":   vp8TranscodeCmd(profile, nil).Args,
	} {
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "libvpx") || !strings.Contains(joined, "ivf") || !strings.Contains(joined, "800k") {
			t.Errorf("%s: %s, want libvpx at 800k into IVF", name, joined)
		}
	}
	if joined := strings.Join(cameraCmd("/dev/video0", profile, VideoCodecH264, nil).Args, " "); !strings.Contains(joined, "libx264") || !strings.Contains(joined, "-maxrate 800k") {
		t.Errorf("camera H.264: %s, want libx264 capped at 800k", joined)
	}
}

func TestCaptureCommandsTakeUserOptions(t *testing.T) {
	args, err := cmdline.Parse(map[string]map[string]any{
		"camera_input": {"-input_format": "mjpeg"},
		"camera":       {"-crf": int64(30), "-preset": "veryfast"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(cameraCmd("/dev/video0", VideoQualityLow.profile(), VideoCodecH264, args).Args[1:], " ")
	for _, want := range []string{"-input_format mjpeg -i /dev/video0", "-preset veryfast", "-crf 30", "-f h264 -"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	if strings.Count(got, "-crf") != 1 || strings.Count(got, "-preset") != 1 {
		t.Errorf("repeated flag: %s", got)
	}
}
