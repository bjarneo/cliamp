// Package playlist manages an ordered track list with shuffle and repeat support.
package playlist

import (
	"maps"
	"math/rand"
	"slices"
	"sync"
)

// RepeatMode controls playlist repeat behavior.
type RepeatMode int

const (
	RepeatOff RepeatMode = iota
	RepeatAll
	RepeatOne
)

func (r RepeatMode) String() string {
	switch r {
	case RepeatAll:
		return "All"
	case RepeatOne:
		return "One"
	default:
		return "Off"
	}
}

// Playlist manages an ordered list of tracks with shuffle and repeat support.
// All exported methods are safe for concurrent use: the Bubbletea UI loop
// mutates the playlist while Wasm plugin goroutines read state through it.
type Playlist struct {
	mu             sync.RWMutex
	revision       uint64
	listRevision   uint64
	detailsFrom    uint64 // only SetTrack raised revision from here to detailsTo
	detailsTo      uint64
	tracks         []Track
	order          []int // indices into tracks, shuffled or sequential
	orderPos       []int // inverse map from track index to position in order
	pos            int   // current position in order
	shuffle        bool
	repeat         RepeatMode
	queue          []int       // track indices queued to play next
	queuePositions map[int]int // first 1-based queue position by track index
	queuedIdx      int         // track index currently playing from queue, -1 if none
	// posWaits is true when a removal took the track at pos away while a
	// queued track plays. The track that moved up to pos then plays next. It
	// counts only while queuedIdx is set.
	posWaits bool
	sortKey  string // view order last applied with SortBy
}

// PlaylistMeta holds a consistent snapshot of playlist metadata fields.
type PlaylistMeta struct {
	Revision    uint64
	Index       int
	Len         int
	QueueLen    int
	Shuffled    bool
	Repeat      RepeatMode
	HasNext     bool
	CurrentPath string
}

// Snapshot preserves the playback state or just the play-next queue.
// Its fields are intentionally private so callers can only return it to Restore
// or Rewind.
type Snapshot struct {
	tracks    []Track
	order     []int
	pos       int
	shuffle   bool
	repeat    RepeatMode
	queue     []int
	queuedIdx int
	posWaits  bool
	queueOnly bool
}

// QueueEntry identifies one play-next entry and the live playlist track it
// references. Queue indexes are stable only until the next playlist revision.
type QueueEntry struct {
	TrackIndex int
	Track      Track
}

// New creates an empty Playlist.
func New() *Playlist {
	return &Playlist{queuedIdx: -1}
}

func (p *Playlist) rebuildQueuePositions() {
	if len(p.queue) == 0 {
		p.queuePositions = nil
		return
	}
	p.queuePositions = make(map[int]int, len(p.queue))
	for i, idx := range p.queue {
		if _, exists := p.queuePositions[idx]; !exists {
			p.queuePositions[idx] = i + 1
		}
	}
}

func (p *Playlist) rebuildOrderPos() {
	if len(p.order) == 0 {
		p.orderPos = nil
		return
	}
	if cap(p.orderPos) < len(p.tracks) {
		p.orderPos = make([]int, len(p.tracks))
	} else {
		p.orderPos = p.orderPos[:len(p.tracks)]
	}
	for i := range p.orderPos {
		p.orderPos[i] = -1
	}
	for pos, idx := range p.order {
		if idx >= 0 && idx < len(p.orderPos) {
			p.orderPos[idx] = pos
		}
	}
}

func (p *Playlist) orderPositionLocked(idx int) int {
	if idx < 0 || idx >= len(p.tracks) {
		return -1
	}
	if !p.shuffle && idx < len(p.order) && p.order[idx] == idx {
		return idx
	}
	if idx < len(p.orderPos) {
		if pos := p.orderPos[idx]; pos >= 0 && pos < len(p.order) && p.order[pos] == idx {
			return pos
		}
	}
	return slices.Index(p.order, idx)
}

func cloneTrack(track Track) Track {
	track.ProviderMeta = maps.Clone(track.ProviderMeta)
	return track
}

func cloneTracks(tracks []Track) []Track {
	cloned := slices.Clone(tracks)
	for i := range cloned {
		cloned[i] = cloneTrack(cloned[i])
	}
	return cloned
}

func equalTrack(a, b Track) bool {
	return equalTrackFields(a, b) && equalTracks(a.playbackContext, b.playbackContext)
}

// equalTrackFields is equalTrack without the tracks of the playback context.
func equalTrackFields(a, b Track) bool {
	if a.Path != b.Path ||
		a.Title != b.Title ||
		a.Artist != b.Artist ||
		a.Album != b.Album ||
		a.Genre != b.Genre ||
		a.Year != b.Year ||
		a.TrackNumber != b.TrackNumber ||
		a.DiscNumber != b.DiscNumber ||
		a.Stream != b.Stream ||
		a.Realtime != b.Realtime ||
		a.Feed != b.Feed ||
		a.DurationSecs != b.DurationSecs ||
		a.UserRating != b.UserRating ||
		a.Bookmark != b.Bookmark ||
		a.Restricted != b.Restricted ||
		a.Unplayable != b.Unplayable ||
		a.DirSourced != b.DirSourced ||
		a.EmbeddedLyrics != b.EmbeddedLyrics ||
		a.AlbumArtURL != b.AlbumArtURL ||
		a.playbackContextIndex != b.playbackContextIndex {
		return false
	}
	return (a.ProviderMeta == nil) == (b.ProviderMeta == nil) && maps.Equal(a.ProviderMeta, b.ProviderMeta)
}

