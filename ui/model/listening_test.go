package model

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/provider"
)

type formatProvider struct {
	commandsTestProvider
	codec string
}

func (p *formatProvider) PlaybackFormat(uri string) (string, int) {
	if uri != "spotify:track:song" {
		return "", 0
	}
	return p.codec, 44100
}

func TestNowPlayingSourceFormat(t *testing.T) {
	for _, tt := range []struct {
		width       int
		codec, want string
	}{
		{100, "flac", "Spotify · FLAC · Lossless · 44.1 kHz"},
		{56, "flac", "FLAC · Lossless"},
		{100, "vorbis", "Spotify · VORBIS · 44.1 kHz"},
		{100, "", "44.1 kHz"},
	} {
		m := newLayoutTestModel(tt.width, 24)
		p := &formatProvider{commandsTestProvider: commandsTestProvider{name: "Spotify"}, codec: tt.codec}
		m.providers = []provider.Entry{{Key: "spotify", Provider: p}}
		m.provider = commandsTestProvider{name: "Radio"}
		m.playingProvider = "Spotify"
		m.listening.decodedRate = 44100
		m.player.(*playbackFakeEngine).playing = true
		m.playlist.Replace([]playlist.Track{{Title: "Signals", Artist: "North", Album: "Night", Path: "spotify:track:song", Stream: true, DurationSecs: 230}})
		first, second := m.nowPlayingRows()
		line := ansi.Strip(second)
		if !strings.Contains(ansi.Strip(first), "North") || !strings.Contains(line, tt.want) || ansi.StringWidth(second) != m.layout.panelWidth ||
			strings.Contains(line, "Lossless") != (tt.codec == "flac") || strings.Count(line, "Spotify") > 1 || strings.Count(line, "kHz") > 1 {
			t.Errorf("width %d codec %q: %q / %q", tt.width, tt.codec, ansi.Strip(first), line)
		}
		m.buffering = true
		if _, hint := m.nowPlayingRows(); strings.Contains(hint, "Lossless") {
			t.Fatal("previous quality visible during buffering")
		}
	}
}

func TestListeningControls(t *testing.T) {
	m := newLayoutTestModel(100, 30)
	p := m.player.(*playbackFakeEngine)
	p.playing, p.seekable, p.volume = true, true, -7
	m.playlist.SetIndex(9)
	pressKeys(t, &m, "alt+n", "\\")
	if !p.Muted() || m.plCursor != 9 || !strings.Contains(ansi.Strip(m.View().Content), "Muted") {
		t.Fatal("mute or jump failed")
	}
	pressKeys(t, &m, "\\")
	if p.Muted() || p.Volume() != -7 {
		t.Fatal("unmute lost the previous gain")
	}
	m.cachedPos, m.cachedDur = 61*time.Second, 4*time.Minute
	for _, want := range []string{"01:01 / -02:59", "-02:59 / 04:00", "01:01 / 04:00"} {
		pressKeys(t, &m, "alt+t")
		if got := ansi.Strip(m.renderTimeStatus()); !strings.Contains(got, want) {
			t.Errorf("clock = %q, want %s", got, want)
		}
		if got := ansi.StringWidth(m.renderSeekBar()); got != m.layout.panelWidth {
			t.Errorf("bar has %d cells", got)
		}
	}
	pressKeys(t, &m, "Z")
	due := m.listening.sleepUntil
	if due.IsZero() || m.expireSleep(due.Add(-time.Second)) {
		t.Fatal("timer fired early")
	}
	m.handleTick(tickMsg(due))
	if p.playing || p.stopCalls != 1 || !m.listening.sleepUntil.IsZero() {
		t.Fatal("timer did not stop playback exactly once")
	}
	pressKeys(t, &m, "Z", "Z", "Z", "Z", "Z", "Z")
	if !m.listening.sleepUntil.IsZero() {
		t.Fatal("timer did not cancel")
	}
	pressKeys(t, &m, "/", "Z", "\\")
	if m.search.query != "Z\\" || p.Muted() || !m.listening.sleepUntil.IsZero() {
		t.Fatal("listening keys intercepted text")
	}
}

