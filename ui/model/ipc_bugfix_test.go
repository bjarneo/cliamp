package model

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/theme"
)

func TestIPCProviderTrackPageIndexes(t *testing.T) {
	tracks := []playlist.Track{{Path: "a.mp3"}, {Path: "b.mp3"}, {Path: "c.mp3"}}
	local := fixedTracksProvider{commandsTestProvider{name: "Local"}, tracks}
	m := Model{player: &playbackFakeEngine{}, playlist: playlist.New(), providers: []provider.Entry{{Key: "local", Provider: local}}}
	for offset := range tracks {
		page := runV2(t, &m, "provider.tracks", ipc.Request{Provider: "local", Playlist: "Mix", Offset: offset, Limit: 1})
		if !page.OK || len(page.Tracks) != 1 || page.Tracks[0].Index != offset || page.Tracks[0].Path != tracks[offset].Path {
			t.Fatalf("page %d: %+v", offset, page)
		}
		more := offset+1 < len(tracks)
		if page.HasMore == nil || *page.HasMore != more || more && page.NextOffset != offset+1 || !more && page.NextOffset != 0 {
			t.Fatalf("page %d: unexpected next page %+v", offset, page)
		}
	}
}

func TestIPCSeekJob(t *testing.T) {
	for _, operation := range []string{"seek", "seek.absolute"} {
		t.Run(operation, func(t *testing.T) {
			engine := &playbackFakeEngine{playing: true, duration: time.Minute}
			m := Model{player: engine, playlist: playlist.New()}
			params := ipc.Request{Value: 10}
			if result := runV2(t, &m, operation, params); result.OK || len(engine.seekCalls) != 0 {
				t.Fatalf("non-seekable: %+v", result)
			}
			engine.seekable = true
			engine.seekErr = errors.New("decoder failed")
			if result := runV2(t, &m, operation, params); result.Error != "internal_error: decoder failed" {
				t.Fatalf("decoder error: %+v", result)
			}
			engine.ytdlSeek = true
			engine.seekYTDLErr = engine.seekErr
			if result := runV2(t, &m, operation, params); result.Error != "internal_error: decoder failed" {
				t.Fatalf("async decoder error: %+v", result)
			}
			engine.seekYTDLErr = nil
			m.SetIPCBroker(ipc.NewBroker())
			m.publishIPCRuntimeState()
			rev := m.runtimeSnapshot().Revision
			msg := v2Request(t, operation, params)
			cmd := m.handleV2Request(msg)
			if job, _ := msg.Jobs.Get(msg.JobID); job.State != ipc.JobRunning {
				t.Fatalf("before the decoder returns: %s", job.State)
			}
			engine.position = 10 * time.Second
			m.handleSeekTick(runSeekCmd(t, cmd))
			if job, _ := msg.Jobs.Get(msg.JobID); job.State != ipc.JobSucceeded || job.Snapshot.Position != 10 || job.Snapshot.Revision <= rev {
				t.Fatalf("after the decoder returns: %+v", job)
			}
			old := v2Request(t, operation, params)
			m.handleV2Request(old)
			m.resetSeek()
			if job, _ := old.Jobs.Get(old.JobID); job.State != ipc.JobFailed || job.Error.Code != ipc.V2ErrorCodeConflict {
				t.Fatalf("track change: %+v", job)
			}
		})
	}
}

