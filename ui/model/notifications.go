package model

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/provider"
)

// playbackNotice is the playback state that the media controls and the
// playback.state plugin event got last. Its position is in whole seconds.
type playbackNotice struct {
	sent  bool
	state playback.State
	// streamTitle is tracked separately because playback.State doesn't
	// include it, yet a plugin can change the stream title without changing
	// any other playback state. The dedup must catch that change so plugins
	// and media controls are notified.
	streamTitle string
}

// attachNotifier sets the media controls notifier. Update then sends it the
// current state.
func (m *Model) attachNotifier(notifier playback.Notifier) {
	m.notifier = notifier
	if m.notice != nil {
		m.notice.sent = false
	}
}

// notifyPlaybackChange sends the playback state to the media controls and
// to the playback.state plugin event when it differs from the state they
// got last. Update calls it once after each message, so no path that
// changes playback has to call it. The comparison uses the position in
// whole seconds, so a playing track sends one state per second. Plugins and
// the MPRIS Position property use that as a heartbeat.
func (m *Model) notifyPlaybackChange() {
	hook := m.pluginMgr != nil && m.pluginMgr.HasHook(plugin.EventPlaybackState)
	if m.player == nil || m.playlist == nil || (m.notifier == nil && !hook) {
		return
	}
	track, state := m.playbackState()
	if m.caches != nil && m.caches.artRef != nil && m.caches.artRef.get() != state.Track.ArtURL {
		m.caches.artRef.set(state.Track.ArtURL)
	}
	key := state
	key.Position = key.Position.Truncate(time.Second)
	streamTitle := m.effectiveStreamTitle()
	if m.notice != nil && m.notice.sent && key == m.notice.state && streamTitle == m.notice.streamTitle {
		return
	}
	if m.notice == nil {
		m.notice = &playbackNotice{}
	}
	*m.notice = playbackNotice{sent: true, state: key, streamTitle: streamTitle}
	if m.notifier != nil {
		m.notifier.Update(state)
	}
	if hook {
		data := trackEventData(track, state.Track.Duration)
		// state.Track.ArtURL is the cover the provider resolved for this track,
		// which is not on the playlist row when the provider reads it on demand.
		data["album_art_url"] = state.Track.ArtURL
		data["status"] = m.playerStatus()
		data["title"] = state.Track.Title
		data["artist"] = state.Track.Artist
		data["stream_title"] = streamTitle
		data["position"] = state.Position.Seconds()
		m.emitPlugin(plugin.EventPlaybackState, data)
	}
}

// playbackState returns the track that plays and the state that the media
// controls show for it.
func (m *Model) playbackState() (playlist.Track, playback.State) {
	status := playback.StatusStopped
	switch {
	case m.isPaused():
		status = playback.StatusPaused
	case m.player.IsPlaying():
		status = playback.StatusPlaying
	}
	track, _ := m.displayTrack()
	artist, title := m.resolveTrackDisplay(track)
	position, duration := m.cachedClock()
	return track, playback.State{
		Status: status,
		Track: playback.Track{
			Title:       title,
			Artist:      artist,
			Album:       track.Album,
			Genre:       track.Genre,
			TrackNumber: track.TrackNumber,
			UserRating:  track.UserRating,
			URL:         m.mediaURL(track),
			ArtURL:      m.artworkURL(track),
			Duration:    playlist.KnownDuration(duration),
		},
		VolumeDB:    m.player.Volume(),
		VolumeMinDB: m.player.VolumeMin(),
		Speed:       m.player.TrackSpeed(),
		Position:    position,
		Seekable:    m.playerSeekable(),
	}
}

// mediaURLCache keeps the URI of the last local file, so an Update does not
// ask the system for the working directory again.
type mediaURLCache struct{ path, url string }

