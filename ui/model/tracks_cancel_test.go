package model

import (
	"context"
	"errors"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// longListProvider loads each list until its context ends, as a plugin does
// for a very long list.
type longListProvider struct {
	commandsTestProvider
	started, stopped chan struct{}
}

func newLongListProvider() longListProvider {
	return longListProvider{
		commandsTestProvider: commandsTestProvider{name: "Long"},
		started:              make(chan struct{}), stopped: make(chan struct{}),
	}
}

func (p longListProvider) TracksContext(ctx context.Context, id string) ([]playlist.Track, error) {
	close(p.started)
	<-ctx.Done()
	close(p.stopped)
	return nil, ctx.Err()
}

func TestLeavingAListStopsItsLoad(t *testing.T) {
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	for _, tc := range []struct {
		name  string
		leave func(m *Model) tea.Cmd
		stops bool
	}{
		{"open another list", func(m *Model) tea.Cmd {
			m.provPane.cursor = 1
			return m.handleKey(enter)
		}, true},
		{"open another list from the filter", func(m *Model) tea.Cmd {
			for _, key := range "/second" {
				m.handleKey(tea.KeyPressMsg{Code: key, Text: string(key)})
			}
			return m.handleKey(enter)
		}, true},
		{"choose another source", func(m *Model) tea.Cmd { return m.switchProvider(0) }, true},
		{"open the same list again", func(m *Model) tea.Cmd { return m.handleKey(enter) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := newLongListProvider()
			m := keybindingTestModel()
			m.provider = prov
			m.providers = append(m.providers, provider.Entry{Key: "long", Name: "Long", Provider: prov})
			m.provPillIdx = len(m.providers) - 1
			m.focus = focusProvider
			m.provPane.setLists([]playlist.PlaylistInfo{{ID: "1", Name: "First"}, {ID: "2", Name: "Second"}})

			load := m.handleKey(enter)
			if load == nil {
				t.Fatal("Enter did not start the load")
			}
			loaded := make(chan tea.Msg, 1)
			go func() { loaded <- load() }()
			waitClosed(t, prov.started, "the provider call did not start")

			next := tc.leave(&m)
			if !tc.stops {
				if next != nil {
					t.Fatal("the load of the same list started again")
				}
				select {
				case <-prov.stopped:
					t.Fatal("the load stopped")
				case <-time.After(20 * time.Millisecond):
				}
				m.nextTracksRequest()
				return
			}
			if next == nil {
				t.Fatal("no new load started")
			}
			waitClosed(t, prov.stopped, "the old load did not stop")
			msg, ok := (<-loaded).(tracksLoadedMsg)
			if !ok || !errors.Is(msg.err, context.Canceled) {
				t.Fatalf("old load = %+v, want a cancel", msg)
			}
			m.handleTracksLoaded(msg)
			if m.err != nil || !m.provPane.loading {
				t.Fatalf("the old load changed the pane: error %v, loading %v", m.err, m.provPane.loading)
			}
		})
	}
}

func TestIPCCancelStopsATracksLoad(t *testing.T) {
	for _, method := range []string{"provider.tracks", "queue.load"} {
		t.Run(method, func(t *testing.T) {
			prov := newLongListProvider()
			m := Model{playlist: playlist.New(), providers: []provider.Entry{{Key: "long", Name: "Long", Provider: prov}}}
			msg := ipcCall(t, method, ipc.Params{Provider: "long", Playlist: "1"})
			cmd := m.handleIPCCall(msg)
			if cmd == nil {
				t.Fatal("no command started")
			}
			go cmd()
			waitClosed(t, prov.started, "the provider call did not start")
			if err := msg.Call.Jobs.Cancel(msg.Call.JobID); err != nil {
				t.Fatal(err)
			}
			waitClosed(t, prov.stopped, "the cancel did not stop the provider call")
		})
	}
}