func equalTracks(a, b []Track) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	if sameTracks(a, b) {
		return true
	}
	for i := range a {
		if !equalTrackFields(a[i], b[i]) {
			return false
		}
		// The tracks of a list share their context, which is as long as the
		// list. One comparison of it is enough for all of them.
		if i > 0 && sameTracks(a[i].playbackContext, a[i-1].playbackContext) && sameTracks(b[i].playbackContext, b[i-1].playbackContext) {
			continue
		}
		if !equalTracks(a[i].playbackContext, b[i].playbackContext) {
			return false
		}
	}
	return true
}

// sameTracks reports whether a and b share their elements in memory.
func sameTracks(a, b []Track) bool {
	return len(a) > 0 && len(a) == len(b) && &a[0] == &b[0]
}

func equalIndices(a, b []int) bool {
	return (a == nil) == (b == nil) && slices.Equal(a, b)
}

func windowBounds(length, start, limit int) (int, int) {
	start = max(0, start)
	if limit <= 0 || start >= length {
		return 0, 0
	}
	end := length
	if limit < end-start {
		end = start + limit
	}
	return start, end
}

func (p *Playlist) cloneTracksAt(indices []int) []Track {
	tracks := make([]Track, len(indices))
	for i, idx := range indices {
		tracks[i] = cloneTrack(p.tracks[idx])
	}
	return tracks
}

// Replace clears the playlist and loads the given tracks, resetting
// position, queue, and shuffle order.
func (p *Playlist) Replace(tracks []Track) {
	p.ReplaceAt(tracks, 0)
}

// ReplaceAt is Replace with the position set to track start. With shuffle
// on, start plays first and the other tracks follow in shuffled order. A
// start outside tracks falls back to 0.
func (p *Playlist) ReplaceAt(tracks []Track, start int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	oldTracks := p.tracks
	oldOrder := p.order
	oldPos := p.pos
	oldQueue := p.queue
	oldQueuedIdx := p.queuedIdx

	p.tracks = cloneTracks(tracks)
	for i := range p.tracks {
		p.tracks[i].loadedPos = 0
	}
	p.sortKey = ""
	p.order = make([]int, len(tracks))
	if len(tracks) == 0 {
		p.orderPos = nil
	} else {
		p.orderPos = make([]int, len(tracks))
		for i := range tracks {
			p.order[i] = i
			p.orderPos[i] = i
		}
	}
	if start < 0 || start >= len(tracks) {
		start = 0
	}
	p.pos = start
	p.queue = nil
	p.queuePositions = nil
	p.queuedIdx = -1
	if p.shuffle && len(tracks) > 0 {
		p.doShuffle()
	}
	changed := oldPos != p.pos ||
		oldQueuedIdx != p.queuedIdx ||
		oldQueue != nil ||
		!equalIndices(oldOrder, p.order) ||
		!equalTracks(oldTracks, p.tracks)
	if changed {
		p.edited()
	}
}

// Add appends tracks to the playlist.
func (p *Playlist) Add(tracks ...Track) {
	p.mu.Lock()
	defer p.mu.Unlock()
	tracks = cloneTracks(tracks)
	if len(tracks) == 0 {
		return
	}
	start := len(p.tracks)
	p.tracks = append(p.tracks, tracks...)
	if !p.shuffle {
		if len(p.orderPos) == start {
			p.orderPos = slices.Grow(p.orderPos, len(tracks))
			for i := start; i < len(p.tracks); i++ {
				p.order = append(p.order, i)
				p.orderPos = append(p.orderPos, i)
			}
		} else {
			for i := start; i < len(p.tracks); i++ {
				p.order = append(p.order, i)
			}
			p.rebuildOrderPos()
		}
		p.revision++
		return
	}
	// Shuffle mode mixes newly added tracks into the upcoming playback order
	// without changing already-played items or the current position.
	if start == 0 {
		for i := start; i < len(p.tracks); i++ {
			p.order = append(p.order, i)
		}
		p.pos = 0
		p.doShuffle()
		p.revision++
		return
	}
	if p.pos < 0 {
		p.pos = 0
	}
	if p.pos >= start {
		// Recover from an invalid position by shuffling the list.
		for i := start; i < len(p.tracks); i++ {
			p.order = append(p.order, i)
		}
		p.pos = 0
		p.doShuffle()
		p.revision++
		return
	}
	inSync := len(p.orderPos) == start
	if inSync {
		p.orderPos = slices.Grow(p.orderPos, len(tracks))
	}
	for i := start; i < len(p.tracks); i++ {
		end := len(p.order)
		p.order = append(p.order, i)
		if inSync {
			p.orderPos = append(p.orderPos, end)
		}
		j := p.pos + 1 + rand.Intn(end-p.pos)
		p.order[end], p.order[j] = p.order[j], p.order[end]
		if inSync {
			p.orderPos[p.order[end]] = end
			p.orderPos[p.order[j]] = j
		}
	}
	if !inSync {
		p.rebuildOrderPos()
	}
	p.revision++
}

// Len returns the number of tracks.
func (p *Playlist) Len() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.tracks)
}

// Revision returns the monotonic version of the playlist's mutable state.
func (p *Playlist) Revision() uint64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.revision
}

// ListRevision returns the monotonic version of the rows and the play-next
// entries. Only an edit raises it. Playback, shuffle, repeat, new track
// details and tracks that Add puts after the last row do not.
func (p *Playlist) ListRevision() uint64 {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.listRevision
}

// ChangedSince reports whether the playlist changed after revision. New
// details of a track do not count, because each track keeps its index.
func (p *Playlist) ChangedSince(revision uint64) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	from := p.revision
	if p.detailsTo == p.revision {
		from = p.detailsFrom
	}
	return revision < from || revision > p.revision
}

