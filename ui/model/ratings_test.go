package model

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

type ratingTestProvider struct {
	name        string
	accept      bool
	calls       int
	ratings     []int
	hadDeadline bool
	err         error
}

func (p *ratingTestProvider) Name() string                                { return p.name }
func (p *ratingTestProvider) Playlists() ([]playlist.PlaylistInfo, error) { return nil, nil }
func (p *ratingTestProvider) Tracks(string) ([]playlist.Track, error)     { return nil, nil }
func (p *ratingTestProvider) CanRateTrack(track playlist.Track) bool {
	return p.accept && track.ProviderMeta[provider.MetaNavidromeID] != ""
}
func (p *ratingTestProvider) SetTrackRating(ctx context.Context, _ playlist.Track, rating int) error {
	p.calls++
	p.ratings = append(p.ratings, rating)
	_, p.hadDeadline = ctx.Deadline()
	return p.err
}

func ratingTestModel(p *ratingTestProvider, tracks ...playlist.Track) Model {
	pl := playlist.New()
	pl.Add(tracks...)
	return Model{
		playlist:  pl,
		provider:  p,
		providers: []provider.Entry{{Key: "navidrome", Name: p.name, Provider: p}},
		focus:     focusPlaylist,
	}
}

func ratingTrack(id string, rating int) playlist.Track {
	return playlist.Track{
		Path:         "https://music.example/rest/stream?id=" + id,
		Title:        "Track " + id,
		UserRating:   rating,
		ProviderMeta: map[string]string{provider.MetaNavidromeID: id},
	}
}

func TestRatingChordReturnsAsyncCommandWithoutBlockingSeekDigits(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true}
	m := ratingTestModel(p, ratingTrack("one", 1))

	if cmd := m.handleMainKey(tea.KeyPressMsg{Text: "*"}); cmd != nil {
		t.Fatal("rating prefix returned a command")
	}
	cmd := m.handleMainKey(tea.KeyPressMsg{Text: "3"})
	if cmd == nil {
		t.Fatal("*3 returned no provider command")
	}
	if p.calls != 0 {
		t.Fatalf("provider calls before command = %d, want 0", p.calls)
	}
	msg, ok := cmd().(trackRatingSyncedMsg)
	if !ok {
		t.Fatalf("command message = %T, want trackRatingSyncedMsg", cmd())
	}
	if p.calls != 1 || len(p.ratings) != 1 || p.ratings[0] != 3 {
		t.Fatalf("provider calls = %d, ratings = %v", p.calls, p.ratings)
	}
	if !p.hadDeadline {
		t.Fatal("provider context has no deadline")
	}
	if msg.rating != 3 {
		t.Fatalf("message rating = %d, want 3", msg.rating)
	}

	plain := ratingTestModel(p, ratingTrack("two", 0))
	if cmd := plain.handleMainKey(tea.KeyPressMsg{Text: "3"}); cmd != nil {
		t.Fatal("plain seek digit returned a command")
	}
	if !plain.pendingSeekActive || plain.pendingSeekPct != 3 {
		t.Fatalf("plain digit seek state = active %v pct %d", plain.pendingSeekActive, plain.pendingSeekPct)
	}
}

// track.rate ends with the state, as the registry and the docs promise. The
// job ends after the queue holds the new rating. An error of the provider
// fails the job.
func TestCanceledRatingSkipsProviderWrite(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true}
	track := ratingTrack("one", 1)
	m := ratingTestModel(p, track)
	msg := ipcCall(t, "track.rate", ipc.Params{Rating: new(3), Track: &ipc.Track{Path: track.Path, ProviderMeta: track.ProviderMeta}})
	cmd := m.handleIPCCall(msg)
	if err := msg.Call.Jobs.Cancel(msg.Call.JobID); err != nil {
		t.Fatal(err)
	}
	if cmd() != nil || p.calls != 0 {
		t.Fatal("the canceled rating reached the provider")
	}
}