// mediaURL returns the location of track for the media controls. A local file
// gets an absolute file:// URI, so a client in another directory can open it.
// A URL loses the login of a media server, because each program on the session
// bus can read it. A provider URI stays as it is.
func (m *Model) mediaURL(track playlist.Track) string {
	path := track.Path
	if track.Stream || !plainLocalPath(path) || strings.Contains(path, "://") || m.isCustomStreamURI(path) {
		return playlist.WithoutLogin(path)
	}
	c := m.ensureCaches()
	if c.mediaURL.path != path {
		c.mediaURL = mediaURLCache{path: path, url: playlist.FileURL(path)}
	}
	return c.mediaURL.url
}

type artworkCacheKey struct {
	path            string
	albumArtURL     string
	playingProvider string
	providerName    string
}

type artworkCache struct {
	key artworkCacheKey
	url string
}

func (m *Model) clearArtworkCache() {
	if m.caches != nil {
		m.caches.artwork = artworkCache{}
	}
}

// artworkURL resolves the cover of the current track. Providers that keep the
// art inside the audio file expose it on demand, so the image can appear
// without blocking the track list.
//
// The track can outlive a provider switch: the tracks queued from the previous
// provider keep playing while m.provider points at the new one. Ask the
// provider that owns the track, and fall back to the active one. The local
// provider plays favorites, history entries and saved playlists, so for a
// track without a cover ask the other providers too.
func (m *Model) artworkURL(track playlist.Track) string {
	track = m.pluginMgr.Enriched(track)
	key := artworkCacheKey{
		path:            track.Path,
		albumArtURL:     track.AlbumArtURL,
		playingProvider: m.playingProvider,
		providerName:    providerName(m.provider),
	}
	if m.caches != nil && m.caches.artwork.url != "" && m.caches.artwork.key == key {
		return m.caches.artwork.url
	}
	prov := m.provider
	if name := m.playingProvider; name != "" && (prov == nil || prov.Name() != name) {
		for _, entry := range m.providers {
			if entry.Name == name {
				prov = entry.Provider
				break
			}
		}
	}
	// Plugins and the media controls get the cover, so it must not hold the
	// login of a media server. The server refuses it without the login.
	resolved := track.WithoutLogin().AlbumArtURL
	if artwork, ok := provider.As[provider.ArtworkProvider](prov); ok {
		if url, found := artwork.ArtworkFor(track); found {
			resolved = url
		}
	}
	for i := 0; resolved == "" && i < len(m.providers); i++ {
		if artwork, ok := provider.As[provider.ArtworkProvider](m.providers[i].Provider); ok {
			if url, found := artwork.ArtworkFor(track); found {
				resolved = url
			}
		}
	}
	if playlist.WithoutLogin(resolved) != resolved {
		resolved = ""
	}
	if resolved != "" {
		c := m.ensureCaches()
		c.artwork.key = key
		c.artwork.url = resolved
	} else {
		m.clearArtworkCache()
	}
	return resolved
}

// playerStatus returns the player state that Wasm plugins see: "playing",
// "paused" or "stopped".
func (m *Model) playerStatus() string {
	switch {
	case m.isPaused():
		return "paused"
	case m.player.IsPlaying():
		return "playing"
	}
	return "stopped"
}

// resolveTrackDisplay returns the display artist and title, applying ICY
// stream title override for radio streams.
func (m *Model) resolveTrackDisplay(track playlist.Track) (artist, title string) {
	return streamDisplay(m.pluginMgr.Enriched(track), m.effectiveStreamTitle())
}

// effectiveStreamTitle returns the stream title to display: a plugin override
// set via cliamp.player.set_stream_title wins when present; otherwise the
// title the player reports. tickStreamTitle drops the override once inline ICY
// metadata arrives, so ICY metadata is never hidden. The caller checks
// track.Stream before showing it.
func (m *Model) effectiveStreamTitle() string {
	if m.pluginStreamTitle != "" {
		return m.pluginStreamTitle
	}
	return m.streamTitle
}