func TestAlbumAndMixedPlaylistPresentation(t *testing.T) {
	tracks := []playlist.Track{{Artist: "Aster", Title: "First", Album: "Spring", Year: 2024}, {Artist: "Aster", Title: "Second", Album: "Spring"}, {Artist: "Aster", Title: "Third", Album: "Spring"}}
	m := newLayoutTestModel(96, 32)
	m.replacePlayerPlaylist(tracks, queueOrigin{})
	got := ansi.Strip(m.renderPlaylist())
	if strings.Count(got, "Aster") != 1 || !strings.Contains(got, "Aster · Spring · 2024") || !strings.Contains(got, "Third") {
		t.Fatalf("album view:\n%s", got)
	}
	tracks[1].Artist, tracks[1].Album = "長い名前", "Another"
	tracks[2].Artist, tracks[2].Album = "Short", "Winter"
	m.replacePlayerPlaylist(tracks, queueOrigin{})
	lines := strings.Split(ansi.Strip(m.renderPlaylist()), "\n")
	col := -1
	for i, track := range tracks {
		prefix, _, ok := strings.Cut(lines[i], track.Title)
		if !ok || (col >= 0 && ansi.StringWidth(prefix) != col) {
			t.Fatalf("titles are not aligned: %v", lines)
		}
		col = ansi.StringWidth(prefix)
	}
}

func TestUpcomingAndTimeFollowQueueEdits(t *testing.T) {
	m := newColumnTestModel(112, 38)
	m.ensureCaches()
	m.playlist.Replace([]playlist.Track{{Title: "One", DurationSecs: 100}, {Title: "Two", DurationSecs: 30}, {Title: "Three", DurationSecs: 40}})
	m.cachedPos, m.cachedDur = 10*time.Second, 100*time.Second
	m.player.(*playbackFakeEngine).hasPreload = true
	pressKeys(t, &m, "alt+l")
	if s := ansi.Strip(m.listeningLine()); !strings.Contains(s, "02:40") || !strings.Contains(s, "Gapless ready") {
		t.Fatal(s)
	}
	before := ansi.Strip(m.renderSettingsPane(14))
	m.playlist.Queue(2)
	after := ansi.Strip(m.renderSettingsPane(14))
	if !strings.Contains(before, "01  Two") || !strings.Contains(after, "01  Three") || !strings.Contains(ansi.Strip(m.listeningLine()), "03:20") {
		t.Fatalf("before %q after %q", before, after)
	}
	if strings.Contains(ansi.Strip(m.renderSettingsPane(6)), "Up next") {
		t.Fatal("preview displaced controls")
	}
}

func TestResumePreviousSource(t *testing.T) {
	m := keybindingTestModel()
	p := m.player.(*playbackFakeEngine)
	p.startsAtOffset, p.seekable = true, true
	m.playlist.Replace([]playlist.Track{{Path: "one.flac"}, {Path: "two.flac"}})
	settlePlay(t, &m, m.playIndex(1))
	p.position = 37 * time.Second
	m.provider = m.providers[1].Provider
	m.replacePlayerPlaylist([]playlist.Track{{Path: "other.mp3"}}, queueOrigin{})
	settlePlay(t, &m, m.playIndex(0))
	m.provider = m.providers[0].Provider
	pressKeys(t, &m, "alt+r", "esc")
	if m.playlist.Len() != 1 || !p.playing {
		t.Fatal("cancel changed playback")
	}
	pressKeys(t, &m, "alt+r")
	enter, _ := keyPressFor("enter")
	settlePlay(t, &m, m.handleKey(enter))
	if m.playlist.Len() != 2 || m.playlist.Index() != 1 || p.position != 37*time.Second {
		t.Fatalf("restore: %d tracks, index %d at %s", m.playlist.Len(), m.playlist.Index(), p.position)
	}
}