func TestIPCTrackRateEndsWithTheState(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code string
	}{
		{name: "saved"},
		{name: "provider error", err: errors.New("offline"), code: ipc.CodeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &ratingTestProvider{name: "Navidrome", accept: true, err: tc.err}
			track := ratingTrack("one", 1)
			m := ratingTestModel(p, track)
			msg := ipcCall(t, "track.rate", ipc.Params{Rating: new(4), Track: &ipc.Track{Path: track.Path, ProviderMeta: track.ProviderMeta}})
			for _, result := range runCmd(m.handleIPCCall(msg)) {
				synced, ok := result.(trackRatingSyncedMsg)
				if !ok {
					t.Fatalf("result = %T, want trackRatingSyncedMsg", result)
				}
				m.handleTrackRatingSynced(synced)
			}
			job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
			outcome := ipcOutcome{method: "track.rate", job: job}
			if tc.code != "" {
				if outcome.code() != tc.code {
					t.Fatalf("track.rate = %s, want %s", outcome.code(), tc.code)
				}
				return
			}
			result := ipcResult[ipc.StateResult](t, outcome)
			if result.State.Queue.Length != 1 {
				t.Fatalf("state = %+v, want the state of a queue of 1 track", result.State)
			}
			if got, _ := m.playlist.Track(0); got.UserRating != 4 {
				t.Fatalf("queue rating = %d, want 4", got.UserRating)
			}
		})
	}
}

func TestRatingChordClearsPendingSeek(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true}
	m := ratingTestModel(p, ratingTrack("one", 1))

	m.handleMainKey(tea.KeyPressMsg{Text: "3"})
	if !m.pendingSeekActive {
		t.Fatal("plain digit did not prime seek")
	}
	m.handleMainKey(tea.KeyPressMsg{Text: "*"})
	if m.pendingSeekActive {
		t.Fatal("rating chord left the prior seek pending")
	}
}

type orderedRatingProvider struct {
	startFirst   chan struct{}
	releaseFirst chan struct{}
	mu           sync.Mutex
	ratings      []int
}

func (p *orderedRatingProvider) Name() string                                { return "Navidrome" }
func (p *orderedRatingProvider) Playlists() ([]playlist.PlaylistInfo, error) { return nil, nil }
func (p *orderedRatingProvider) Tracks(string) ([]playlist.Track, error)     { return nil, nil }
func (p *orderedRatingProvider) CanRateTrack(playlist.Track) bool            { return true }
func (p *orderedRatingProvider) SetTrackRating(_ context.Context, _ playlist.Track, rating int) error {
	if rating == 3 {
		close(p.startFirst)
		<-p.releaseFirst
	}
	p.mu.Lock()
	p.ratings = append(p.ratings, rating)
	p.mu.Unlock()
	return nil
}

func TestRatingWritesSerializeAndSkipSupersededQueuedValue(t *testing.T) {
	p := &orderedRatingProvider{startFirst: make(chan struct{}), releaseFirst: make(chan struct{})}
	track := ratingTrack("one", 1)
	pl := playlist.New()
	pl.Add(track)
	m := Model{
		playlist:  pl,
		provider:  p,
		providers: []provider.Entry{{Key: "navidrome", Name: p.Name(), Provider: p}},
		focus:     focusPlaylist,
	}

	first := m.rateSelectedTrack(3)
	done := make(chan tea.Msg, 3)
	go func() { done <- first() }()
	<-p.startFirst
	second := m.rateSelectedTrack(4)
	third := m.rateSelectedTrack(5)
	go func() { done <- second() }()
	go func() { done <- third() }()
	close(p.releaseFirst)
	for range 3 {
		<-done
	}

	p.mu.Lock()
	got := append([]int(nil), p.ratings...)
	p.mu.Unlock()
	if len(got) != 2 || got[0] != 3 || got[1] != 5 {
		t.Fatalf("provider ratings = %v, want [3 5]", got)
	}
}

func TestRatingWritesUseProviderSongIdentityAcrossStreamURLs(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true}
	firstTrack := ratingTrack("one", 1)
	firstTrack.Path += "&salt=first"
	m := ratingTestModel(p, firstTrack)
	first := m.rateSelectedTrack(3)

	secondTrack := firstTrack
	secondTrack.Path = strings.Replace(firstTrack.Path, "salt=first", "salt=second", 1)
	m.playlist.SetTrack(0, secondTrack)
	second := m.rateSelectedTrack(4)

	second()
	first()
	if len(p.ratings) != 1 || p.ratings[0] != 4 {
		t.Fatalf("provider ratings = %v, want only latest [4]", p.ratings)
	}
}

