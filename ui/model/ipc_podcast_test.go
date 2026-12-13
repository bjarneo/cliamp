package model

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
)

const ipcPodcastRSS = `<rss><channel><title>Podcast</title>
<item><title>Zulu</title><guid>z</guid><enclosure url="https://example.com/z.mp3" type="audio/mpeg"/></item>
<item><title>Alpha</title><guid>a</guid><enclosure url="https://example.com/a.mp3" type="audio/mpeg"/></item>
</channel></rss>`

func ipcPodcastTestModel() (Model, *playbackFakeEngine) {
	engine := &playbackFakeEngine{playing: true}
	pl := playlist.New()
	pl.Add(
		playlist.Track{Path: "/music/current.flac", Title: "Current"},
		playlist.Track{Path: "/music/one.flac", Title: "One"},
		playlist.Track{Path: "/music/two.flac", Title: "Two"},
	)
	pl.Queue(2)
	pl.Queue(1)
	return Model{player: engine, playlist: pl, loadedPlaylist: "Saved"}, engine
}

// feedAdd is one way to add a track with queue.add: next puts it in the
// play-next order and play starts it.
type feedAdd struct {
	name       string
	next, play bool
}

var feedAdds = []feedAdd{{name: "next", next: true}, {name: "play", play: true}}

func (a feedAdd) params(track ipc.Track) ipc.Params {
	return ipc.Params{Tracks: []ipc.Track{track}, Next: a.next, Play: a.play}
}

func feedTrack(url string) ipc.Track {
	return ipcTrack(playlist.Track{
		Path: url, Title: "Podcast", Feed: true,
		ProviderMeta: map[string]string{"kind": "album", "albumID": url},
	}, 0, 0, false)
}

