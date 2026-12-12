// Package audioinfo reads local media metadata outside the playback pipeline.
package audioinfo

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
)

// Duration returns whole seconds, or zero when ffprobe cannot read the file.
func Duration(ctx context.Context, path string) int {
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", "-i", path)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil || seconds <= 0 {
		return 0
	}
	return max(0, int(seconds))
}
