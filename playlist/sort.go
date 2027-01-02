package playlist

import (
	"cmp"
	"slices"
	"strings"
)

// SortKeys lists the view orders that SortBy accepts, in cycle order. The
// empty key is the order the tracks were loaded in.
var SortKeys = []string{"", "title", "artist", "album"}

// SortKey returns the view order last applied with SortBy.
func (p *Playlist) SortKey() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.sortKey
}

// SortBy reorders the tracks by key. The current track and the play-next queue
// keep pointing at the same tracks. With shuffle off, playback follows the new
// order.
func (p *Playlist) SortBy(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sortKey = key
	p.revision++
	n := len(p.tracks)
	if n < 2 {
		return
	}
	// Remember the loaded order the first time, so it can be restored. Tracks
	// added after that sort behind the others.
	if !slices.ContainsFunc(p.tracks, func(t Track) bool { return t.loadedPos > 0 }) {
		for i := range p.tracks {
			p.tracks[i].loadedPos = int32(i + 1)
		}
	}
	rank := func(t Track) int {
		if t.loadedPos == 0 {
			return int(^uint(0) >> 1)
		}
		return int(t.loadedPos)
	}
	text := func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) }
	sorted := make([]int, n) // new row -> old row
	for i := range sorted {
		sorted[i] = i
	}
	slices.SortStableFunc(sorted, func(i, j int) int {
		a, b := p.tracks[i], p.tracks[j]
		switch key {
		case "title":
			return cmp.Or(text(a.Title, b.Title), text(a.Artist, b.Artist))
		case "artist":
			return cmp.Or(text(a.Artist, b.Artist), text(a.Album, b.Album), cmp.Compare(a.TrackNumber, b.TrackNumber))
		case "album":
			return cmp.Or(text(a.Album, b.Album), cmp.Compare(a.TrackNumber, b.TrackNumber))
		}
		return cmp.Compare(rank(a), rank(b))
	})
	tracks := make([]Track, n)
	positions := make([]int, n) // old row -> new row
	for to, from := range sorted {
		tracks[to] = p.tracks[from]
		positions[from] = to
	}
	p.tracks = tracks
	for i, idx := range p.order {
		p.order[i] = positions[idx]
	}
	for i, idx := range p.queue {
		p.queue[i] = positions[idx]
	}
	p.rebuildQueuePositions()
	if p.queuedIdx >= 0 {
		p.queuedIdx = positions[p.queuedIdx]
	}
	// pos is past the end when a removal took the last track while a queued
	// track plays.
	if !p.shuffle && p.pos < len(p.order) {
		cur := p.order[p.pos]
		for i := range p.order {
			p.order[i] = i
		}
		p.pos = cur
	}
	p.rebuildOrderPos()
}