// queue.add expands a feed track to its episodes off the event loop. The
// queue changes only when the episodes arrive, and a bad feed changes
// nothing.
func TestIPCPodcastFeedAdd(t *testing.T) {
	tests := []struct {
		name, body, wantError string
		status                int
	}{
		{name: "episodes", body: ipcPodcastRSS},
		{name: "empty", body: `<rss><channel><item><title>No audio</title></item></channel></rss>`, wantError: "no playable episodes"},
		{name: "malformed after episodes", body: strings.TrimSuffix(ipcPodcastRSS, "</channel></rss>"), wantError: "parsing feed"},
		{name: "not RSS", body: `<html>Not a feed</html>`, wantError: "parsing feed"},
		{name: "HTTP error", status: http.StatusBadGateway, wantError: "502"},
	}
	for _, add := range feedAdds {
		for _, tt := range tests {
			t.Run(add.name+"/"+tt.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet || r.URL.Path != "/show" {
						t.Errorf("feed request = %s %s, want GET /show", r.Method, r.URL.Path)
					}
					if tt.status != 0 {
						w.WriteHeader(tt.status)
					}
					io.WriteString(w, tt.body)
				}))
				defer srv.Close()
				feedURL := srv.URL + "/show"
				m, engine := ipcPodcastTestModel()
				before, revision, engineBefore := m.playlist.Snapshot(), m.playlist.Revision(), *engine
				original := m.playlist.Tracks()
				queued := m.playlist.QueueTracks()
				msg := ipcCall(t, "queue.add", add.params(feedTrack(feedURL)))
				updated, cmd := m.Update(msg)
				m = updated.(Model)
				if cmd == nil {
					t.Fatal("a feed add did not return an async command")
				}
				done, ok := cmd().(ipcDoneMsg)
				if !ok {
					t.Fatal("the command did not return an ipcDoneMsg")
				}
				if pending, _ := msg.Call.Jobs.Get(msg.Call.JobID); pending.State != ipc.JobRunning {
					t.Fatalf("the job ended before the episodes arrived: %+v", pending)
				}
				if !reflect.DeepEqual(m.playlist.Snapshot(), before) || m.playlist.Revision() != revision || !reflect.DeepEqual(*engine, engineBefore) {
					t.Fatal("the feed command changed playback before its result arrived")
				}
				updated, playbackCmd := m.Update(done)
				m = updated.(Model)
				completed, _ := msg.Call.Jobs.Get(msg.Call.JobID)
				if tt.wantError != "" {
					if completed.State != ipc.JobFailed || completed.Error == nil || !strings.Contains(completed.Error.Message, tt.wantError) {
						t.Fatalf("job = %s %+v, want an error with %q", completed.State, completed.Error, tt.wantError)
					}
					if playbackCmd != nil || !reflect.DeepEqual(m.playlist.Snapshot(), before) || m.playlist.Revision() != revision || !reflect.DeepEqual(*engine, engineBefore) || m.loadedPlaylist != "Saved" {
						t.Fatal("a bad feed changed the queue, the play-next order or playback")
					}
					return
				}
				result := ipcResult[ipc.AddResult](t, ipcOutcome{method: "queue.add", job: completed})
				if result.Added != 2 || result.Index != len(original) || len(result.Items) != 2 {
					t.Fatalf("result = %+v, want 2 episodes at index %d", result, len(original))
				}
				for _, track := range result.Items {
					if track.Feed || track.Path == feedURL || track.ProviderMeta["kind"] == "album" {
						t.Fatalf("the result holds a feed placeholder: %+v", track)
					}
				}
				wantEpisodes := []playlist.Track{
					{Path: "https://example.com/z.mp3", Title: "Zulu", Artist: "Podcast", Album: "Podcast", Stream: true, ProviderMeta: map[string]string{"podcast.feed": feedURL, "podcast.guid": "z"}},
					{Path: "https://example.com/a.mp3", Title: "Alpha", Artist: "Podcast", Album: "Podcast", Stream: true, ProviderMeta: map[string]string{"podcast.feed": feedURL, "podcast.guid": "a"}},
				}
				wantTracks := append(original, wantEpisodes...)
				wantIndex := 0
				if add.next {
					queued = append(queued, wantEpisodes...)
				} else {
					wantIndex = len(original)
				}
				if !reflect.DeepEqual(m.playlist.Tracks(), wantTracks) || !reflect.DeepEqual(m.playlist.QueueTracks(), queued) || m.playlist.Index() != wantIndex {
					t.Fatalf("queue = %+v, play-next = %+v, index = %d; want the old tracks plus the episodes in feed order at index %d", m.playlist.Tracks(), m.playlist.QueueTracks(), m.playlist.Index(), wantIndex)
				}
				if playbackCmd != nil {
					message := playbackCmd()
					if _, ok := message.(feedTrackResolvedMsg); ok {
						t.Fatal("playback used the feed resolver that replaces the queue")
					}
					updated, _ = m.Update(message)
					m = updated.(Model)
				}
				if add.play && !reflect.DeepEqual(engine.playCalls, []string{wantEpisodes[0].Path}) {
					t.Fatalf("played = %v, want the first episode", engine.playCalls)
				}
				if m.feedLoading || !reflect.DeepEqual(m.playlist.Tracks(), wantTracks) || !reflect.DeepEqual(m.playlist.QueueTracks(), queued) {
					t.Fatal("episode playback changed the queue or the play-next order")
				}
				if add.next {
					for _, track := range queued {
						settlePlay(t, &m, m.nextTrack())
						if len(engine.playCalls) == 0 || engine.playCalls[len(engine.playCalls)-1] != track.Path {
							t.Fatalf("played = %v, want the next track %q", engine.playCalls, track.Path)
						}
					}
					if m.feedLoading || !reflect.DeepEqual(m.playlist.Tracks(), wantTracks) || m.playlist.QueueLen() != 0 {
						t.Fatal("the episodes replaced the queue or lost the play-next order")
					}
				}
			})
		}
	}
}