// edited raises both revisions after an edit of the rows or of the play-next
// entries. The caller holds p.mu.
func (p *Playlist) edited() {
	p.revision++
	p.listRevision++
}

func (p *Playlist) currentTrackIndex() int {
	if len(p.order) == 0 {
		return -1
	}
	if p.queuedIdx >= 0 {
		return p.queuedIdx
	}
	return p.currentOrderTrackIndex()
}

func (p *Playlist) currentOrderTrackIndex() int {
	if len(p.order) == 0 {
		return -1
	}
	return p.order[p.pos]
}

func (p *Playlist) isPlayable(idx int) bool {
	return idx >= 0 && idx < len(p.tracks) && !p.tracks[idx].Unplayable
}

func (p *Playlist) firstPlayableOrderSlot(from, to int) (orderPos int, trackIdx int, ok bool) {
	for i := from; i < to && i < len(p.order); i++ {
		idx := p.order[i]
		if p.isPlayable(idx) {
			return i, idx, true
		}
	}
	return -1, -1, false
}

func (p *Playlist) lastPlayableOrderSlot(from int) (orderPos int, trackIdx int, ok bool) {
	if from >= len(p.order) {
		from = len(p.order) - 1
	}
	for i := from; i >= 0; i-- {
		idx := p.order[i]
		if p.isPlayable(idx) {
			return i, idx, true
		}
	}
	return -1, -1, false
}

func (p *Playlist) nextPlayableQueued() (trackIdx int, remaining []int, ok bool) {
	for i, idx := range p.queue {
		if p.isPlayable(idx) {
			return idx, p.queue[i+1:], true
		}
	}
	return -1, nil, false
}

func (p *Playlist) nextShuffleWrap() (orderPos int, trackIdx int, ok bool) {
	origOrder := slices.Clone(p.order)
	origPos := p.pos
	p.doShuffle()
	if orderPos, trackIdx, ok = p.firstPlayableOrderSlot(1, len(p.order)); ok {
		return orderPos, trackIdx, true
	}
	if orderPos, trackIdx, ok = p.firstPlayableOrderSlot(0, 1); ok {
		return orderPos, trackIdx, true
	}
	p.order = origOrder
	p.pos = origPos
	p.rebuildOrderPos()
	return -1, -1, false
}

// nextSlot returns the first order slot that plays after the current track.
func (p *Playlist) nextSlot() int {
	if p.queuedIdx >= 0 && p.posWaits {
		return p.pos
	}
	return p.pos + 1
}

func (p *Playlist) advanceFromOrder() (orderPos int, trackIdx int, ok bool) {
	if orderPos, trackIdx, ok = p.firstPlayableOrderSlot(p.nextSlot(), len(p.order)); ok {
		return orderPos, trackIdx, true
	}
	if p.repeat != RepeatAll {
		return -1, -1, false
	}
	if p.shuffle && p.atShuffleWrap() {
		return p.nextShuffleWrap()
	}
	return p.firstPlayableOrderSlot(0, len(p.order))
}

func (p *Playlist) resolveSelectedPlayablePos() (orderPos int, trackIdx int, ok bool) {
	if len(p.order) == 0 {
		return -1, -1, false
	}
	if idx := p.order[p.pos]; p.isPlayable(idx) {
		return p.pos, idx, true
	}
	if orderPos, trackIdx, ok = p.firstPlayableOrderSlot(p.pos+1, len(p.order)); ok {
		return orderPos, trackIdx, true
	}
	if p.repeat == RepeatAll {
		return p.firstPlayableOrderSlot(0, p.pos)
	}
	return -1, -1, false
}

// Current returns the currently selected track and its index.
func (p *Playlist) Current() (Track, int) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.tracks) == 0 {
		return Track{}, -1
	}
	idx := p.currentTrackIndex()
	return cloneTrack(p.tracks[idx]), idx
}

// Index returns the track index of the current position.
func (p *Playlist) Index() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.currentTrackIndex()
}

func (p *Playlist) CurrentIsQueued() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.queuedIdx >= 0
}

func (p *Playlist) atShuffleWrap() bool {
	_, _, hasQueued := p.nextPlayableQueued()
	return p.repeat == RepeatAll && p.shuffle && !hasQueued && p.queuedIdx == -1 && p.pos+1 >= len(p.order)
}

// SelectionActivation describes the playable track activated from the selected row.
type SelectionActivation struct {
	Track   Track
	Index   int
	Skipped bool
}

// PeekSelected returns the track that ActivateSelected would activate,
// without a change to the playlist.
func (p *Playlist) PeekSelected() (Track, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	_, idx, ok := p.resolveSelectedPlayablePos()
	if !ok {
		return Track{}, false
	}
	return cloneTrack(p.tracks[idx]), true
}

// ActivateSelected promotes the selected row to the active playable track.
// Queue state is ignored for candidate selection and left unchanged. If no
// playable track can be activated, playlist state is unchanged.
func (p *Playlist) ActivateSelected() (SelectionActivation, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	origPos := p.pos
	origQueuedIdx := p.queuedIdx
	selectedPos := p.pos
	orderPos, idx, ok := p.resolveSelectedPlayablePos()
	if !ok {
		return SelectionActivation{}, false
	}
	p.pos = orderPos
	p.queuedIdx = -1
	if p.pos != origPos || p.queuedIdx != origQueuedIdx {
		p.revision++
	}
	return SelectionActivation{
		Track:   cloneTrack(p.tracks[idx]),
		Index:   idx,
		Skipped: orderPos != selectedPos,
	}, true
}