func TestRestoreBrowserPositions(t *testing.T) {
	m := keybindingTestModel()
	m.provPane.lists = []playlist.PlaylistInfo{{ID: "a"}, {ID: "b"}}
	m.provPane.cursor = 1
	m.switchProvider(1)
	m.switchProvider(0)
	m.replaceProviderLists([]playlist.PlaylistInfo{{ID: "new"}, {ID: "a"}, {ID: "b"}})
	if m.provPane.cursor != 2 {
		t.Fatalf("provider cursor = %d", m.provPane.cursor)
	}
	browse := interactionBrowseProvider{commandsTestProvider{name: "Music"}}
	m.navBrowser = navBrowserState{visible: true, prov: browse, mode: navBrowseModeByArtistAlbum, artists: []provider.ArtistInfo{{ID: "1", Name: "Jane"}, {ID: "2", Name: "James"}}, search: "ja", searchIdx: []int{0, 1}, cursor: 1}
	pressKeys(t, &m, "enter", "esc")
	if m.navBrowser.cursor != 1 || m.navBrowser.search != "ja" || len(m.navBrowser.searchIdx) != 2 {
		t.Fatalf("artist selection lost: %+v", m.navBrowser)
	}
}

func TestInterruptedStreamBoundsRetries(t *testing.T) {
	m := keybindingTestModel()
	track := playlist.Track{Path: "https://example.com/live", Stream: true, Realtime: true}
	m.playlist.Add(track)
	m.player.(*playbackFakeEngine).playing = true
	m.scheduleReconnect(time.Now())
	for attempt := 1; attempt <= 5; attempt++ {
		if m.reconnect.at.IsZero() || m.reconnect.attempts != attempt {
			t.Fatalf("retry %d: %+v", attempt, m.reconnect)
		}
		m.tickReconnect(m.reconnect.at.Add(time.Millisecond))
		m.handleStreamPlayed(streamPlayedMsg{gen: m.requests.stream, path: track.Path, err: errors.New("offline")})
	}
	if !m.reconnect.at.IsZero() || m.err == nil || !strings.Contains(m.err.Error(), "Space to retry") {
		t.Fatalf("retry did not stop: %+v, %v", m.reconnect, m.err)
	}
}

func TestLengthResultsBelongToOneList(t *testing.T) {
	m := newLayoutTestModel(100, 30)
	m.ensureCaches()
	m.replacePlayerPlaylist([]playlist.Track{{Path: "first.flac", DurationSecs: 30}, {Path: "second.flac"}}, queueOrigin{})
	m.listeningControl("alt+l")
	defer func() { m.resetLengthProbe() }()
	old := lengthsMsg{gen: m.listening.probeGen, lengths: map[string]int{"second.flac": 50}}
	m.replacePlayerPlaylist([]playlist.Track{{Path: "first.flac", DurationSecs: 40}, {Path: "second.flac"}}, queueOrigin{})
	updated, _ := m.Update(old)
	m = updated.(Model)
	if _, seconds := m.preview(); seconds != -1 {
		t.Fatalf("stale duration applied: %d", seconds)
	}
	rev := m.playlist.Revision()
	updated, _ = m.Update(lengthsMsg{gen: m.listening.probeGen, lengths: map[string]int{"second.flac": 60}})
	m = updated.(Model)
	if !strings.Contains(ansi.Strip(m.listeningLine()), "01:40") || m.playlist.Revision() != rev {
		t.Fatal("duration did not refresh independently of playlist edits")
	}
}

