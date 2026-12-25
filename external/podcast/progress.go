package podcast

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

const (
	// playedTail is how close to the end an episode must get to count as
	// played. Podcast outros run long, so stopping inside the last minute
	// means the listener is done with it.
	playedTail = 60 * time.Second
	// minResumePosition is the shortest stored position worth resuming from.
	// Below it, starting over costs the listener nothing.
	minResumePosition = 15 * time.Second
	// resumeRewind backs up a resumed episode so the listener hears a few
	// seconds of context before where they stopped.
	resumeRewind = 5 * time.Second
	// maxStoredEpisodes bounds the store. The least recently updated episodes
	// are dropped first, together with any aliases that point at them.
	maxStoredEpisodes = 2000
	// flushInterval throttles disk writes while an episode plays. Interim
	// positions arrive every 15 seconds and are not worth a write each time.
	flushInterval = 30 * time.Second
	// progressFormat is the on-disk layout version. Version 1 was a flat map
	// of episode keys; version 2 separates episodes from their aliases.
	progressFormat = 2
	// ambiguousAlias marks a title that two different episodes have claimed.
	// Such a title identifies neither, so it is never resolved.
	ambiguousAlias = "\x00ambiguous"
	// keySep joins the feed and GUID of an episode key. A GUID is only as
	// unique as its publisher made it, so the feed scopes it.
	keySep = "\x00"
)

// episodeState is one episode's stored listening state.
type episodeState struct {
	Feed string `json:"feed,omitempty"`
	// Published is the episode's publication date as YYYY-MM-DD. It tells
	// two episodes apart when their titles match and the feed gave neither
	// a GUID, the one case where the key alone cannot.
	Published   string `json:"published,omitempty"`
	PositionSec int    `json:"position_sec"`
	DurationSec int    `json:"duration_sec,omitempty"`
	Played      bool   `json:"played,omitempty"`
	UpdatedUnix int64  `json:"updated_unix"`
}

// progressFile is the persisted form of the store.
type progressFile struct {
	Version  int                     `json:"version"`
	Episodes map[string]episodeState `json:"episodes"`
	// Aliases map a show-and-title key to an episode key, so an episode that
	// arrives without its feed and GUID can still be found.
	Aliases map[string]string `json:"aliases,omitempty"`
}

// progressStore keeps per-episode listening state, persisted as JSON.
//
// Each episode has one record under a key built from its feed and GUID, the
// two things a feed states about it. A restored track has lost both, and its
// URL is no help since podcast CDNs rewrite enclosure URLs per request, so
// the store also keeps aliases from show and title to the episode key. An
// alias is only trusted while it points at exactly one episode.
type progressStore struct {
	mu        sync.Mutex
	loadOnce  sync.Once
	path      string
	episodes  map[string]episodeState
	aliases   map[string]string
	dirty     bool
	lastFlush time.Time
	// changed maps each episode that changed since the last write to the record
	// that the file held then. A write applies only these episodes, because
	// another cliamp instance can use the same file.
	changed map[string]episodeState
	// loadErr is set when an existing file could not be read. While it is
	// set the store never writes, so a file that failed to parse is left for
	// the listener rather than overwritten with an empty one.
	loadErr error
}

func newProgressStore() *progressStore {
	s := &progressStore{
		episodes: map[string]episodeState{},
		aliases:  map[string]string{},
		changed:  map[string]episodeState{},
	}
	dir, err := appdir.Dir()
	if err != nil {
		s.loadErr = fmt.Errorf("podcast progress directory: %w", err)
		applog.Warn("podcast progress: %v; positions will not be saved", s.loadErr)
		return s
	}
	s.path = filepath.Join(dir, "podcast_progress.json")
	return s
}