func TestRatingProviderFailureDoesNotMutateLocalState(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true, err: errors.New("server rejected it")}
	track := ratingTrack("one", 2)
	m := ratingTestModel(p, track)
	m.setPlaybackTrack(track)

	m.handleTrackRatingSynced(m.rateSelectedTrack(4)().(trackRatingSyncedMsg))
	got, _ := m.playlist.Track(0)
	if got.UserRating != 2 || m.playingTrack.UserRating != 2 {
		t.Fatalf("ratings after failure = row %d playing %d, want 2/2", got.UserRating, m.playingTrack.UserRating)
	}
	if !strings.Contains(m.status.text, "Navidrome did not save rating: server rejected it") {
		t.Fatalf("status = %q", m.status.text)
	}
}

func TestRatingSuccessUpdatesRowAndMatchingActivePlayback(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true}
	track := ratingTrack("one", 1)
	m := ratingTestModel(p, track)
	m.setPlaybackTrack(track)

	m.handleTrackRatingSynced(m.rateSelectedTrack(5)().(trackRatingSyncedMsg))
	got, _ := m.playlist.Track(0)
	if got.UserRating != 5 || m.playingTrack.UserRating != 5 {
		t.Fatalf("ratings after success = row %d playing %d, want 5/5", got.UserRating, m.playingTrack.UserRating)
	}

	detached := ratingTestModel(p, track)
	detached.setPlaybackTrack(track)
	detached.playbackDetached = true
	detached.handleTrackRatingSynced(detached.rateSelectedTrack(4)().(trackRatingSyncedMsg))
	if detached.playingTrack.UserRating != 4 {
		t.Fatalf("detached playing rating = %d, want the 4 of the same song", detached.playingTrack.UserRating)
	}
}

// The queue can change before the server answers. The user still gets the
// result, and the track that plays on outside the queue gets its rating.
func TestRatingResultAfterTheTrackLeftTheQueue(t *testing.T) {
	for _, tt := range []struct {
		name        string
		err         error
		wantStatus  string
		wantPlaying int
	}{
		{name: "saved", wantStatus: "Rated 5/5: Track one", wantPlaying: 5},
		{name: "refused", err: errors.New("server down"), wantStatus: "Navidrome did not save rating: server down", wantPlaying: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := &ratingTestProvider{name: "Navidrome", accept: true, err: tt.err}
			track := ratingTrack("one", 1)
			m := ratingTestModel(p, track)
			m.setPlaybackTrack(track)
			reply := m.rateSelectedTrack(5)().(trackRatingSyncedMsg)
			m.playlist.Replace([]playlist.Track{ratingTrack("two", 2)})
			m.playbackDetached = true

			m.handleTrackRatingSynced(reply)

			if m.status.text != tt.wantStatus {
				t.Errorf("status = %q, want %q", m.status.text, tt.wantStatus)
			}
			if m.playingTrack.UserRating != tt.wantPlaying {
				t.Errorf("playing rating = %d, want %d", m.playingTrack.UserRating, tt.wantPlaying)
			}
			if got, _ := m.playlist.Track(0); got.UserRating != 2 {
				t.Errorf("rating of the new queue = %d, want 2", got.UserRating)
			}
		})
	}
}

func TestRatingRepliesUpdateTrackBySongIDAfterCursorMoveOrLaterRequest(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true}
	first := ratingTrack("one", 1)
	second := ratingTrack("two", 2)
	m := ratingTestModel(p, first, second)

	firstReply := m.rateSelectedTrack(5)().(trackRatingSyncedMsg)
	m.plCursor = 1
	secondReply := m.rateSelectedTrack(4)().(trackRatingSyncedMsg)

	m.handleTrackRatingSynced(firstReply)
	m.handleTrackRatingSynced(secondReply)

	gotFirst, _ := m.playlist.Track(0)
	gotSecond, _ := m.playlist.Track(1)
	if gotFirst.UserRating != 5 || gotSecond.UserRating != 4 {
		t.Fatalf("ratings after replies = %d/%d, want 5/4", gotFirst.UserRating, gotSecond.UserRating)
	}
}

