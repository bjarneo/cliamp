package model

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

func channelsListenerTestModel() Model {
	m := keybindingTestModel()
	m.player = &playbackFakeEngine{}
	cp := radio.NewChannels()
	m.provider = cp
	m.providers = []provider.Entry{{Key: "cliamp", Name: "cliamp radio", Provider: cp}}
	m.provPillIdx = 0
	m.provPane.lists = []playlist.PlaylistInfo{{ID: "edm", Name: "EDM"}, {ID: "quiet", Name: "Quiet"}}
	m.focus = focusProvider
	return m
}

func TestRadioListenersApplyToRows(t *testing.T) {
	m := channelsListenerTestModel()
	gen := nextRequest(&m.requests.radioListeners)

	m.handleRadioListenersLoaded(radioListenersLoadedMsg{counts: map[string]int{"edm": 3, "quiet": 0}, gen: gen})

	edm := m.providerRowLabel("  ", m.provPane.lists[0])
	if !strings.Contains(edm, "● 3 listening now") {
		t.Errorf("edm row = %q, want the listener count", edm)
	}
	quiet := m.providerRowLabel("  ", m.provPane.lists[1])
	if !strings.Contains(quiet, "○ quiet right now") {
		t.Errorf("quiet row = %q, want the quiet marker", quiet)
	}
	if m.radioListenersAt.IsZero() {
		t.Error("radioListenersAt is zero after a fetch; want the backoff stamped")
	}
}

func TestRadioListenersStaleAndForeignIgnored(t *testing.T) {
	m := channelsListenerTestModel()
	m.handleRadioListenersLoaded(radioListenersLoadedMsg{counts: map[string]int{"edm": 3}, gen: nextRequest(&m.requests.radioListeners)})

	t.Run("stale generation", func(t *testing.T) {
		m.handleRadioListenersLoaded(radioListenersLoadedMsg{counts: map[string]int{"edm": 99}, gen: m.requests.radioListeners - 1})
		if got := m.providerRowLabel("  ", m.provPane.lists[0]); !strings.Contains(got, "● 3 listening now") {
			t.Errorf("edm row = %q, want the old count kept", got)
		}
	})

	t.Run("other provider", func(t *testing.T) {
		other := commandsTestProvider{name: "Spotify"}
		m.provider = other
		m.handleRadioListenersLoaded(radioListenersLoadedMsg{counts: map[string]int{"edm": 99}, gen: nextRequest(&m.requests.radioListeners)})
		m.provider = m.providers[0].Provider
		if got := m.providerRowLabel("  ", m.provPane.lists[0]); !strings.Contains(got, "● 3 listening now") {
			t.Errorf("edm row = %q, want the old count kept", got)
		}
	})
}

func TestRadioListenersFailureShowsNothing(t *testing.T) {
	m := channelsListenerTestModel()
	gen := nextRequest(&m.requests.radioListeners)

	m.handleRadioListenersLoaded(radioListenersLoadedMsg{gen: gen})

	if got := m.providerRowLabel("  ", m.provPane.lists[0]); strings.Contains(got, "listening now") || strings.Contains(got, "quiet") {
		t.Errorf("edm row = %q, want no count on failure", got)
	}
	if m.radioListenersAt.IsZero() {
		t.Error("radioListenersAt is zero after a failure; want the backoff stamped")
	}
}

func TestRadioListenersFailureKeepsPreviousCounts(t *testing.T) {
	m := channelsListenerTestModel()
	m.handleRadioListenersLoaded(radioListenersLoadedMsg{counts: map[string]int{"edm": 3}, gen: nextRequest(&m.requests.radioListeners)})

	m.handleRadioListenersLoaded(radioListenersLoadedMsg{gen: nextRequest(&m.requests.radioListeners)})

	if got := m.providerRowLabel("  ", m.provPane.lists[0]); !strings.Contains(got, "● 3 listening now") {
		t.Errorf("edm row = %q, want the previous count kept", got)
	}
}

func TestRadioListenersOptimisticBump(t *testing.T) {
	newPlaying := func() Model {
		m := channelsListenerTestModel()
		m.activeProviderPlaylistID = "edm"
		m.player.(*playbackFakeEngine).playing = true
		return m
	}

	t.Run("playing channel gains one", func(t *testing.T) {
		m := newPlaying()
		m.radioListeners = map[string]int{"edm": 3}
		if got := m.providerRowLabel("  ", m.provPane.lists[0]); !strings.Contains(got, "● 4 listening now") {
			t.Errorf("edm row = %q, want the optimistic bump", got)
		}
	})

	t.Run("playing channel without data still counts itself", func(t *testing.T) {
		m := newPlaying()
		if got := m.providerRowLabel("  ", m.provPane.lists[0]); !strings.Contains(got, "● 1 listening now") {
			t.Errorf("edm row = %q, want a single self count", got)
		}
	})

	t.Run("other rows do not gain", func(t *testing.T) {
		m := newPlaying()
		m.radioListeners = map[string]int{"quiet": 0}
		if got := m.providerRowLabel("  ", m.provPane.lists[1]); !strings.Contains(got, "○ quiet right now") {
			t.Errorf("quiet row = %q, want quiet without a bump", got)
		}
	})

	t.Run("idle channel shows server truth", func(t *testing.T) {
		m := channelsListenerTestModel()
		m.activeProviderPlaylistID = "edm"
		m.radioListeners = map[string]int{"edm": 3}
		if got := m.providerRowLabel("  ", m.provPane.lists[0]); !strings.Contains(got, "● 3 listening now") {
			t.Errorf("edm row = %q, want no bump when idle", got)
		}
	})
}