// Next advances to the next track according to queue, repeat, and shuffle.
// Unplayable queued entries are pruned as playback advances. RepeatOne still
// limits playback to the current track. A queued track that is also the next
// track in play order moves the position onto it, so it plays once.
func (p *Playlist) Next() (Track, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.nextLocked(p.repeat)
}

// Skip is Next for a skip the user asks for. RepeatOne repeats a track when it
// ends, so a skip moves on in play order as with repeat off, the way Prev
// already moves back. RepeatOff and RepeatAll skip as Next advances.
func (p *Playlist) Skip() (Track, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	mode := p.repeat
	if mode == RepeatOne {
		mode = RepeatOff
	}
	return p.nextLocked(mode)
}

// nextLocked is Next with repeat read as mode. The caller holds p.mu.
func (p *Playlist) nextLocked(mode RepeatMode) (Track, bool) {
	if len(p.tracks) == 0 {
		return Track{}, false
	}
	origPos := p.pos
	origQueuedIdx := p.queuedIdx

	if idx, remaining, ok := p.nextPlayableQueued(); ok {
		p.queue = remaining
		p.rebuildQueuePositions()
		p.activateQueued(idx, mode)
		p.revision++
		return cloneTrack(p.tracks[idx]), true
	}
	queueCleared := false
	if len(p.queue) > 0 {
		p.queue = nil
		p.queuePositions = nil
		queueCleared = true
	}
	if mode == RepeatOne {
		idx := p.currentOrderTrackIndex()
		if p.isPlayable(idx) {
			p.queuedIdx = -1
			if queueCleared || origQueuedIdx != -1 {
				p.revision++
			}
			return cloneTrack(p.tracks[idx]), true
		}
		p.pos = origPos
		p.queuedIdx = origQueuedIdx
		if queueCleared {
			p.revision++
		}
		return Track{}, false
	}

	shuffleWrap := p.atShuffleWrap()
	var origOrder []int
	if shuffleWrap {
		origOrder = slices.Clone(p.order)
	}
	orderPos, idx, ok := p.advanceFromOrder()
	if !ok {
		p.pos = origPos
		p.queuedIdx = origQueuedIdx
		if queueCleared {
			p.revision++
		}
		return Track{}, false
	}
	p.queuedIdx = -1
	p.pos = orderPos
	if queueCleared || origQueuedIdx != -1 || origPos != orderPos || (shuffleWrap && !slices.Equal(p.order, origOrder)) {
		p.revision++
	}
	return cloneTrack(p.tracks[idx]), true
}

// Resume the order after a queued track if it was already next. Setting
// queuedIdx first prevents a reshuffle at the end of the list.
func (p *Playlist) activateQueued(idx int, mode RepeatMode) {
	if p.queuedIdx < 0 {
		p.posWaits = false // the track at pos was the current one
	}
	p.queuedIdx = idx
	if mode != RepeatOne {
		if pos, next, ok := p.advanceFromOrder(); ok && next == idx {
			p.pos, p.queuedIdx = pos, -1
		}
	}
}

// Preview returns the next playable tracks. With a non-nil map of additional
// lengths it also totals the duration to the end, excluding the current track. A
// detached player starts the new list on its selected track. A negative
// duration means an unknown length, repeat, or no duration request.
func (p *Playlist) Preview(limit int, detached bool, lengths map[string]int) ([]Track, int) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	// Walk a private cursor over the same immutable rows. Never roll the
	// shuffle order here: only the actual transition can decide that order.
	c := Playlist{tracks: p.tracks, order: p.order, pos: p.pos, queue: p.queue, queuedIdx: p.queuedIdx, posWaits: p.posWaits, repeat: p.repeat, shuffle: p.shuffle}
	seconds := -1
	if lengths != nil && c.repeat == RepeatOff {
		seconds = 0
	}
	var next []Track
	for len(next) < limit || seconds >= 0 {
		var idx int
		var ok bool
		switch {
		case detached:
			c.pos, idx, ok = c.resolveSelectedPlayablePos()
			c.queuedIdx, detached = -1, false
		case len(c.queue) > 0:
			idx, c.queue, ok = c.nextPlayableQueued()
			if !ok {
				continue
			}
			c.activateQueued(idx, c.repeat)
		case c.repeat == RepeatOne:
			idx = c.currentOrderTrackIndex()
			if c.isPlayable(idx) {
				next = append(next, cloneTrack(c.tracks[idx]))
			}
			return next, -1
		case c.atShuffleWrap():
			return next, -1
		default:
			c.pos, idx, ok = c.advanceFromOrder()
			c.queuedIdx = -1
		}
		if !ok {
			break
		}
		track := c.tracks[idx]
		if len(next) < limit {
			next = append(next, cloneTrack(track))
		}
		if seconds >= 0 {
			length := track.KnownDurationSecs()
			if length <= 0 {
				length = KnownSecs(lengths[track.Path])
			}
			if length <= 0 || track.IsLive() {
				seconds = -1
			} else {
				seconds = int(min(int64(seconds)+int64(length), MaxDurationSecs))
			}
		}
	}
	return next, seconds
}

func (p *Playlist) hasNextLocked() bool {
	if len(p.tracks) == 0 {
		return false
	}
	if _, _, ok := p.nextPlayableQueued(); ok {
		return true
	}
	if p.repeat == RepeatOne {
		return p.isPlayable(p.currentOrderTrackIndex())
	}
	if _, _, ok := p.firstPlayableOrderSlot(p.nextSlot(), len(p.order)); ok {
		return true
	}
	if p.repeat != RepeatAll {
		return false
	}
	_, _, ok := p.firstPlayableOrderSlot(0, len(p.order))
	return ok
}