// ensureLoaded reads podcast_progress.json once on first use.
func (s *progressStore) ensureLoaded() {
	s.loadOnce.Do(func() {
		if s.path == "" {
			return
		}
		// Windows cannot replace a file while an unshared reader has it open.
		// Initial reads use the same lock as read-merge-write flushes.
		unlock, err := lockStore(s.path)
		if err != nil {
			s.mu.Lock()
			s.loadErr = err
			s.mu.Unlock()
			applog.Warn("podcast progress: %v; positions will not be saved", err)
			return
		}
		defer unlock()
		data, err := os.ReadFile(s.path)
		if os.IsNotExist(err) {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if err == nil {
			err = s.load(data)
		}
		if err != nil {
			s.episodes = map[string]episodeState{}
			s.aliases = map[string]string{}
			s.loadErr = fmt.Errorf("load podcast progress from %s: %w", s.path, err)
			applog.Warn("podcast progress: %v; the file is left untouched and positions will not be saved", s.loadErr)
		}
	})
}

// load parses either layout. A version 1 file is a flat map keyed by bare
// GUID; its entries carry the feed, so they migrate to feed-scoped keys. The
// title keys version 1 wrote for restored tracks name no episode and are
// dropped; the listener earns them back the next time the episode plays.
//
// A file from a newer cliamp is an error, not a partial read: whatever this
// version cannot decode would be lost on the next flush, and the error keeps
// the file untouched instead.
func (s *progressStore) load(data []byte) error {
	var file progressFile
	if err := json.Unmarshal(data, &file); err == nil && file.Version > progressFormat {
		return fmt.Errorf("unsupported podcast progress version %d (this build writes %d)", file.Version, progressFormat)
	} else if err == nil && file.Version == progressFormat {
		if file.Episodes == nil {
			file.Episodes = map[string]episodeState{}
		}
		if file.Aliases == nil {
			file.Aliases = map[string]string{}
		}
		s.episodes, s.aliases = file.Episodes, file.Aliases
		return nil
	}
	var flat map[string]episodeState
	if err := json.Unmarshal(data, &flat); err != nil {
		return err
	}
	for key, entry := range flat {
		if strings.HasPrefix(key, "title:") {
			continue
		}
		s.episodes[episodeKeyFor(entry.Feed, key)] = entry
	}
	s.dirty = true
	return nil
}

// episodeKeyFor builds the store key for a feed and GUID. A GUID without a
// feed is stored bare, which is the best the data allows.
func episodeKeyFor(feed, guid string) string {
	if feed == "" {
		return guid
	}
	return feed + keySep + guid
}

// episodeKey identifies an episode from its metadata, or returns "" for a
// track that carries none.
func episodeKey(track playlist.Track) string {
	feed := strings.TrimSpace(track.Meta(provider.MetaPodcastFeed))
	if feed == "" {
		return ""
	}
	guid := strings.TrimSpace(track.Meta(provider.MetaPodcastGUID))
	if guid == "" {
		guid = track.Path
	}
	return episodeKeyFor(feed, guid)
}

// titleKey identifies an episode by show and title, the two things that
// survive a saved playlist and a rewritten URL. It returns "" when either is
// missing, since a key needs both to be worth trusting.
func titleKey(track playlist.Track) string {
	show := strings.ToLower(strings.TrimSpace(track.Album))
	title := strings.ToLower(strings.TrimSpace(track.Title))
	if show == "" || title == "" {
		return ""
	}
	return "title:" + show + keySep + title
}

// resolveLocked returns the episode key for a track: its own when it carries
// metadata, otherwise the one its title aliases. A key built from the audio
// URL, because the feed gave the episode no GUID of its own, is only as
// stable as that URL; when nothing is stored under it, the title alias is
// consulted before a fresh record starts, so a CDN rewrite does not orphan
// the position. The alias is refused when the publication dates disagree:
// that is a second episode with the same title, and it gets its own record,
// which marks the title ambiguous. The caller holds s.mu.
func (s *progressStore) resolveLocked(track playlist.Track) (string, bool) {
	key := episodeKey(track)
	if key == "" {
		return s.aliasTargetLocked(track)
	}
	if _, ok := s.episodes[key]; ok {
		// A URL-derived key is reused when the feed republishes under the
		// same enclosure URL. Refuse the collision instead of overwriting
		// the first episode's record.
		if pathDerivedGUID(track) && !s.samePublicationLocked(key, track) {
			return "", false
		}
		return key, true
	}
	if !pathDerivedGUID(track) {
		return key, true
	}
	if target, ok := s.aliasTargetLocked(track); ok && s.samePublicationLocked(target, track) {
		return target, true
	}
	return key, true
}

// samePublicationLocked reports whether a stored episode and a track could
// be the same episode, judged by feed and publication date. A feed or date
// missing on either side cannot contradict the other. The caller holds s.mu.
func (s *progressStore) samePublicationLocked(key string, track playlist.Track) bool {
	stored := s.episodes[key]
	feed := strings.TrimSpace(track.Meta(provider.MetaPodcastFeed))
	if stored.Feed != "" && feed != "" && stored.Feed != feed {
		return false
	}
	got := strings.TrimSpace(track.Meta(provider.MetaPodcastPublished))
	return stored.Published == "" || got == "" || stored.Published == got
}

// aliasTargetLocked returns the episode a track's title names, when it names
// exactly one that the store still holds. The caller holds s.mu.
func (s *progressStore) aliasTargetLocked(track playlist.Track) (string, bool) {
	target, ok := s.aliases[titleKey(track)]
	if !ok || target == ambiguousAlias {
		return "", false
	}
	if _, ok := s.episodes[target]; !ok {
		return "", false
	}
	return target, true
}

// pathDerivedGUID reports whether a track's GUID is its audio URL: the feed
// reader puts the URL there when the feed has no GUID, and some feeds do the
// same themselves. Either way the key changes whenever the URL does.
func pathDerivedGUID(track playlist.Track) bool {
	guid := strings.TrimSpace(track.Meta(provider.MetaPodcastGUID))
	return guid == "" || guid == strings.TrimSpace(track.Path)
}

// record stores a position for an episode, marking it played when position
// lands inside the last playedTail of duration. A duration of 0 is unknown.
// The length in the feed then goes into the record, but it marks nothing: a
// file with inserted advertisements is longer.
func (s *progressStore) record(track playlist.Track, position, duration time.Duration) {
	if position < 0 {
		return
	}
	// An episode shorter than the tail would otherwise count as played from
	// its first report, so a short one has to reach at least its midpoint.
	played := duration > 0 && position >= max(duration-playedTail, duration/2)
	if duration <= 0 {
		duration = track.Duration()
	}

	s.ensureLoaded()
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.resolveLocked(track)
	if !ok {
		return
	}
	state := episodeState{
		Feed:        track.Meta(provider.MetaPodcastFeed),
		Published:   strings.TrimSpace(track.Meta(provider.MetaPodcastPublished)),
		PositionSec: int(position / time.Second),
		DurationSec: int(duration / time.Second),
		UpdatedUnix: time.Now().Unix(),
	}
	if state.Feed == "" {
		state.Feed = s.episodes[key].Feed
	}
	if state.Published == "" {
		state.Published = s.episodes[key].Published
	}
	if played {
		state.Played = true
		state.PositionSec = 0
	}
	// Last write wins. Replaying a finished episode clears its played mark and
	// tracks the new position, which is what a listener starting it again
	// expects to see.
	s.setLocked(key, state)
	s.aliasLocked(titleKey(track), key)
	s.prune()
	if err := s.flushLocked(false); err != nil {
		applog.Warn("podcast progress: %v", err)
	}
}

// setLocked stores the record of an episode for the next write. The caller
// holds s.mu.
func (s *progressStore) setLocked(key string, state episodeState) {
	if _, ok := s.changed[key]; !ok {
		s.changed[key] = s.episodes[key]
	}
	s.episodes[key] = state
	s.dirty = true
}

// aliasLocked points a title at an episode. A title that already names a
// different episode is marked ambiguous and never resolved again: two
// episodes with one title cannot be told apart, so neither may claim a
// restored track. The caller holds s.mu.
func (s *progressStore) aliasLocked(title, key string) {
	if title == "" {
		return
	}
	existing, ok := s.aliases[title]
	switch {
	case !ok:
		s.aliases[title] = key
	case existing == key, existing == ambiguousAlias:
	default:
		s.aliases[title] = ambiguousAlias
	}
}

// state returns the stored state for an episode.
func (s *progressStore) state(track playlist.Track) (provider.PlaybackState, bool) {
	s.ensureLoaded()
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.resolveLocked(track)
	if !ok {
		return provider.PlaybackState{}, false
	}
	entry, ok := s.episodes[key]
	if !ok {
		return provider.PlaybackState{}, false
	}
	return provider.PlaybackState{
		Played:   entry.Played,
		Position: time.Duration(entry.PositionSec) * time.Second,
	}, true
}

// knows reports whether the store can identify a track that carries no
// metadata: only an episode this listener has played before, whose title
// names exactly one episode, is recognized. A radio stream or a library
// track is never mistaken for one.
func (s *progressStore) knows(track playlist.Track) bool {
	if episodeKey(track) != "" {
		return true
	}
	if titleKey(track) == "" {
		return false
	}
	s.ensureLoaded()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.resolveLocked(track)
	return ok
}

// resumeAt returns where an episode should start, or 0 to start over.
func (s *progressStore) resumeAt(track playlist.Track) time.Duration {
	state, ok := s.state(track)
	if !ok || state.Played || state.Position < minResumePosition {
		return 0
	}
	if state.Position <= resumeRewind {
		return 0
	}
	return state.Position - resumeRewind
}

// has reports whether any state is stored.
func (s *progressStore) has() bool {
	s.ensureLoaded()
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.episodes) > 0
}