// if_revision covers the time that a feed takes to resolve. An edit of the
// queue in that time makes the add fail with conflict and change nothing.
func TestIPCPodcastFeedCommit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, ipcPodcastRSS)
	}))
	defer srv.Close()
	for _, add := range feedAdds {
		for _, tt := range []struct {
			name, change                string
			checkRevision, wantConflict bool
		}{
			{name: "matching revision", checkRevision: true},
			{name: "queue conflict", change: "queue", checkRevision: true, wantConflict: true},
			{name: "play-next conflict", change: "playnext", checkRevision: true, wantConflict: true},
			{name: "unconditional add", change: "queue"},
		} {
			t.Run(add.name+"/"+tt.name, func(t *testing.T) {
				m, engine := ipcPodcastTestModel()
				broker := ipc.NewBroker()
				defer broker.Close()
				m.SetIPCBroker(broker)
				params := add.params(feedTrack(srv.URL))
				if tt.checkRevision {
					params.IfRevision = ptr(m.playlist.Revision())
				}
				msg := ipcCall(t, "queue.add", params)
				updated, cmd := m.Update(msg)
				m = updated.(Model)
				if cmd == nil {
					t.Fatal("a feed add did not return an async command")
				}
				done, ok := cmd().(ipcDoneMsg)
				if !ok {
					t.Fatal("the command did not return an ipcDoneMsg")
				}
				switch tt.change {
				case "queue":
					m.playlist.Add(playlist.Track{Path: "/music/added.flac", Title: "Added while fetching"})
				case "playnext":
					m.playlist.Queue(0)
				}
				before, revision, engineBefore := m.playlist.Snapshot(), m.playlist.Revision(), *engine
				tracks := m.playlist.Tracks()
				updated, cmd = m.Update(done)
				m = updated.(Model)
				completed, _ := msg.Call.Jobs.Get(msg.Call.JobID)
				if tt.wantConflict {
					if completed.State != ipc.JobFailed || completed.Error == nil || completed.Error.Code != ipc.CodeConflict {
						t.Fatalf("job = %+v, want a revision conflict", completed)
					}
					if string(completed.Error.Data) != `{"revision":`+strconv.FormatUint(revision, 10)+`}` || len(completed.Result) != 0 {
						t.Fatalf("conflict = %+v, want the current revision and no result", completed)
					}
					if cmd != nil || !reflect.DeepEqual(m.playlist.Snapshot(), before) || m.playlist.Revision() != revision || !reflect.DeepEqual(*engine, engineBefore) || m.loadedPlaylist != "Saved" {
						t.Fatal("a stale feed result changed the queue or playback")
					}
					return
				}
				result := ipcResult[ipc.AddResult](t, ipcOutcome{method: "queue.add", job: completed})
				if result.Added != 2 || m.playlist.Len() != len(tracks)+2 {
					t.Fatalf("added %d, queue length %d, want 2 episodes after %d tracks", result.Added, m.playlist.Len(), len(tracks))
				}
				if got := m.playlist.Tracks()[:len(tracks)]; !reflect.DeepEqual(got, tracks) {
					t.Fatal("the add did not keep the current queue")
				}
				if result.State.Revision == 0 || !reflect.DeepEqual(result.State, m.ipcState()) {
					t.Fatalf("result state = %+v, want the state at the commit %+v", result.State, m.ipcState())
				}
				committed := m.playlist.Snapshot()
				if err := msg.Call.Jobs.Cancel(msg.Call.JobID); !errors.Is(err, ipc.ErrInvalidJobState) {
					t.Fatalf("Cancel of a committed add = %v, want ErrInvalidJobState", err)
				}
				afterCancel, _ := msg.Call.Jobs.Get(msg.Call.JobID)
				if !reflect.DeepEqual(afterCancel, completed) || !reflect.DeepEqual(m.playlist.Snapshot(), committed) {
					t.Fatal("a late cancel changed the committed job or the queue")
				}
				clear := runIPC(t, &m, "queue.clear", ipc.Params{}).mustOK(t)
				cleared := ipcResult[ipc.StateResult](t, clear)
				if m.playlist.Len() != 0 || cleared.State.Revision <= result.State.Revision {
					t.Fatal("the next call did not change the state")
				}
				if afterClear, _ := msg.Call.Jobs.Get(msg.Call.JobID); !reflect.DeepEqual(afterClear, completed) {
					t.Fatal("the add job changed with a later call")
				}
				updated, cmd = m.Update(done)
				m = updated.(Model)
				if cmd != nil || m.playlist.Len() != 0 {
					t.Fatal("the result of an ended job was committed again")
				}
			})
		}
	}
}