// Tracks that join the queue while the remaining playlist time shows get their
// lengths checked too. The known lengths stay, and no file is checked twice.
func TestNewTracksGetTheirLengthsChecked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ffprobe is a shell script")
	}
	settle := func(m *Model, cmd tea.Cmd) {
		for range 4 {
			cmd = run(m, cmd)
		}
	}
	add := func(m *Model, added playlist.Track) {
		m.player.(*playbackFakeEngine).playing = true // Else the added track starts.
		settle(m, sendMsg(m, fbTracksResolvedMsg{tracks: []playlist.Track{added}}))
	}
	for _, tt := range []struct {
		name string
		join func(t *testing.T, m *Model, added playlist.Track)
	}{
		{"after the check", func(t *testing.T, m *Model, added playlist.Track) {
			settle(m, press(t, m, "alt+l"))
			add(m, added)
		}},
		{"while the check runs", func(t *testing.T, m *Model, added playlist.Track) {
			checked := runCmd(press(t, m, "alt+l"))
			add(m, added)
			for _, msg := range checked {
				settle(m, sendMsg(m, msg))
			}
		}},
		{"in an empty queue", func(t *testing.T, m *Model, added playlist.Track) {
			tracks := m.playlist.Tracks()
			m.replacePlayerPlaylist(nil, queueOrigin{})
			settle(m, press(t, m, "alt+l"))
			settle(m, sendMsg(m, fbTracksResolvedMsg{tracks: append(tracks, added)}))
		}},
		{"by an undo", func(t *testing.T, m *Model, added playlist.Track) {
			m.appendTracks(added)
			if _, err := m.removeTrack(2, true); err != nil {
				t.Fatal(err)
			}
			settle(m, press(t, m, "alt+l"))
			settle(m, press(t, m, "ctrl+z"))
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "log")
			script := "#!/bin/sh\nfor file; do :; done\nbasename \"$file\" >> '" + log + "'\necho 60\n"
			if err := os.WriteFile(filepath.Join(dir, "ffprobe"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			first, second, added := filepath.Join(dir, "first"), filepath.Join(dir, "second"), filepath.Join(dir, "added")
			writeFiles(t, first, second, added)

			m := newLayoutTestModel(100, 30)
			m.ensureCaches()
			m.replacePlayerPlaylist([]playlist.Track{{Path: first, DurationSecs: 60}, {Path: second}}, queueOrigin{})
			t.Cleanup(func() { m.resetLengthProbe() })
			tt.join(t, &m, playlist.Track{Path: added})

			if got := ansi.Strip(m.listeningLine()); m.playlist.Len() != 3 || !strings.Contains(got, "Playlist 03:00 left") {
				t.Errorf("%d tracks, line = %q, want 3 tracks and 03:00 left", m.playlist.Len(), got)
			}
			data, _ := os.ReadFile(log)
			checked := strings.Fields(string(data))
			slices.Sort(checked) // A probe reads files at the same time.
			if !slices.Equal(checked, []string{"added", "second"}) {
				t.Errorf("checked files = %q, want each file once", checked)
			}
		})
	}
}

func TestLongListRuleAndMatchedCharacters(t *testing.T) {
	m := newLayoutTestModel(80, 24)
	start := ansi.Strip(m.renderPlaybackHeader())
	pressKeys(t, &m, "end")
	end := ansi.Strip(m.renderPlaybackHeader())
	if !strings.Contains(start, "━") || strings.Index(start, "━") >= strings.Index(end, "━") || ansi.StringWidth(start) != ansi.StringWidth(end) {
		t.Fatalf("scroll indicator: %q then %q", start, end)
	}
	m.playlist.Replace([]playlist.Track{{Artist: "Aster", Title: "Love Story"}})
	pressKeys(t, &m, "/", "l", "s", "t")
	line := m.renderSearchList()
	if !strings.Contains(line, "\x1b[4mL\x1b[24m") || !strings.Contains(ansi.Strip(line), "Love Story") {
		t.Fatalf("lost highlighted characters: %q", line)
	}
}

