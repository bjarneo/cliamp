package model

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/jellyfin"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// cachingProvider keeps the playlists of its server in memory until Refresh,
// as the server providers do.
type cachingProvider struct {
	commandsTestProvider
	server    []playlist.PlaylistInfo
	serverErr error
	cached    []playlist.PlaylistInfo
}

func (p *cachingProvider) Playlists() ([]playlist.PlaylistInfo, error) {
	if p.cached == nil {
		if p.serverErr != nil {
			return nil, p.serverErr
		}
		p.cached = slices.Clone(p.server)
	}
	return slices.Clone(p.cached), nil
}

func (p *cachingProvider) Refresh() { p.cached = nil }

// provider.refresh reads the library of a server again, also in headless mode,
// which has no Ctrl+R key. A pane that shows the provider gets the new rows.
func TestIPCRefreshReadsTheLibraryAgain(t *testing.T) {
	one := []playlist.PlaylistInfo{{ID: "1", Name: "One"}}
	two := append(slices.Clone(one), playlist.PlaylistInfo{ID: "2", Name: "Two"})
	for _, tt := range []struct {
		name      string
		headless  bool
		openOther bool // the pane shows another provider
		serverErr error
		wantPane  []playlist.PlaylistInfo
	}{
		{name: "headless", headless: true},
		{name: "the pane shows the provider", wantPane: two},
		{name: "the pane shows another provider", openOther: true},
		{name: "the server refuses the list", headless: true, serverErr: errors.New("401 Unauthorized")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			prov := &cachingProvider{commandsTestProvider: commandsTestProvider{name: "Server"}, server: one}
			m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{
				{Key: "server", Name: "Server", Provider: prov},
				{Key: "local", Name: "Local", Provider: commandsTestProvider{name: "Local"}},
			})
			m.headless = tt.headless
			if tt.openOther {
				m.provider = m.providers[1].Provider
			}
			rows := func() int {
				t.Helper()
				return len(ipcResult[ipc.PlaylistPage](t, runIPC(t, &m, "provider.playlists", ipc.Params{Provider: "server"})).Items)
			}
			if got := rows(); got != 1 {
				t.Fatalf("playlists at the start = %d, want 1", got)
			}
			prov.server, prov.serverErr = two, tt.serverErr

			msg := ipcCall(t, "provider.refresh", ipc.Params{Provider: "server"})
			for _, result := range runCmd(sendMsg(&m, msg)) {
				for _, loaded := range runCmd(sendMsg(&m, result)) {
					sendMsg(&m, loaded)
				}
			}
			job, _ := msg.Call.Jobs.Get(msg.Call.JobID)
			if tt.serverErr != nil {
				if job.Error == nil || !strings.Contains(job.Error.Message, tt.serverErr.Error()) {
					t.Fatalf("job = %+v, want the error of the server", job)
				}
				return
			}
			var result ipc.RefreshResult
			if job.State != ipc.JobSucceeded || json.Unmarshal(job.Result, &result) != nil || result.Total != 2 {
				t.Fatalf("job = %s with the result %s, want 2 playlists", job.State, job.Result)
			}
			if got := rows(); got != 2 {
				t.Fatalf("playlists after the refresh = %d, want 2", got)
			}
			if !slices.Equal(m.provPane.lists, tt.wantPane) || m.provPane.loading && !tt.headless && !tt.openOther {
				t.Fatalf("pane rows = %+v, loading %v, want %+v", m.provPane.lists, m.provPane.loading, tt.wantPane)
			}
		})
	}
}

// The user can sign in outside the pane, for example in another cliamp process.
// The lists that load then replace the sign-in prompt.
func TestLoadedListsReplaceTheSignInPrompt(t *testing.T) {
	for name, refresh := range map[string]func(*Model) tea.Cmd{
		"key": func(m *Model) tea.Cmd { return press(t, m, "ctrl+r") },
		"ipc": func(m *Model) tea.Cmd {
			return run(m, sendMsg(m, ipcCall(t, "provider.refresh", ipc.Params{Provider: "server"})))
		},
	} {
		t.Run(name, func(t *testing.T) {
			prov := &cachingProvider{commandsTestProvider: commandsTestProvider{name: "Server"}, serverErr: playlist.ErrNeedsAuth}
			m := newLayoutTestModel(80, 24)
			m.provider, m.focus = prov, focusProvider
			m.providers = []provider.Entry{{Key: "server", Name: "Server", Provider: prov}}
			run(&m, m.fetchProviderPlaylists())
			if !strings.Contains(ansi.Strip(m.View().Content), "Sign in to Server.") {
				t.Fatalf("no sign-in prompt:\n%s", ansi.Strip(m.View().Content))
			}

			prov.server, prov.serverErr = []playlist.PlaylistInfo{{ID: "1", Name: "Road trip"}}, nil
			run(&m, refresh(&m))
			if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Road trip") || strings.Contains(view, "Sign in to") {
				t.Fatalf("the pane does not show the loaded lists:\n%s", view)
			}
		})
	}
}

// A provider that reads its files on each call has nothing to refresh.
func TestIPCRefreshNeedsACache(t *testing.T) {
	m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{{Key: "local", Name: "Local", Provider: commandsTestProvider{name: "Local"}}})
	if outcome := runIPC(t, &m, "provider.refresh", ipc.Params{Provider: "local"}); outcome.code() != ipc.CodeUnsupported {
		t.Fatalf("error code = %q, want %q", outcome.code(), ipc.CodeUnsupported)
	}
}

// Jellyfin can disable an account after 3 wrong passwords, so cliamp sends a
// refused password only once. provider.refresh sends it again.
func TestIPCRefreshSendsARefusedPasswordAgain(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // the sign-in creates the device ID
	var accepts atomic.Bool
	var signIns atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Users/AuthenticateByName" {
			io.WriteString(w, `{"Items":[]}`)
			return
		}
		signIns.Add(1)
		if !accepts.Load() {
			http.Error(w, "wrong password", http.StatusUnauthorized)
			return
		}
		io.WriteString(w, `{"User":{"Id":"user-1"},"AccessToken":"session"}`)
	}))
	t.Cleanup(srv.Close)
	prov := jellyfin.NewFromConfig(config.JellyfinConfig{URL: srv.URL, User: "user", Password: "password"})
	m := newHeadlessModel(t, &headlessEngine{}, []provider.Entry{{Key: "jellyfin", Name: "Jellyfin", Provider: prov}})

	params := ipc.Params{Provider: "jellyfin"}
	for range 2 {
		if outcome := runIPC(t, &m, "provider.playlists", params); outcome.ok() {
			t.Fatal("the playlists loaded with a refused password")
		}
	}
	if got := signIns.Load(); got != 1 {
		t.Fatalf("sign-ins = %d before the refresh, want 1", got)
	}
	accepts.Store(true)
	if result := ipcResult[ipc.RefreshResult](t, runIPC(t, &m, "provider.refresh", params)); result.Total != 1 {
		t.Fatalf("playlists = %d, want the Favorites row", result.Total)
	}
	if got := signIns.Load(); got != 2 {
		t.Fatalf("sign-ins = %d after the refresh, want 2", got)
	}
}