// Meta returns playlist metadata under one read lock without track map clones.
func (p *Playlist) Meta() PlaylistMeta {
	p.mu.RLock()
	defer p.mu.RUnlock()
	idx := p.currentTrackIndex()
	currentPath := ""
	if idx >= 0 && idx < len(p.tracks) {
		currentPath = p.tracks[idx].Path
	}
	return PlaylistMeta{
		Revision:    p.revision,
		Index:       idx,
		Len:         len(p.tracks),
		QueueLen:    len(p.queue),
		Shuffled:    p.shuffle,
		Repeat:      p.repeat,
		HasNext:     p.hasNextLocked(),
		CurrentPath: currentPath,
	}
}

// HasNext reports whether a playable track follows the current one in play
// order: the play-next queue first, then repeat-one, then the shuffled or
// sequential order, wrapping to the start when repeat-all is on. Unlike
// PeekNext it answers existence, so it stays true at a shuffle wrap where the
// next track is not decided yet.
func (p *Playlist) HasNext() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.hasNextLocked()
}

// PeekNext returns the next track without advancing the playlist position.
// Returns false when the next track can't be predicted (e.g., shuffle wrap).
func (p *Playlist) PeekNext() (Track, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.tracks) == 0 {
		return Track{}, false
	}
	if idx, _, ok := p.nextPlayableQueued(); ok {
		return cloneTrack(p.tracks[idx]), true
	}
	if p.repeat == RepeatOne {
		idx := p.currentOrderTrackIndex()
		if p.isPlayable(idx) {
			return cloneTrack(p.tracks[idx]), true
		}
		return Track{}, false
	}
	if p.atShuffleWrap() {
		return Track{}, false
	}
	_, idx, ok := p.advanceFromOrder()
	if !ok {
		return Track{}, false
	}
	return cloneTrack(p.tracks[idx]), true
}

// Prev moves to the previous track, skipping unavailable tracks. From a
// queued track, that is the track in play order that played before it. Wraps
// around with RepeatAll.
func (p *Playlist) Prev() (Track, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.tracks) == 0 {
		return Track{}, false
	}
	origPos := p.pos
	origQueuedIdx := p.queuedIdx
	prevSlot := p.pos - 1
	if p.queuedIdx >= 0 {
		prevSlot = p.nextSlot() - 1
	}
	p.queuedIdx = -1

	if orderPos, idx, ok := p.lastPlayableOrderSlot(prevSlot); ok {
		p.pos = orderPos
		if p.pos != origPos || p.queuedIdx != origQueuedIdx {
			p.revision++
		}
		return cloneTrack(p.tracks[idx]), true
	}
	if p.repeat == RepeatAll {
		if orderPos, idx, ok := p.lastPlayableOrderSlot(len(p.order) - 1); ok {
			p.pos = orderPos
			if p.pos != origPos || p.queuedIdx != origQueuedIdx {
				p.revision++
			}
			return cloneTrack(p.tracks[idx]), true
		}
	}
	p.pos = origPos
	p.queuedIdx = origQueuedIdx
	if origQueuedIdx >= 0 {
		return cloneTrack(p.tracks[origQueuedIdx]), false
	}
	return cloneTrack(p.tracks[p.order[p.pos]]), false
}

// SelectAdded sets the current position to the track at index i, which Add
// just appended. With shuffle on, Add gives that track a random slot in the
// upcoming play order, and SetIndex would skip the tracks before the slot. So
// the track first moves to the slot after the current position.
func (p *Playlist) SelectAdded(i int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if from, to := p.orderPositionLocked(i), p.nextSlot(); p.shuffle && from > to {
		p.order = slices.Insert(slices.Delete(p.order, from, from+1), to, i)
		p.rebuildOrderPos()
	}
	p.setIndexLocked(i)
}

// SetIndex sets the current position to the given track index.
func (p *Playlist) SetIndex(i int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.setIndexLocked(i)
}

func (p *Playlist) setIndexLocked(i int) {
	origPos := p.pos
	origQueuedIdx := p.queuedIdx
	p.queuedIdx = -1
	if pos := p.orderPositionLocked(i); pos >= 0 {
		p.pos = pos
	}
	if p.pos != origPos || p.queuedIdx != origQueuedIdx {
		p.revision++
	}
}

// Queue adds a track to the play-next queue by its index.
func (p *Playlist) Queue(trackIdx int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if trackIdx < 0 || trackIdx >= len(p.tracks) {
		return
	}
	p.queue = append(p.queue, trackIdx)
	if _, exists := p.queuePositions[trackIdx]; !exists {
		if p.queuePositions == nil {
			p.queuePositions = make(map[int]int)
		}
		p.queuePositions[trackIdx] = len(p.queue)
	}
	p.edited()
}

// Dequeue removes a track from the queue. Returns true if it was found.
func (p *Playlist) Dequeue(trackIdx int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, idx := range p.queue {
		if idx == trackIdx {
			p.queue = slices.Delete(p.queue, i, i+1)
			p.rebuildQueuePositions()
			p.edited()
			return true
		}
	}
	return false
}

// QueuePosition returns the 1-based position of a track in the queue,
// or 0 if the track is not queued.
func (p *Playlist) QueuePosition(trackIdx int) int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.queuePositions[trackIdx]
}

// QueueLen returns the number of tracks in the queue.
func (p *Playlist) QueueLen() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.queue)
}

