package model

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/playlist"
)

func lyricsPlaybackModel(index int) (Model, *playbackFakeEngine) {
	eng := &playbackFakeEngine{playing: true, seekable: true, duration: 180 * time.Second, position: time.Second}
	p := playlist.New()
	p.Replace([]playlist.Track{
		{Artist: "Art", Title: "A", Path: "a.mp3", DurationSecs: 180},
		{Artist: "Art", Title: "B", Path: "b.mp3", DurationSecs: 180},
		{Artist: "Art", Title: "C", Path: "c.mp3", DurationSecs: 180},
	})
	p.SetIndex(index)
	m := Model{player: eng, playlist: p, seekStepLarge: 30 * time.Second}
	m.setPlaybackTrack(p.Tracks()[index])
	m.lyrics.visible = true
	m.lyrics.lines = []lyrics.Line{{Text: "one"}, {Text: "two"}}
	return m, eng
}

// The playback keys work while the lyrics overlay is open, and the overlay
// stays open.
func TestLyricsOverlayPlaybackKeys(t *testing.T) {
	tests := []struct {
		name  string
		key   tea.KeyPressMsg
		check func(t *testing.T, m *Model, eng *playbackFakeEngine)
	}{
		{"space pauses", tea.KeyPressMsg{Code: tea.KeySpace}, func(t *testing.T, _ *Model, eng *playbackFakeEngine) {
			if !eng.paused {
				t.Fatal("player not paused")
			}
		}},
		{"next with >", tea.KeyPressMsg{Text: ">"}, func(t *testing.T, m *Model, _ *playbackFakeEngine) { wantIndex(t, m, 2) }},
		{"next with .", tea.KeyPressMsg{Text: "."}, func(t *testing.T, m *Model, _ *playbackFakeEngine) { wantIndex(t, m, 2) }},
		{"previous with <", tea.KeyPressMsg{Text: "<"}, func(t *testing.T, m *Model, _ *playbackFakeEngine) { wantIndex(t, m, 0) }},
		{"previous with ,", tea.KeyPressMsg{Text: ","}, func(t *testing.T, m *Model, _ *playbackFakeEngine) { wantIndex(t, m, 0) }},
		{"seek left", tea.KeyPressMsg{Code: tea.KeyLeft}, func(t *testing.T, _ *Model, eng *playbackFakeEngine) { wantSeek(t, eng, -5*time.Second) }},
		{"seek right", tea.KeyPressMsg{Code: tea.KeyRight}, func(t *testing.T, _ *Model, eng *playbackFakeEngine) { wantSeek(t, eng, 5*time.Second) }},
		{"seek shift+left", tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift}, func(t *testing.T, _ *Model, eng *playbackFakeEngine) { wantSeek(t, eng, -30*time.Second) }},
		{"seek shift+right", tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift}, func(t *testing.T, _ *Model, eng *playbackFakeEngine) { wantSeek(t, eng, 30*time.Second) }},
		{"volume +", tea.KeyPressMsg{Text: "+"}, func(t *testing.T, _ *Model, eng *playbackFakeEngine) { wantVolume(t, eng, 1) }},
		{"volume =", tea.KeyPressMsg{Text: "="}, func(t *testing.T, _ *Model, eng *playbackFakeEngine) { wantVolume(t, eng, 1) }},
		{"volume -", tea.KeyPressMsg{Text: "-"}, func(t *testing.T, _ *Model, eng *playbackFakeEngine) { wantVolume(t, eng, -1) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, eng := lyricsPlaybackModel(1)
			m.handleLyricsKey(tt.key)
			if !m.lyrics.visible {
				t.Fatal("the lyrics overlay closed")
			}
			tt.check(t, &m, eng)
		})
	}
}

// After next or previous, the overlay shows the lyrics of the new track. The
// old lines go, the lookup names the new track and a late result for the old
// track is dropped.
func TestLyricsOverlayReloadsOnTrackChange(t *testing.T) {
	tests := []struct {
		name      string
		key       tea.KeyPressMsg
		wantIndex int
	}{
		{"next with >", tea.KeyPressMsg{Text: ">"}, 2},
		{"next with .", tea.KeyPressMsg{Text: "."}, 2},
		{"previous with <", tea.KeyPressMsg{Text: "<"}, 0},
		{"previous with ,", tea.KeyPressMsg{Text: ","}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := lyricsPlaybackModel(1)
			oldKey := lyricsLookupKey(m.playingTrack, "Art", "B")
			m.lyrics.query = oldKey
			m.lyrics.scroll = 1

			cmd := m.handleLyricsKey(tt.key)
			if cmd == nil {
				t.Fatal("no command to fetch the new lyrics")
			}
			wantIndex(t, &m, tt.wantIndex)
			newTrack := m.playlist.Tracks()[tt.wantIndex]
			wantKey := lyricsLookupKey(newTrack, "Art", newTrack.Title)
			if wantKey == oldKey {
				t.Fatal("test setup: old and new lookup keys are equal")
			}
			if !m.lyrics.visible || !m.lyrics.loading || m.lyrics.query != wantKey {
				t.Fatalf("lyrics state = %+v, want visible and loading for %q", m.lyrics, wantKey)
			}
			if len(m.lyrics.lines) != 0 || m.lyrics.err != nil || m.lyrics.scroll != 0 {
				t.Fatalf("old lyrics remain: %+v", m.lyrics)
			}

			// A late result for the old track changes nothing.
			late := lyricsLoadedMsg{lines: []lyrics.Line{{Text: "late"}}, query: oldKey, gen: m.requests.lyrics}
			updated, _ := m.Update(late)
			m = updated.(Model)
			if len(m.lyrics.lines) != 0 || !m.lyrics.loading {
				t.Fatalf("the old result was accepted: %+v", m.lyrics)
			}
			late.gen--
			late.query = wantKey
			updated, _ = m.Update(late)
			m = updated.(Model)
			if len(m.lyrics.lines) != 0 || !m.lyrics.loading {
				t.Fatalf("a result of an old request was accepted: %+v", m.lyrics)
			}

			// The result for the new track shows.
			updated, _ = m.Update(lyricsLoadedMsg{lines: []lyrics.Line{{Text: "new"}}, query: wantKey, gen: m.requests.lyrics})
			m = updated.(Model)
			if m.lyrics.loading || len(m.lyrics.lines) != 1 || m.lyrics.lines[0].Text != "new" {
				t.Fatalf("the new result is missing: %+v", m.lyrics)
			}
		})
	}
}

