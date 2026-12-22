package model

import (
	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
)

// This file holds one action verb for each user intent that more than one
// entry point starts. The keys, the full-screen visualizer keys, the
// playback messages from media controls and Plugin, the Plugin queue calls and
// IPC call the same verb. So each intent gets the same config save and
// preload rearm, whatever starts it. The scrobble of a track that is left
// comes from playTrack and stopPlayback, and Update tells the media controls
// and plugins about each change.

// skipNext starts the next track, and moves on even when repeat is One.
// playTrack or stopPlayback scrobbles the track that it leaves.
func (m *Model) skipNext() tea.Cmd {
	return m.startNext(true)
}

// skipPrev goes to the previous track. Past 3 seconds into a track, it
// restarts that track instead. A restart also scrobbles the track.
func (m *Model) skipPrev() tea.Cmd {
	return m.prevTrack()
}

// play starts or resumes playback. It does nothing while a track plays or
// loads. A stream that waits for a restart restarts at once.
func (m *Model) play() tea.Cmd {
	if m.startPending() {
		return m.releaseStart()
	}
	if m.playerStatus() == "playing" {
		return nil
	}
	return m.togglePlayPause()
}

// pause pauses the track that plays, or the start of a track that loads or
// waits for a restart. It does nothing when no track plays.
func (m *Model) pause() {
	m.seek.unpause = false
	if m.startPending() {
		m.holdStart()
	} else if m.playerStatus() == "playing" {
		m.togglePlayerPause()
	}
}

// playIndex starts the track at idx. An unplayable track is skipped forward.
func (m *Model) playIndex(idx int) tea.Cmd {
	m.playlist.SetIndex(idx)
	return m.playCurrentTrack()
}

// setShuffle turns shuffle on or off, saves the mode and re-arms the preload
// for the new next track.
func (m *Model) setShuffle(on bool) tea.Cmd {
	if m.playlist.Shuffled() != on {
		m.playlist.ToggleShuffle()
	}
	m.adjustScroll()
	_ = m.saveConfigBool("shuffle", m.playlist.Shuffled())
	return m.rearmStalePreload()
}

// setRepeat sets the repeat mode, saves it and re-arms the preload for the
// new next track.
func (m *Model) setRepeat(mode playlist.RepeatMode) tea.Cmd {
	m.playlist.SetRepeat(mode)
	_ = m.saveConfigString("repeat", m.playlist.Repeat().String())
	return m.rearmStalePreload()
}

// cycleVisualizer switches to the next visualizer mode, fits the layout to
// it and saves the choice. It returns the error of the config save.
func (m *Model) cycleVisualizer() error {
	m.vis.CycleMode()
	m.vis.RequestRefresh()
	m.applyHeightMode()
	m.adjustScroll()
	return m.saveVisualizerChoice()
}

// setVolume sets the volume in dB. The player clamps db to its range.
func (m *Model) setVolume(db float64) {
	m.player.SetVolume(db)
	if m.player.Muted() {
		m.player.SetMuted(false)
	}
}

// adjustVolume changes the volume by delta dB. See setVolume.
func (m *Model) adjustVolume(delta float64) {
	m.setVolume(m.player.Volume() + delta)
}

// setMono turns the mono downmix on or off and saves the choice.
func (m *Model) setMono(on bool) {
	if m.player.Mono() != on {
		m.player.ToggleMono()
	}
	_ = m.saveConfigBool("mono", on)
}