// streamDisplay returns the artist and title to show for track while its
// stream sends streamTitle. A title in the form "Artist - Title" replaces
// both. A title without the separator replaces the title. A title with the
// separator and an empty part keeps the track values, so a broken tag does
// not show.
func streamDisplay(track playlist.Track, streamTitle string) (artist, title string) {
	artist, title = track.Artist, track.Title
	if streamTitle == "" || !track.Stream {
		return artist, title
	}
	if a, t, ok := splitStreamTitle(streamTitle); ok {
		return a, t
	}
	if !strings.Contains(streamTitle, " - ") {
		title = streamTitle
	}
	return artist, title
}

// splitStreamTitle splits an ICY stream title such as "Artist - Title" at
// the first " - ". It trims both parts and reports false unless both are
// set. Every surface that shows or looks up a stream song uses this rule.
func splitStreamTitle(s string) (artist, title string, ok bool) {
	artist, title, ok = strings.Cut(s, " - ")
	artist, title = strings.TrimSpace(artist), strings.TrimSpace(title)
	if !ok || artist == "" || title == "" {
		return "", "", false
	}
	return artist, title, true
}

// trackToMap builds a metadata map from a track for Wasm plugin events.
func trackToMap(track playlist.Track) map[string]any {
	return plugin.TrackData(pluginTrack(track))
}

// trackEventData returns the track table of a plugin event. A track with no
// duration of its own, such as a scanned local file, gets dur in whole
// seconds when dur is known. A dur above playlist.MaxDurationSecs seconds
// counts as unknown.
func trackEventData(track playlist.Track, dur time.Duration) map[string]any {
	data := trackToMap(track)
	if secs := int(playlist.KnownDuration(dur) / time.Second); track.KnownDurationSecs() <= 0 && secs > 0 {
		data["duration"] = secs
	}
	return data
}

// pluginTrack returns track as Wasm plugins see it, without the login of a
// media server. The engine can find that the playing track is live, so
// publishPluginState sets Live of that track itself.
func pluginTrack(track playlist.Track) plugin.Track {
	track = track.WithoutLogin()
	return plugin.Track{
		Title:    track.Title,
		Artist:   track.Artist,
		Album:    track.Album,
		Genre:    track.Genre,
		Path:     track.Path,
		Year:     track.Year,
		Number:   track.TrackNumber,
		Disc:     track.DiscNumber,
		Duration: track.KnownDurationSecs(),
		ArtURL:   track.AlbumArtURL,
		Stream:   track.Stream,
		Live:     track.Realtime,
	}
}

// stopByUser is an explicit stop from a key, IPC, or media controls. Besides
// stopping, it tells plugins so they can drop any continuation they planned.
// A queue running out never comes through here.
func (m *Model) stopByUser() {
	m.stopPlayback()
	m.cancelQueueResume()
	m.emitPlugin(plugin.EventPlaybackStop, nil)
}

// nowPlaying adds a track that the engine started to the local history. It
// also fires a now-playing notification for the track if configured. The
// command refreshes the views that list the history. It can also restart a
// lyrics lookup, now with the length of the track.
func (m *Model) nowPlaying(track playlist.Track) tea.Cmd {
	if m.pluginMgr != nil {
		m.pluginMgr.Enrich(track)
	}
	m.playingTrackStarted = true
	m.listening.decodedRate = m.player.DecodedSampleRate()
	if m.onTrackStart != nil && m.onTrackStart(track) {
		m.onTrackStart = nil
	}
	if m.pluginMgr != nil && m.pluginMgr.HasHook(plugin.EventTrackChange) {
		data := trackEventData(track, m.player.Duration())
		// The cover is resolved on demand, so the playlist row may not carry it.
		data["album_art_url"] = m.artworkURL(track)
		m.emitPlugin(plugin.EventTrackChange, data)
	}

	cmd := tea.Batch(m.recordListenedTrack(track), m.lyricsForLength(track))
	reporter := m.findPlaybackReporter(track)
	if reporter == nil {
		return cmd
	}
	canSeek := m.player.Seekable()
	position := m.savedPosition(m.player.Position())
	m.queueReport(reporter, "", func() {
		if err := reporter.ReportNowPlaying(track, position, canSeek); err != nil {
			applog.Warn("now-playing report failed for %q: %v", track.Title, err)
		}
	})
	return cmd
}

