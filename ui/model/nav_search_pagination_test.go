package model

import (
	"errors"
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

type pagedAlbumBrowseProvider struct {
	commandsTestProvider
	albums []provider.AlbumInfo
	calls  []int
}

func (p *pagedAlbumBrowseProvider) AlbumList(_ string, offset, size int) ([]provider.AlbumInfo, error) {
	p.calls = append(p.calls, offset)
	if offset >= len(p.albums) {
		return nil, nil
	}
	end := min(len(p.albums), offset+size)
	return append([]provider.AlbumInfo(nil), p.albums[offset:end]...), nil
}

func (*pagedAlbumBrowseProvider) AlbumSortTypes() []provider.SortType { return nil }
func (*pagedAlbumBrowseProvider) DefaultAlbumSort() string            { return "" }

func TestNavAlbumSearchLoadsRemainingPages(t *testing.T) {
	albums := make([]provider.AlbumInfo, navAlbumPageSize*2+1)
	for i := range navAlbumPageSize * 2 {
		albums[i] = provider.AlbumInfo{ID: fmt.Sprintf("album-%03d", i), Name: fmt.Sprintf("Album %03d", i)}
	}
	albums[navAlbumPageSize*2] = provider.AlbumInfo{ID: "target", Name: "Needle Album"}

	prov := &pagedAlbumBrowseProvider{
		commandsTestProvider: commandsTestProvider{name: "Navidrome"},
		albums:               albums,
	}
	m := Model{navBrowser: navBrowserState{
		prov:      prov,
		visible:   true,
		mode:      navBrowseModeByAlbum,
		screen:    navBrowseScreenList,
		albums:    append([]provider.AlbumInfo(nil), albums[:navAlbumPageSize]...),
		albumDone: false,
	}}

	cmd := m.handleNavBrowserKey(tea.KeyPressMsg{Text: "/"})
	if cmd == nil {
		t.Fatal("starting album search did not request the remaining pages")
	}
	m.handlePaste("needle")
	if len(m.navBrowser.searchIdx) != 0 {
		t.Fatalf("search matched %d albums before the remaining page loaded, want 0", len(m.navBrowser.searchIdx))
	}

	next, _ := m.Update(cmd())
	m = next.(Model)
	if len(m.navBrowser.albums) != len(albums) {
		t.Fatalf("loaded albums = %d, want %d", len(m.navBrowser.albums), len(albums))
	}
	if len(m.navBrowser.searchIdx) != 1 || m.navBrowser.albums[m.navBrowser.searchIdx[0]].ID != "target" {
		t.Fatalf("search results = %v, want target album", m.navBrowser.searchIdx)
	}
	wantCalls := []int{navAlbumPageSize, navAlbumPageSize * 2}
	if len(prov.calls) != len(wantCalls) || prov.calls[0] != wantCalls[0] || prov.calls[1] != wantCalls[1] {
		t.Fatalf("album page offsets = %v, want %v", prov.calls, wantCalls)
	}
}

// fullPageProvider answers each request with a page of size albums, so no page
// is short. first returns the number of the first album for an offset.
type fullPageProvider struct {
	commandsTestProvider
	first func(offset int) int
	size  int
	calls int
}

func (p *fullPageProvider) albums(offset int) []provider.AlbumInfo {
	page := make([]provider.AlbumInfo, p.size)
	for i := range page {
		page[i].ID = fmt.Sprintf("album-%d", p.first(offset)+i)
	}
	return page
}

func (p *fullPageProvider) AlbumList(_ string, offset, _ int) ([]provider.AlbumInfo, error) {
	if p.calls++; p.calls > 1100 {
		return nil, errors.New("the load has no end")
	}
	return p.albums(offset), nil
}

func (*fullPageProvider) AlbumSortTypes() []provider.SortType { return nil }
func (*fullPageProvider) DefaultAlbumSort() string            { return "" }

// The filter loads all albums. A provider that ignores the offset sends the
// same page again and again, and the load must end there.
func TestNavAlbumSearchEndsWithoutAShortPage(t *testing.T) {
	same := func(int) int { return 0 }
	for _, tt := range []struct {
		name       string
		first      func(int) int
		size       int
		loaded     bool // the first page is there before the filter opens
		wantCalls  int
		wantAlbums int
		wantDone   bool
	}{
		{name: "same page", first: same, size: 100, loaded: true, wantCalls: 1, wantAlbums: 100, wantDone: true},
		{name: "same page, none loaded", first: same, size: 100, wantCalls: 2, wantAlbums: 100, wantDone: true},
		{name: "all albums in each page", first: same, size: 250, loaded: true, wantCalls: 1, wantAlbums: 250, wantDone: true},
		{name: "no last page", first: func(offset int) int { return offset }, size: 100, loaded: true, wantCalls: 1000, wantAlbums: 100100},
	} {
		t.Run(tt.name, func(t *testing.T) {
			prov := &fullPageProvider{commandsTestProvider: commandsTestProvider{name: "Plugin"}, first: tt.first, size: tt.size}
			m := Model{navBrowser: navBrowserState{prov: prov, visible: true, mode: navBrowseModeByAlbum, screen: navBrowseScreenList}}
			if tt.loaded {
				m.navBrowser.albums = prov.albums(0)
			}
			cmd := m.handleNavBrowserKey(tea.KeyPressMsg{Text: "/"})
			if cmd == nil {
				t.Fatal("the filter does not load the albums")
			}
			next, _ := m.Update(cmd())
			m = next.(Model)
			if prov.calls != tt.wantCalls {
				t.Errorf("requests = %d, want %d", prov.calls, tt.wantCalls)
			}
			if got := len(m.navBrowser.albums); got != tt.wantAlbums || m.navBrowser.albumDone != tt.wantDone || m.navBrowser.albumLoading {
				t.Errorf("albums = %d, done %v, loading %v, want %d albums, done %v", got, m.navBrowser.albumDone, m.navBrowser.albumLoading, tt.wantAlbums, tt.wantDone)
			}
		})
	}
}

var _ playlist.Provider = (*pagedAlbumBrowseProvider)(nil)
var _ provider.AlbumBrowser = (*pagedAlbumBrowseProvider)(nil)