// QueueTracks returns copies of the tracks in queue order.
func (p *Playlist) QueueTracks() []Track {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cloneTracksAt(p.queue)
}

// QueueEntries returns copies of play-next entries in their playback order.
func (p *Playlist) QueueEntries() []QueueEntry {
	p.mu.RLock()
	defer p.mu.RUnlock()
	entries := make([]QueueEntry, len(p.queue))
	for i, index := range p.queue {
		entries[i] = QueueEntry{TrackIndex: index, Track: cloneTrack(p.tracks[index])}
	}
	return entries
}

// QueueWindow returns copies of at most limit queued tracks starting at start.
func (p *Playlist) QueueWindow(start, limit int) []Track {
	p.mu.RLock()
	defer p.mu.RUnlock()
	start, end := windowBounds(len(p.queue), start, limit)
	if start == end {
		return nil
	}
	return p.cloneTracksAt(p.queue[start:end])
}

// TrackWindow returns copies of at most limit tracks starting at start, and
// the play-next position of each one. A track outside the play-next order
// has position 0. It copies only the window, so a page of a long playlist
// stays cheap.
func (p *Playlist) TrackWindow(start, limit int) ([]Track, []int) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	start, end := windowBounds(len(p.tracks), start, limit)
	if start == end {
		return nil, nil
	}
	positions := make([]int, end-start)
	for i := range positions {
		positions[i] = p.queuePositions[start+i]
	}
	return cloneTracks(p.tracks[start:end]), positions
}

// ClearQueue removes all entries from the play-next queue.
func (p *Playlist) ClearQueue() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.queue) == 0 && p.queuePositions == nil {
		return
	}
	p.queue = nil
	p.queuePositions = nil
	p.edited()
}

// QueueSnapshot saves only play-next indices. Use it for queue edits while
// the track list stays the same, so a toggle never copies the library.
func (p *Playlist) QueueSnapshot() Snapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return Snapshot{queue: slices.Clone(p.queue), queueOnly: true}
}

// Snapshot returns an independent copy of the playlist's mutable state.
func (p *Playlist) Snapshot() Snapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.snapshot()
}

func (p *Playlist) snapshot() Snapshot {
	return Snapshot{
		tracks:    cloneTracks(p.tracks),
		order:     slices.Clone(p.order),
		pos:       p.pos,
		shuffle:   p.shuffle,
		repeat:    p.repeat,
		queue:     slices.Clone(p.queue),
		queuedIdx: p.queuedIdx,
		posWaits:  p.posWaits,
	}
}

func (p *Playlist) matches(snapshot Snapshot) bool {
	return equalTracks(p.tracks, snapshot.tracks) &&
		equalIndices(p.order, snapshot.order) &&
		p.pos == snapshot.pos &&
		p.shuffle == snapshot.shuffle &&
		p.repeat == snapshot.repeat &&
		equalIndices(p.queue, snapshot.queue) &&
		p.queuedIdx == snapshot.queuedIdx &&
		p.posWaits == snapshot.posWaits
}

// Restore replaces the state captured by Snapshot or QueueSnapshot.
func (p *Playlist) Restore(snapshot Snapshot) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if snapshot.queueOnly {
		if equalIndices(p.queue, snapshot.queue) || slices.ContainsFunc(snapshot.queue, func(i int) bool { return i < 0 || i >= len(p.tracks) }) {
			return
		}
		p.queue = slices.Clone(snapshot.queue)
		p.rebuildQueuePositions()
		p.edited()
		return
	}
	if p.restore(snapshot) {
		p.edited()
	}
}

// Rewind takes playback back to a Snapshot of the same rows. It is no edit, so
// Undo still takes back the last one.
func (p *Playlist) Rewind(snapshot Snapshot) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.restore(snapshot) {
		p.revision++
	}
}

// restore sets the state of a full snapshot. It returns false when the playlist
// is in that state already. The caller holds p.mu.
func (p *Playlist) restore(snapshot Snapshot) bool {
	if p.matches(snapshot) {
		return false
	}
	p.tracks = cloneTracks(snapshot.tracks)
	p.order = slices.Clone(snapshot.order)
	p.pos = snapshot.pos
	p.shuffle = snapshot.shuffle
	p.repeat = snapshot.repeat
	p.queue = slices.Clone(snapshot.queue)
	p.queuedIdx = snapshot.queuedIdx
	p.posWaits = snapshot.posWaits
	p.rebuildOrderPos()
	p.rebuildQueuePositions()
	return true
}

// Undo takes back an edit after playback moved on. before is the state before
// the edit, and after holds the play-next entries right after it. A full
// snapshot puts the track that Remove took from index removed back. A
// QueueSnapshot puts only play-next entries back. The current track, shuffle,
// repeat and new track details stay, and an entry that played since the edit
// does not come back. The caller checks that ListRevision is the same as right
// after the edit. Undo reports whether it changed the list.
func (p *Playlist) Undo(before, after Snapshot, removed int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	// rowBefore maps an index of the current list to the list before the edit.
	rowBefore := func(i int) int {
		if !before.queueOnly && i >= removed {
			return i + 1
		}
		return i
	}
	queue := slices.Clone(before.queue)
	for _, idx := range after.queue[:len(after.queue)-len(p.queue)] {
		if i := slices.Index(queue, rowBefore(idx)); i >= 0 {
			queue = slices.Delete(queue, i, i+1)
		}
	}
	if before.queueOnly && slices.Equal(queue, p.queue) {
		return false
	}
	if !before.queueOnly {
		order := make([]int, len(p.order), len(p.order)+1)
		for i, idx := range p.order {
			order[i] = rowBefore(idx)
		}
		slot := removed
		if p.shuffle {
			slot = slices.Index(before.order, removed)
			if !slices.Equal(slices.Delete(slices.Clone(before.order), slot, slot+1), order) {
				// The play order is a new one, so the track gets a random slot
				// that still waits, as in Add.
				slot = p.pos + 1 + rand.Intn(len(order)-p.pos)
			}
		}
		if len(order) > 0 && p.pos >= slot {
			p.pos++
		}
		if p.queuedIdx >= 0 {
			p.queuedIdx = rowBefore(p.queuedIdx)
		}
		p.tracks = slices.Insert(p.tracks, removed, cloneTrack(before.tracks[removed]))
		p.order = slices.Insert(order, slot, removed)
		p.rebuildOrderPos()
	}
	p.queue = queue
	p.rebuildQueuePositions()
	p.edited()
	return true
}

