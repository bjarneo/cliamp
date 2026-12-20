package history

import (
	"math/bits"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

func TestMergeTrackMetaFillsUnknownDuration(t *testing.T) {
	stored := []int{-1}
	if bits.UintSize == 64 {
		over := int64(playlist.MaxDurationSecs) + 1
		stored = append(stored, int(over))
	}
	for _, d := range append(stored, 0) {
		prev := playlist.Track{Path: "a", DurationSecs: 200}
		got := mergeTrackMeta(prev, playlist.Track{Path: "a", DurationSecs: d})
		if got.DurationSecs != 200 {
			t.Errorf("stored %d: DurationSecs = %d, want 200", d, got.DurationSecs)
		}
	}
}