// prune drops the least recently updated episodes once the store is full,
// and the aliases that pointed at them. The caller holds s.mu.
func (s *progressStore) prune() {
	if len(s.episodes) <= maxStoredEpisodes {
		return
	}
	keys := make([]string, 0, len(s.episodes))
	for k := range s.episodes {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Compare(s.episodes[a].UpdatedUnix, s.episodes[b].UpdatedUnix)
	})
	for _, k := range keys[:len(s.episodes)-maxStoredEpisodes] {
		delete(s.episodes, k)
	}
	for title, target := range s.aliases {
		if target == ambiguousAlias {
			continue
		}
		if _, ok := s.episodes[target]; !ok {
			delete(s.aliases, title)
		}
	}
}

// mergeLocked reads the file again and returns its contents with the changes of
// this store. The caller holds s.mu and the file lock.
func (s *progressStore) mergeLocked() (*progressStore, error) {
	merged := &progressStore{episodes: map[string]episodeState{}, aliases: map[string]string{}}
	data, err := os.ReadFile(s.path)
	if err == nil {
		err = merged.load(data)
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for key, before := range s.changed {
		state, ok := s.episodes[key]
		if !ok {
			continue
		}
		// The newer record wins, but only against a record that another
		// instance wrote. The clock can be wrong, so a time in the file alone
		// must not stop this store from an update of its own record.
		if stored := merged.episodes[key]; stored != before && stored.UpdatedUnix > state.UpdatedUnix {
			continue
		}
		merged.episodes[key] = state
	}
	for title, key := range s.aliases {
		if _, ok := merged.episodes[key]; ok || key == ambiguousAlias {
			merged.aliasLocked(title, key)
		}
	}
	merged.prune()
	return merged, nil
}

// flushLocked writes the changes of the store to disk and takes over the
// changes that another instance wrote. Interim writes are throttled to
// flushInterval; force bypasses that. Nothing is written while loadErr is
// set, so a file that could not be read is never replaced. The caller holds
// s.mu.
func (s *progressStore) flushLocked(force bool) error {
	if !s.dirty || s.path == "" || s.loadErr != nil {
		return nil
	}
	if !force && !s.lastFlush.IsZero() && time.Since(s.lastFlush) < flushInterval {
		return nil
	}
	// After an error the state stays dirty in memory, so the next flush retries it.
	unlock, err := lockStore(s.path)
	if err != nil {
		return fmt.Errorf("locking podcast progress: %w", err)
	}
	defer func() { _ = unlock() }()
	merged, err := s.mergeLocked()
	if err != nil {
		return fmt.Errorf("reading podcast progress from %s: %w", s.path, err)
	}
	data, err := json.Marshal(progressFile{Version: progressFormat, Episodes: merged.episodes, Aliases: merged.aliases})
	if err != nil {
		return fmt.Errorf("encoding podcast progress: %w", err)
	}
	if err := fileutil.WriteFileAtomic(s.path, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("writing podcast progress to %s: %w", s.path, err)
	}
	s.episodes, s.aliases = merged.episodes, merged.aliases
	clear(s.changed)
	s.dirty = false
	s.lastFlush = time.Now()
	return nil
}

// flush writes any pending state to disk immediately.
func (s *progressStore) flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked(true)
}

