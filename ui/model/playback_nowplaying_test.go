package model

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/luaplugin"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
)

// nowPlayingProv records ReportNowPlaying calls, which nowPlaying issues
// alongside the plugin track.change event.
type nowPlayingProv struct {
	plainProv
	reports chan playlist.Track
}

// newEventTestPlugin loads a plugin that reports the track carried by event
// through cliamp.message as "path\nartist\ntitle".
func newEventTestPlugin(t *testing.T, event string) (*luaplugin.Manager, <-chan string, func()) {
	t.Helper()
	return newReportTestPlugin(t, event, `ev.path .. "\n" .. ev.artist .. "\n" .. ev.title`)
}

// newReportTestPlugin loads a plugin whose hook for event sends report, a Lua
// expression over the event data ev, through cliamp.message.
func newReportTestPlugin(t *testing.T, event, report string) (*luaplugin.Manager, <-chan string, func()) {
	t.Helper()
	configDir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", configDir)
	pluginDir := filepath.Join(configDir, "plugins")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pluginPath := filepath.Join(pluginDir, "event-spy.lua")
	script := fmt.Sprintf(`
local p = plugin.register({name = "event-spy", type = "hook"})
p:on(%q, function(ev)
    cliamp.message(%s)
end)
`, event, report)
	if err := os.WriteFile(pluginPath, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := plugintrust.Approve(pluginDir, "event-spy", pluginPath); err != nil {
		t.Fatal(err)
	}
	mgr, err := luaplugin.New(nil, nil, nil)
	closePlugins := sync.OnceFunc(mgr.Close)
	t.Cleanup(closePlugins)
	if err != nil {
		t.Fatal(err)
	}
	if !mgr.HasHook(event) {
		t.Fatalf("test plugin did not register %s", event)
	}
	messages := make(chan string, 4)
	ctx := t.Context()
	mgr.SetUIProvider(luaplugin.UIProvider{
		ShowMessage: func(text string, _ time.Duration) {
			select {
			case messages <- text:
			case <-ctx.Done():
			}
		},
	})
	return mgr, messages, closePlugins
}

func TestPlayTrackEmitsPluginTrackChange(t *testing.T) {
	for _, path := range []string{
		"/music/local.flac",
		"https://example.com/stream.mp3",
		"https://www.youtube.com/watch?v=GBRAnuT48qo",
		"https://music.youtube.com/watch?v=GBRAnuT48qo",
		"https://soundcloud.com/artist/track",
	} {
		for _, outcome := range []string{"started", "failed", "buffering", "superseded"} {
			if !playlist.IsURL(path) && (outcome == "buffering" || outcome == "superseded") {
				continue
			}
			for _, reporter := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/reporter=%t", path, outcome, reporter), func(t *testing.T) {
					mgr, messages, closePlugins := newEventTestPlugin(t, luaplugin.EventTrackChange)
					track := playlist.Track{Path: path, Title: "Title", Artist: "Artist", Stream: playlist.IsURL(path)}
					pl := playlist.New()
					pl.Add(track)
					engine := &playbackFakeEngine{}
					if outcome == "failed" {
						engine.playErr = errors.New("playback startup failed")
					}
					m := Model{player: engine, playlist: pl, luaMgr: mgr}
					if reporter {
						prov := &nowPlayingProv{reports: make(chan playlist.Track, 1)}
						m.providers = []provider.Entry{{Key: "p", Name: "P", Provider: prov}}
					}
					cmd := m.playTrack(track)
					if outcome != "buffering" {
						if outcome == "superseded" {
							// A second request for the same path must invalidate the first.
							m.playTrack(track)
						}
						if cmd == nil {
							t.Fatal("missing stream playback command")
						}
						msg := streamPlayedFrom(t, cmd)
						updated, _ := m.Update(msg)
						m = updated.(Model)
					}
					if outcome == "failed" && !errors.Is(m.err, engine.playErr) {
						t.Fatalf("playback error = %v, want %v", m.err, engine.playErr)
					}
					// Close waits for every asynchronous Lua callback before assertions.
					closePlugins()
					if outcome == "started" {
						select {
						case got := <-messages:
							if want := track.Path + "\n" + track.Artist + "\n" + track.Title; got != want {
								t.Fatalf("plugin received %q, want %q", got, want)
							}
						default:
							t.Fatal("plugin did not receive track.change")
						}
					}
					select {
					case got := <-messages:
						t.Fatalf("unexpected track.change: %q", got)
					default:
					}
				})
			}
		}
	}
}

func (p *nowPlayingProv) CanReportPlayback(playlist.Track) bool { return true }

func (p *nowPlayingProv) ReportNowPlaying(t playlist.Track, _ time.Duration, _ bool) error {
	p.reports <- t
	return nil
}

func (p *nowPlayingProv) ReportScrobble(playlist.Track, time.Duration, time.Duration, bool) error {
	return nil
}

// TestPlayTrackFiresNowPlayingForEverySource checks provider reporting after
// both synchronous and asynchronous playback starts.
func TestPlayTrackFiresNowPlayingForEverySource(t *testing.T) {
	for _, path := range []string{
		"/music/local.flac",
		"https://example.com/stream.mp3",
		"https://www.youtube.com/watch?v=GBRAnuT48qo",
		"https://music.youtube.com/watch?v=GBRAnuT48qo",
		"https://soundcloud.com/artist/track",
	} {
		t.Run(path, func(t *testing.T) {
			prov := &nowPlayingProv{reports: make(chan playlist.Track, 1)}
			pl := playlist.New()
			track := playlist.Track{Path: path, Title: "T", Stream: playlist.IsURL(path)}
			pl.Add(track)
			m := Model{
				player:    &playbackFakeEngine{},
				playlist:  pl,
				providers: []provider.Entry{{Key: "p", Name: "P", Provider: prov}},
			}
			cmd := m.playTrack(track)
			if cmd == nil {
				t.Fatal("missing playback command")
			}
			m.Update(streamPlayedFrom(t, cmd))
			select {
			case got := <-prov.reports:
				if got.Path != path {
					t.Fatalf("now-playing reported %q, want %q", got.Path, path)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("playTrack did not fire nowPlaying")
			}
		})
	}
}

// TestOnTrackStartRunsUntilDone checks that the SetOnTrackStart hook skips a
// failed start, sees every start after it, and stops once it returns true.
func TestOnTrackStartRunsUntilDone(t *testing.T) {
	welcome := playlist.Track{Path: "https://example.com/welcome.mp3", Title: "Welcome", Stream: true}
	other := playlist.Track{Path: "https://example.com/other.mp3", Title: "Other", Stream: true}
	pl := playlist.New()
	pl.Add(welcome, other)
	m := Model{player: &playbackFakeEngine{}, playlist: pl}
	var seen []string
	m.SetOnTrackStart(func(started playlist.Track) bool {
		seen = append(seen, started.Title)
		return started.Path == welcome.Path
	})

	failed := streamPlayedFrom(t, m.playTrack(welcome))
	failed.err = errors.New("offline")
	updated, _ := m.Update(failed)
	m = updated.(Model)

	for _, track := range []playlist.Track{other, welcome, other} {
		updated, _ := m.Update(streamPlayedFrom(t, m.playTrack(track)))
		m = updated.(Model)
	}
	if got, want := fmt.Sprint(seen), "[Other Welcome]"; got != want {
		t.Fatalf("hook saw %s, want %s", got, want)
	}
}
