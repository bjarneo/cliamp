package model

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/playlist"
)

// PluginQueueMsg is sent by Wasm plugins (cliamp.queue.*) to mutate the queue.
// Mutations are routed through the Update loop rather than applied directly
// from the plugin goroutine so the model's derived state (cursor, current
// index, playback) stays consistent. Indices are 0-based.
type PluginQueueMsg struct {
	Op     string           // "add" | "add_track" | "jump" | "remove" | "move"
	Path   string           // add
	Failed func(error)      // add: gets the reason when Path gives no track, off the event loop
	Track  playlist.Track   // add_track
	Tracks []playlist.Track // append
	Index  int              // jump, remove, move (from)
	To     int              // move (to)
}

// PluginStreamTitleMsg is sent by Wasm plugins (cliamp.player.set_stream_title)
// to override the display title of a live stream. Mutations are routed
// through the Update loop so the model's derived state stays consistent.
type PluginStreamTitleMsg struct {
	Title string // new stream title; "" clears any plugin override
}

// PluginStreamFormatMsg is sent by Wasm plugins
// (cliamp.player.set_stream_format) to show the format that the source of the
// playing track really plays, such as a network streamer that cliamp drives.
// Zero fields are unknown; the zero value clears the override.
type PluginStreamFormatMsg struct {
	Codec      string
	SampleRate int // Hz
	BitDepth   int
	Bitrate    int // kbps
	// Path is the track that played when the plugin reported, as plugins see
	// it. A report that arrives after another track started is dropped.
	Path string
}

// pluginQueueAddedMsg carries tracks resolved for a cliamp.queue.add() call
// back to the Update loop, which appends them.
type pluginQueueAddedMsg struct{ tracks []playlist.Track }

// handlePluginQueue applies a queue mutation requested by a plugin and returns
// any follow-up command (resolve for add, playback for jump).
func (m *Model) handlePluginQueue(msg PluginQueueMsg) tea.Cmd {
	switch msg.Op {
	case "append":
		return m.appendPluginTracks(msg.Tracks...)
	case "add":
		return resolvePluginAddCmd(msg.Path, msg.Failed)

	case "add_track":
		// Queued as described, like IPC queue.add with tracks: the path is
		// not resolved.
		track := msg.Track
		track.Stream = track.Stream || playlist.IsURL(track.Path)
		return m.appendPluginTracks(track)

	case "jump":
		if msg.Index < 0 || msg.Index >= m.playlist.Len() {
			return nil
		}
		return m.playIndex(msg.Index)

	case "remove":
		cmd, _ := m.removeTrack(msg.Index, false)
		return cmd

	case "move":
		cmd, _ := m.moveTrack(msg.Index, msg.To)
		return cmd
	}
	return nil
}

// handlePluginStreamTitle applies a stream title override requested by a plugin.
// A plugin can set, update or clear its override on a live stream. Inline ICY
// metadata refuses a new override, while a title from the metadata resolver
// does not. Non-streams are ignored. The override ends when inline ICY metadata
// arrives (see tickStreamTitle) and when the track ends (see beginPlaybackTrack
// and clearPlaybackTrack, which also drop the raw title).
func (m *Model) handlePluginStreamTitle(msg PluginStreamTitleMsg) tea.Cmd {
	track, _ := m.currentPlaybackTrack()
	// Only an active live stream can take a plugin title override. A
	// non-stream, a stopped player, or a track still buffering must be
	// ignored so the override never leaks onto unrelated playback.
	// The engine still reports the previous stream while a track buffers.
	if !track.Stream || !m.playingTrackActive || m.buffering || !m.player.IsPlaying() {
		return nil
	}
	if msg.Title != "" && m.player.StreamTitleICY() {
		applog.Warn("set_stream_title: stream already has ICY metadata, refusing override")
		return nil
	}
	if msg.Title == m.pluginStreamTitle {
		return nil
	}
	m.pluginStreamTitle = msg.Title
	m.refreshStreamTitleUI()
	// An open lyrics view must refresh with the effective title now that the
	// plugin override changed. A lookup still loading is for the old title, so
	// a new request generation drops its result.
	if m.lyrics.visible {
		if m.lyrics.loading {
			nextRequest(&m.requests.lyrics)
			m.lyrics.loading = false
		}
		return m.retryLyrics()
	}
	return nil
}

// refreshStreamTitleUI reapplies the layout and scroll after a stream title
// change.
func (m *Model) refreshStreamTitleUI() {
	m.resetTitleScroll()
	m.applyHeightMode()
	m.adjustScroll()
}

// appendPluginTracks appends tracks a plugin added to the end of the playlist
// and re-arms the gapless preload, since an append can change the next track
// (repeat-all on the last track, or a shuffle of the upcoming order). A plugin
// can keep a track in its store, so an old one gets its StableTrack form.
func (m *Model) appendPluginTracks(tracks ...playlist.Track) tea.Cmd {
	if len(tracks) == 0 {
		return nil
	}
	for i, track := range tracks {
		tracks[i] = playlist.StableTrack(track)
	}
	m.appendTracks(tracks...)
	return m.rearmStalePreload()
}

// resolvePluginAddCmd resolves a plugin-supplied path/URL off the UI thread,
// reusing the same pipeline as CLI positional arguments, and hands the tracks
// back via pluginQueueAddedMsg. failed gets the reason when there is none.
func resolvePluginAddCmd(path string, failed func(error)) tea.Cmd {
	return func() tea.Msg {
		tracks, err := resolvePaths(context.Background(), []string{path})
		if err == nil && len(tracks) == 0 {
			err = fmt.Errorf("found no playable tracks in %s", httpclient.SanitizeURLText(path))
		}
		if err != nil && failed != nil {
			failed(err)
		}
		return pluginQueueAddedMsg{tracks: tracks}
	}
}

// handlePluginStreamFormat applies a plugin's format report to the playing
// track. Without a playing track there is nothing to describe. Track start
// and stop clear the report.
func (m *Model) handlePluginStreamFormat(msg PluginStreamFormatMsg) {
	if !m.playingTrackActive || msg.Path != playlist.WithoutLogin(m.playingTrack.Path) {
		return
	}
	msg.Path = ""
	m.pluginFormat = msg
}
