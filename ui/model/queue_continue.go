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
	// request numbers the latest request. It only grows, so an answer to an
	// earlier request for the same track is told apart from the current one.
	request uint64
	// after is the playing track whose next batch is loading.
	after *playlist.Track
	// loading is set while that batch is loading.
	loading bool
	// resume is set when the queue ended while that batch was loading, so
	// the batch starts playing when it arrives.
	resume bool
}

// reset forgets the request in flight. Its answer is then ignored.
func (s *queueContinueState) reset() {
	*s = queueContinueState{request: s.request}
}

// queueContinuedMsg carries the batch that continues the queue after track.
// request is the number of the request that it answers.
type queueContinuedMsg struct {
	request uint64
	after   playlist.Track
	tracks  []playlist.Track
	err     error
}

// continueQueueCmd asks the provider for the next batch when track ends a
// batch of an endless list and is the last track of the queue. Asking when
// that track starts leaves its whole length to load the batch and preload
// the next track. A track with something queued after it asks nothing, so a
// queue that the user added to ends where the user ended it. A track that
// starts again while its batch is loading asks nothing: that batch serves it.
//
// A batch that is loading stays expected while its track still ends the
// queue, also when another track starts: with shuffle on, the last track of
// the queue is not the last one to play.
func (m *Model) continueQueueCmd(track playlist.Track) tea.Cmd {
	if !m.endsQueue(track) {
		if m.queueContinue.loading && m.queueContinue.after != nil && m.endsQueue(*m.queueContinue.after) {
			// Playback goes on, so the batch has nothing to start.
			m.queueContinue.resume = false
		} else {
			m.queueContinue.reset()
		}
		return nil
	}
	if m.queueContinue.loading && m.queueContinue.after != nil && sameQueueEntry(*m.queueContinue.after, track) {
		m.queueContinue.resume = false
		return nil
	}
	m.queueContinue.reset()
	continuer, _ := findCapable(m, func(c provider.QueueContinuer) bool {
		return c.CanContinueAfter(track)
	})
	if continuer == nil {
		return nil
	}
	request := m.queueContinue.request + 1
	after := track
	m.queueContinue = queueContinueState{request: request, after: &after, loading: true}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), queueContinueTimeout)
		defer cancel()
		tracks, err := continuer.ContinueAfter(ctx, track)
		return queueContinuedMsg{request: request, after: track, tracks: tracks, err: err}
	}
}

// sameQueueEntry reports whether a and b are one queue entry: the same path
// and the same provider data, not two entries of the same song.
func sameQueueEntry(a, b playlist.Track) bool {
	return a.Path == b.Path && maps.Equal(a.ProviderMeta, b.ProviderMeta)
}

// endsQueue reports whether the queue ends with track itself.
func (m *Model) endsQueue(track playlist.Track) bool {
	if m.playlist == nil {
		return false
	}
	last, ok := m.playlist.Track(m.playlist.Len() - 1)
	return ok && sameQueueEntry(last, track)
}

// queueEndedWhileContinuing notes that the queue ran out while its next
// batch was still loading.
func (m *Model) queueEndedWhileContinuing() {
	if m.queueContinue.loading {
		m.queueContinue.resume = true
	}
}

// cancelQueueResume keeps a batch that is still loading from starting
// playback, as after a stop by the user. The batch is still appended.
func (m *Model) cancelQueueResume() {
	m.queueContinue.resume = false
}

// handleQueueContinued appends the next batch when the queue still ends with
// the track that it continues. A queue that changed its end in the meantime
// keeps its content, and a failed request for it shows no warning: the user
// left that list. An answer to a request that was given up is ignored, so
// it cannot end a newer request for the same track. When the queue ran out
// while the batch was loading, playback goes on with the track that follows
// in play order: with shuffle on that is not the first track of the batch.
// It goes on also with repeat One: the queue ran out because the user skipped.
// Otherwise the next track is preloaded at once, because the batch can arrive
// just before the last track ends.
func (m *Model) handleQueueContinued(msg queueContinuedMsg) tea.Cmd {
	if !m.queueContinue.loading || m.queueContinue.request != msg.request {
		return nil
	}
	resume := m.queueContinue.resume
	m.queueContinue.reset()
	if msg.err != nil {
		applog.Warn("continue queue: %v", msg.err)
	}
	if !m.endsQueue(msg.after) {
		return nil
	}
	if msg.err != nil {
		m.status.Warningf(statusTTLDefault, "Couldn't load more tracks: %s", msg.err)
		return nil
	}
	if len(msg.tracks) == 0 {
		return nil
	}
	m.appendTracks(msg.tracks...)
	if !resume {
		return m.rearmStalePreload()
	}
	next, ok := m.advanceToNext(true)
	if !ok {
		return nil
	}
	return m.playFollowing(next)
}
