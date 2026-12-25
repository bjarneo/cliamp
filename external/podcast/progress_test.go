package podcast

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

func episodeTrack(guid, path string) playlist.Track {
	meta := map[string]string{provider.MetaPodcastFeed: "https://example.com/feed"}
	if guid != "" {
		meta[provider.MetaPodcastGUID] = guid
	}
	return playlist.Track{Path: path, Title: "Ep", Stream: true, ProviderMeta: meta}
}

// A reader must not wait for the writer's lock, including on a render query.
func TestProgressInitialReadDoesNotWaitForTheWriterLock(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")
	s := p.progress
	unlock, err := lockStore(s.path)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	defer func() {
		_ = unlock()
		<-done
	}()
	go func() {
		p.HasPlaybackState()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("initial progress read waited for the writer lock")
	}
	if s.loadErr != nil {
		t.Fatal(s.loadErr)
	}
}

func TestPlaybackStateReadsDoNotRequireAWritableLockFile(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	track := episodeTrack("saved", "https://cdn.example.com/saved.mp3")
	s := newProgressStore()
	s.record(track, 2*time.Minute, time.Hour)
	if err := s.flush(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.path + ".lock"); err != nil {
		t.Fatal(err)
	}
	// An unusable lock path must not prevent reading existing progress.
	if err := os.Mkdir(s.path+".lock", 0700); err != nil {
		t.Fatal(err)
	}
	p := New("us")
	if !p.HasPlaybackState() {
		t.Fatal("cold progress query required a writable lock file")
	}
	// After the initial shared read, further queries use the memory snapshot.
	if err := os.Remove(s.path); err != nil {
		t.Fatal(err)
	}
	if state, ok := p.PlaybackState(track); !ok || state.Position != 2*time.Minute {
		t.Fatalf("snapshot = %+v, %v; want the saved position", state, ok)
	}
}