func wantIndex(t *testing.T, m *Model, want int) {
	t.Helper()
	if got := m.playlist.Index(); got != want {
		t.Fatalf("playlist index = %d, want %d", got, want)
	}
}

func wantSeek(t *testing.T, eng *playbackFakeEngine, want time.Duration) {
	t.Helper()
	if len(eng.seekCalls) != 1 || eng.seekCalls[0] != want {
		t.Fatalf("Seek calls = %v, want [%v]", eng.seekCalls, want)
	}
}

func wantVolume(t *testing.T, eng *playbackFakeEngine, want float64) {
	t.Helper()
	if eng.volume != want {
		t.Fatalf("volume = %v, want %v", eng.volume, want)
	}
}

// The keys of the overlay keep their job.
func TestLyricsOverlayOwnKeys(t *testing.T) {
	tests := []struct {
		name      string
		key       tea.KeyPressMsg
		wantOpen  bool
		wantState func(m *Model) bool
	}{
		{"esc closes", tea.KeyPressMsg{Code: tea.KeyEscape}, false, nil},
		{"y closes", tea.KeyPressMsg{Text: "y"}, false, nil},
		{"q closes", tea.KeyPressMsg{Text: "q"}, false, nil},
		{"down scrolls", tea.KeyPressMsg{Code: tea.KeyDown}, true, func(m *Model) bool { return m.lyrics.scroll == 1 }},
		{"j scrolls", tea.KeyPressMsg{Text: "j"}, true, func(m *Model) bool { return m.lyrics.scroll == 1 }},
		{"r retries", tea.KeyPressMsg{Text: "r"}, true, func(m *Model) bool {
			return m.lyrics.loading && m.lyrics.query == "Art\nB" && len(m.lyrics.lines) == 0
		}},
		{"[ moves the offset back", tea.KeyPressMsg{Text: "["}, true, func(m *Model) bool { return m.lyrics.offset == -250*time.Millisecond }},
		{"] moves the offset forward", tea.KeyPressMsg{Text: "]"}, true, func(m *Model) bool { return m.lyrics.offset == 250*time.Millisecond }},
		{"ctrl+x expands the view", tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}, true, func(m *Model) bool { return m.heightExpanded }},
		{"up stays at top", tea.KeyPressMsg{Code: tea.KeyUp}, true, func(m *Model) bool { return m.lyrics.scroll == 0 }},
		{"k stays at top", tea.KeyPressMsg{Text: "k"}, true, func(m *Model) bool { return m.lyrics.scroll == 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, eng := lyricsPlaybackModel(1)
			// Synced lines make the offset keys work and turn the scroll
			// keys off. The r key needs no lines.
			switch tt.name {
			case "r retries":
				m.lyrics.lines = nil
			case "[ moves the offset back", "] moves the offset forward":
				m.lyrics.lines = []lyrics.Line{{Start: time.Second, Text: "one"}, {Start: 2 * time.Second, Text: "two"}}
			}
			m.handleLyricsKey(tt.key)
			if m.lyrics.visible != tt.wantOpen {
				t.Fatalf("overlay open = %v, want %v", m.lyrics.visible, tt.wantOpen)
			}
			if tt.wantState != nil && !tt.wantState(&m) {
				t.Fatalf("unexpected lyrics state: %+v", m.lyrics)
			}
			if eng.paused || len(eng.seekCalls) != 0 || m.playlist.Index() != 1 {
				t.Fatal("an overlay key changed playback")
			}
		})
	}
}

// The help bar of the lyrics overlay lists the playback keys after its own
// keys. A key that does not fit is dropped, and no lyrics key is lost.
func TestLyricsHelpBarText(t *testing.T) {
	synced := []lyrics.Line{{Start: time.Second, Text: "one"}}
	tests := []struct {
		name  string
		width int
		lines []lyrics.Line
		want  string
	}{
		{"plain 80", 80, nil, "Esc Close  r Retry  Ctrl+K Help  Space Pause  > . Next  < , Prev  + - Vol"},
		{"synced 80", 80, synced, "Esc Close  Ctrl+K Help  [ ] Sync offset (−/+250 ms)  Space Pause  > . Next"},
		{"plain 120", 120, nil, "Esc Close   r Retry   Ctrl+K Help   Space Pause   > . Next   < , Prev   Left Right Seek   + - Vol"},
		{"synced 120", 120, synced, "Esc Close   Ctrl+K Help   [ ] Sync offset (−/+250 ms)   Space Pause   > . Next   < , Prev   Left Right Seek   + - Vol"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := lyricsPlaybackModel(1)
			m.width = tt.width
			m.lyrics.lines = tt.lines
			if got := ansi.Strip(m.commandHelp(commandModeLyrics)); got != tt.want {
				t.Fatalf("help bar = %q, want %q", got, tt.want)
			}
		})
	}
}
