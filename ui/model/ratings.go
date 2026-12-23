package model

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

const trackRatingTimeout = 30 * time.Second

type trackRatingSyncedMsg struct {
	provider string
	track    playlist.Track
	request  uint64
	rating   int
	err      error
	// job is the IPC job of track.rate, or nil for a rating key.
	job *ipcJob
}

func ratingTrackIdentity(track playlist.Track) string {
	if songID := track.Meta(provider.MetaNavidromeID); songID != "" {
		return songID
	}
	return track.Path
}

func (m *Model) findTrackRater(track playlist.Track) (provider.TrackRater, string) {
	return findCapable(m, func(r provider.TrackRater) bool { return r.CanRateTrack(track) })
}

func (m *Model) rateSelectedTrack(rating int) tea.Cmd {
	if rating < 0 || rating > 5 || m.playlist == nil || m.plCursor < 0 || m.plCursor >= m.playlist.Len() {
		return nil
	}
	track, ok := m.playlist.Track(m.plCursor)
	if !ok {
		return nil
	}
	return m.rateTrack(track, rating, nil)
}

// rateTrack sends the rating of track to the provider that rates it. job,
// when set, is the IPC job of track.rate. It ends in Update with the state
// after the rating, or with the error of the provider.
func (m *Model) rateTrack(track playlist.Track, rating int, job *ipcJob) tea.Cmd {
	rater, name := m.findTrackRater(track)
	if rater == nil {
		if job != nil {
			job.fail(ipc.Errorf(ipc.CodeUnsupported, "no provider rates %s", track.DisplayName()))
			return nil
		}
		m.status.Warningf(statusTTLMedium, "Rating is not available for %s", track.DisplayName())
		return nil
	}
	rt := m.ensureRuntime()
	if rt.ratingSync == nil {
		rt.ratingSync = &favorites.SyncQueue{}
	}
	identity := ratingTrackIdentity(track)
	syncKey := name + "\x00" + identity
	if m.ratingLatest == nil {
		m.ratingLatest = make(map[string]uint64)
	}
	m.ratingRequest++
	request := m.ratingRequest
	m.ratingLatest[syncKey] = request
	base := context.Background()
	if job != nil {
		base = job.ctx
	}
	run := rt.ratingSync.Enqueue(syncKey, func() error {
		// A canceled call can still have waited behind another write.
		if job != nil && !job.active() {
			return context.Canceled
		}
		ctx, cancel := context.WithTimeout(base, trackRatingTimeout)
		defer cancel()
		return rater.SetTrackRating(ctx, track, rating)
	})
	return func() tea.Msg {
		ran, err := run()
		if job != nil && !job.active() && err != nil {
			return nil
		}
		if !ran {
			if job != nil {
				job.fail(ipc.Errorf(ipc.CodeConflict, "a newer rating of the track replaced this one"))
			}
			return nil
		}
		return trackRatingSyncedMsg{
			provider: name,
			track:    track,
			request:  request,
			rating:   rating,
			err:      err,
			job:      job,
		}
	}
}

func (m *Model) handleTrackRatingSynced(msg trackRatingSyncedMsg) {
	if msg.job != nil {
		// The job ends after the queue holds the new rating, so its state
		// shows the rating.
		defer func() {
			if msg.err != nil {
				msg.job.fail(ipc.Errorf(ipc.CodeFailed, "%s did not save the rating: %v", msg.provider, msg.err))
				return
			}
			m.succeedWithState(*msg.job)
		}()
	}
	if m.playlist == nil {
		return
	}
	identity := ratingTrackIdentity(msg.track)
	if identity == "" {
		return
	}
	syncKey := msg.provider + "\x00" + identity
	if msg.request != 0 && m.ratingSaved[syncKey] > msg.request {
		return
	}
	if msg.err == nil && msg.request != 0 {
		if m.ratingSaved == nil {
			m.ratingSaved = make(map[string]uint64)
		}
		m.ratingSaved[syncKey] = msg.request
	}
	// The queue can change before the provider answers. The result still
	// needs a message then, with the track of the request.
	var matched []int
	displayTrack := msg.track
	for i := 0; i < m.playlist.Len(); i++ {
		candidate, ok := m.playlist.Track(i)
		if ok && ratingTrackIdentity(candidate) == identity {
			if len(matched) == 0 {
				displayTrack = candidate
			}
			matched = append(matched, i)
		}
	}
	if msg.err != nil {
		if msg.request == 0 || msg.request == m.ratingLatest[syncKey] {
			m.status.Warningf(statusTTLMedium, "%s did not save rating: %s", msg.provider, msg.err)
		}
		return
	}
	for _, index := range matched {
		track, _ := m.playlist.Track(index)
		track.UserRating = msg.rating
		m.playlist.SetTrack(index, track)
	}
	if m.playingTrackActive && ratingTrackIdentity(m.playingTrack) == identity {
		m.playingTrack.UserRating = msg.rating
	}
	if msg.request != 0 && m.ratingLatest[syncKey] > msg.request {
		return
	}
	if msg.rating == 0 {
		m.status.Showf(statusTTLMedium, "Cleared rating: %s", displayTrack.DisplayName())
	} else {
		m.status.Showf(statusTTLMedium, "Rated %d/5: %s", msg.rating, displayTrack.DisplayName())
	}
}
