// Package audioinfo reads local media metadata outside the playback pipeline.
package audioinfo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

// probes is the number of files that Cache.Durations reads at the same time.
const probes = 4

// Cache keeps the length of each file that it read, until the size or the date
// of the file changes. The zero value is ready for use.
type Cache struct {
	mu    sync.Mutex
	files map[string]cachedFile
}

type cachedFile struct {
	size    int64
	modTime time.Time
	secs    int
}

// Durations returns the length of each file in whole seconds. The length is 0
// for a file that ffprobe cannot read, and for a file that the call did not
// reach before ctx ended. The next call goes on with the files that are left.
func (c *Cache) Durations(ctx context.Context, paths []string) map[string]int {
	found := make([]int, len(paths))
	var next atomic.Int64
	var workers sync.WaitGroup
	for range probes {
		workers.Go(func() {
			for ctx.Err() == nil {
				i := next.Add(1) - 1
				if i >= int64(len(paths)) {
					return
				}
				found[i] = c.duration(ctx, paths[i])
			}
		})
	}
	workers.Wait()
	lengths := make(map[string]int, len(paths))
	for i, path := range paths {
		lengths[path] = found[i]
	}
	return lengths
}

func (c *Cache) duration(ctx context.Context, path string) int {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return 0
	}
	c.mu.Lock()
	known, ok := c.files[path]
	c.mu.Unlock()
	if ok && known.size == info.Size() && known.modTime.Equal(info.ModTime()) {
		return known.secs
	}
	abs, err := filepath.Abs(path) // ffprobe reads a:b.mp3 as a protocol.
	if err != nil {
		return 0
	}
	secs := Duration(ctx, abs)
	if ctx.Err() == nil { // Else ffprobe ended early.
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.files == nil {
			c.files = make(map[string]cachedFile)
		}
		c.files[path] = cachedFile{size: info.Size(), modTime: info.ModTime(), secs: secs}
	}
	return secs
}

// Duration returns whole seconds, or zero when ffprobe cannot read the file.
func Duration(ctx context.Context, path string) int {
	if f, err := os.Open(path); err == nil {
		chained := ChainedOgg(f)
		f.Close()
		if chained {
			return 0 // ffprobe gives the length of the last stream.
		}
	}
	// ffprobe must not read a path such as tcp://host as a network address.
	cmd := exec.CommandContext(ctx, "ffprobe", "-protocol_whitelist", "file", "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", "-i", "file:"+path)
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