// queueReport runs report on the report queue of reporter, after the reports
// that Update added there before it. progress is the track path of a progress
// report, which a newer progress report of that track replaces while it waits.
// The other reports pass "".
func (m *Model) queueReport(reporter any, progress string, report func()) {
	m.reportsTo(reporter).add(progress, report)
}

// reportsTo returns the report queue of reporter. The providers that keep the
// listening state on this computer have their own queue, so a server that does
// not answer holds no position back.
func (m *Model) reportsTo(reporter any) *reportQueue {
	rt := m.ensureRuntime()
	if keepsPlaybackState(reporter) {
		return rt.localReports
	}
	return rt.reports
}

// WaitReports waits up to timeout for the playback reports that Update
// queued, such as the scrobble of the track that played at quit. It reports
// whether they all ran. main calls it after the program ends, so the
// process does not exit before the reports reach the providers.
func (m Model) WaitReports(timeout time.Duration) bool {
	if m.rt == nil {
		return true
	}
	deadline := time.Now().Add(timeout)
	local := m.rt.localReports.wait(timeout)
	return m.rt.reports.wait(time.Until(deadline)) && local
}

// recordListenedTrack adds a starting track to local history and refreshes
// any Recently Played surfaces. Called when playback of the track begins so
// the list mirrors what is playing right now, not the previous song.
//
// The write is synchronous, so successive entries keep their order on disk. It
// takes about 6 ms on an SSD, because WriteFileAtomic waits for the disk.
func (m *Model) recordListenedTrack(track playlist.Track) tea.Cmd {
	if m.historyStore == nil {
		return nil
	}
	if err := m.historyStore.Record(track, time.Now()); err != nil {
		applog.Warn("history record failed for %q: %v", playlist.WithoutLogin(track.Path), err)
		return nil
	}
	return m.refreshHistoryViews()
}

// refreshHistoryViews reloads the surfaces that list Recently Played after
// a history write: the playlist manager and the provider pane.
func (m *Model) refreshHistoryViews() tea.Cmd {
	if m.plManager.visible {
		m.plMgrRefreshList()
		if m.plManager.screen == plMgrScreenTracks && m.plManager.selPlaylist == history.PlaylistName {
			m.plManager.reload = true
		}
	}
	return m.refreshPaneAfterLocalWrite()
}

// maybeScrobble fires a playback-complete report for the given track when it
// is left (skip, stop, natural end) and at least 50% of its known duration
// played, matching Last.fm-style play-count conventions. A part that a seek
// skipped did not play. The part before a resume position counts. Local history
// is recorded separately at track start via recordListenedTrack. It returns
// true when a provider gets the report.
func (m *Model) maybeScrobble(track playlist.Track, elapsed, duration time.Duration) bool {
	if duration <= 0 {
		// Unknown duration: use DurationSecs metadata as fallback.
		duration = track.Duration()
	}
	if duration <= 0 {
		return false
	}
	played := elapsed - m.ensureRuntime().jumped
	counts := played >= duration/2

	// Emit scrobble event to Wasm plugins for all tracks (not just Navidrome).
	if counts && m.pluginMgr != nil && m.pluginMgr.HasHook(plugin.EventTrackScrobble) {
		data := trackEventData(track, duration)
		data["played_secs"] = played.Seconds()
		m.emitPlugin(plugin.EventTrackScrobble, data)
	}

	reporter := m.findPlaybackReporter(track)
	if reporter == nil || keepsPlaybackState(reporter) {
		return false
	}
	// A provider that starts a track at its stored position takes the position
	// and the end of the track from this report, so a seek counts there.
	if !counts && (elapsed < duration/2 || m.findTrackPosition(track) == nil) {
		return false
	}
	m.queueScrobble(reporter, track, m.savedPosition(elapsed), duration)
	return true
}

