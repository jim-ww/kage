package cmdline

import (
	"strings"
	"testing"
)

func build(t *testing.T, raw map[string]map[string]any, prog Program, l Line) string {
	t.Helper()
	args, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(args.Build(prog, l), " ")
}

func TestBuildReplacesAddsAndRemoves(t *testing.T) {
	l := Line{
		Options: []Option{Opt("-w", "screen"), Opt("-f", "15"), Opt("-v", "no")},
		Tail:    []string{"-o", "/dev/stdout"},
	}
	got := build(t, map[string]map[string]any{"gpu_screen_recorder": {
		"-f":      int64(30),
		"-v":      false,
		"-cursor": "no",
		"-bare":   true,
	}}, GPUScreenRecorder, l)
	if want := "-w screen -f 30 -bare -cursor no -o /dev/stdout"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestBuildWithoutSettings(t *testing.T) {
	l := Line{Options: []Option{Opt("-f", "v4l2")}, Tail: []string{"-i", "/dev/video0"}}
	if got := strings.Join(Args(nil).Build(CameraInput, l), " "); got != "-f v4l2 -i /dev/video0" {
		t.Fatal(got)
	}
}

func TestBuildMergesRepeatedSubSettings(t *testing.T) {
	l := Line{
		Options: []Option{Opt("-c", "libx264"), Opt("-p", "tune=zerolatency"), Opt("-p", "b=800k"), Opt("-r", "15")},
		Tail:    []string{"-f", "/dev/stdout"},
	}
	got := build(t, map[string]map[string]any{"wf_recorder": {
		"--codec-param": map[string]any{"b": "2M", "tune": false, "preset": "veryfast"},
	}}, WFRecorder, l)
	if want := "-c libx264 -p b=2M -p preset=veryfast -r 15 -f /dev/stdout"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestBuildMergesJoinedSubSettings(t *testing.T) {
	l := Line{Options: []Option{Opt("-ffmpeg-video-opts", "profile=constrained_baseline;coder=cavlc")}}
	got := build(t, map[string]map[string]any{"gpu_screen_recorder": {
		"-ffmpeg-video-opts": map[string]any{"refs": int64(1)},
	}}, GPUScreenRecorder, l)
	if want := "-ffmpeg-video-opts profile=constrained_baseline;coder=cavlc;refs=1"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestParseRejects(t *testing.T) {
	for name, raw := range map[string]map[string]map[string]any{
		"unknown program":   {"obs": {"-x": "1"}},
		"no dash":           {"camera": {"crf": "20"}},
		"locked":            {"camera": {"-c:v": "libx265"}},
		"locked alias":      {"wf_recorder": {"--muxer": "mp4"}},
		"locked sub":        {"gpu_screen_recorder": {"-ffmpeg-video-opts": map[string]any{"profile": "high"}}},
		"sub not a table":   {"wf_recorder": {"-p": "preset=fast"}},
		"table on a scalar": {"camera": {"-crf": map[string]any{"a": "b"}}},
		"array value":       {"camera": {"-crf": []any{"20"}}},
	} {
		if _, err := Parse(raw); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
}
