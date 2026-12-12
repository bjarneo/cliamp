package model

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
)

func pressKeys(t *testing.T, m *Model, keys ...string) {
	t.Helper()
	for _, key := range keys {
		msg, ok := keyPressFor(key)
		if !ok {
			t.Fatalf("unknown key %q", key)
		}
		m.handleKey(msg)
		m.recomputeLayout()
	}
}

func TestQuestionHelpReturnsToOrigin(t *testing.T) {
	for _, screen := range []topLevelScreen{
		screenFileBrowser, screenQueue, screenDevicePicker, screenPlaylistManager,
		screenThemePicker, screenVisPicker, screenFullVisualizer, screenLyrics, screenInfo,
		screenNavBrowser, screenPlaylistPicker, screenSubs,
	} {
		t.Run(screen.label(), func(t *testing.T) {
			m := newLayoutTestModel(40, 10)
			overlayOpeners[screen](&m)
			pressKeys(t, &m, "?")
			if !m.keymap.visible {
				t.Fatal("help did not open")
			}
			for _, key := range []string{"home", "up", "down", "pgdown", "pgup", "end"} {
				pressKeys(t, &m, key)
				entry, ok := m.selectedKeymapEntry()
				if !ok || entry.divider || !strings.Contains(ansi.Strip(m.renderKeymapList()), cursorMarker+" ") {
					t.Fatalf("no visible command after %s: %+v", key, entry)
				}
			}
			pressKeys(t, &m, "esc")
			if m.activeScreen() != screen {
				t.Fatalf("returned to %s", m.activeScreen().label())
			}
		})
	}
}

func TestEditLongURLAndFilterOnNarrowScreen(t *testing.T) {
	for _, key := range []string{"u", "/"} {
		m := newLayoutTestModel(40, 10)
		pressKeys(t, &m, key)
		m.handlePaste("https://example.com/" + strings.Repeat("音楽", 45))
		pressKeys(t, &m, "?", "a", "b")
		for _, step := range []struct{ key, want string }{
			{"end", "?ab_"}, {"left", "?a_b"}, {"home", "_h"}, {"right", "h_t"},
		} {
			pressKeys(t, &m, step.key)
			line := ansi.Strip(m.renderPlaylistHeader())
			if m.keymap.visible || !strings.Contains(line, step.want) || ansi.StringWidth(line) > m.layout.panelWidth {
				t.Fatalf("after %s in %s: %q, want %q", step.key, key, line, step.want)
			}
		}
	}
}

func TestSearchEditPreservesSelectionAndRejectsStaleResults(t *testing.T) {
	m := newLayoutTestModel(56, 16)
	pressKeys(t, &m, "/", "x", "x", "enter")
	if !m.search.active || m.search.query != "xx" {
		t.Fatal("Enter discarded an unmatched query")
	}
	pressKeys(t, &m, "ctrl+u", "t", "down", "left")
	if m.search.cursor != 1 {
		t.Fatal("cursor movement reset the selected track")
	}
	pressKeys(t, &m, "esc", "ctrl+f", "a", "enter")
	old := netSearchResultsMsg{gen: m.requests.netSearch, query: m.netSearch.request, tracks: []playlist.Track{{Title: "Old"}}}
	pressKeys(t, &m, "left")
	if !m.netSearch.loading {
		t.Fatal("cursor movement canceled the request")
	}
	m.handlePaste("b")
	m.handleNetSearchResults(old)
	if m.netSearch.loading || m.netSearch.screen != netSearchInput || m.netSearch.query != "ba" {
		t.Fatal("a stale result replaced the new query")
	}
}

func TestQueueEditKeysAndUndo(t *testing.T) {
	m := newLayoutTestModel(40, 10)
	pressKeys(t, &m, "a", "down", "a", "ctrl+z")
	if m.playlist.QueueLen() != 1 || m.playlist.QueuePosition(0) != 1 {
		t.Fatal("undo did not remove the last queued track")
	}
	pressKeys(t, &m, "/", "t", "tab", "ctrl+z", "esc")
	if m.playlist.QueuePosition(0) != 1 {
		t.Fatal("undo did not restore the track removed from search")
	}
	pressKeys(t, &m, "home", "down", "a", "A", "end", "shift+up")
	if m.playlist.QueuePosition(1) != 1 {
		t.Fatal("Shift+Up did not move the last queued track")
	}
	pressKeys(t, &m, "ctrl+z", "c", "x", "c")
	if m.playlist.QueuePosition(1) != 2 || !m.queue.confirmClear {
		t.Fatal("a key other than c edited the queue under the prompt")
	}
	pressKeys(t, &m, "ctrl+k", "enter")
	if m.queue.confirmClear || !m.queue.visible || m.playlist.QueueLen() != 2 {
		t.Fatal("the prompt's first help entry did not cancel")
	}
}

func TestProviderFailureStaysInProviderPane(t *testing.T) {
	m := newLayoutTestModel(40, 10)
	m.provider = commandsTestProvider{name: "Radio"}
	m.handlePlaylistsLoaded(playlistsLoadedMsg{providerName: "Radio", err: errors.New("offline")})
	if got := m.renderTransient(); got != "" {
		t.Fatalf("background list failure appeared over playback: %q", got)
	}
	pressKeys(t, &m, "esc")
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Ctrl+R Retry") || strings.Contains(view, "Enter Load") {
		t.Fatalf("missing retry action:\n%s", view)
	}
	m.handlePlaylistsLoaded(playlistsLoadedMsg{providerName: "Radio", playlists: []playlist.PlaylistInfo{{Name: "Mix"}}})
	if m.provPane.listErr != nil {
		t.Fatal("retry did not clear the error")
	}
}