// reportLeftPosition gives the position where the listener left track to a
// provider that starts the track there again. The last interim report can be
// progressReportInterval old, so a seek since then would be lost. The 50% rule
// of a scrobble does not apply, because the listener can leave a track anywhere.
// A provider that keeps the listening state on this computer takes the position
// from a scrobble report. A server takes it from a progress report, unless it
// has the scrobble report of this play.
func (m *Model) reportLeftPosition(track playlist.Track, position, duration time.Duration, scrobbled bool) {
	reporter := m.findPlaybackReporter(track)
	local := keepsPlaybackState(reporter)
	server, ok := provider.As[provider.ProgressReporter](reporter)
	if !local && (!ok || scrobbled || m.findTrackPosition(track) == nil) {
		return
	}
	switch {
	case m.seek.active:
		// The engine is not there yet, but the listener already is.
		position = m.seek.targetPos
	case position <= 0 && !(m.ensureRuntime().rewound && m.player.IsPlaying()):
		// A stream can start and give no audio, and a stopped engine is at 0
		// too. A report of 0 would replace the position that the provider
		// stored for the track, so it needs a seek to the start.
		return
	case position < m.missedStart:
		// The track could not start at its stored position. That position
		// stays until playback passes it.
		return
	}
	if local {
		m.queueScrobble(reporter, track, position, duration)
	} else {
		m.queueProgress(server, track, position)
	}
}

// keepsPlaybackState reports whether the provider p keeps the listening state on
// this computer.
func keepsPlaybackState(p any) bool {
	_, ok := provider.As[provider.PlaybackStateReporter](p)
	return ok
}

func (m *Model) queueScrobble(reporter provider.PlaybackReporter, track playlist.Track, elapsed, duration time.Duration) {
	canSeek := m.player.Seekable()
	m.queueReport(reporter, "", func() {
		if err := reporter.ReportScrobble(track, elapsed, duration, canSeek); err != nil {
			applog.Warn("scrobble failed for %q: %v", track.Title, err)
		}
	})
}

func (m *Model) queueProgress(reporter provider.ProgressReporter, track playlist.Track, position time.Duration) {
	m.queueReport(reporter, track.Path, func() {
		if err := reporter.ReportProgress(track, position); err != nil {
			applog.Warn("progress report failed for %q: %v", track.Title, err)
		}
	})
}

// leaveAtClock leaves the track that plays at the engine position, before the
// engine moves on. After a gapless switch that the tick has not followed yet,
// that position belongs to the next track. The track that plays is then left at
// its end, and leaveAtClock returns true.
func (m *Model) leaveAtClock() (ended bool) {
	if m.player.GaplessAdvanced() {
		m.leaveAtEnd()
		return true
	}
	m.leaveTrack(m.leaveClock())
	return false
}

// leaveClock returns the position and the length of the track that plays. The
// engine is stopped while a broken stream restarts, so the track is then where it
// broke.
func (m *Model) leaveClock() (pos, dur time.Duration) {
	if m.playingTrackStarted && !m.player.IsPlaying() {
		return m.reconnect.failedAt, m.ensureRuntime().failedLength
	}
	return m.player.PositionAndDuration()
}

// leaveAtEnd leaves a track that a gapless switch ended. The track played
// fully, so elapsed = duration. The player stashed the finished pipeline's real
// duration at swap time. The metadata is only a fallback for tracks without it.
func (m *Model) leaveAtEnd() {
	dur := m.player.LastPlayedDuration()
	if dur <= 0 {
		track, _ := m.currentPlaybackTrack()
		dur = track.Duration()
	}
	// A seek that still waits can no longer land in this track.
	m.resetSeek()
	m.leaveTrack(dur, dur)
}

