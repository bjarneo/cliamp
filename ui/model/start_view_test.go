package model

import (
	"testing"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// startViewProvider stands in for Navidrome. It browses artists and albums.
// A zero mode means that it has no start view and is not a
// DefaultBrowseModeProvider.
type startViewProvider struct {
	interactionBrowseProvider
}

func (startViewProvider) AlbumList(string, int, int) ([]provider.AlbumInfo, error) {
	return nil, nil
}
func (startViewProvider) AlbumSortTypes() []provider.SortType { return nil }
func (startViewProvider) DefaultAlbumSort() string            { return "" }

type startViewModeProvider struct {
	startViewProvider
	mode provider.BrowseMode
}

func (p startViewModeProvider) DefaultBrowseMode() provider.BrowseMode { return p.mode }

func newStartViewProvider(mode provider.BrowseMode) playlist.Provider {
	base := startViewProvider{interactionBrowseProvider{commandsTestProvider{name: "Navidrome"}}}
	if mode == 0 {
		return base
	}
	return startViewModeProvider{startViewProvider: base, mode: mode}
}

var startViewCases = []struct {
	name string
	mode provider.BrowseMode
	want navBrowseModeType
}{
	{"artist", provider.BrowseArtists, navBrowseModeByArtist},
	{"album", provider.BrowseAlbums, navBrowseModeByAlbum},
	{"artist_album", provider.BrowseArtistAlbums, navBrowseModeByArtistAlbum},
}

// 642-2 and 642-3: the browser opens in the mode of the start view at start.
func TestStartInProviderOpensStartViewBrowser(t *testing.T) {
	for _, tt := range startViewCases {
		t.Run(tt.name, func(t *testing.T) {
			m := keybindingTestModel()
			m.provider = newStartViewProvider(tt.mode)
			m.StartInProvider()
			if !m.openDefaultProviderOnce {
				t.Fatal("StartInProvider did not queue the browser")
			}
			updated, _ := m.Update(openDefaultProviderBrowserMsg{})
			got := updated.(Model)
			if !got.navBrowser.visible || got.navBrowser.mode != tt.want {
				t.Fatalf("browser visible/mode = %v/%d, want true/%d", got.navBrowser.visible, got.navBrowser.mode, tt.want)
			}
		})
	}
}

// 642-1, 642-5 and 642-6: with no start view the provider pane stays. A model
// that never calls StartInProvider, as for arguments or --playlist, opens no
// browser even when the provider has a start view.
func TestStartViewOffKeepsProviderPane(t *testing.T) {
	m := keybindingTestModel()
	m.provider = newStartViewProvider(0)
	m.StartInProvider()
	if m.openDefaultProviderOnce {
		t.Fatal("a provider without a start view queued the browser")
	}
	updated, _ := m.Update(openDefaultProviderBrowserMsg{})
	if got := updated.(Model); got.navBrowser.visible || got.focus != focusProvider {
		t.Fatalf("browser visible = %v, focus = %v, want provider pane", got.navBrowser.visible, got.focus)
	}

	m = keybindingTestModel()
	m.provider = newStartViewProvider(provider.BrowseArtists)
	updated, _ = m.Update(openDefaultProviderBrowserMsg{})
	if got := updated.(Model); got.navBrowser.visible {
		t.Fatal("the browser opened although StartInProvider did not run")
	}
}

// 642-4: a switch to the provider opens the browser in the start view mode.
// 642-1: a provider without a start view opens the provider pane.
func TestSwitchProviderOpensStartViewBrowser(t *testing.T) {
	for _, tt := range startViewCases {
		t.Run(tt.name, func(t *testing.T) {
			m := keybindingTestModel()
			m.providers = append(m.providers, provider.Entry{Key: "navidrome", Name: "Navidrome", Provider: newStartViewProvider(tt.mode)})
			m.switchToProvider("navidrome")
			if !m.navBrowser.visible || m.navBrowser.mode != tt.want {
				t.Fatalf("browser visible/mode = %v/%d, want true/%d", m.navBrowser.visible, m.navBrowser.mode, tt.want)
			}
		})
	}
	m := keybindingTestModel()
	m.providers = append(m.providers, provider.Entry{Key: "navidrome", Name: "Navidrome", Provider: newStartViewProvider(0)})
	m.switchToProvider("navidrome")
	if m.navBrowser.visible {
		t.Fatal("a provider without a start view opened the browser")
	}
}
