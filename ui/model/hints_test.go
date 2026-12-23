package model

import (
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/theme"
)

// countryBrowserProvider names its genre level, as Radio does.
type countryBrowserProvider struct{ *genreBrowserProvider }

func (countryBrowserProvider) GenreLabel() string { return "Countries" }

// The hint bar at 80 columns must name the keys that work, with what they do.
func TestHintsAt80Columns(t *testing.T) {
	countries := func(favorite bool) func(*Model) {
		return func(m *Model) {
			genres := []provider.GenreInfo{{ID: "country:NO", Name: "Norway (213)", Favorite: favorite}}
			m.navBrowser = navBrowserState{
				prov: countryBrowserProvider{&genreBrowserProvider{genres: genres}}, visible: true,
				mode: navBrowseModeByGenre, screen: navBrowseScreenList, genres: genres,
			}
		}
	}
	for _, tt := range []struct {
		name   string
		open   func(*Model)
		want   []string
		reject []string
	}{
		{name: "playlist", open: func(*Model) {}, want: []string{"Space Start", "Enter Play", "/ Filter"}},
		{name: "empty playlist", open: func(m *Model) { m.playlist.Replace(nil) }, want: []string{"Esc Source", "o Files"}, reject: []string{"Space", "Enter", "/ Filter"}},
		{name: "country list", open: countries(false), want: []string{"Enter Open", "/ Filter", "f Pin"}, reject: []string{"genre"}},
		{name: "pinned country", open: countries(true), want: []string{"f Unpin"}},
		{name: "theme picker", open: func(m *Model) {
			m.themePicker.visible = true
			m.themes = make([]theme.Theme, 40)
		}, want: []string{"Enter Save", "/ Filter"}},
		{name: "visualizer picker", open: func(m *Model) { m.visPicker.visible = true }, want: []string{"/ Filter"}},
		{name: "EQ", open: func(m *Model) { m.focus = focusEQ }, want: []string{"Esc Playlist", "Up Down Gain"}},
		{name: "repeat", open: func(m *Model) { m.focus = focusRepeat }, want: []string{"Esc Playlist", "Enter Cycle repeat", "Arrows Choose"}},
		{name: "speed", open: func(m *Model) { m.focus = focusSpeed }, want: []string{"Esc Playlist", "Left Right Speed"}},
		{name: "playlist manager", open: func(m *Model) {
			m.plManager = plManagerState{visible: true, screen: plMgrScreenList, playlists: []playlist.PlaylistInfo{{Name: "Mix"}}}
		}, want: []string{"Enter Open"}},
		{name: "new row of the playlist manager", open: func(m *Model) { m.plManager = plManagerState{visible: true, screen: plMgrScreenList} }, want: []string{"Enter New"}},
		{name: "chat picker", open: func(m *Model) {
			m.focus, m.provider = focusProvider, &chatFilterProvider{}
			m.provPane.picking = true
		}, want: []string{"Esc Cancel", "Enter Save", "Space Mark", "a All", "n None"}, reject: []string{"Load", "/ Filter", "o Files"}},
		{name: "chat picker that loads", open: func(m *Model) {
			m.focus, m.provider = focusProvider, &chatFilterProvider{}
			m.provPane.picking, m.provPane.pickLoad = true, true
		}, want: []string{"Esc Cancel"}, reject: []string{"Load", "Enter", "Space"}},
		{name: "tracks of a saved playlist", open: func(m *Model) {
			m.plManager = plManagerState{visible: true, screen: plMgrScreenTracks, selPlaylist: "Mix", tracks: []playlist.Track{{Path: "/a.mp3"}}}
		}, want: []string{"Enter Play"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newLayoutTestModel(80, 24)
			tt.open(&m)
			m.recomputeLayout()
			help := ansi.Strip(m.renderHelp())
			for _, want := range tt.want {
				if !strings.Contains(help, want) {
					t.Errorf("hints = %q, want %q", help, want)
				}
			}
			for _, reject := range tt.reject {
				if strings.Contains(help, reject) {
					t.Errorf("hints = %q, want no %q", help, reject)
				}
			}
		})
	}
}

// f on a country pins it. The message must not call it a genre or a favorite.
func TestPinnedCountryMessage(t *testing.T) {
	genres := []provider.GenreInfo{{ID: "country:NO", Name: "Norway (213)"}}
	m := newLayoutTestModel(80, 24)
	m.navBrowser = navBrowserState{
		prov: countryBrowserProvider{&genreBrowserProvider{genres: genres}}, visible: true,
		mode: navBrowseModeByGenre, screen: navBrowseScreenList, genres: genres,
	}
	for _, want := range []string{"★ Pinned Norway in Genres", "☆ Unpinned Norway in Genres"} {
		run(&m, m.handleNavBrowserKey(tea.KeyPressMsg{Text: "f"}))
		if m.status.text != want {
			t.Fatalf("status = %q, want %q", m.status.text, want)
		}
	}
}