func TestMaybeFetchRadioListeners(t *testing.T) {
	t.Run("other providers and headless skip", func(t *testing.T) {
		m := keybindingTestModel()
		if cmd := m.maybeFetchRadioListeners(); cmd != nil {
			t.Error("non-channels provider returned a fetch command")
		}
		m = channelsListenerTestModel()
		m.headless = true
		if cmd := m.maybeFetchRadioListeners(); cmd != nil {
			t.Error("headless model returned a fetch command")
		}
	})

	t.Run("fresh cache skips, stale fetches", func(t *testing.T) {
		m := channelsListenerTestModel()
		m.radioListeners = map[string]int{"edm": 1}
		m.radioListenersAt = time.Now()
		if cmd := m.maybeFetchRadioListeners(); cmd != nil {
			t.Error("fresh cache returned a fetch command")
		}
		m.radioListenersAt = time.Now().Add(-radioListenersTTL - time.Minute)
		if cmd := m.maybeFetchRadioListeners(); cmd == nil {
			t.Error("stale cache returned no fetch command")
		}
	})
}

// An open list does not load its counts again by itself. docs/radio.md says so
// and names the age of the counts.
func TestRadioDocsNameTheAgeOfTheCounts(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "radio.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		fmt.Sprintf("at most once every %.0f minutes", radioListenersTTL.Minutes()),
		"An open list keeps its counts until you press `Ctrl+R`",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("docs/radio.md does not say %q", want)
		}
	}
}

func TestProviderRowLabelPlainForOtherProviders(t *testing.T) {
	m := keybindingTestModel()
	m.radioListeners = map[string]int{"mix": 10}
	info := playlist.PlaylistInfo{ID: "mix", Name: "Mix", TrackCount: 12}
	if got, want := m.providerRowLabel("  ", info), playlistLabel("  ", info); got != want {
		t.Errorf("row = %q, want plain %q", got, want)
	}
}

func TestRadioListenersCacheAtStart(t *testing.T) {
	cachePath := filepath.Join(t.TempDir(), "radio_listeners.json")
	m := channelsListenerTestModel()
	m.SetRadioListenersCachePath(cachePath)
	m.handleRadioListenersLoaded(radioListenersLoadedMsg{
		counts: map[string]int{"edm": 7, "quiet": 0},
		gen:    nextRequest(&m.requests.radioListeners),
	})
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("listener cache: %v", err)
	}

	next := channelsListenerTestModel()
	next.SetRadioListenersCachePath(cachePath)
	if got := next.providerRowLabel("  ", next.provPane.lists[0]); !strings.Contains(got, "● 7 listening now") {
		t.Fatalf("first paint row = %q, want the cached count", got)
	}
	if got := next.providerRowLabel("  ", next.provPane.lists[1]); !strings.Contains(got, "○ quiet right now") {
		t.Fatalf("first paint quiet row = %q, want the cached quiet marker", got)
	}
	if !next.radioListenersAt.IsZero() {
		t.Fatal("loaded cache stamped radioListenersAt; want the background refresh to run")
	}
	if cmd := next.maybeFetchRadioListeners(); cmd == nil {
		t.Fatal("cached start did not schedule the background refresh")
	}
}

func TestRadioListenersCacheIgnoresBadFiles(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	m := channelsListenerTestModel()
	m.SetRadioListenersCachePath(missing)
	if m.radioListeners != nil {
		t.Fatalf("missing cache set counts = %v, want nil", m.radioListeners)
	}

	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	m = channelsListenerTestModel()
	m.SetRadioListenersCachePath(bad)
	if m.radioListeners != nil {
		t.Fatalf("malformed cache set counts = %v, want nil", m.radioListeners)
	}

	mixed := filepath.Join(dir, "mixed.json")
	if err := os.WriteFile(mixed, []byte(`{"counts":{"":5,"edm":-2,"quiet":0,"rock":3}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m = channelsListenerTestModel()
	m.SetRadioListenersCachePath(mixed)
	want := map[string]int{"quiet": 0, "rock": 3}
	if len(m.radioListeners) != len(want) {
		t.Fatalf("mixed cache counts = %v, want %v", m.radioListeners, want)
	}
	for id, n := range want {
		if m.radioListeners[id] != n {
			t.Fatalf("mixed cache counts = %v, want %v", m.radioListeners, want)
		}
	}
}
