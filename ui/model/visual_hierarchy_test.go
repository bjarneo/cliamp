package model

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/provider"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

func TestNowPlayingKeepsMetadataAndTransportSeparate(t *testing.T) {
	m := newLayoutTestModel(56, 16)
	m.playlist.Replace([]playlist.Track{{Artist: "North Shore", Title: "Signals", Album: "Quiet Hours", Year: 2024, DurationSecs: 258}})
	m.cachedPos = 102 * time.Second
	m.player.(*playbackFakeEngine).playing = true
	first, second := m.nowPlayingRows()
	if text := ansi.Strip(first); !strings.HasPrefix(text, "♫ North Shore · Signals") || !strings.HasSuffix(text, "▶ Playing") {
		t.Fatalf("unexpected title and status: %q", text)
	}
	if text := ansi.Strip(second); !strings.HasPrefix(text, "  Quiet Hours · 2024") || !strings.HasSuffix(text, "01:42 / 04:18") {
		t.Fatalf("unexpected album and clock: %q", text)
	}
	for _, line := range []string{first, second} {
		if ansi.StringWidth(line) != m.layout.panelWidth {
			t.Fatalf("transport does not line up: %q", line)
		}
	}
}

func TestSelectionAndPlaybackStayDistinctAcrossThemes(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	t.Cleanup(func() { applyThemeAll(theme.Default()) })
	m := newLayoutTestModel(40, 10)
	m.playlist.Replace([]playlist.Track{
		{Title: "First", DurationSecs: 241},
		{Title: "夜の音楽", Artist: strings.Repeat("Long name ", 8), DurationSecs: 181},
	})
	m.playlist.Queue(1)
	m.plCursor = 1
	m.player.(*playbackFakeEngine).playing = true
	m.playlistCache = &playlistRenderCache{}
	for _, palette := range append(theme.LoadAll(), theme.Default()) {
		applyThemeAll(palette)
		lines := strings.Split(m.renderPlaylist(), "\n")
		first, second := ansi.Strip(lines[0]), ansi.Strip(lines[1])
		if !strings.HasPrefix(first, " ▶") || !strings.HasPrefix(second, "▸ Q1") || !strings.Contains(second, "夜の音楽") {
			t.Fatalf("%s: markers or title missing: %q, %q", palette.Name, first, second)
		}
		if !strings.HasSuffix(second, "3:01") || ansi.StringWidth(second) != m.layout.panelWidth {
			t.Fatalf("%s: duration moved: %q", palette.Name, second)
		}
		if strings.Contains(lines[0], "48;2;") || strings.Contains(lines[1], "48;2;") != (palette.BG != "") {
			t.Fatalf("%s: selection background does not follow theme: %q", palette.Name, lines)
		}
	}
	m.player.(*playbackFakeEngine).paused = true
	if !strings.HasPrefix(ansi.Strip(m.renderPlaylist()), " ⏸") {
		t.Fatal("the cached playlist still shows a play marker after pause")
	}
}

func TestSpectrumPauseAndStop(t *testing.T) {
	m := newLayoutTestModel(80, 24)
	m.spectrumCache = &spectrumFrame{}
	p := m.player.(*playbackFakeEngine)
	baseline := m.renderSpectrum()
	if !strings.Contains(baseline, "▁") || m.vis.Frame() != 0 {
		t.Fatal("the stopped spectrum needs a static baseline")
	}
	p.playing = true
	m.vis.SetBands([]float64{1, .5, .3, .7, .1, .8, .6, .4, .9, .2})
	live := m.renderSpectrum()
	p.paused = true
	m.vis.SetBands(make([]float64, ui.DefaultSpectrumBands))
	paused := m.renderSpectrum()
	if paused == live || ansi.Strip(paused) != ansi.Strip(live) || !strings.Contains(paused, "█") {
		t.Fatal("pause must retain the spectrum at reduced brightness")
	}
	m.width, m.height = 56, 16
	m.recomputeLayout()
	small := m.renderSpectrum()
	if !strings.Contains(small, "█") || strings.Count(small, "\n")+1 != m.vis.Rows {
		t.Fatalf("paused spectrum lost its bars after resize: %q", small)
	}
	for line := range strings.SplitSeq(small, "\n") {
		if ansi.StringWidth(line) != m.vis.Cols {
			t.Fatalf("paused row width after resize: %q", line)
		}
	}
	m.width, m.height = 80, 24
	m.recomputeLayout()
	if got := m.renderSpectrum(); got != paused {
		t.Fatal("resize lost the original paused frame")
	}
	p.playing, p.paused = false, false
	if got := m.renderSpectrum(); got != baseline {
		t.Fatal("stop retained the previous track's spectrum")
	}
}