func TestEpisodeKey(t *testing.T) {
	tests := []struct {
		name  string
		track playlist.Track
		want  string
	}{
		{"feed scopes the guid", episodeTrack("guid-1", "https://cdn.example.com/a.mp3"), "https://example.com/feed" + keySep + "guid-1"},
		{"falls back to path", episodeTrack("", "https://cdn.example.com/a.mp3"), "https://example.com/feed" + keySep + "https://cdn.example.com/a.mp3"},
		{"not an episode", playlist.Track{Path: "https://stream.example.com/live.mp3"}, ""},
		{"blank feed is not an episode", playlist.Track{
			Path:         "https://cdn.example.com/a.mp3",
			ProviderMeta: map[string]string{provider.MetaPodcastFeed: "  "},
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := episodeKey(tt.track); got != tt.want {
				t.Errorf("episodeKey() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestProgressStoreRecordAndResume(t *testing.T) {
	tests := []struct {
		name         string
		position     time.Duration
		duration     time.Duration
		wantPlayed   bool
		wantPosition time.Duration
		wantResume   time.Duration
	}{
		{"mid episode", 20 * time.Minute, time.Hour, false, 20 * time.Minute, 20*time.Minute - resumeRewind},
		{"inside the tail counts as played", time.Hour - 30*time.Second, time.Hour, true, 0, 0},
		{"exactly at the tail edge", time.Hour - playedTail, time.Hour, true, 0, 0},
		{"just before the tail", time.Hour - playedTail - time.Second, time.Hour, false, time.Hour - playedTail - time.Second, time.Hour - playedTail - time.Second - resumeRewind},
		{"too early to resume", 5 * time.Second, time.Hour, false, 5 * time.Second, 0},
		{"unknown duration never plays out", 20 * time.Minute, 0, false, 20 * time.Minute, 20*time.Minute - resumeRewind},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
			s := newProgressStore()
			track := episodeTrack("guid-1", "https://cdn.example.com/a.mp3")
			s.record(track, tt.position, tt.duration)

			state, ok := s.state(track)
			if !ok {
				t.Fatal("state() returned no entry for a recorded episode")
			}
			if state.Played != tt.wantPlayed {
				t.Errorf("Played = %v, want %v", state.Played, tt.wantPlayed)
			}
			if state.Position != tt.wantPosition {
				t.Errorf("Position = %v, want %v", state.Position, tt.wantPosition)
			}
			if got := s.resumeAt(track); got != tt.wantResume {
				t.Errorf("resumeAt() = %v, want %v", got, tt.wantResume)
			}
		})
	}
}

// The length in the feed can be too short, because the file can hold inserted
// advertisements. So an interim report, which has no other length, stores the
// position also at the end of that length.
func TestInterimReportNeverMarksPlayed(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")
	track := episodeTrack("guid-1", "https://cdn.example.com/a.mp3")
	track.DurationSecs = 3600

	for _, position := range []time.Duration{time.Hour - 10*time.Second, time.Hour, time.Hour + 4*time.Minute} {
		if err := p.ReportProgress(track, position); err != nil {
			t.Fatal(err)
		}
		if state, ok := p.PlaybackState(track); !ok || state.Played || state.Position != position {
			t.Errorf("state after %v = %+v, %v; want the position and no played mark", position, state, ok)
		}
		if got := p.progress.episodes[episodeKey(track)].DurationSec; got != 3600 {
			t.Errorf("stored length = %d s, want the length in the feed", got)
		}
	}

	if err := p.ReportScrobble(track, 65*time.Minute+30*time.Second, 66*time.Minute, true); err != nil {
		t.Fatal(err)
	}
	if state, _ := p.PlaybackState(track); !state.Played {
		t.Error("a stop in the last minute of the measured length did not mark the episode played")
	}
}

func TestProgressStoreReplayClearsPlayed(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	s := newProgressStore()
	track := episodeTrack("guid-1", "https://cdn.example.com/a.mp3")

	s.record(track, time.Hour, time.Hour)
	s.record(track, 4*time.Minute, time.Hour)

	state, ok := s.state(track)
	if !ok {
		t.Fatal("state() returned no entry")
	}
	if state.Played {
		t.Error("Played = true after replaying from the middle, want false")
	}
	if state.Position != 4*time.Minute {
		t.Errorf("Position = %v, want 4m0s", state.Position)
	}
}

func TestProgressStoreIgnoresNonEpisodes(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	s := newProgressStore()
	radio := playlist.Track{Path: "https://stream.example.com/live.mp3", Stream: true}

	s.record(radio, 10*time.Minute, 0)

	if _, ok := s.state(radio); ok {
		t.Error("state() returned an entry for a track that is not an episode")
	}
	if s.has() {
		t.Error("has() = true after recording only a non-episode")
	}
}

func TestProgressStorePersistsAcrossLoads(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	track := episodeTrack("guid-1", "https://cdn.example.com/a.mp3")

	s := newProgressStore()
	s.record(track, 20*time.Minute, time.Hour)
	s.flush()

	if _, err := os.Stat(filepath.Join(dir, "podcast_progress.json")); err != nil {
		t.Fatalf("progress file not written: %v", err)
	}

	reloaded := newProgressStore()
	state, ok := reloaded.state(track)
	if reloaded.loadErr != nil {
		t.Fatalf("loadErr = %v", reloaded.loadErr)
	}
	if !ok {
		t.Fatal("state() returned no entry after reload")
	}
	if state.Position != 20*time.Minute {
		t.Errorf("Position = %v, want 20m0s", state.Position)
	}
}

func TestProgressStoreCorruptFileStartsEmpty(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "podcast_progress.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	s := newProgressStore()

	if s.has() {
		t.Error("has() = true after a failed load")
	}
	if s.loadErr == nil {
		t.Error("loadErr = nil for a corrupt store, want an error")
	}
}

// A feed with no GUIDs keys its episodes by audio URL, which the CDN rewrites
// per request. The position recorded under the first URL must be found again
// under the second, through the title alias, and must not be duplicated.
func TestProgressStoreFollowsRewrittenPathKeys(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	s := newProgressStore()
	before := episodeTrack("", "https://cdn.example.com/a.mp3?token=1")
	before.Album = "Some Show"
	before.ProviderMeta[provider.MetaPodcastPublished] = "2026-09-10"
	after := episodeTrack("", "https://cdn.example.com/a.mp3?token=2")
	after.Album = "Some Show"
	after.ProviderMeta[provider.MetaPodcastPublished] = "2026-09-10"

	s.record(before, 20*time.Minute, time.Hour)

	state, ok := s.state(after)
	if !ok || state.Position != 20*time.Minute {
		t.Fatalf("state(after) = %+v, %v; want the 20m recorded under the first URL", state, ok)
	}
	s.record(after, 30*time.Minute, time.Hour)
	if len(s.episodes) != 1 {
		t.Errorf("episodes = %d, want the rewritten URL to update the one record", len(s.episodes))
	}
	if state, _ := s.state(before); state.Position != 30*time.Minute {
		t.Errorf("state(before) = %+v, want 30m shared with the second URL", state)
	}

	// A publisher GUID binds tighter: a different GUID under the same title
	// is a different episode, even when the stored one's URL matches.
	other := episodeTrack("guid-2", "https://cdn.example.com/a.mp3?token=1")
	other.Album = "Some Show"
	if _, ok := s.state(other); ok {
		t.Error("state(other) = ok for a new GUID that only shares a title")
	}
}

// Two episodes of one show with the same title and no GUIDs are still two
// episodes: their publication dates differ, so the second must not inherit
// the first's record through the title alias, and the title goes ambiguous.
func TestProgressStoreKeepsSameTitledNoGUIDEpisodesApart(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	s := newProgressStore()
	first := episodeTrack("", "https://cdn.example.com/1.mp3?token=1")
	first.Album, first.Title = "Some Show", "Weekly Roundup"
	first.ProviderMeta[provider.MetaPodcastPublished] = "2026-09-03"
	second := episodeTrack("", "https://cdn.example.com/2.mp3?token=1")
	second.Album, second.Title = "Some Show", "Weekly Roundup"
	second.ProviderMeta[provider.MetaPodcastPublished] = "2026-09-10"

	s.record(first, 20*time.Minute, time.Hour)
	if _, ok := s.state(second); ok {
		t.Fatal("state(second) = ok before it was ever played; it borrowed the first episode's record")
	}
	s.record(second, 5*time.Minute, time.Hour)

	if len(s.episodes) != 2 {
		t.Fatalf("episodes = %d, want one record per episode", len(s.episodes))
	}
	if state, _ := s.state(first); state.Position != 20*time.Minute {
		t.Errorf("state(first) = %+v, want its own 20m untouched", state)
	}
	if got := s.aliases[titleKey(first)]; got != ambiguousAlias {
		t.Errorf("alias = %q, want ambiguous once two episodes claim the title", got)
	}
	// After the URLs rotate, neither can be told from the other by title, so
	// neither resumes: the documented rule for a shared title.
	rotated := episodeTrack("", "https://cdn.example.com/1.mp3?token=2")
	rotated.Album, rotated.Title = "Some Show", "Weekly Roundup"
	rotated.ProviderMeta[provider.MetaPodcastPublished] = "2026-09-03"
	if _, ok := s.state(rotated); ok {
		t.Error("state(rotated) = ok through an ambiguous title")
	}
}

// A feed can publish a later episode under an enclosure URL it used before.
// The new episode must not overwrite the first one's record.
func TestProgressStoreKeepsReusedURLApart(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	s := newProgressStore()
	first := episodeTrack("", "https://cdn.example.com/1.mp3")
	first.Album, first.Title = "Some Show", "Episode One"
	first.ProviderMeta[provider.MetaPodcastPublished] = "2026-09-03"
	s.record(first, 20*time.Minute, time.Hour)

	second := episodeTrack("", "https://cdn.example.com/1.mp3")
	second.Album, second.Title = "Some Show", "Episode Two"
	second.ProviderMeta[provider.MetaPodcastPublished] = "2026-09-10"
	s.record(second, 5*time.Minute, time.Hour)

	if state, ok := s.state(first); !ok || state.Position != 20*time.Minute {
		t.Errorf("state(first) = %+v, %v; want the 20m record untouched", state, ok)
	}
	if _, ok := s.state(second); ok {
		t.Error("state(second) = ok; the reused URL claimed the first episode's record")
	}
}

// The title alias is scoped to a feed: a second show with the same show and
// episode titles must not read the first show's record.
func TestProgressStoreKeepsFeedsApart(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	s := newProgressStore()
	first := episodeTrack("", "https://cdn.example.com/a.mp3")
	first.Album, first.Title = "Some Show", "Weekly Roundup"
	first.ProviderMeta[provider.MetaPodcastPublished] = "2026-09-03"
	s.record(first, 20*time.Minute, time.Hour)

	second := episodeTrack("", "https://cdn.example.com/b.mp3")
	second.Album, second.Title = "Some Show", "Weekly Roundup"
	second.ProviderMeta[provider.MetaPodcastFeed] = "https://example.com/other-feed"
	second.ProviderMeta[provider.MetaPodcastPublished] = "2026-09-03"

	if _, ok := s.state(second); ok {
		t.Fatal("state(second) = ok; the title alias ignored the feed")
	}
}

func TestProgressStoreLeavesNewerVersionUntouched(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	path := filepath.Join(dir, "podcast_progress.json")
	future := []byte(`{"version": 3, "episodes": {}, "aliases": {}, "chapters": {"x": 1}}` + "\n")
	if err := os.WriteFile(path, future, 0o600); err != nil {
		t.Fatal(err)
	}

	s := newProgressStore()

	if s.has() {
		t.Fatal("has() = true for an unsupported version 3 file")
	}
	if s.loadErr == nil {
		t.Fatal("loadErr = nil for a version 3 file, want an error")
	}
	s.record(episodeTrack("guid-1", "https://cdn.example.com/a.mp3"), 10*time.Minute, time.Hour)
	if err := s.flush(); err != nil {
		t.Fatalf("flush() error = %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(future) {
		t.Errorf("file after flush = %s, want the version 3 file left as written", got)
	}
}

func TestProgressStorePrunesOldestFirst(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	s := newProgressStore()
	now := time.Now().Unix()
	for i := range maxStoredEpisodes + 10 {
		key := fmt.Sprintf("feed%s%d", keySep, i)
		s.episodes[key] = episodeState{UpdatedUnix: now + int64(i)}
		s.aliases[fmt.Sprintf("title:show%s%d", keySep, i)] = key
	}
	oldest := fmt.Sprintf("feed%s%d", keySep, 0)
	s.aliases["title:ambiguous"] = ambiguousAlias

	s.prune()

	if len(s.episodes) != maxStoredEpisodes {
		t.Errorf("episodes = %d, want %d", len(s.episodes), maxStoredEpisodes)
	}
	if _, ok := s.episodes[oldest]; ok {
		t.Error("the least recently updated episode survived pruning")
	}
	// Aliases follow their episodes out, so none is left pointing at nothing.
	for title, target := range s.aliases {
		if target == ambiguousAlias {
			continue
		}
		if _, ok := s.episodes[target]; !ok {
			t.Errorf("alias %q points at pruned episode %q", title, target)
		}
	}
	if s.aliases["title:ambiguous"] != ambiguousAlias {
		t.Error("the ambiguous marker was pruned")
	}
}

func TestProviderProgressRoundTrip(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")
	track := episodeTrack("guid-1", "https://cdn.example.com/a.mp3")

	if !p.CanReportPlayback(track) || !p.CanTrackPosition(track) {
		t.Fatal("provider does not claim a podcast episode")
	}
	if got := p.TrackPosition(track); got != 0 {
		t.Errorf("TrackPosition() = %v before anything was reported, want 0", got)
	}
	if err := p.ReportProgress(track, 20*time.Minute); err != nil {
		t.Fatalf("ReportProgress: %v", err)
	}
	if got, want := p.TrackPosition(track), 20*time.Minute-resumeRewind; got != want {
		t.Errorf("TrackPosition() = %v, want %v", got, want)
	}
	if !p.HasPlaybackState() {
		t.Error("HasPlaybackState() = false after a report")
	}
	state, ok := p.PlaybackState(track)
	if !ok || state.Played || state.Position != 20*time.Minute {
		t.Errorf("PlaybackState() = %+v, %v; want a 20m unplayed position", state, ok)
	}
}

// ReportNowPlaying fires with the offset TrackPosition just returned, so it
// must not write that back and shorten the stored position.
func TestProviderNowPlayingKeepsStoredPosition(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")
	track := episodeTrack("guid-1", "https://cdn.example.com/a.mp3")

	if err := p.ReportProgress(track, 20*time.Minute); err != nil {
		t.Fatalf("ReportProgress: %v", err)
	}
	if err := p.ReportNowPlaying(track, 0, true); err != nil {
		t.Fatalf("ReportNowPlaying: %v", err)
	}

	state, ok := p.PlaybackState(track)
	if !ok {
		t.Fatal("PlaybackState() returned no entry")
	}
	if state.Position != 20*time.Minute {
		t.Errorf("Position = %v, want 20m0s", state.Position)
	}
}

func TestProviderNowPlayingClearsPlayedMark(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")
	track := episodeTrack("guid-1", "https://cdn.example.com/a.mp3")

	if err := p.ReportScrobble(track, time.Hour, time.Hour, true); err != nil {
		t.Fatalf("ReportScrobble: %v", err)
	}
	if state, _ := p.PlaybackState(track); !state.Played {
		t.Fatal("PlaybackState() before the restart = not played, want played")
	}
	if err := p.ReportNowPlaying(track, 0, true); err != nil {
		t.Fatalf("ReportNowPlaying: %v", err)
	}
	state, ok := p.PlaybackState(track)
	if !ok {
		t.Fatal("PlaybackState() returned no entry")
	}
	if state.Played {
		t.Error("Played = true after the listener restarted the episode")
	}
}

func TestProviderScrobbleMarksPlayed(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")
	track := episodeTrack("guid-1", "https://cdn.example.com/a.mp3")

	if err := p.ReportScrobble(track, time.Hour, time.Hour, true); err != nil {
		t.Fatalf("ReportScrobble: %v", err)
	}

	state, ok := p.PlaybackState(track)
	if !ok || !state.Played {
		t.Errorf("PlaybackState() = %+v, %v; want played", state, ok)
	}
	if got := p.TrackPosition(track); got != 0 {
		t.Errorf("TrackPosition() = %v for a played episode, want 0", got)
	}
}

func TestProviderIgnoresForeignTracks(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")
	radio := playlist.Track{Path: "https://stream.example.com/live.mp3", Stream: true}

	if p.CanReportPlayback(radio) || p.CanTrackPosition(radio) {
		t.Error("provider claimed a track that is not a podcast episode")
	}
	if _, ok := p.PlaybackState(radio); ok {
		t.Error("PlaybackState() claimed a track that is not a podcast episode")
	}
}

func restoredTrack(show, title string) playlist.Track {
	// What a saved playlist gives back: a URL, a show, a title, no metadata.
	return playlist.Track{
		Path:         "https://cdn.example.com/rewritten-" + title + ".mp3",
		Title:        title,
		Album:        show,
		Stream:       true,
		DurationSecs: 3600,
	}
}

func TestTitleKey(t *testing.T) {
	tests := []struct {
		name  string
		track playlist.Track
		want  bool
	}{
		{"show and title", restoredTrack("Part Of The Problem", "Netanyahu Knew"), true},
		{"no show", playlist.Track{Title: "Orphan"}, false},
		{"no title", playlist.Track{Album: "Some Show"}, false},
		{"blank both", playlist.Track{Album: "  ", Title: "\t"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := titleKey(tt.track) != ""; got != tt.want {
				t.Errorf("titleKey(%+v) non-empty = %v, want %v", tt.track, got, tt.want)
			}
		})
	}
}

func TestTitleKeyIgnoresCaseAndPadding(t *testing.T) {
	a := titleKey(playlist.Track{Album: "Part Of The Problem", Title: "Netanyahu Knew"})
	b := titleKey(playlist.Track{Album: "  part of the problem ", Title: "NETANYAHU KNEW"})
	if a != b {
		t.Errorf("keys differ across case and padding:\n%q\n%q", a, b)
	}
}

// The whole point: an episode played from a feed must be found again after a
// saved playlist strips its metadata and its URL has been rewritten.
func TestPositionSurvivesLosingTheMetadata(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")

	fromFeed := episodeTrack("guid-1", "https://cdn.example.com/original.mp3")
	fromFeed.Album = "Part Of The Problem"
	fromFeed.Title = "Netanyahu Knew"
	if err := p.ReportProgress(fromFeed, 20*time.Minute); err != nil {
		t.Fatalf("ReportProgress: %v", err)
	}

	restored := restoredTrack("Part Of The Problem", "Netanyahu Knew")

	if !p.CanTrackPosition(restored) {
		t.Fatal("CanTrackPosition() = false for an episode the store already knows")
	}
	if got, want := p.TrackPosition(restored), 20*time.Minute-resumeRewind; got != want {
		t.Errorf("TrackPosition() = %v, want %v", got, want)
	}
	state, ok := p.PlaybackState(restored)
	if !ok || state.Position != 20*time.Minute {
		t.Errorf("PlaybackState() = %+v, %v; want the stored 20m", state, ok)
	}
}

// A track the store has never seen must not be claimed, so radio streams and
// library tracks are never mistaken for episodes.
func TestUnknownTracksAreNotClaimed(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")

	tests := []struct {
		name  string
		track playlist.Track
	}{
		{"a radio stream", playlist.Track{Path: "https://ice1.somafm.com/groovesalad", Title: "Groove Salad", Stream: true}},
		{"a library track", playlist.Track{Path: "https://nas.local/stream/42", Title: "So What", Album: "Kind of Blue"}},
		{"an unheard episode", restoredTrack("Some Show", "Never Played")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if p.CanReportPlayback(tt.track) || p.CanTrackPosition(tt.track) {
				t.Error("provider claimed a track it has never recorded")
			}
			if err := p.ReportProgress(tt.track, 5*time.Minute); err != nil {
				t.Fatalf("ReportProgress: %v", err)
			}
			if _, ok := p.PlaybackState(tt.track); ok {
				t.Error("a position was recorded for a track the provider does not track")
			}
		})
	}
}

// Once known by title, a restored episode keeps recording where it stopped.
func TestRestoredEpisodeKeepsRecording(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")
	fromFeed := episodeTrack("guid-1", "https://cdn.example.com/original.mp3")
	fromFeed.Album = "Part Of The Problem"
	fromFeed.Title = "Netanyahu Knew"
	if err := p.ReportProgress(fromFeed, 5*time.Minute); err != nil {
		t.Fatalf("ReportProgress: %v", err)
	}

	restored := restoredTrack("Part Of The Problem", "Netanyahu Knew")
	if err := p.ReportProgress(restored, 30*time.Minute); err != nil {
		t.Fatalf("ReportProgress: %v", err)
	}

	state, ok := p.PlaybackState(restored)
	if !ok || state.Position != 30*time.Minute {
		t.Errorf("PlaybackState() = %+v, %v; want 30m", state, ok)
	}
	// The original identity must see the same advance, not a stale 5m.
	if got, ok := p.PlaybackState(fromFeed); !ok || got.Position != 30*time.Minute {
		t.Errorf("PlaybackState(fromFeed) = %+v, %v; want 30m", got, ok)
	}
}

// A feed can give one GUID to two episodes. Each keeps its own position and
// played mark, and an episode keeps the position that it had while it was the
// only one with the GUID.
func TestEpisodesWithOneGUIDKeepTheirOwnPositions(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	items := []string{`<item><title>One</title><guid>same</guid><pubDate>2026-09-01T06:00:00Z</pubDate><enclosure url="https://cdn.example.com/1.mp3"/></item>`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<rss><channel><title>Show</title>%s</channel></rss>`, strings.Join(items, ""))
	}))
	t.Cleanup(srv.Close)
	p := New("us")
	episodes := func() map[string]playlist.Track {
		t.Helper()
		tracks, err := p.Tracks(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		byTitle := map[string]playlist.Track{}
		for _, track := range tracks {
			byTitle[track.Title] = track
		}
		return byTitle
	}

	if err := p.ReportProgress(episodes()["One"], 20*time.Minute); err != nil {
		t.Fatal(err)
	}
	items = append(items, `<item><title>Two</title><guid>same</guid><pubDate>2026-09-02T06:00:00Z</pubDate><enclosure url="https://cdn.example.com/2.mp3"/></item>`)
	loaded := episodes()
	if got, want := p.TrackPosition(loaded["One"]), 20*time.Minute-resumeRewind; got != want {
		t.Errorf("the first episode resumes at %v after the second one came, want %v", got, want)
	}
	if got := p.TrackPosition(loaded["Two"]); got != 0 {
		t.Errorf("the second episode resumes at %v, want its start", got)
	}
	if err := p.ReportScrobble(loaded["Two"], time.Hour, time.Hour, true); err != nil {
		t.Fatal(err)
	}
	if state, _ := p.PlaybackState(loaded["One"]); state.Played || state.Position != 20*time.Minute {
		t.Errorf("state of the first episode = %+v after the end of the second one, want 20m0s", state)
	}
	if state, _ := p.PlaybackState(loaded["Two"]); !state.Played {
		t.Errorf("state of the second episode = %+v, want played", state)
	}
}

// Two episodes with one title cannot be told apart, so the title must claim
// neither: a restored track with that title is not recognized, and neither
// episode's position leaks onto the other.
func TestTitleSharedByTwoEpisodesIsAmbiguous(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")
	first := episodeTrack("guid-1", "https://cdn.example.com/1.mp3")
	first.Album, first.Title = "Some Show", "Bonus Episode"
	second := episodeTrack("guid-2", "https://cdn.example.com/2.mp3")
	second.Album, second.Title = "Some Show", "Bonus Episode"

	if err := p.ReportProgress(first, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := p.ReportProgress(second, 40*time.Minute); err != nil {
		t.Fatal(err)
	}

	restored := restoredTrack("Some Show", "Bonus Episode")
	if p.CanTrackPosition(restored) {
		t.Error("an ambiguous title was resolved to an episode")
	}
	// Each episode keeps its own position under its own key.
	if got, _ := p.PlaybackState(first); got.Position != 10*time.Minute {
		t.Errorf("first = %v, want 10m", got.Position)
	}
	if got, _ := p.PlaybackState(second); got.Position != 40*time.Minute {
		t.Errorf("second = %v, want 40m", got.Position)
	}
}

// A version 1 file, a flat map keyed by bare GUID, migrates to feed-scoped
// keys; its title keys named no episode and are dropped.
func TestProgressStoreMigratesVersionOne(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	v1 := `{
	  "guid-1": {"feed": "https://example.com/feed", "position_sec": 1200, "updated_unix": 1},
	  "title:some show\u0000old title": {"position_sec": 300, "updated_unix": 1}
	}`
	if err := os.WriteFile(filepath.Join(dir, "podcast_progress.json"), []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}

	s := newProgressStore()

	state, ok := s.state(episodeTrack("guid-1", "https://cdn.example.com/a.mp3"))
	if s.loadErr != nil {
		t.Fatalf("loadErr = %v", s.loadErr)
	}
	if !ok || state.Position != 20*time.Minute {
		t.Errorf("migrated state = %+v, %v; want 20m under the feed-scoped key", state, ok)
	}
	if len(s.aliases) != 0 {
		t.Errorf("aliases = %v, want none carried over from version 1", s.aliases)
	}
	if err := s.flush(); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "podcast_progress.json"))
	var file progressFile
	if err := json.Unmarshal(data, &file); err != nil || file.Version != progressFormat {
		t.Errorf("rewritten file version = %d (%v), want %d", file.Version, err, progressFormat)
	}
}

// A file that cannot be read is left alone: no write may replace it with the
// empty state that the failure left in memory.
func TestProgressStoreNeverOverwritesAnUnreadableFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	path := filepath.Join(dir, "podcast_progress.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := New("us")

	if err := p.ReportScrobble(episodeTrack("guid-1", "https://cdn.example.com/a.mp3"), time.Hour, time.Hour, true); err != nil {
		t.Fatalf("ReportScrobble: %v", err)
	}
	p.Close()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "{not json" {
		t.Errorf("file was rewritten to %q; the unreadable original should have been kept", data)
	}
}

// A failed write is reported, not swallowed, so the listener can act on it.
func TestScrobbleReportsAFailedWrite(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	p := New("us")
	// Trigger initial lazy load while the store file is absent so loadErr stays nil.
	_ = p.HasPlaybackState()
	// Make the target path a directory so the atomic write cannot replace it.
	if err := os.Mkdir(filepath.Join(dir, "podcast_progress.json"), 0o755); err != nil {
		t.Fatal(err)
	}

	err := p.ReportScrobble(episodeTrack("guid-1", "https://cdn.example.com/a.mp3"), time.Hour, time.Hour, true)

	if err == nil {
		t.Fatal("ReportScrobble returned nil for a write that cannot succeed")
	}
	if !strings.Contains(err.Error(), "podcast progress") {
		t.Errorf("error = %q, want it to name the store", err)
	}
}

// A short episode must not count as played from its first report: with a
// 45-second duration the tail rule alone would fire at zero seconds.
func TestShortEpisodeNeedsHalfToCountAsPlayed(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	s := newProgressStore()
	track := episodeTrack("guid-1", "https://cdn.example.com/short.mp3")

	s.record(track, 5*time.Second, 45*time.Second)
	if state, _ := s.state(track); state.Played {
		t.Error("a 45s episode was marked played at 5s")
	}

	s.record(track, 23*time.Second, 45*time.Second)
	if state, _ := s.state(track); !state.Played {
		t.Error("a 45s episode was not marked played past its midpoint")
	}
}

func TestProgressStorePruneHandlesWideUnixTimestamps(t *testing.T) {
	s := &progressStore{
		episodes: make(map[string]episodeState, maxStoredEpisodes+2),
		aliases:  map[string]string{},
	}
	s.episodes["oldest"] = episodeState{UpdatedUnix: -(1 << 40)}
	s.episodes["newest"] = episodeState{UpdatedUnix: 1 << 40}
	for i := range maxStoredEpisodes {
		s.episodes[fmt.Sprintf("mid-%d", i)] = episodeState{UpdatedUnix: int64(i + 1)}
	}

	s.prune()

	if _, ok := s.episodes["oldest"]; ok {
		t.Error("oldest episode was not pruned")
	}
	if _, ok := s.episodes["newest"]; !ok {
		t.Error("newest episode was incorrectly pruned")
	}
	if len(s.episodes) != maxStoredEpisodes {
		t.Fatalf("len(episodes) = %d, want %d", len(s.episodes), maxStoredEpisodes)
	}
}

// A file holding JSON null decodes to no entries, not to a nil map that the
// next record would panic on.
func TestProgressStoreTreatsNullAsEmpty(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "podcast_progress.json"), []byte("null\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newProgressStore()
	s.record(episodeTrack("guid-1", "https://cdn.example.com/a.mp3"), 20*time.Minute, time.Hour)
	if s.loadErr != nil {
		t.Fatalf("loadErr = %v, want null accepted as empty", s.loadErr)
	}

	if !s.has() {
		t.Error("record after a null file stored nothing")
	}
}

func TestProviderSubscriptions(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New("us")

	if got := p.Subscriptions(); len(got) != 0 {
		t.Fatalf("Subscriptions() = %v before subscribing, want empty", got)
	}

	first := show{Title: "Wading Through AI", FeedURL: "https://example.com/wtai", Author: "Casey Muratori"}
	second := show{Title: "Part Of The Problem", FeedURL: "https://example.com/potp", Author: "GaS Digital Network"}
	for _, s := range []show{first, second} {
		p.shows[s.FeedURL] = s
		if added, _, err := p.ToggleFavorite("c:" + s.FeedURL); err != nil || !added {
			t.Fatalf("subscribe %q = %v, %v", s.Title, added, err)
		}
	}

	subs := p.Subscriptions()
	if len(subs) != 2 {
		t.Fatalf("Subscriptions() = %d entries, want 2", len(subs))
	}
	// The provider stores subscriptions sorted by title, so assert by lookup
	// rather than by the order they were added in.
	byID := make(map[string]provider.SubscriptionInfo, len(subs))
	for _, s := range subs {
		byID[s.ID] = s
	}
	for _, want := range []show{first, second} {
		got, ok := byID[want.FeedURL]
		if !ok {
			// The ID must be the feed URL, since that is what AlbumTracks takes.
			t.Errorf("no subscription with ID %q", want.FeedURL)
			continue
		}
		if got.Name != want.Title || got.Author != want.Author {
			t.Errorf("subscription %q = %+v, want name %q and author %q", want.FeedURL, got, want.Title, want.Author)
		}
	}
}

func readProgressFile(t *testing.T, dir string) progressFile {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "podcast_progress.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file progressFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	return file
}

func writeProgressFile(t *testing.T, dir string, file progressFile) {
	t.Helper()
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "podcast_progress.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Each instance writes only what it changed, so the episodes of the other one
// stay in the file whichever instance writes last.
func TestTwoInstancesKeepEachOthersPositions(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	a, b := openInstances(t)
	first, second := episodeTrack("guid-1", "https://cdn.example.com/1.mp3"), episodeTrack("guid-2", "https://cdn.example.com/2.mp3")
	first.Album, first.Title = "Some Show", "Episode One"
	second.Album, second.Title = "Some Show", "Episode Two"

	if err := a.ReportProgress(first, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := b.ReportProgress(second, 20*time.Minute); err != nil {
		t.Fatal(err)
	}
	b.Close()
	if err := a.ReportProgress(first, 11*time.Minute); err != nil {
		t.Fatal(err)
	}
	a.Close()

	file := readProgressFile(t, dir)
	for track, want := range map[*playlist.Track]int{&first: 660, &second: 1200} {
		if got := file.Episodes[episodeKey(*track)].PositionSec; got != want {
			t.Errorf("%s = %d s, want %d s", track.Title, got, want)
		}
		if got := file.Aliases[titleKey(*track)]; got != episodeKey(*track) {
			t.Errorf("alias of %s = %q, want its episode", track.Title, got)
		}
	}
	// The write also brought the episode of the other instance into memory.
	if state, ok := a.PlaybackState(second); !ok || state.Position != 20*time.Minute {
		t.Errorf("PlaybackState(second) = %+v, %v; want 20m", state, ok)
	}
}

func TestProgressMergeOfOneEpisode(t *testing.T) {
	track := episodeTrack("guid-1", "https://cdn.example.com/a.mp3")
	key := episodeKey(track)
	now := time.Now().Unix()

	for _, tt := range []struct {
		name   string
		loaded *episodeState // in the file when this instance starts
		other  *episodeState // written by another instance after that
		want   int           // the stored position after this instance reports 300 s
	}{
		{"new episode", nil, nil, 300},
		{"an older record of another instance", nil, &episodeState{PositionSec: 50, UpdatedUnix: now - 100}, 300},
		{"a newer record of another instance", nil, &episodeState{PositionSec: 900, UpdatedUnix: now + 100}, 900},
		// A clock that was wrong once must not freeze the position.
		{"own record from the future", &episodeState{PositionSec: 50, UpdatedUnix: now + 1<<30}, nil, 300},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			if tt.loaded != nil {
				writeProgressFile(t, dir, progressFile{Version: progressFormat, Episodes: map[string]episodeState{key: *tt.loaded}})
			}
			s := newProgressStore()
			_ = s.has()
			if tt.other != nil {
				writeProgressFile(t, dir, progressFile{Version: progressFormat, Episodes: map[string]episodeState{key: *tt.other}})
			}

			s.record(track, 5*time.Minute, time.Hour)
			if err := s.flush(); err != nil {
				t.Fatal(err)
			}

			if got := readProgressFile(t, dir).Episodes[key].PositionSec; got != tt.want {
				t.Errorf("stored position = %d s, want %d s", got, tt.want)
			}
			if state, _ := s.state(track); int(state.Position/time.Second) != tt.want {
				t.Errorf("state() = %v, want %d s", state.Position, tt.want)
			}
		})
	}
}

// Two episodes that got the same title in 2 instances are as ambiguous as 2
// episodes in one instance.
func TestProgressMergeMarksASharedTitle(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	a, b := openInstances(t)
	first, second := episodeTrack("guid-1", "https://cdn.example.com/1.mp3"), episodeTrack("guid-2", "https://cdn.example.com/2.mp3")
	first.Album, first.Title = "Some Show", "Bonus Episode"
	second.Album, second.Title = "Some Show", "Bonus Episode"

	if err := a.ReportProgress(first, 10*time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := b.ReportProgress(second, 20*time.Minute); err != nil {
		t.Fatal(err)
	}

	if got := readProgressFile(t, dir).Aliases[titleKey(first)]; got != ambiguousAlias {
		t.Errorf("alias = %q, want ambiguous", got)
	}
}

// A file that another program broke after the load is not replaced, and the
// position stays in memory for the next write.
func TestProgressFlushKeepsAFileThatNoLongerParses(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	path := filepath.Join(dir, "podcast_progress.json")
	s := newProgressStore()
	_ = s.has()
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	track := episodeTrack("guid-1", "https://cdn.example.com/a.mp3")
	s.record(track, 5*time.Minute, time.Hour)

	if err := s.flush(); err == nil || !strings.Contains(err.Error(), "podcast progress") {
		t.Fatalf("flush() = %v, want an error that names the store", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{not json" {
		t.Errorf("file = %q, %v; want it untouched", data, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := s.flush(); err != nil {
		t.Fatal(err)
	}
	if got := readProgressFile(t, dir).Episodes[episodeKey(track)].PositionSec; got != 300 {
		t.Errorf("stored position after the retry = %d s, want 300 s", got)
	}
}