var (
	_ provider.ProgressReporter      = (*Provider)(nil)
	_ provider.TrackPosition         = (*Provider)(nil)
	_ provider.PlaybackStateReporter = (*Provider)(nil)
	_ provider.Closer                = (*Provider)(nil)
)

// CanReportPlayback reports whether track is an episode this provider tracks:
// one carrying podcast metadata, or one already in the store under its show and
// title, which is how an episode restored from a saved playlist is recognized.
func (p *Provider) CanReportPlayback(track playlist.Track) bool {
	return p.progress.knows(track)
}

// ReportNowPlaying clears the played mark when the listener starts an
// episode again. It stores no position of its own: it fires where the
// position is either zero or the offset TrackPosition just supplied, and
// writing that would overwrite the position it came from.
func (p *Provider) ReportNowPlaying(track playlist.Track, _ time.Duration, _ bool) error {
	if !p.recordable(track) {
		return nil
	}
	p.progress.clearPlayed(track)
	return nil
}

// clearPlayed drops the played mark for an episode the listener restarted.
// The stored position stays as it was; TrackPosition already decides where
// playback begins. The caller holds no lock.
func (s *progressStore) clearPlayed(track playlist.Track) {
	s.ensureLoaded()
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.resolveLocked(track)
	if !ok {
		return
	}
	entry, ok := s.episodes[key]
	if !ok || !entry.Played {
		return
	}
	entry.Played = false
	s.setLocked(key, entry)
	if err := s.flushLocked(false); err != nil {
		applog.Warn("podcast progress: %v", err)
	}
}

