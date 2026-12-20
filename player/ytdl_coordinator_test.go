package player

import (
	"errors"
	"strings"
	"testing"
)

func TestYTDLCoordinator(t *testing.T) {
	var c ytdlCoordinator

	if c.matches("https://youtube.com/watch?v=abc") {
		t.Fatal("matches() = true with no matcher registered")
	}
	c.setMatcher(func(u string) bool { return strings.Contains(u, "youtube.com") })
	if !c.matches("https://youtube.com/watch?v=abc") {
		t.Fatal("matches() = false for matching URL")
	}
	if c.matches("https://example.com/song.mp3") {
		t.Fatal("matches() = true for non-matching URL")
	}

	before := c.seekGeneration()
	after := c.cancelSeek()
	if after != before+1 || c.seekGeneration() != after {
		t.Fatalf("seekGeneration() = %d after cancelSeek() = %d (before %d)", c.seekGeneration(), after, before)
	}

	page := "https://youtube.com/watch?v=abc"
	if c.directFailedFor(page) {
		t.Fatal("directFailedFor() = true before any failure")
	}

	// Pipelines without ytdlMedia or without a stream error are ignored.
	c.noteDirectFailure(nil)
	c.noteDirectFailure(&trackPipeline{path: page, decoder: &errTestStream{}})
	c.noteDirectFailure(&trackPipeline{path: page, decoder: &errTestStream{}, ytdlMedia: &ytdlMedia{}})
	if c.directFailedFor(page) {
		t.Fatal("directFailedFor() = true for non-failing pipeline")
	}

	failing := &errTestStream{err: errors.New("connection reset")}
	c.noteDirectFailure(&trackPipeline{path: page, decoder: failing, ytdlMedia: &ytdlMedia{}})
	if !c.directFailedFor(page) {
		t.Fatal("directFailedFor() = false after direct media stream error")
	}
	if c.directFailedFor("https://youtube.com/watch?v=other") {
		t.Fatal("directFailedFor() = true for unrelated page")
	}
}

type errTestStream struct{ err error }

func (*errTestStream) Stream([][2]float64) (int, bool) { return 0, false }
func (e *errTestStream) Err() error                    { return e.err }
func (*errTestStream) Len() int                        { return 0 }
func (*errTestStream) Position() int                   { return 0 }
func (*errTestStream) Seek(int) error                  { return nil }
func (*errTestStream) Close() error                    { return nil }
