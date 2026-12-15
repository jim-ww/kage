package main

import (
	"testing"

	"github.com/jim-ww/kage/call"
	"github.com/jim-ww/kage/config"
)

// TestAReloadKeepsTheVideoQualityPicked checks a config reload leaves the
// video quality picked in a call, which config.toml couldn't take, unless
// the file changed it.
func TestAReloadKeepsTheVideoQualityPicked(t *testing.T) {
	t.Cleanup(func() {
		videoQualityInFile.loaded, videoQualityInFile.value = false, ""
		videoQuality.Store(0)
	})
	applyVideoQualityFromFile(config.Config{CallsConfig: config.CallsConfig{VideoQuality: "medium"}})
	if got := currentVideoQuality(); got != call.VideoQualityFromString("medium") {
		t.Fatalf("at start: %v, want medium", got)
	}

	videoQuality.Store(int32(call.VideoQualityFromString("high"))) // picked; the file stays
	applyVideoQualityFromFile(config.Config{CallsConfig: config.CallsConfig{VideoQuality: "medium"}})
	if got := currentVideoQuality(); got != call.VideoQualityFromString("high") {
		t.Fatalf("after a reload: %v, want the high picked", got)
	}

	applyVideoQualityFromFile(config.Config{CallsConfig: config.CallsConfig{VideoQuality: "low"}})
	if got := currentVideoQuality(); got != call.VideoQualityFromString("low") {
		t.Fatalf("after the file changed it: %v, want low", got)
	}
}
