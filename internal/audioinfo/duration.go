// Package audioinfo reads local media metadata outside the playback pipeline.
package audioinfo

import (
	"context"
	"os/exec"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/playlist"
)

// Duration returns whole seconds, or zero when ffprobe cannot read the file.
func Duration(ctx context.Context, path string) int {
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", "-i", path)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	return parseDuration(string(out))
}

// parseDuration converts the ffprobe duration text to whole seconds. It returns
// 0 for text that is not a number, for NaN, for an infinity, for a value of 0
// or less, and for a value above playlist.MaxDurationSecs.
func parseDuration(out string) int {
	seconds, err := strconv.ParseFloat(strings.TrimSpace(out), 64)
	if err != nil || !(seconds > 0 && seconds <= playlist.MaxDurationSecs) {
		return 0
	}
	return int(seconds)
}