// leaveTrack reports that the listener left the track that plays after
// elapsed of dur, and scrobbles it when it qualifies. It reports only a track
// that the engine started, and each start once, so a stop or a start that
// follows the end of a track does not report the track again.
func (m *Model) leaveTrack(elapsed, dur time.Duration) {
	if !m.playingTrackActive || !m.playingTrackStarted || m.playingTrackLeft {
		return
	}
	m.playingTrackLeft = true
	if dur > 0 && elapsed == dur {
		m.missedStart = 0 // the track played to its end
	}
	m.rememberSource(elapsed, dur)
	scrobbled := m.maybeScrobble(m.playingTrack, elapsed, dur)
	m.reportLeftPosition(m.playingTrack, elapsed, dur, scrobbled)
}

// findTrackPosition returns the provider that can report track's saved
// position, independent of whether it also reports playback.
func (m *Model) findTrackPosition(track playlist.Track) provider.TrackPosition {
	tp, _ := findCapable(m, func(tp provider.TrackPosition) bool { return tp.CanTrackPosition(track) })
	return tp
}

// findPlaybackReporter returns the first registered provider that can report
// playback for the given track.
func (m *Model) findPlaybackReporter(track playlist.Track) provider.PlaybackReporter {
	reporter, _ := findCapable(m, func(r provider.PlaybackReporter) bool { return r.CanReportPlayback(track) })
	return reporter
}

// progressReportInterval bounds how often interim listening positions are
// pushed to providers that accept them.
const progressReportInterval = 15 * time.Second

// tickProgressReport pushes an interim position update for the playing track to
// providers that accept them, at most once per progressReportInterval.
func (m *Model) tickProgressReport(now time.Time) {
	if m.player == nil || !m.player.IsPlaying() || m.player.IsPaused() ||
		m.buffering || m.seek.active || m.seek.inFlight || m.seek.pending {
		return
	}
	if !m.lastProgressReport.IsZero() && now.Sub(m.lastProgressReport) < progressReportInterval {
		return
	}
	track, idx := m.currentPlaybackTrack()
	if idx < 0 {
		return
	}
	reporter, ok := provider.As[provider.ProgressReporter](m.findPlaybackReporter(track))
	if !ok {
		return
	}
	// A stream can start and give no audio. A report of 0 would replace the
	// position that the provider stored for the track.
	position := m.savedPosition(m.player.Position())
	if position <= 0 {
		return
	}
	m.lastProgressReport = now
	m.queueProgress(reporter, track, position)
}

// hasPlaybackStateFrom reports whether any reporter in reporters stores local
// listening state.
func hasPlaybackStateFrom(reporters []provider.PlaybackStateReporter) bool {
	for _, p := range reporters {
		if p.HasPlaybackState() {
			return true
		}
	}
	return false
}

// hasPlaybackState reports whether any provider stores local listening state,
// so a render pass can decide whether to reserve the played-marker column.
func (m Model) hasPlaybackState() bool {
	return hasPlaybackStateFrom(m.playbackStateReporters())
}

// playbackStateReporters returns the providers that keep listening state
// locally. Implementations answer without I/O, so a render pass may call them
// for every visible row.
func (m Model) playbackStateReporters() []provider.PlaybackStateReporter {
	var reporters []provider.PlaybackStateReporter
	if r, ok := provider.As[provider.PlaybackStateReporter](m.provider); ok {
		reporters = append(reporters, r)
	}
	for _, pe := range m.providers {
		if pe.Provider == nil || pe.Provider == m.provider {
			continue
		}
		if r, ok := provider.As[provider.PlaybackStateReporter](pe.Provider); ok {
			reporters = append(reporters, r)
		}
	}
	return reporters
}

// playbackStateFrom returns the stored listening state for track, from the
// first reporter that claims it. A render pass resolves the reporters once and
// passes them in for every row.
func playbackStateFrom(reporters []provider.PlaybackStateReporter, track playlist.Track) (provider.PlaybackState, bool) {
	for _, r := range reporters {
		if state, ok := r.PlaybackState(track); ok {
			return state, true
		}
	}
	return provider.PlaybackState{}, false
}
