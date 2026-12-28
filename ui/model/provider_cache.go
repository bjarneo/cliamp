package model

import (
	"encoding/json"
	"os"
	"sync"

	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/playlist"
)

const providerListCacheMax = 5000

// providerListCache keeps the last rows of each provider so the pane can paint
// them at once on the next start while the live list loads.
type providerListCache struct {
	mu     sync.Mutex
	path   string
	lists  map[string][]playlist.PlaylistInfo
	loaded bool
}

func (c *providerListCache) ensureLoaded() {
	if c.loaded || c.path == "" {
		return
	}
	c.loaded = true
	data, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	var disk map[string][]playlist.PlaylistInfo
	if json.Unmarshal(data, &disk) != nil {
		return
	}
	c.lists = make(map[string][]playlist.PlaylistInfo, len(disk))
	for name, lists := range disk {
		if name != "" && len(lists) > 0 && len(lists) <= providerListCacheMax {
			c.lists[name] = lists
		}
	}
}

// SetProviderListCachePath makes the last provider pane rows persist at path.
func (m *Model) SetProviderListCachePath(path string) {
	c := &m.ensureRuntime().providerLists
	c.mu.Lock()
	c.path = path
	c.loaded = false
	c.lists = nil
	c.ensureLoaded()
	c.mu.Unlock()
	if m.provider != nil && len(m.provPane.lists) == 0 {
		m.showCachedProviderLists()
	}
}

// showCachedProviderLists paints the cached rows of the active provider and
// treats them as a ready list while the live fetch runs behind them. Without
// this the pane's keys disappear and reappear as loading ends, flicking the
// bottom help bar even though the rows never change.
func (m *Model) showCachedProviderLists() bool {
	if m.provider == nil {
		return false
	}
	lists, ok := m.cachedProviderLists(m.provider.Name())
	if !ok {
		return false
	}
	m.replaceProviderLists(lists)
	m.provPane.loading = false
	return true
}

func (m *Model) cachedProviderLists(name string) ([]playlist.PlaylistInfo, bool) {
	c := &m.ensureRuntime().providerLists
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureLoaded()
	lists := c.lists[name]
	if len(lists) == 0 {
		return nil, false
	}
	return clonePlaylistInfos(lists), true
}

func clonePlaylistInfos(lists []playlist.PlaylistInfo) []playlist.PlaylistInfo {
	return append([]playlist.PlaylistInfo(nil), lists...)
}

func (m *Model) saveProviderLists(name string, lists []playlist.PlaylistInfo) {
	if name == "" || len(lists) == 0 || len(lists) > providerListCacheMax {
		return
	}
	c := &m.ensureRuntime().providerLists
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureLoaded()
	if c.lists == nil {
		c.lists = make(map[string][]playlist.PlaylistInfo)
	}
	c.lists[name] = clonePlaylistInfos(lists)
	if c.path == "" {
		return
	}
	entries := make(map[string][]playlist.PlaylistInfo, len(c.lists))
	for key, value := range c.lists {
		entries[key] = clonePlaylistInfos(value)
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return
	}
	_ = fileutil.WriteFileAtomic(c.path, data, 0o600)
}

func (m *Model) deleteProviderLists(name string) {
	c := &m.ensureRuntime().providerLists
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureLoaded()
	if _, ok := c.lists[name]; !ok {
		return
	}
	delete(c.lists, name)
	if c.path == "" {
		return
	}
	data, err := json.Marshal(c.lists)
	if err != nil {
		return
	}
	_ = fileutil.WriteFileAtomic(c.path, data, 0o600)
}