// recordable reports whether a position may be written for track. A track with
// no podcast metadata is only tracked once the store already knows it, so
// nothing new is recorded for a stream this provider cannot identify.
func (p *Provider) recordable(track playlist.Track) bool {
	return p.progress.knows(track)
}

// ReportProgress stores an interim listening position. The UI sends one every
// 15 seconds, so a position can be up to that stale after an abrupt exit. It
// never marks the episode played, because the UI sends no measured length.
func (p *Provider) ReportProgress(track playlist.Track, position time.Duration) error {
	if !p.recordable(track) {
		return nil
	}
	p.progress.record(track, position, 0)
	return nil
}

// ReportScrobble stores the final position for a track being left. The UI
// calls it each time the listener leaves an episode, because this provider is a
// PlaybackStateReporter.
func (p *Provider) ReportScrobble(track playlist.Track, elapsed, duration time.Duration, _ bool) error {
	if !p.recordable(track) {
		return nil
	}
	p.progress.record(track, elapsed, duration)
	return p.progress.flush()
}

// CanTrackPosition reports whether this provider has a position for track.
func (p *Provider) CanTrackPosition(track playlist.Track) bool {
	return p.progress.knows(track)
}

// TrackPosition returns where an episode should resume, or 0 to start over.
func (p *Provider) TrackPosition(track playlist.Track) time.Duration {
	return p.progress.resumeAt(track)
}

// HasPlaybackState reports whether any episode state is stored.
func (p *Provider) HasPlaybackState() bool { return p.progress.has() }

// PlaybackState returns the stored listening state for an episode.
func (p *Provider) PlaybackState(track playlist.Track) (provider.PlaybackState, bool) {
	return p.progress.state(track)
}

// Close writes any pending listening state to disk. provider.Closer returns
// nothing, so a failure at exit is reported on stderr, where the listener
// still sees it after the TUI is gone.
func (p *Provider) Close() {
	if err := p.progress.flush(); err != nil {
		applog.Warn("podcast progress: %v", err)
		fmt.Fprintf(os.Stderr, "podcast progress: %v\n", err)
	}
}
