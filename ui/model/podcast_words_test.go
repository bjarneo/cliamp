package model

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/external/podcast"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

const dailyFeed = `<rss version="2.0"><channel><title>The Daily</title>
<item><title>Two</title><guid>2</guid><enclosure url="https://cdn.example/2.mp3" type="audio/mpeg"/></item>
<item><title>One</title><guid>1</guid><enclosure url="https://cdn.example/1.mp3" type="audio/mpeg"/></item>
</channel></rss>`

// podcastModel returns a model with the Podcasts provider and the feed URL of
// a subscribed show with 2 episodes. subscriptions replaces the contents of the
// subscriptions file when it is not empty.
func podcastModel(t *testing.T, subscriptions string) (*Model, *podcast.Provider, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, dailyFeed) }))
	t.Cleanup(srv.Close)
	if subscriptions == "" {
		data, err := json.Marshal([]map[string]any{{"title": "The Daily", "feed_url": srv.URL, "episode_count": 2}})
		if err != nil {
			t.Fatal(err)
		}
		subscriptions = string(data)
	}
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "podcast_subscriptions.json"), []byte(subscriptions), 0o600); err != nil {
		t.Fatal(err)
	}
	p := podcast.New("")
	m := newLayoutTestModel(120, 24)
	m.provider = p
	return &m, p, srv.URL
}

// showLists opens each list of shows with the cursor on the show of the feed.
var showLists = map[string]func(t *testing.T, m *Model, p *podcast.Provider, feed string){
	"provider list": func(t *testing.T, m *Model, p *podcast.Provider, feed string) {
		if _, err := p.SearchCatalog(feed); err != nil {
			t.Fatal(err)
		}
		m.focus = focusProvider
		m.refreshProviderListsAfterMutation()
		m.provPane.cursor = slices.IndexFunc(m.provPane.lists, func(l playlist.PlaylistInfo) bool { return l.ID == "s:"+feed })
		if m.provPane.cursor < 0 {
			t.Fatalf("no row for the show in %+v", m.provPane.lists)
		}
	},
	"category": func(_ *testing.T, m *Model, p *podcast.Provider, feed string) {
		m.navBrowser = navBrowserState{
			prov: p, visible: true, openInPlaylist: true, mode: navBrowseModeByArtistAlbum, screen: navBrowseScreenAlbums,
			albums: []provider.AlbumInfo{{ID: feed, Name: "The Daily", TrackCount: 2}},
		}
	},
	"results": func(t *testing.T, m *Model, p *podcast.Provider, feed string) {
		results, err := p.SearchTracks(t.Context(), feed, 1)
		if err != nil {
			t.Fatal(err)
		}
		m.searchOverlay = searchOverlayState{prov: p, visible: true, screen: searchOverlayResults, results: results}
	},
}

// A show has a subscription, so f does not name a favorite. The list marks the
// same show as subscribed.
func TestShowsAreSubscribedTo(t *testing.T) {
	for name, open := range showLists {
		t.Run(name, func(t *testing.T) {
			m, p, feed := podcastModel(t, "")
			open(t, m, p, feed)
			for _, step := range []struct{ hint, status string }{
				{"f Unsubscribe", "Ctrl+Z to undo. Unsubscribed: The Daily"},
				{"f Subscribe", "Subscribed: The Daily"},
			} {
				mode, _ := m.keymapContext()
				if hint := strings.Join(strings.Fields(stripAnsi(m.commandHint(mode, "f"))), " "); hint != step.hint {
					t.Errorf("hint = %q, want %q", hint, step.hint)
				}
				if help := stripAnsi(m.commandHelp(mode)); strings.Contains(help, "Favorite") {
					t.Errorf("the hint bar names a favorite: %q", help)
				}
				run(m, press(t, m, "f"))
				if m.status.text != step.status {
					t.Errorf("status = %q, want %q", m.status.text, step.status)
				}
			}
		})
	}

	t.Run("save error", func(t *testing.T) {
		m, p, feed := podcastModel(t, "{")
		showLists["provider list"](t, m, p, feed)
		press(t, m, "f")
		if !strings.HasPrefix(m.status.text, "Subscription save failed: ") {
			t.Errorf("status = %q, want the reason of the failed save", m.status.text)
		}
	})
}

// The rows and messages of a show count episodes, and they name the show
// without the label of its row.
func TestShowsHaveEpisodes(t *testing.T) {
	for _, tt := range []struct {
		list string
		keys []string
		want string
	}{
		{"provider list", []string{"a"}, "Added 2 episodes from The Daily"},
		{"category", []string{"enter"}, "Ctrl+Z to undo. Replaced queue with 2 episodes"},
		{"results", []string{"enter"}, "Playing show: The Daily (2 episodes)"},
		{"results", []string{"a"}, "Added show: The Daily (2 episodes)"},
		{"results", []string{"q"}, "Queued show: The Daily (2 episodes)"},
		{"results", []string{"R", "enter"}, "Replaced queue with show: The Daily (2 episodes)"},
	} {
		t.Run(tt.list+" "+strings.Join(tt.keys, " "), func(t *testing.T) {
			m, p, feed := podcastModel(t, "")
			showLists[tt.list](t, m, p, feed)
			cmd := press(t, m, tt.keys...)
			if m.searchOverlay.visible {
				if body := stripAnsi(m.renderSearchOverlayBody()); !strings.Contains(body, "Loading show") {
					t.Errorf("the results show %q while the feed loads, want Loading show", body)
				}
			}
			run(m, cmd)
			if m.status.text != tt.want {
				t.Errorf("status = %q, want %q", m.status.text, tt.want)
			}
		})
	}

	m, p, feed := podcastModel(t, "")
	showLists["provider list"](t, m, p, feed)
	if row, want := m.providerRowLabel("", m.provPane.lists[m.provPane.cursor]), "[subscribed] The Daily · 2 episodes"; row != want {
		t.Errorf("row = %q, want %q", row, want)
	}
	showLists["results"](t, m, p, feed)
	if body := stripAnsi(m.renderSearchOverlayBody()); !strings.Contains(body, "── Shows ") || strings.Contains(body, "Albums") {
		t.Errorf("results = %q, want the section Shows", body)
	}
}