// RemoveQueueAt removes the entry at the given 0-based queue position.
func (p *Playlist) RemoveQueueAt(pos int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pos >= 0 && pos < len(p.queue) {
		p.queue = slices.Delete(p.queue, pos, pos+1)
		p.rebuildQueuePositions()
		p.edited()
	}
}

// MoveQueue moves the play-next entry at position from to position to. The
// entries between them move by one.
func (p *Playlist) MoveQueue(from, to int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if from < 0 || from >= len(p.queue) || to < 0 || to >= len(p.queue) || from == to {
		return false
	}
	entry := p.queue[from]
	p.queue = slices.Insert(slices.Delete(p.queue, from, from+1), to, entry)
	p.rebuildQueuePositions()
	p.edited()
	return true
}

// Move moves the track at position from to position to. The tracks between
// them move by one. The current track, the play-next queue and the play
// order keep pointing at the same tracks, so playback is unaffected. When
// shuffle is off, the visual order becomes the new playback order.
func (p *Playlist) Move(from, to int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if from < 0 || from >= len(p.tracks) || to < 0 || to >= len(p.tracks) || from == to {
		return false
	}
	moved := func(i int) int {
		switch {
		case i == from:
			return to
		case from < to && i > from && i <= to:
			return i - 1
		case to < from && i >= to && i < from:
			return i + 1
		}
		return i
	}
	track := p.tracks[from]
	p.tracks = slices.Insert(slices.Delete(p.tracks, from, from+1), to, track)
	for i, idx := range p.order {
		p.order[i] = moved(idx)
	}
	for i, idx := range p.queue {
		p.queue[i] = moved(idx)
	}
	p.rebuildQueuePositions()
	if p.queuedIdx >= 0 {
		p.queuedIdx = moved(p.queuedIdx)
	}

	// When shuffle is off, reset order to [0,1,...,n] so playback follows
	// the new visual order rather than preserving the old sequence.
	if !p.shuffle {
		cur := p.order[p.pos]
		if p.nextSlot() == p.pos {
			// The tracks from pos on wait and the others are over. So pos
			// changes only when the moved track goes to the other side.
			cur = p.pos
			switch {
			case from < cur && to >= cur:
				cur--
			case from >= cur && to < cur:
				cur++
			}
			p.posWaits = cur < len(p.order)
			cur = min(cur, len(p.order)-1)
		}
		for i := range p.order {
			p.order[i] = i
		}
		p.pos = cur
	}
	p.rebuildOrderPos()

	p.edited()
	return true
}

// Reverse flips the track order. The current track, the play-next queue
// and, with shuffle on, the play order keep pointing at the same tracks.
// With shuffle off, playback follows the new visual order.
func (p *Playlist) Reverse() {
	p.reverse(false)
}

// ReverseExplicit reverses only rows that a saved playlist can reorder.
func (p *Playlist) ReverseExplicit() {
	p.reverse(true)
}

// ReversePositions maps each row to its new position. A directory source
// keeps its slots when the queue mirrors a saved playlist.
func ReversePositions(tracks []Track, keepDirs bool) []int {
	positions := make([]int, len(tracks))
	j := len(tracks) - 1
	for i, t := range tracks {
		if keepDirs && t.DirSourced {
			positions[i] = i
			continue
		}
		for keepDirs && tracks[j].DirSourced {
			j--
		}
		positions[i] = j
		j--
	}
	return positions
}

func (p *Playlist) reverse(keepDirs bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(p.tracks)
	if n < 2 {
		return
	}
	positions := ReversePositions(p.tracks, keepDirs)
	for i, j := range positions {
		if j > i {
			p.tracks[i], p.tracks[j] = p.tracks[j], p.tracks[i]
		}
	}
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
	if !p.shuffle {
		cur := p.order[p.pos]
		for i := range p.order {
			p.order[i] = i
		}
		p.pos = cur
		p.posWaits = false // the tracks that waited are above the next one now
	}
	p.rebuildOrderPos()
	p.edited()
}

