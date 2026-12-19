package model

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// relatedProvider is a provider with the Relater capability. It relates the
// tracks with the prefix "fake:" and records its calls.
type relatedProvider struct {
	related []playlist.Track
	err     error
	// block makes RelatedTracks wait for the context.
	block   bool
	started chan struct{}
	stopped chan struct{}
	calls   int
	gotN    int
	gotSeed playlist.Track
}

func (r *relatedProvider) Name() string                                { return "Fake" }
func (r *relatedProvider) Playlists() ([]playlist.PlaylistInfo, error) { return nil, nil }
func (r *relatedProvider) Tracks(string) ([]playlist.Track, error)     { return nil, nil }
func (r *relatedProvider) CanRelate(track playlist.Track) bool {
	return strings.HasPrefix(track.Path, "fake:")
}
func (r *relatedProvider) RelatedTracks(ctx context.Context, seed playlist.Track, n int) ([]playlist.Track, error) {
	r.calls++
	r.gotN, r.gotSeed = n, seed
	if r.block {
		close(r.started)
		<-ctx.Done()
		close(r.stopped)
		return nil, ctx.Err()
	}
	return r.related, r.err
}

// plainProvider has no Relater.
type plainProvider struct{}

func (plainProvider) Name() string                                { return "Plain" }
func (plainProvider) Playlists() ([]playlist.PlaylistInfo, error) { return nil, nil }
func (plainProvider) Tracks(string) ([]playlist.Track, error)     { return nil, nil }

func TestIPCProviderRelated(t *testing.T) {
	seed := &ipc.Track{Path: "fake:seed", Title: "Seed", Artist: "Artist"}
	related := []playlist.Track{
		{Path: "fake:1", Title: "One", Artist: "A", DurationSecs: 61},
		{Path: "fake:2", Title: "Two", Artist: "B"},
		{Path: "fake:3", Title: "Three", Artist: "C"},
	}
	tests := []struct {
		name     string
		provider string
		params   ipc.Params
		prov     *relatedProvider
		wantCode string
		wantText string
		wantPath []string
		wantN    int
	}{
		{name: "related tracks", provider: "fake", params: ipc.Params{Provider: "fake", Track: seed}, prov: &relatedProvider{related: related},
			wantPath: []string{"fake:1", "fake:2", "fake:3"}, wantN: defaultSearchLimit},
		{name: "limit", provider: "fake", params: ipc.Params{Provider: "fake", Track: seed, Limit: 2}, prov: &relatedProvider{related: related},
			wantPath: []string{"fake:1", "fake:2"}, wantN: 2},
		{name: "no related tracks", provider: "fake", params: ipc.Params{Provider: "fake", Track: seed}, prov: &relatedProvider{},
			wantPath: []string{}, wantN: defaultSearchLimit},
		{name: "track of another provider", provider: "fake", params: ipc.Params{Provider: "fake", Track: &ipc.Track{Path: "/music/a.mp3"}}, prov: &relatedProvider{related: related},
			wantCode: ipc.CodeUnsupported, wantText: "does not support related tracks"},
		{name: "provider without Relater", provider: "plain", params: ipc.Params{Provider: "plain", Track: seed},
			wantCode: ipc.CodeUnsupported, wantText: "does not support related tracks"},
		{name: "unknown provider", provider: "fake", params: ipc.Params{Provider: "missing", Track: seed}, prov: &relatedProvider{},
			wantCode: ipc.CodeNotFound},
		{name: "provider failure", provider: "fake", params: ipc.Params{Provider: "fake", Track: seed}, prov: &relatedProvider{err: errors.New("session lost")},
			wantCode: ipc.CodeFailed, wantText: "session lost"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var entry provider.Entry
			if tc.prov != nil {
				entry = provider.Entry{Key: "fake", Name: "Fake", Provider: tc.prov}
			} else {
				entry = provider.Entry{Key: "plain", Name: "Plain", Provider: plainProvider{}}
			}
			queue := []playlist.Track{{Path: "/music/q1.mp3"}, {Path: "/music/q2.mp3"}}
			m := Model{playlist: playlist.New(), providers: []provider.Entry{entry}}
			m.playlist.Add(queue...)
			before := m.playlist.Snapshot()
			outcome := runIPC(t, &m, "provider.related", tc.params)
			if outcome.code() != tc.wantCode || !strings.Contains(outcome.message(), tc.wantText) {
				t.Fatalf("provider.related = %q: %q, want %q containing %q", outcome.code(), outcome.message(), tc.wantCode, tc.wantText)
			}
			if after := m.playlist.Snapshot(); !reflect.DeepEqual(after, before) {
				t.Fatalf("the queue changed: %+v, want %+v", after, before)
			}
			if tc.wantCode != "" {
				if tc.prov != nil && tc.wantCode == ipc.CodeUnsupported && tc.prov.calls != 0 {
					t.Fatalf("RelatedTracks ran %d times for a track it cannot relate", tc.prov.calls)
				}
				return
			}
			page := ipcResult[ipc.Page[ipc.Track]](t, outcome)
			paths := make([]string, len(page.Items))
			for i, item := range page.Items {
				paths[i] = item.Path
			}
			if strings.Join(paths, ",") != strings.Join(tc.wantPath, ",") {
				t.Fatalf("paths = %v, want %v", paths, tc.wantPath)
			}
			if tc.prov.gotN != tc.wantN || tc.prov.gotSeed.Path != "fake:seed" || tc.prov.gotSeed.Title != "Seed" {
				t.Fatalf("provider got n %d and seed %+v, want n %d and the seed track", tc.prov.gotN, tc.prov.gotSeed, tc.wantN)
			}
			if len(page.Items) > 0 && (page.Items[0].Title != "One" || page.Items[0].Duration != 61) {
				t.Fatalf("first item = %+v, want the track shape of provider.search", page.Items[0])
			}
		})
	}
}

// The provider call runs in the command of the job, not in the handler on
// the event loop, and a cancel of the job stops it.
func TestIPCProviderRelatedRunsOffTheEventLoopAndCancels(t *testing.T) {
	prov := &relatedProvider{block: true, started: make(chan struct{}), stopped: make(chan struct{})}
	m := Model{playlist: playlist.New(), providers: []provider.Entry{{Key: "fake", Name: "Fake", Provider: prov}}}
	msg := ipcCall(t, "provider.related", ipc.Params{Provider: "fake", Track: &ipc.Track{Path: "fake:seed"}})
	cmd := m.handleIPCCall(msg)
	if cmd == nil || prov.calls != 0 {
		t.Fatalf("handler returned cmd %v and made %d provider calls, want a command and no call", cmd != nil, prov.calls)
	}
	done := make(chan struct{})
	go func() { cmd(); close(done) }()
	waitClosed(t, prov.started, "the provider call did not start")
	if err := msg.Call.Jobs.Cancel(msg.Call.JobID); err != nil {
		t.Fatal(err)
	}
	waitClosed(t, prov.stopped, "the cancel did not stop the provider call")
	waitClosed(t, done, "the command did not return after the cancel")
}

func waitClosed(t *testing.T, c <-chan struct{}, msg string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatal(msg)
	}
}