// A canceled add changes nothing at any stage, and the cancel stops the
// HTTP request of the feed.
func TestIPCPodcastCanceledJob(t *testing.T) {
	for _, add := range feedAdds {
		for _, stage := range []string{"before dispatch", "before fetch", "during fetch", "after resolution"} {
			t.Run(add.name+"/"+stage, func(t *testing.T) {
				started, requestCanceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					close(started)
					if stage == "during fetch" {
						select {
						case <-r.Context().Done():
							close(requestCanceled)
							return
						case <-release:
						}
					}
					io.WriteString(w, ipcPodcastRSS)
				}))
				defer srv.Close()
				defer close(release)
				msg := ipcCall(t, "queue.add", add.params(feedTrack(srv.URL+"/show")))
				jobs, id := msg.Call.Jobs, msg.Call.JobID
				cancel := func() {
					t.Helper()
					if err := jobs.Cancel(id); err != nil {
						t.Fatal(err)
					}
				}
				m, engine := ipcPodcastTestModel()
				before, revision, engineBefore := m.playlist.Snapshot(), m.playlist.Revision(), *engine
				if stage == "before dispatch" {
					cancel()
				}
				updated, cmd := m.Update(msg)
				m = updated.(Model)
				if stage == "before dispatch" {
					if cmd != nil {
						t.Fatal("a canceled job returned a command")
					}
				} else {
					if cmd == nil {
						t.Fatal("a feed add did not return an async command")
					}
					if stage == "before fetch" {
						cancel()
					}
					finished := make(chan tea.Msg, 1)
					go func() { finished <- cmd() }()
					if stage == "during fetch" {
						select {
						case <-started:
						case <-time.After(5 * time.Second):
							t.Fatal("the feed request did not start")
						}
						cancel()
						select {
						case <-requestCanceled:
						case <-time.After(5 * time.Second):
							t.Fatal("the cancel did not stop the HTTP request")
						}
					}
					var result tea.Msg
					select {
					case result = <-finished:
					case <-time.After(5 * time.Second):
						t.Fatal("the feed resolve did not finish")
					}
					if stage == "after resolution" {
						if _, ok := result.(ipcDoneMsg); !ok {
							t.Fatalf("result = %T, want ipcDoneMsg", result)
						}
						cancel()
					}
					if result != nil {
						updated, cmd = m.Update(result)
						m = updated.(Model)
						if cmd != nil {
							t.Fatal("a canceled feed returned a playback command")
						}
					}
				}
				completed, _ := jobs.Get(id)
				if completed.State != ipc.JobCanceled || completed.Error == nil || completed.Error.Code != ipc.CodeCanceled {
					t.Fatalf("job = %+v, want canceled", completed)
				}
				if !reflect.DeepEqual(m.playlist.Snapshot(), before) || m.playlist.Revision() != revision || !reflect.DeepEqual(*engine, engineBefore) || m.loadedPlaylist != "Saved" {
					t.Fatal("a canceled feed changed the queue or playback")
				}
			})
		}
	}
}

// A context that ended stops the feed resolve before any HTTP request.
func TestIPCPodcastResolutionContextErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("an ended context made an HTTP request")
		io.WriteString(w, ipcPodcastRSS)
	}))
	defer srv.Close()
	for _, wantErr := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(wantErr.Error(), func(t *testing.T) {
			var ctx context.Context
			var cancel context.CancelFunc
			if wantErr == context.Canceled {
				ctx, cancel = context.WithCancel(context.Background())
				cancel()
			} else {
				ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			}
			defer cancel()
			if _, err := expandFeeds(ctx, []playlist.Track{{Path: srv.URL, Feed: true}}); !errors.Is(err, wantErr) {
				t.Fatalf("expandFeeds error = %v, want %v", err, wantErr)
			}
		})
	}
}

// A track that is not a feed goes into the queue at once.
func TestIPCQueueAddNonFeedTrack(t *testing.T) {
	for _, add := range feedAdds {
		for _, info := range []ipc.Track{
			{Title: "Single track", Path: "/music/new.flac"},
			{Title: "Episode", Path: "https://example.com/episode.mp3", ProviderMeta: map[string]string{"podcast.feed": "https://example.com/feed"}},
			{Title: "Non-feed album", Path: "https://example.com/album", ProviderMeta: map[string]string{"kind": "album", "albumID": "album-id"}},
		} {
			t.Run(add.name+"/"+info.Title, func(t *testing.T) {
				m, _ := ipcPodcastTestModel()
				original, queued := m.playlist.Tracks(), m.playlist.QueueTracks()
				msg := ipcCall(t, "queue.add", add.params(info))
				updated, _ := m.Update(msg)
				m = updated.(Model)
				if completed, _ := msg.Call.Jobs.Get(msg.Call.JobID); completed.State != ipc.JobSucceeded {
					t.Fatalf("job = %+v, want an immediate success", completed)
				}
				track := ipcTrackToPlaylist(info)
				wantIndex := len(original)
				if add.next {
					queued = append(queued, track)
					wantIndex = 0
				}
				if !reflect.DeepEqual(m.playlist.Tracks(), append(original, track)) || !reflect.DeepEqual(m.playlist.QueueTracks(), queued) || m.playlist.Index() != wantIndex {
					t.Fatal("the add of a track that is not a feed changed")
				}
			})
		}
	}
}
