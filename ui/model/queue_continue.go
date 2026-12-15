package model

import (
	"context"
	"maps"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// queueContinueTimeout limits one request for the next batch.
const queueContinueTimeout = 30 * time.Second

// queueContinueState follows the request for the next batch of an endless
// list, such as a Plex radio station.
type queueContinueState struct {
	// after is the path of the playing track whose next batch is loading.
	// It is empty when no batch is loading for the playing track.
	after string
	// resume is set when the queue ended while that batch was loading, so
	// the batch starts playing when it arrives.
	resume bool
}

// queueContinuedMsg carries the batch that continues the queue after track.
type queueContinuedMsg struct {
	after  playlist.Track
	tracks []playlist.Track
	err    error
}

// continueQueueCmd asks the provider for the next batch when track ends a
// batch of an endless list and is the last track of the queue. Asking when
// that track starts leaves its whole length to load the batch and preload
// the next track. A track with something queued after it asks nothing, so a
// queue that the user added to ends where the user ended it.
func (m *Model) continueQueueCmd(track playlist.Track) tea.Cmd {
	m.queueContinue = queueContinueState{}
	if !m.endsQueue(track) {
		return nil
	}
	continuer, _ := findCapable(m, func(c provider.QueueContinuer) bool {
		return c.CanContinueAfter(track)
	})
	if continuer == nil {
		return nil
	}
	m.queueContinue.after = track.Path
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), queueContinueTimeout)
		defer cancel()
		tracks, err := continuer.ContinueAfter(ctx, track)
		return queueContinuedMsg{after: track, tracks: tracks, err: err}
	}
}

// endsQueue reports whether the queue ends with track itself: the same path
// and the same provider data, not another entry of the same song.
func (m *Model) endsQueue(track playlist.Track) bool {
	if m.playlist == nil {
		return false
	}
	last, ok := m.playlist.Track(m.playlist.Len() - 1)
	return ok && last.Path == track.Path && maps.Equal(last.ProviderMeta, track.ProviderMeta)
}

// queueEndedWhileContinuing notes that the queue ran out while its next
// batch was still loading.
func (m *Model) queueEndedWhileContinuing() {
	if m.queueContinue.after != "" {
		m.queueContinue.resume = true
	}
}

// handleQueueContinued appends the next batch when the queue still ends with
// the track that it continues. A queue that changed its end in the meantime
// keeps its content. When the queue ran out while the batch was loading,
// the batch starts playing; otherwise its first track is preloaded at once,
// because the batch can arrive just before the last track ends.
func (m *Model) handleQueueContinued(msg queueContinuedMsg) tea.Cmd {
	resume := m.queueContinue.resume && m.queueContinue.after == msg.after.Path
	if m.queueContinue.after == msg.after.Path {
		m.queueContinue = queueContinueState{}
	}
	if msg.err != nil {
		applog.Warn("continue queue: %v", msg.err)
		m.status.Warningf(statusTTLDefault, "Couldn't load more tracks: %s", msg.err)
		return nil
	}
	if len(msg.tracks) == 0 || !m.endsQueue(msg.after) {
		return nil
	}
	first := m.appendTracks(msg.tracks...)
	if !resume {
		return m.rearmStalePreload()
	}
	m.playlist.SetIndex(first)
	m.plCursor = first
	m.adjustScroll()
	return m.playCurrentTrack()
}
