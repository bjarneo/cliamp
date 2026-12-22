package model

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
)

// currentPlaybackTrack returns the track that plays, that starts or that waits
// for a restart. Otherwise it returns the current row of the playlist.
func (m Model) currentPlaybackTrack() (playlist.Track, int) {
	if m.playingTrackActive && (m.buffering || !m.reconnect.at.IsZero() || (m.player != nil && m.player.IsPlaying())) {
		return m.playingTrack, 0
	}
	if m.playlist == nil {
		return playlist.Track{}, -1
	}
	return m.playlist.Current()
}

// trackThatPlays returns the track that plays, that is paused or whose start is
// pending. While the player is stopped, it returns no track.
func (m *Model) trackThatPlays() playlist.Track {
	if m.player == nil || m.playerStatus() == "stopped" && !m.startPending() {
		return playlist.Track{}
	}
	track, _ := m.currentPlaybackTrack()
	return track
}

// displayTrack returns the track of currentPlaybackTrack as the user sees it. A
// plugin can replace the title and other values. The history, the favorites,
// the scrobbles, the resume position and the lyrics lookup use the original.
func (m Model) displayTrack() (playlist.Track, int) {
	track, idx := m.currentPlaybackTrack()
	return m.pluginMgr.Enriched(track), idx
}

func (m Model) currentPlaybackIsLive(track playlist.Track) bool {
	if m.clockFresh && !m.buffering && track.IsLive() && playlist.IsYTDL(track.Path) {
		return m.cachedDur <= 0
	}
	return playsLive(track, m.player)
}

// playsLive reports whether track, playing on engine, is a live stream with
// no track boundary. The Model and the published plugin state use this rule.
func playsLive(track playlist.Track, engine player.Engine) bool {
	if track.IsLive() {
		// A yt-dlp live flag is a listing-time snapshot and may be restored from
		// a favorite or saved playlist. Once the broadcast ends the same URL
		// serves a finite recording, and the player then reports its duration.
		return !playlist.IsYTDL(track.Path) || engine == nil || engine.Duration() <= 0
	}
	return engine != nil && engine.IsLiveStream()
}

// playbackErr returns the error of the stream that plays. When nothing plays,
// it returns why the last track did not start. While a track loads, it returns
// nil, because the engine still holds the stream before it.
func (m *Model) playbackErr() error {
	if m.buffering {
		return nil
	}
	if err := m.playerStreamErr(); err != nil {
		return err
	}
	return m.startErr
}

// startPending reports a track that loads or that waits for a restart.
func (m Model) startPending() bool {
	return m.buffering || !m.reconnect.at.IsZero()
}

// startHeld reports that the user paused while the start of a track is
// pending. A track that loads then starts paused, and a restart waits until
// the user resumes.
func (m Model) startHeld() bool {
	return m.startPaused && m.startPending()
}

// holdStart pauses while the start of a track is pending. The engine can still
// play the track before it, so that audio pauses too.
func (m *Model) holdStart() {
	m.startPaused = true
	if m.player.IsPlaying() && !m.player.IsPaused() {
		m.togglePlayerPause()
	}
}

// releaseStart lets a pending start go on with sound. A restart does not wait
// for its delay.
func (m *Model) releaseStart() tea.Cmd {
	m.startPaused = false
	m.pausedAt = time.Time{}
	if m.buffering {
		return nil
	}
	cmd, _ := m.restartStream()
	return cmd
}

func (m *Model) setPlaybackTrack(track playlist.Track) {
	m.playingTrack = track
	m.playingTrackActive = true
	m.playingTrackStarted = false
	m.playingTrackLeft = false
	m.playbackDetached = false
	rt := m.ensureRuntime()
	rt.jumped, rt.rewound = 0, false
}

func (m *Model) detachPlaybackTrack() {
	track, idx := m.currentPlaybackTrack()
	if idx < 0 {
		return
	}
	m.playingTrack = track
	m.playingTrackActive = true
	m.playbackDetached = true
}

func (m *Model) clearPlaybackTrack() {
	m.clearArtworkCache()
	m.playingTrack = playlist.Track{}
	m.playingTrackActive = false
	m.playingTrackStarted = false
	m.playingTrackLeft = false
	m.playbackDetached = false
	m.playingProvider = ""
	m.pluginStreamTitle = ""
	m.pluginFormat = PluginStreamFormatMsg{}
	m.streamTitle = ""
}

// stopPlayback stops audio and clears the active track. It also advances the
// stream generation so a yt-dlp or HTTP stream still spinning up for the
// previous track is refused when it becomes ready, instead of starting to play
// seconds after the user stopped or ran past the end of the queue. It returns
// the track that was playing and whether the engine had started it. It
// scrobbles that track through leaveTrack before the engine stops.
func (m *Model) stopPlayback() (playlist.Track, bool) {
	m.leaveAtClock()
	nextRequest(&m.requests.stream)
	m.player.SetPlaybackGeneration(m.requests.stream)
	m.player.Stop()
	m.clearPreload()
	m.clockFresh = false
	// The refused stream result would have cleared these. Nothing else will.
	m.buffering = false
	m.startPaused = false
	// A pending reconnect would restart the playlist's current track when its
	// timer fires, and its "reconnecting in" message would stay up. An error
	// shown since then is left alone.
	if m.err != nil && m.err == m.reconnect.notice {
		m.err = nil
	}
	m.startErr = nil
	m.reconnect = reconnectState{}
	// A seek must not land on the stopped player.
	m.resetSeek()
	finished, started := m.playingTrack, m.playingTrackActive && m.playingTrackStarted
	m.clearPlaybackTrack()
	return finished, started
}

// stopOnLostOutput stops playback after the audio output ended for good. No
// reconnect and no other track can play before a restart of cliamp, which err
// asks for. The exit save gets the position of the track.
func (m *Model) stopOnLostOutput(err error) {
	if m.playingTrackStarted {
		m.keepExitResume()
	}
	m.stopPlayback()
	m.err = err
	applog.Error("playback stopped: %v", err)
}

// endQueue stops playback because nothing follows the current track and tells
// plugins which track finished, so they can tell the end of the queue apart
// from a manual stop. Only a track the engine started is reported: a stream
// still buffering, a failed start, or an empty player only stops.
func (m *Model) endQueue() {
	// The engine forgets the duration when it stops.
	dur := m.player.Duration()
	if finished, started := m.stopPlayback(); started {
		m.emitPlugin(plugin.EventQueueEnd, trackEventData(finished, dur))
	}
}