// Esc went back only 1 control, so 6 presses were necessary from Speed.
func TestEscLeavesTheSettings(t *testing.T) {
	for _, width := range []int{60, 100} {
		for _, key := range []tea.KeyPressMsg{{Code: tea.KeyEscape}, {Code: tea.KeyBackspace}, {Text: "b", Code: 'b'}} {
			m := newColumnTestModel(width, 30)
			for _, area := range m.mainFocusAreas() {
				if area == focusPlaylist {
					continue
				}
				m.focus = area
				m.handleKey(key)
				if m.focus != focusPlaylist {
					t.Errorf("%s from %s at %d columns goes to %s, want the playlist", key.String(), area.label(), width, m.focus.label())
				}
			}
		}
	}
}

// The empty queue offered a key that works only in the playlist.
func TestEmptyQueueText(t *testing.T) {
	for _, width := range []int{44, 60, 80, 120} {
		m := newLayoutTestModel(width, 24)
		m.queue.visible = true
		m.recomputeLayout()
		text := strings.Join(strings.Fields(ansi.Strip(m.renderQueueBody())), " ")
		if want := "The queue is empty. Press a on a playlist track to play it next."; text != want {
			t.Errorf("empty queue at %d columns = %q, want %q", width, text, want)
		}
	}
}

// Ctrl+F on Local finds no song of the loaded list, so the screen must say so.
func TestLocalSearchNamesItsScope(t *testing.T) {
	m := newLayoutTestModel(80, 24)
	local := &commandsTestProvider{name: "Local"}
	m.localProvider = local
	const want = "Local searches your saved playlists. To filter the loaded list, press Esc and then /."
	for _, tt := range []struct {
		prov   playlist.Provider
		screen searchOverlayScreenType
		want   bool
	}{{local, searchOverlayInput, true}, {local, searchOverlayResults, true}, {&commandsTestProvider{name: "Spotify"}, searchOverlayResults, false}} {
		m.searchOverlay = searchOverlayState{visible: true, prov: tt.prov, screen: tt.screen}
		text := strings.Join(strings.Fields(ansi.Strip(m.renderSearchOverlayBody())), " ")
		if strings.Contains(text, want) != tt.want {
			t.Errorf("%s: body = %q, want the scope: %v", tt.prov.Name(), text, tt.want)
		}
	}
}

// tmux and other terminals send Ctrl+I as Tab, so a hint for it is wrong there.
func TestCtrlIHintNeedsTheTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Windows console names each key")
	}
	m := newColumnTestModel(120, 40)
	m.SetShowMetadata(true)
	for _, tt := range []struct {
		flags int
		want  bool
	}{{0, false}, {ansi.KittyDisambiguateEscapeCodes, true}} {
		updated, _ := m.Update(tea.KeyboardEnhancementsMsg{Flags: tt.flags})
		m = updated.(Model)
		if got := strings.Contains(ansi.Strip(m.View().Content), "Metadata [Ctrl+I]"); got != tt.want {
			t.Errorf("flags %d: the metadata pane names Ctrl+I: %v, want %v", tt.flags, got, tt.want)
		}
		m.info.visible = true
		if got := strings.Contains(ansi.Strip(m.renderHelp()), "Ctrl+I Metadata"); got != tt.want {
			t.Errorf("flags %d: the hint bar of Track Info names Ctrl+I: %v, want %v", tt.flags, got, tt.want)
		}
		m.info.visible = false
	}
}

// In the TUI, Queue is the play-next list. The loaded list is the playlist.
func TestQueueNamesOnlyThePlayNextList(t *testing.T) {
	for _, spec := range commandRegistry {
		if strings.Contains(spec.Label, "Replace queue") {
			t.Errorf("label %q names the playlist a queue", spec.Label)
		}
	}
	m := newLayoutTestModel(80, 24)
	m.fileBrowser = fileBrowserState{visible: true, confirmReplace: true}
	if got := ansi.Strip(m.fbHeaderLine()); !strings.Contains(got, "Replace playlist?") {
		t.Errorf("prompt = %q, want Replace playlist?", got)
	}
	m.fileBrowser = fileBrowserState{}
	m.localProvider = &commandsTestProvider{name: "Local"}
	m.plManager = plManagerState{visible: true, screen: plMgrScreenList}
	m.handlePlMgrListKey(tea.KeyPressMsg{Text: "w"})
	if got, want := m.plPicker.title, "Save 16 loaded tracks"; m.playlist.Len() != 16 || got != want {
		t.Errorf("title of the picker for %d tracks = %q, want %q", m.playlist.Len(), got, want)
	}
}