// Remove deletes the track at index idx, updating order, queue, and position
// references so playback state is preserved when possible. Returns true if a
// track was removed. If the removed track was the active one, the position
// stays at the same order slot so playback advances naturally on next. If a
// queued track plays and the removed track played before it, the track that
// moves up to that slot plays next.
func (p *Playlist) Remove(idx int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if idx < 0 || idx >= len(p.tracks) {
		return false
	}

	p.tracks = slices.Delete(p.tracks, idx, idx+1)

	removedOrderPos := -1
	newOrder := p.order[:0]
	for i, ord := range p.order {
		if ord == idx {
			removedOrderPos = i
			continue
		}
		if ord > idx {
			ord--
		}
		newOrder = append(newOrder, ord)
	}
	p.order = newOrder
	p.rebuildOrderPos()

	switch {
	case removedOrderPos >= 0 && removedOrderPos < p.pos:
		p.pos--
	case removedOrderPos == p.pos && p.queuedIdx >= 0:
		p.posWaits = p.pos < len(p.order)
	}
	if p.pos >= len(p.order) {
		p.pos = len(p.order) - 1
	}
	if p.pos < 0 {
		p.pos = 0
	}

	newQueue := p.queue[:0]
	for _, q := range p.queue {
		if q == idx {
			continue
		}
		if q > idx {
			q--
		}
		newQueue = append(newQueue, q)
	}
	p.queue = newQueue
	p.rebuildQueuePositions()

	switch {
	case p.queuedIdx == idx:
		p.queuedIdx = -1
	case p.queuedIdx > idx:
		p.queuedIdx--
	}
	if p.queuedIdx >= 0 {
		// The queued track can be next in play order now. It plays once.
		p.activateQueued(p.queuedIdx, p.repeat)
	}

	p.edited()
	return true
}

// SetTrack replaces the track at index i.
func (p *Playlist) SetTrack(i int, t Track) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if i >= 0 && i < len(p.tracks) {
		t = cloneTrack(t)
		if equalTrack(p.tracks[i], t) {
			return
		}
		p.tracks[i] = t
		if p.detailsTo != p.revision {
			p.detailsFrom = p.revision
		}
		p.revision++
		p.detailsTo = p.revision
	}
}

// Tracks returns an independent snapshot of all tracks in the playlist.
// Render paths should use OrderWindow to avoid copying the full playlist.
func (p *Playlist) Tracks() []Track {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneTracks(p.tracks)
}

// TracksAndQueue returns an independent snapshot of all tracks and the track
// indices of the play-next queue in queue order. It reads both under one
// lock, so the indices always refer to the returned tracks.
func (p *Playlist) TracksAndQueue() ([]Track, []int) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneTracks(p.tracks), slices.Clone(p.queue)
}

// Track returns an independent copy of the track at index.
func (p *Playlist) Track(index int) (Track, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if index < 0 || index >= len(p.tracks) {
		return Track{}, false
	}
	return cloneTrack(p.tracks[index]), true
}

// OrderWindow returns the track indices and independent track copies at no
// more than limit play order positions from position start. While shuffle is
// on, the play order is the shuffle order. Otherwise, it is the track order.
// It is intended for bounded render windows.
func (p *Playlist) OrderWindow(start, limit int) ([]int, []Track) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	start, end := windowBounds(len(p.order), start, limit)
	if start == end {
		return nil, nil
	}
	indices := slices.Clone(p.order[start:end])
	return indices, p.cloneTracksAt(indices)
}

// OrderWindowShallow returns the track indices and shallow track copies for at
// most count play order positions from start. The returned tracks share
// ProviderMeta maps with the playlist and are for read-only rendering.
func (p *Playlist) OrderWindowShallow(start, count int) ([]int, []Track) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	start, end := windowBounds(len(p.order), start, count)
	if start == end {
		return nil, nil
	}
	indices := slices.Clone(p.order[start:end])
	tracks := make([]Track, len(indices))
	for i, idx := range indices {
		tracks[i] = p.tracks[idx]
	}
	return indices, tracks
}

// DisplayNames returns the display name of every track in track order without
// cloning ProviderMeta maps.
func (p *Playlist) DisplayNames() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.tracks) == 0 {
		return nil
	}
	names := make([]string, len(p.tracks))
	for i := range p.tracks {
		names[i] = p.tracks[i].DisplayName()
	}
	return names
}

// OrderPosition returns the play order position of the track at index idx.
// It returns -1 if idx is out of range.
func (p *Playlist) OrderPosition(idx int) int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.orderPositionLocked(idx)
}

// ToggleShuffle enables or disables shuffle mode.
// Uses Fisher-Yates shuffle, preserving the current track at position 0.
func (p *Playlist) ToggleShuffle() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shuffle = !p.shuffle
	if len(p.tracks) == 0 {
		p.revision++
		return
	}
	if p.shuffle {
		p.doShuffle()
	} else {
		cur := p.order[p.pos]
		p.order = make([]int, len(p.tracks))
		p.orderPos = make([]int, len(p.tracks))
		for i := range p.order {
			p.order[i] = i
			p.orderPos[i] = i
		}
		p.pos = cur
	}
	p.revision++
}

func (p *Playlist) doShuffle() {
	cur := p.order[p.pos]
	others := make([]int, 0, len(p.tracks)-1)
	for i := range len(p.tracks) {
		if i != cur {
			others = append(others, i)
		}
	}
	for i := len(others) - 1; i > 0; i-- {
		j := rand.Intn(i + 1)
		others[i], others[j] = others[j], others[i]
	}
	p.order = make([]int, 0, len(p.tracks))
	p.order = append(p.order, cur)
	p.order = append(p.order, others...)
	p.pos = 0
	p.rebuildOrderPos()
}

// CycleRepeat cycles through Off -> All -> One.
func (p *Playlist) CycleRepeat() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.repeat = (p.repeat + 1) % 3
	p.revision++
}

// SetRepeat sets the repeat mode directly.
func (p *Playlist) SetRepeat(mode RepeatMode) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.repeat != mode {
		p.repeat = mode
		p.revision++
	}
}

// Shuffled returns whether shuffle is enabled.
func (p *Playlist) Shuffled() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.shuffle
}

// Repeat returns the current repeat mode.
func (p *Playlist) Repeat() RepeatMode {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.repeat
}
