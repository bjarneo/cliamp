package model

import (
	"math/bits"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

// hugeSecs returns a length above playlist.MaxDurationSecs. It skips the test
// when int is too small to hold one.
func hugeSecs(t *testing.T) int {
	t.Helper()
	if bits.UintSize < 64 {
		t.Skip("int is too small for a length above the bound")
	}
	v := int64(playlist.MaxDurationSecs) + 1
	return int(v)
}

func TestLengthAboveBoundIsUnknown(t *testing.T) {
	huge := hugeSecs(t)
	known := playlist.Track{Path: "/a.mp3", Title: "A"}
	over := playlist.Track{Path: "/a.mp3", Title: "A", DurationSecs: huge}

	t.Run("clock text", func(t *testing.T) {
		m := newColumnTestModel(100, 30)
		a := (&m).trackLine(over, trackRow{})
		b := (&m).trackLine(known, trackRow{})
		if a != b {
			t.Fatalf("row with huge length = %q, want %q", a, b)
		}
	})
	t.Run("probed length in clock text", func(t *testing.T) {
		m := newColumnTestModel(100, 30)
		m.listening.lengths = map[string]int{"/a.mp3": huge}
		plain := newColumnTestModel(100, 30)
		if a, b := (&m).trackLine(known, trackRow{}), (&plain).trackLine(known, trackRow{}); a != b {
			t.Fatalf("row with huge probe = %q, want %q", a, b)
		}
	})
	t.Run("metadata", func(t *testing.T) {
		m := keybindingTestModel()
		m.playlist.Add(over)
		for _, f := range m.metadataFields() {
			if f.label == "Length" {
				t.Fatalf("metadata has a length: %v", f)
			}
		}
	})
	t.Run("ipc", func(t *testing.T) {
		if got := ipcTrack(over, 0, 0, false).Duration; got != 0 {
			t.Fatalf("ipc duration = %d, want 0", got)
		}
		if got := ipcTrack(playlist.Track{DurationSecs: 90}, 0, 0, false).Duration; got != 90 {
			t.Fatalf("ipc duration = %d, want 90", got)
		}
	})
	t.Run("media controls", func(t *testing.T) {
		if got := pluginTrack(over).Duration; got != 0 {
			t.Fatalf("plugin duration = %d, want 0", got)
		}
	})
	t.Run("guard", func(t *testing.T) {
		data := trackEventData(over, 90*time.Second)
		if got := data["duration"]; got != 90 {
			t.Fatalf("event duration = %v, want 90", got)
		}
	})
	t.Run("readout", func(t *testing.T) {
		m := newColumnTestModel(100, 30)
		a, _ := m.playbackReadout(over)
		b, _ := m.playbackReadout(known)
		if a != b {
			t.Fatalf("readout = %q, want %q", a, b)
		}
	})
}

func TestSavedRowOrderFillsUnknownDuration(t *testing.T) {
	stored := []int{-1, 0}
	if bits.UintSize == 64 {
		over := int64(playlist.MaxDurationSecs) + 1
		stored = append(stored, int(over))
	}
	for _, d := range stored {
		saved := []playlist.Track{{Path: "a", DurationSecs: d}}
		order := []playlist.Track{{Path: "a", DurationSecs: 90}}
		savedRowOrder(saved, order, pathRowsOf(order))
		if saved[0].DurationSecs != 90 {
			t.Errorf("stored %d: DurationSecs = %d, want 90", d, saved[0].DurationSecs)
		}
	}
}

func TestTrackEventDataRuntimeLength(t *testing.T) {
	track := playlist.Track{Path: "/a.mp3", Title: "A"}
	over := playlist.MaxDurationSecs*time.Second + 1
	for _, tt := range []struct {
		name string
		dur  time.Duration
		want any
	}{
		{"valid", 90 * time.Second, 90},
		{"zero", 0, 0},
		{"negative", -time.Second, 0},
		{"above bound", over, 0},
		{"largest", time.Duration(1<<63 - 1), 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := trackEventData(track, tt.dur)["duration"]; got != tt.want {
				t.Fatalf("duration = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRuntimeLengthAboveBoundIsUnknown(t *testing.T) {
	over := playlist.MaxDurationSecs*time.Second + 1
	t.Run("clock text", func(t *testing.T) {
		track := playlist.Track{Path: "/a.mp3", Title: "A"}
		m := newColumnTestModel(100, 30)
		m.cachedDur = over
		a := (&m).trackLine(track, trackRow{playing: true})
		m.cachedDur = 0
		b := (&m).trackLine(track, trackRow{playing: true})
		if a != b {
			t.Fatalf("clock text = %q, want %q", a, b)
		}
		m.cachedDur = 90 * time.Second
		if c := (&m).trackLine(track, trackRow{playing: true}); c == b {
			t.Fatalf("a valid length does not show: %q", c)
		}
	})
	t.Run("playback state", func(t *testing.T) {
		engine := &playbackFakeEngine{playing: true, seekable: true, duration: over}
		pl := playlist.New()
		pl.Add(playlist.Track{Path: "/a.mp3", Title: "A"})
		pl.SetIndex(0)
		m := Model{player: engine, playlist: pl}
		if _, state := m.playbackState(); state.Track.Duration != 0 {
			t.Fatalf("duration = %v, want 0", state.Track.Duration)
		}
		engine.duration = 90 * time.Second
		m.clockFresh = false
		if _, state := m.playbackState(); state.Track.Duration != 90*time.Second {
			t.Fatalf("duration = %v, want 1m30s", state.Track.Duration)
		}
	})
}

func TestRuntimeLengthBoundInCompares(t *testing.T) {
	atBound := playlist.MaxDurationSecs * time.Second
	over := atBound + time.Millisecond
	t.Run("stored length stays", func(t *testing.T) {
		track := playlist.Track{Path: "/a.mp3", Title: "A", DurationSecs: 90}
		m := newColumnTestModel(100, 30)
		m.cachedDur = 0
		want := (&m).trackLine(track, trackRow{playing: true})
		m.cachedDur = over
		if got := (&m).trackLine(track, trackRow{playing: true}); got != want {
			t.Fatalf("row = %q, want %q", got, want)
		}
	})
	t.Run("streaming bar", func(t *testing.T) {
		m := newColumnTestModel(100, 30)
		engine := m.player.(*playbackFakeEngine)
		engine.playing = true
		engine.seekable = false
		m.layout.panelWidth = 40
		m.cachedDur = 0
		want := m.renderProgressBar()
		if !strings.Contains(want, "STREAMING") {
			t.Fatalf("bar = %q, want STREAMING", want)
		}
		m.cachedDur = over
		if got := m.renderProgressBar(); got != want {
			t.Fatalf("bar = %q, want %q", got, want)
		}
	})
	t.Run("render cache key", func(t *testing.T) {
		m := newColumnTestModel(100, 30)
		m.playlist.Replace([]playlist.Track{{Path: "/a.mp3", Title: "A"}})
		m.playlistCache = &playlistRenderCache{}
		key := func(d time.Duration) playlistCacheKey {
			m.cachedDur = d
			m.playlistCache.valid = false
			m.renderPlaylist()
			return m.playlistCache.key
		}
		if key(atBound) == key(over) {
			t.Fatal("cache key does not change across the bound")
		}
	})
	t.Run("ipc fingerprint", func(t *testing.T) {
		m := newColumnTestModel(100, 30)
		m.clockFresh = true
		m.cachedDur = atBound
		a := m.runtimeFingerprint()
		m.cachedDur = over
		b := m.runtimeFingerprint()
		if !playbackFingerprintChanged(a, b) {
			t.Fatal("fingerprint does not change across the bound")
		}
	})
}
