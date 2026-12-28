// Package audioinfo reads local media metadata outside the playback pipeline.
package audioinfo

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/playlist"
)

// probes is the number of files that Cache.Durations reads at the same time.
const probes = 4

// maxStoredEntries bounds the number of lengths kept in the on-disk cache.
const maxStoredEntries = 50_000

// Cache keeps the length of each file that it read, until the size or the date
// of the file changes. The zero value is ready for use. SetStore makes the
// cache persist across runs.
type Cache struct {
	mu     sync.Mutex
	files  map[string]cachedFile
	store  string
	loaded bool
	dirty  bool
	saveMu sync.Mutex
}

type cachedFile struct {
	size     int64
	modTime  time.Time
	secs     int
	lastUsed time.Time
}

type storedFile struct {
	Size    int64 `json:"size"`
	ModTime int64 `json:"mod_time"`
	Secs    int   `json:"secs"`
	Used    int64 `json:"used"`
}

// SetStore sets the JSON file that keeps the cache between runs. An empty path
// keeps the cache in memory only.
func (c *Cache) SetStore(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store = path
	c.loaded = false
	c.dirty = false
}

func (c *Cache) ensureLoadedLocked() {
	if c.loaded {
		return
	}
	c.loaded = true
	if c.store == "" {
		return
	}
	data, err := os.ReadFile(c.store)
	if err != nil {
		return
	}
	var disk map[string]storedFile
	if json.Unmarshal(data, &disk) != nil {
		return
	}
	if len(disk) == 0 {
		return
	}
	if c.files == nil {
		c.files = make(map[string]cachedFile, len(disk))
	}
	for path, e := range disk {
		if len(c.files) >= maxStoredEntries {
			break
		}
		if _, ok := c.files[path]; ok || e.Secs <= 0 || e.Secs > playlist.MaxDurationSecs || e.Size < 0 {
			continue
		}
		c.files[path] = cachedFile{
			size:     e.Size,
			modTime:  time.Unix(0, e.ModTime),
			secs:     e.Secs,
			lastUsed: time.Unix(0, e.Used),
		}
	}
}

// Durations returns the length of each file in whole seconds. The length is 0
// for a file that ffprobe cannot read, and for a file that the call did not
// reach before ctx ended. The next call goes on with the files that are left.
func (c *Cache) Durations(ctx context.Context, paths []string) map[string]int {
	c.mu.Lock()
	c.ensureLoadedLocked()
	c.mu.Unlock()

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
	if c.store != "" {
		c.save()
	}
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
	if ok && known.size == info.Size() && known.modTime.Equal(info.ModTime()) {
		known.lastUsed = time.Now()
		c.files[path] = known
		c.mu.Unlock()
		return known.secs
	}
	c.mu.Unlock()
	abs, err := filepath.Abs(path) // ffprobe reads a:b.mp3 as a protocol.
	if err != nil {
		return 0
	}
	secs := Duration(ctx, abs)
	if ctx.Err() == nil { // Else ffprobe ended early.
		c.mu.Lock()
		if c.files == nil {
			c.files = make(map[string]cachedFile)
		}
		c.files[path] = cachedFile{size: info.Size(), modTime: info.ModTime(), secs: secs, lastUsed: time.Now()}
		c.dirty = true
		c.mu.Unlock()
	}
	return secs
}

// save writes the cache to its store. Failures leave dirty set so a later call
// tries again.
func (c *Cache) save() {
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	if c.store == "" || !c.dirty {
		c.mu.Unlock()
		return
	}
	store := c.store
	entries := make(map[string]storedFile, len(c.files))
	for path, e := range c.files {
		if e.secs <= 0 || e.secs > playlist.MaxDurationSecs {
			continue
		}
		entries[path] = storedFile{Size: e.size, ModTime: e.modTime.UnixNano(), Secs: e.secs, Used: e.lastUsed.UnixNano()}
	}
	if len(entries) > maxStoredEntries {
		type keyUsed struct {
			path string
			used int64
		}
		all := make([]keyUsed, 0, len(entries))
		for path, e := range entries {
			all = append(all, keyUsed{path, e.Used})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].used < all[j].used })
		for _, k := range all[:len(all)-maxStoredEntries] {
			delete(entries, k.path)
		}
	}
	c.dirty = false
	c.mu.Unlock()
	if len(entries) == 0 {
		return
	}
	data, err := json.Marshal(entries)
	if err == nil {
		err = fileutil.WriteFileAtomic(store, data, 0o600)
	}
	if err != nil {
		c.mu.Lock()
		c.dirty = true
		c.mu.Unlock()
	}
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
	if secs, ok := nativeDuration(path); ok {
		return secs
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