func TestPluginStreamFormat(t *testing.T) {
	m := newLayoutTestModel(100, 24)
	m.listening.decodedRate = 44100
	m.player.(*playbackFakeEngine).playing = true
	track := playlist.Track{Title: "Blue in Green", Artist: "Miles Davis", Path: "plugin://wiim/1", Stream: true, DurationSecs: 341}
	m.playlist.Replace([]playlist.Track{track})
	report := PluginStreamFormatMsg{SampleRate: 48000, BitDepth: 24, Bitrate: 1499, Path: track.Path}

	m.handlePluginStreamFormat(report)
	if m.pluginFormat != (PluginStreamFormatMsg{}) {
		t.Fatal("format kept without a playing track")
	}
	m.playingTrack, m.playingTrackActive = track, true
	stale := report
	stale.Path = "plugin://wiim/0"
	m.handlePluginStreamFormat(stale)
	if m.pluginFormat != (PluginStreamFormatMsg{}) {
		t.Fatal("format of an earlier track kept")
	}
	m.handlePluginStreamFormat(report)
	_, second := m.nowPlayingRows()
	line := ansi.Strip(second)
	if !strings.Contains(line, "24-bit · 48 kHz · 1499 kbps") || strings.Contains(line, "44.1 kHz") {
		t.Errorf("now playing = %q", line)
	}
	m.buffering = true
	if _, second := m.nowPlayingRows(); strings.Contains(second, "48 kHz") {
		t.Error("format visible during buffering")
	}
	m.buffering = false
	// A report too long for the line must not bring back the decoder's rate.
	m.pluginFormat = PluginStreamFormatMsg{Codec: strings.Repeat("X", 16), SampleRate: 48000}
	narrow := m
	narrow.layout.panelWidth = 28
	narrow.playingTrack.Artist = ""
	if _, second := narrow.nowPlayingRows(); strings.Contains(ansi.Strip(second), "44.1") {
		t.Errorf("decoder rate shown with a report that did not fit: %q", ansi.Strip(second))
	}
	m.clearPlaybackTrack()
	if m.pluginFormat != (PluginStreamFormatMsg{}) {
		t.Error("format kept after the track ended")
	}
}

func TestPluginFormatLabel(t *testing.T) {
	f := PluginStreamFormatMsg{Codec: "flac", SampleRate: 44100, BitDepth: 16, Bitrate: 1411}
	for _, tt := range []struct {
		room int
		want string
	}{
		{80, "FLAC · 16-bit · 44.1 kHz · 1411 kbps"},
		{25, "FLAC · 16-bit · 44.1 kHz"},
		{6, "FLAC"},
		{3, ""},
	} {
		if got := pluginFormatLabel(f, tt.room); got != tt.want {
			t.Errorf("room %d: %q, want %q", tt.room, got, tt.want)
		}
	}
	if got := pluginFormatLabel(PluginStreamFormatMsg{SampleRate: 96000}, 80); got != "96 kHz" {
		t.Errorf("rate only: %q", got)
	}
}

// A track of a plugin names its own source, also from a saved playlist while
// another source is open. A plugin with 2 sources keeps the one of the list.
func TestSourceOfPluginTrack(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	for _, manifest := range []wasm.Manifest{
		{ID: "clouds", Name: "Clouds", Provider: &wasm.Provider{}},
		{ID: "music", Name: "Music", Provider: &wasm.Provider{Views: []wasm.View{{ID: "video", Name: "Video"}}}},
	} {
		manifest.Permissions = []string{"provider"}
		wasmtest.Install(t, filepath.Join(dir, "plugins"), manifest)
	}
	plugins, err := plugin.New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plugins.Close)
	sources := append([]provider.Entry{{Key: "radio", Name: "Radio", Provider: commandsTestProvider{name: "Radio"}}}, plugins.Providers()...)

	for _, tt := range []struct{ name, plugin, open, list, want string }{
		{"saved playlist", "clouds", "Radio", "", "Clouds"},
		{"track in the list of another source", "clouds", "Radio", "Radio", "Clouds"},
		{"plugin with 2 sources", "music", "Radio", "", "Music"},
		{"list of the second source", "music", "Radio", "Video", "Video"},
		{"second source open", "music", "Video", "", "Video"},
		{"plugin that is not installed", "gone", "Radio", "", "Radio"},
		{"track without a plugin", "", "Radio", "Video", "Video"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newLayoutTestModel(80, 24)
			m.providers = sources
			m.provider = sources[slices.IndexFunc(sources, func(e provider.Entry) bool { return e.Name == tt.open })].Provider
			m.listening.queueSource = tt.list
			track := playlist.Track{Title: "Song", Path: "https://example.org/song", Stream: true}
			if tt.plugin != "" {
				track.ProviderMeta = map[string]string{"plugin.id": tt.plugin}
			}
			m.beginPlaybackTrack(track)
			if m.playingProvider != tt.want {
				t.Errorf("source = %q, want %q", m.playingProvider, tt.want)
			}
		})
	}
}