func TestRatingReplyMatchesTrackByPathWithoutNavidromeID(t *testing.T) {
	p := &ratingTestProvider{name: "Generic", accept: true}
	track := playlist.Track{Path: "provider://song/one", Title: "Track one", UserRating: 1}
	m := ratingTestModel(p, track)

	msg := trackRatingSyncedMsg{provider: p.name, track: track, rating: 4}
	m.handleTrackRatingSynced(msg)

	got, _ := m.playlist.Track(0)
	if got.UserRating != 4 {
		t.Fatalf("rating after path-matched reply = %d, want 4", got.UserRating)
	}
}

func TestRatingKeepsLastSuccessAfterNewerFailure(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true}
	m := ratingTestModel(p, ratingTrack("one", 1))
	older := m.rateSelectedTrack(3)().(trackRatingSyncedMsg)
	p.err = errors.New("offline")
	newer := m.rateSelectedTrack(5)().(trackRatingSyncedMsg)
	m.handleTrackRatingSynced(newer)
	m.handleTrackRatingSynced(older)
	if got, _ := m.playlist.Track(0); got.UserRating != 3 || !strings.Contains(m.status.text, "offline") {
		t.Fatalf("rating = %d, status = %q", got.UserRating, m.status.text)
	}
}

func TestRatingReplyIgnoresOlderRequestForSameSong(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true}
	m := ratingTestModel(p, ratingTrack("one", 1))

	older := m.rateSelectedTrack(3)().(trackRatingSyncedMsg)
	newer := m.rateSelectedTrack(5)().(trackRatingSyncedMsg)
	m.handleTrackRatingSynced(newer)
	m.handleTrackRatingSynced(older)

	got, _ := m.playlist.Track(0)
	if got.UserRating != 5 {
		t.Fatalf("rating after reverse replies = %d, want latest 5", got.UserRating)
	}
}

func TestRatingSuccessUpdatesEveryMatchingPlaylistRow(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true}
	first := ratingTrack("one", 1)
	second := first
	second.Path += "&duplicate=1"
	m := ratingTestModel(p, first, second)

	m.handleTrackRatingSynced(m.rateSelectedTrack(4)().(trackRatingSyncedMsg))

	gotFirst, _ := m.playlist.Track(0)
	gotSecond, _ := m.playlist.Track(1)
	if gotFirst.UserRating != 4 || gotSecond.UserRating != 4 {
		t.Fatalf("duplicate ratings = %d/%d, want 4/4", gotFirst.UserRating, gotSecond.UserRating)
	}
}

func TestRatingFailureWarnsAfterCursorMove(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: true, err: errors.New("late failure")}
	m := ratingTestModel(p, ratingTrack("one", 1), ratingTrack("two", 2))
	msg := m.rateSelectedTrack(5)().(trackRatingSyncedMsg)
	m.plCursor = 1

	m.handleTrackRatingSynced(msg)

	if !strings.Contains(m.status.text, "Navidrome did not save rating: late failure") {
		t.Fatalf("status = %q, want rating failure warning", m.status.text)
	}
}

func TestRatingUnsupportedTrackDoesNotReturnCommandOrMutate(t *testing.T) {
	p := &ratingTestProvider{name: "Navidrome", accept: false}
	m := ratingTestModel(p, ratingTrack("one", 2))
	if cmd := m.rateSelectedTrack(4); cmd != nil {
		t.Fatal("unsupported track returned a command")
	}
	got, _ := m.playlist.Track(0)
	if got.UserRating != 2 || p.calls != 0 {
		t.Fatalf("unsupported state = rating %d calls %d", got.UserRating, p.calls)
	}
	if !strings.Contains(m.status.text, "Rating is not available") {
		t.Fatalf("status = %q", m.status.text)
	}
}

func TestRatingChordIsRegisteredWithoutSingleKeyRun(t *testing.T) {
	for _, spec := range commandRegistry {
		if spec.KeyLabel == "* then 0-5" {
			if spec.runKey() != "" {
				t.Fatalf("rating chord run key = %q, want empty", spec.runKey())
			}
			if !spec.Keymap || spec.Mode&commandModeMain == 0 {
				t.Fatalf("rating chord registry = %+v", spec)
			}
			return
		}
	}
	t.Fatal("rating chord is absent from command registry")
}