func TestIPCIfRevisionZeroDetectsConflict(t *testing.T) {
	eng := &playbackFakeEngine{}
	p := playlist.New()
	p.Add(playlist.Track{Path: "a.mp3", Title: "A"}) // bumps revision from 0 -> 1
	m := Model{
		player:      eng,
		playlist:    p,
		configSaver: &recordingSaver{},
	}
	jobs := ipc.NewJobStore()
	defer jobs.CancelAll()
	job, err := jobs.Create("queue.clear")
	if err != nil {
		t.Fatal(err)
	}
	params := json.RawMessage(`{"if_revision":0}`)
	updated, _ := m.Update(V2RequestMsg{
		Request: ipc.V2Request{Operation: "queue.clear", Params: params},
		Jobs:    jobs,
		JobID:   job.ID,
	})
	m = updated.(Model)
	done, ok := jobs.Get(job.ID)
	if !ok || done.State != ipc.JobFailed || done.Error == nil || done.Error.Code != ipc.V2ErrorCodeConflict {
		t.Fatalf("job = %+v, want conflict failure for stale if_revision: 0", done)
	}
	if m.playlist.Len() != 1 {
		t.Fatalf("playlist len = %d after rejected if_revision: 0 clear, want 1", m.playlist.Len())
	}
}

func TestIPCProviderLoadEmptyStopsPlayback(t *testing.T) {
	eng := &playbackFakeEngine{playing: true}
	p := playlist.New()
	p.Add(playlist.Track{Path: "a.mp3", Title: "A"})
	p.SetIndex(0)
	m := Model{
		player:             eng,
		playlist:           p,
		ipcProviderLoadGen: 1,
	}
	startedPlaybackTrack(&m, p.Tracks()[0])
	jobs := ipc.NewJobStore()
	defer jobs.CancelAll()
	job, err := jobs.Create("provider.load")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.Start(job.ID); err != nil {
		t.Fatal(err)
	}

	m.handleIPCProviderLoad(ipcProviderLoadResult{
		request: ipcLibraryRequest{Jobs: jobs, JobID: job.ID},
		gen:     1,
		tracks:  nil,
		start:   0,
	})
	if eng.playing {
		t.Fatal("handleIPCProviderLoad left old track playing after loading empty playlist")
	}
}

func TestIPCV2ThemeUnknownDoesNotCorruptActiveThemeIndex(t *testing.T) {
	m := Model{
		playlist: playlist.New(),
		themes: []theme.Theme{
			{Name: "CustomA"},
			{Name: "CustomB"},
		},
		themeIdx: 1,
	}
	jobs := ipc.NewJobStore()
	defer jobs.CancelAll()
	job, err := jobs.Create("theme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.Start(job.ID); err != nil {
		t.Fatal(err)
	}

	m.handleV2Theme(jobs, job.ID, ipc.Request{Name: "NonExistentThemeXYZ"})
	if m.ThemeName() != "CustomB" {
		t.Fatalf("ThemeName() = %q after unknown theme request, want CustomB", m.ThemeName())
	}
}

type recordingLimitSearchProvider struct {
	gotLimit int
}

func (r *recordingLimitSearchProvider) Name() string                                { return "Lim" }
func (r *recordingLimitSearchProvider) Playlists() ([]playlist.PlaylistInfo, error) { return nil, nil }
func (r *recordingLimitSearchProvider) Tracks(string) ([]playlist.Track, error)     { return nil, nil }
func (r *recordingLimitSearchProvider) SearchTracks(_ context.Context, _ string, limit int) ([]playlist.Track, error) {
	r.gotLimit = limit
	return nil, nil
}

func TestIPCProviderSearchDoesNotOverflowLargeOffset(t *testing.T) {
	prov := &recordingLimitSearchProvider{}
	m := Model{
		playlist:  playlist.New(),
		providers: []provider.Entry{{Key: "lim", Provider: prov}},
	}
	reply := make(chan ipc.Response, 1)
	cmd := m.handleIPCLibrary(ipcLibraryRequest{
		Op:       "provider.search",
		Provider: "lim",
		Query:    "test",
		Offset:   math.MaxInt,
		Limit:    25,
		Reply:    reply,
	})
	if cmd == nil {
		t.Fatal("handleIPCLibrary returned nil cmd")
	}
	cmd()
	resp := <-reply
	if !resp.OK {
		t.Fatalf("response = %+v, want OK", resp)
	}
	if prov.gotLimit != 100 {
		t.Fatalf("Search limit = %d, want 100 (no signed int overflow)", prov.gotLimit)
	}
}
