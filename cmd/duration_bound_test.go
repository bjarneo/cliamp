package cmd

import (
	"bytes"
	"math/bits"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/history"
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

func TestExportUnknownLengthAboveBound(t *testing.T) {
	huge := hugeSecs(t)
	for _, tt := range []struct {
		name  string
		write func(*bytes.Buffer, []playlist.Track) error
		want  string
	}{
		{"m3u", func(b *bytes.Buffer, tr []playlist.Track) error { return writeM3U(b, tr) }, "#EXTINF:-1,"},
		{"pls", func(b *bytes.Buffer, tr []playlist.Track) error { return writePLS(b, tr) }, "Length1=-1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := tt.write(&buf, []playlist.Track{{Path: "/a.mp3", Title: "A", DurationSecs: huge}}); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(buf.String(), tt.want) {
				t.Fatalf("output = %q, want %q", buf.String(), tt.want)
			}
		})
	}
}

func TestHistoryJSONOmitsLengthAboveBound(t *testing.T) {
	huge := hugeSecs(t)
	e := history.Entry{Track: playlist.Track{Path: "/a.mp3", Title: "A", DurationSecs: huge}, PlayedAt: time.Unix(0, 0)}
	var buf bytes.Buffer
	if err := writeHistory(&buf, []history.Entry{e}, true, time.Unix(60, 0)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "duration_secs") {
		t.Fatalf("output has a length: %s", buf.String())
	}
}

func TestParseProbeDurationBound(t *testing.T) {
	for in, want := range map[string]int{"12.5": 12, "2147483647": 2147483647, "2147483648": 0, "1e30": 0, "Inf": 0, "NaN": 0, "-1": 0} {
		if got := parseProbeDuration([]byte(in)); got != want {
			t.Errorf("parseProbeDuration(%q) = %d, want %d", in, got, want)
		}
	}
}
