package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jim-ww/kage/call/cmdline"
)

func TestVideoArgs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write(`
[calls.video_args.camera_input]
"-input_format" = "mjpeg"
[calls.video_args.wf_recorder]
"-p" = { preset = "veryfast" }
`)
	cfg, _, err := loadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	args, err := cmdline.Parse(cfg.VideoArgs)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(args.Build(cmdline.CameraInput, cmdline.Line{Tail: []string{"-i", "/dev/video0"}}), " ")
	if got != "-input_format mjpeg -i /dev/video0" {
		t.Fatalf("camera input: %q", got)
	}

	write("[calls.video_args.gpu_screen_recorder]\n\"-o\" = \"/tmp/out.mp4\"\n")
	if _, _, err := loadConfigFile(path); err == nil || !strings.Contains(err.Error(), "-o") {
		t.Fatalf("locked flag: err = %v", err)
	}
}
