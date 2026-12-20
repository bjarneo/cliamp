package model

import (
	"math/bits"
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