func TestPlaylistStateMarkersStayVisibleWithoutColor(t *testing.T) {
	p := playlist.New()
	p.Add(
		playlist.Track{Path: "/playing.mp3", Title: "Playing"},
		playlist.Track{Title: "Unavailable", Unplayable: true},
	)
	p.Queue(0)
	fake := &playbackFakeEngine{playing: true}
	m := Model{
		layout:    frameLayout{panelWidth: 80},
		player:    fake,
		playlist:  p,
		focus:     focusPlaylist,
		plCursor:  0,
		plVisible: 2,
		favSet:    map[string]struct{}{"/playing.mp3": {}},
	}

	plain := ansi.Strip(m.renderPlaylist())
	if !strings.Contains(plain, "▸▶Q1"+favHeart) {
		t.Fatalf("playlist markers = %q, want cursor, playback, queue, and favorite columns", plain)
	}
	if !strings.Contains(plain, "!") {
		t.Fatalf("playlist markers = %q, want unavailable marker", plain)
	}

	m.playbackDetached = true
	plain = ansi.Strip(m.renderPlaylist())
	if strings.Contains(plain, "▶") {
		t.Fatalf("detached playlist markers = %q, must not show playback marker", plain)
	}
}

func TestPlaylistShowsKnownTrackDuration(t *testing.T) {
	p := playlist.New()
	p.Add(playlist.Track{Title: "Timed", DurationSecs: 222})
	m := Model{
		layout:    frameLayout{panelWidth: 80},
		player:    &playbackFakeEngine{},
		playlist:  p,
		focus:     focusPlaylist,
		plVisible: 1,
	}

	plain := ansi.Strip(m.renderPlaylist())
	if !strings.Contains(plain, "3:42") {
		t.Fatalf("playlist row = %q, want right-aligned duration", plain)
	}
}

func TestNonSeekableStreamUsesLiveTime(t *testing.T) {
	fake := &playbackFakeEngine{}
	p := playlist.New()
	p.Add(playlist.Track{Title: "Station", Stream: true})
	m := Model{
		player:    fake,
		playlist:  p,
		cachedPos: 65 * time.Second,
	}

	if plain := ansi.Strip(m.renderTimeStatus()); !strings.Contains(plain, "01:05 / LIVE") {
		t.Fatalf("stream time = %q, want elapsed LIVE time", plain)
	}
}

func TestProviderIndicatorProgressivelyShowsNeighbors(t *testing.T) {
	m := Model{
		providers:   []provider.Entry{{Name: "Radio"}, {Name: "Spotify"}, {Name: "Local"}},
		provPillIdx: 1,
	}

	m.layout.panelWidth = 80
	if plain := ansi.Strip(m.renderProviderPill()); !strings.Contains(plain, "SRC   Spotify") || !strings.HasSuffix(plain, "2/3") || strings.Contains(plain, "Radio") {
		t.Fatalf("compact source indicator = %q, want current provider only", plain)
	}

	m.layout.panelWidth = 120
	if plain := ansi.Strip(m.renderProviderPill()); !strings.Contains(plain, "Radio") || !strings.Contains(plain, "Local") {
		t.Fatalf("wide source indicator = %q, want neighboring providers", plain)
	}
}
