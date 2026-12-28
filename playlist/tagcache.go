package playlist

import (
	"encoding/json"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/internal/fileutil"
)

const tagCacheMaxEntries = 50_000

// tagCacheEntry is the subset of a Track that readTags reads from a local
// file's tags. The path is the map key, and the stat fields invalidate it.
type tagCacheEntry struct {
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
	Art     bool   `json:"art,omitempty"`
	Used    int64  `json:"used"`
	Title   string `json:"title,omitempty"`
	Artist  string `json:"artist,omitempty"`
	Album   string `json:"album,omitempty"`
	Genre   string `json:"genre,omitempty"`
	Year    int    `json:"year,omitempty"`
	Track   int    `json:"track,omitempty"`
	Disc    int    `json:"disc,omitempty"`
	Lyrics  string `json:"lyrics,omitempty"`
	ArtURL  string `json:"art_url,omitempty"`
}

type tagCacheState struct {
	mu      sync.Mutex
	saveMu  sync.Mutex
	enabled bool
	path    string
	loaded  bool
	dirty   bool
	files   map[string]tagCacheEntry
	timer   *time.Timer
}

var sharedTagCache tagCacheState

// ConfigureTagCache enables the persistent tag cache at path. An empty path
// disables the cache. It is meant to be called once at process start; tests
// call it again to reload the file.
func ConfigureTagCache(path string) {
	c := &sharedTagCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.enabled = path != ""
	c.path = path
	c.loaded = false
	c.dirty = false
	c.files = nil
}

func (c *tagCacheState) loadLocked() {
	if c.loaded || !c.enabled {
		return
	}
	c.loaded = true
	data, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	var disk map[string]tagCacheEntry
	if json.Unmarshal(data, &disk) != nil || len(disk) == 0 {
		return
	}
	c.files = make(map[string]tagCacheEntry, len(disk))
	for path, e := range disk {
		if len(c.files) >= tagCacheMaxEntries {
			break
		}
		if path == "" || e.Size < 0 {
			continue
		}
		c.files[path] = e
	}
}

func tagCacheGet(path string, info os.FileInfo, cacheArt bool) (Track, bool) {
	c := &sharedTagCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.enabled {
		return Track{}, false
	}
	c.loadLocked()
	e, ok := c.files[path]
	if !ok || e.Size != info.Size() || e.ModTime != info.ModTime().UnixNano() {
		return Track{}, false
	}
	if cacheArt && !e.Art {
		return Track{}, false
	}
	e.Used = time.Now().UnixNano()
	c.files[path] = e
	return tagEntryTrack(path, e, cacheArt), true
}

func tagEntryTrack(path string, e tagCacheEntry, cacheArt bool) Track {
	art := e.ArtURL
	if !cacheArt {
		art = ""
	}
	return Track{
		Path:           path,
		Title:          e.Title,
		Artist:         e.Artist,
		Album:          e.Album,
		Genre:          e.Genre,
		Year:           e.Year,
		TrackNumber:    e.Track,
		DiscNumber:     e.Disc,
		EmbeddedLyrics: e.Lyrics,
		AlbumArtURL:    art,
	}
}

func tagCachePut(path string, info os.FileInfo, cacheArt bool, t Track) {
	c := &sharedTagCache
	c.mu.Lock()
	if !c.enabled {
		c.mu.Unlock()
		return
	}
	c.loadLocked()
	e := tagCacheEntry{
		Size:    info.Size(),
		ModTime: info.ModTime().UnixNano(),
		Art:     cacheArt,
		Used:    time.Now().UnixNano(),
		Title:   t.Title,
		Artist:  t.Artist,
		Album:   t.Album,
		Genre:   t.Genre,
		Year:    t.Year,
		Track:   t.TrackNumber,
		Disc:    t.DiscNumber,
		Lyrics:  t.EmbeddedLyrics,
		ArtURL:  t.AlbumArtURL,
	}
	if c.files == nil {
		c.files = make(map[string]tagCacheEntry)
	}
	c.files[path] = e
	c.dirty = true
	if c.timer == nil {
		c.timer = time.AfterFunc(time.Second, func() { FlushTagCache() })
	}
	c.mu.Unlock()
}

// FlushTagCache writes pending tag cache entries to its store. A process that
// configured no cache does nothing.
func FlushTagCache() {
	c := &sharedTagCache
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	if !c.enabled || !c.dirty || c.path == "" {
		c.mu.Unlock()
		return
	}
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	entries := make(map[string]tagCacheEntry, len(c.files))
	for path, e := range c.files {
		entries[path] = e
	}
	if len(entries) > tagCacheMaxEntries {
		type usedKey struct {
			path string
			used int64
		}
		all := make([]usedKey, 0, len(entries))
		for path, e := range entries {
			all = append(all, usedKey{path, e.Used})
		}
		sort.Slice(all, func(i, j int) bool { return all[i].used < all[j].used })
		for _, k := range all[:len(all)-tagCacheMaxEntries] {
			delete(entries, k.path)
		}
	}
	store := c.path
	c.dirty = false
	c.mu.Unlock()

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
