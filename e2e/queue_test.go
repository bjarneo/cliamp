//go:build linux

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type trackPage struct {
	Total      int         `json:"total"`
	HasMore    bool        `json:"has_more"`
	NextOffset int         `json:"next_offset"`
	Tracks     []trackInfo `json:"tracks"`
}

func (e *env) queueTitles() []string {
	e.t.Helper()
	var page trackPage
	e.doInto("queue.list", map[string]any{"limit": 100}, &page)
	titles := make([]string, len(page.Tracks))
	for i, tr := range page.Tracks {
		titles[i] = tr.Title
	}
	return titles
}

func (e *env) playNext() []trackInfo {
	e.t.Helper()
	var page trackPage
	e.doInto("playnext.list", map[string]any{"limit": 100}, &page)
	if page.Total != len(page.Tracks) {
		e.t.Fatalf("playnext.list total %d, %d tracks", page.Total, len(page.Tracks))
	}
	return page.Tracks
}

func sameList(a, b []string) bool {
	return strings.Join(a, "|") == strings.Join(b, "|")
}

// TestQueueOperations edits the live playlist and the play-next list.
func TestQueueOperations(t *testing.T) {
	e := newEnv(t)
	lib := fx.library
	e.startDaemon(fx.libraryDir)
	if s := e.state(); s.State != "stopped" || s.Total != 4 {
		t.Fatalf("start snapshot = %s, want 4 stopped tracks", s)
	}

	t.Log("queue.list pages the live playlist")
	var page trackPage
	e.doInto("queue.list", map[string]any{"offset": 0, "limit": 3}, &page)
	if page.Total != 4 || !page.HasMore || page.NextOffset != 3 || len(page.Tracks) != 3 {
		t.Fatalf("first page = %+v", page)
	}
	for i, tr := range page.Tracks {
		if tr.Index != i || tr.Title != lib[i].title || tr.Path != lib[i].path {
			t.Fatalf("track %d = %+v, want %s", i, tr, lib[i].title)
		}
	}
	e.doInto("queue.list", map[string]any{"offset": 3, "limit": 3}, &page)
	if page.HasMore || len(page.Tracks) != 1 || page.Tracks[0].Index != 3 {
		t.Fatalf("last page = %+v", page)
	}

	t.Log("cliamp queue sends the absolute path of a relative file")
	copyFile(t, fx.stereo.path, filepath.Join(e.root, "rel", "Stereo.wav"))
	e.ok("queue", "rel/Stereo.wav")
	e.doInto("queue.list", map[string]any{"offset": 4, "limit": 1}, &page)
	if page.Total != 5 || page.Tracks[0].Path != filepath.Join(e.root, "rel", "Stereo.wav") {
		t.Fatalf("queued track = %+v", page)
	}
	e.fails("queue", "rel/missing.wav")
	e.fails("queue", "rel")
	if s := e.state(); s.Total != 5 {
		t.Fatalf("a failed queue changed the playlist: %s", s)
	}

	t.Log("queue.move swaps tracks, and a stale revision fails with conflict")
	rev := e.state().PlaylistRevision
	e.do("queue.move", map[string]any{"index": 0, "to": 1, "if_revision": rev})
	want := []string{lib[1].title, lib[0].title, lib[2].title, lib[3].title, "Stereo"}
	if got := e.queueTitles(); !sameList(got, want) {
		t.Fatalf("order after move = %v, want %v", got, want)
	}
	if code := e.reject("queue.move", map[string]any{"index": 0, "to": 1, "if_revision": rev}); code != "conflict" {
		t.Fatalf("stale move error = %q, want conflict", code)
	}
	e.ok("shuffle", "on")
	if code := e.reject("queue.move", map[string]any{"index": 0, "to": 1}); code != "conflict" {
		t.Fatalf("move while shuffled error = %q, want conflict", code)
	}
	e.ok("shuffle", "off")
	if code := e.reject("queue.move", map[string]any{"index": 0, "to": 9}); code == "" {
		t.Fatal("move to a missing index succeeded")
	}

	t.Log("queue.remove removes one track")
	e.do("queue.remove", map[string]any{"index": 4})
	want = want[:4]
	if got := e.queueTitles(); !sameList(got, want) {
		t.Fatalf("order after remove = %v, want %v", got, want)
	}

	t.Log("queue.play plays a track of the live playlist")
	mark := e.sink.mark()
	e.do("queue.play", map[string]any{"index": 2})
	e.waitState("queue.play", func(s snapshot) bool { return s.State == "playing" && s.Index == 2 && s.title() == lib[2].title })
	e.sink.waitTone(t, mark, lib[2].freq, 5*time.Second)

	t.Log("queue.enqueue builds the play-next list, and next plays it first")
	e.do("queue.enqueue", map[string]any{"index": 0})
	e.do("queue.enqueue", map[string]any{"index": 3})
	next := e.playNext()
	if len(next) != 2 || next[0].Title != lib[1].title || next[1].Title != lib[3].title {
		t.Fatalf("play-next = %+v, want %s then %s", next, lib[1].title, lib[3].title)
	}
	if next[0].QueuePosition != 1 || next[1].QueuePosition != 2 {
		t.Fatalf("queue positions = %d, %d, want 1, 2", next[0].QueuePosition, next[1].QueuePosition)
	}
	e.do("playnext.move", map[string]any{"index": 0, "to": 1})
	if next = e.playNext(); next[0].Title != lib[3].title {
		t.Fatalf("play-next after move = %+v", next)
	}
	e.do("playnext.remove", map[string]any{"index": 1})
	if next = e.playNext(); len(next) != 1 || next[0].Title != lib[3].title {
		t.Fatalf("play-next after remove = %+v", next)
	}
	mark = e.sink.mark()
	e.ok("next")
	e.waitState("next plays the play-next track", func(s snapshot) bool { return s.title() == lib[3].title && s.PlayNextTotal == 0 })
	e.sink.waitTone(t, mark, lib[3].freq, 5*time.Second)
	e.do("queue.enqueue", map[string]any{"index": 0})
	e.do("playnext.clear", nil)
	if next = e.playNext(); len(next) != 0 {
		t.Fatalf("play-next after clear = %+v", next)
	}

	t.Log("track.play and track.queue take a track object")
	mark = e.sink.mark()
	e.do("track.play", map[string]any{"track": map[string]any{"path": fx.stereo.path, "title": "Supplied"}})
	e.waitState("track.play", func(s snapshot) bool { return s.State == "playing" && s.title() == "Supplied" })
	e.sink.waitTone(t, mark, fx.stereo.freq, 5*time.Second)
	e.do("track.queue", map[string]any{"track": map[string]any{"path": lib[0].path, "title": "Queued object"}})
	if next = e.playNext(); len(next) != 1 || next[0].Title != "Queued object" {
		t.Fatalf("play-next after track.queue = %+v", next)
	}

	t.Log("queue.clear empties the live playlist")
	e.do("queue.clear", nil)
	s := e.waitState("clear", func(s snapshot) bool { return s.Total == 0 })
	if s.PlayNextTotal != 0 || s.Index != -1 {
		t.Fatalf("snapshot after clear = %s", s)
	}
	if code := e.reject("queue.play", map[string]any{"index": 0}); code == "" {
		t.Fatal("queue.play on an empty playlist succeeded")
	}
}

// TestAutoAdvanceGapless plays 3 short tracks to the end. Each track starts
// after the previous one with no silence between them, playback stops after
// the last one, and the history lists the 3 tracks.
func TestAutoAdvanceGapless(t *testing.T) {
	e := newEnv(t)
	short := fx.short
	e.startDaemon("--auto-play", fx.shortDir)
	first := e.sink.waitTone(t, 0, short[0].freq, 10*time.Second)
	second := e.sink.waitTone(t, first, short[1].freq, 10*time.Second)
	third := e.sink.waitTone(t, second, short[2].freq, 10*time.Second)
	e.waitState("the end of the playlist", func(s snapshot) bool { return s.State == "stopped" })
	e.sink.waitQuiet(t, 5*time.Second)

	// The output of the 3 tracks must have no silent window between the
	// start of the first and the end of the last.
	ws := e.sink.since(first)
	end := third - first
	for i := end; i < len(ws) && ws[i].tone(short[2].freq); i++ {
		end = i
	}
	for i, w := range ws[:end] {
		if w.silent() {
			t.Fatalf("silent window %d of %d between the tracks: %v", i, end, ws[max(0, i-2):min(len(ws), i+3)])
		}
	}
	if secs := float64(end) * windowFrames / sampleRate; secs < 6.5 || secs > 8.5 {
		t.Errorf("3 tracks of 2.5 s played for %.1f s", secs)
	}

	t.Log("history lists each track that started")
	var history []struct {
		Title string `json:"title"`
		Path  string `json:"path"`
	}
	out := e.ok("history", "--json")
	if err := json.Unmarshal([]byte(out), &history); err != nil {
		t.Fatalf("history --json: %v: %s", err, out)
	}
	var got []string
	for _, h := range history {
		got = append(got, h.Title)
	}
	if want := []string{short[2].title, short[1].title, short[0].title}; !sameList(got, want) {
		t.Fatalf("history = %v, want %v (newest first)", got, want)
	}
	var viaIPC struct {
		History []struct {
			Track trackInfo `json:"track"`
		} `json:"history"`
	}
	e.doInto("history", map[string]any{"limit": 2}, &viaIPC)
	if len(viaIPC.History) != 2 || viaIPC.History[0].Track.Title != short[2].title {
		t.Fatalf("IPC history with limit 2 = %+v", viaIPC)
	}
	if out := e.ok("history", "--limit", "1"); !strings.Contains(out, "1. "+short[2].title) || strings.Contains(out, "2. ") {
		t.Errorf("history --limit 1:\n%s", out)
	}
	e.ok("history", "clear")
	if out := e.ok("history", "--json"); strings.TrimSpace(out) != "[]" {
		t.Fatalf("history after clear = %s", out)
	}
	if _, err := os.Stat(filepath.Join(e.config, "history.toml")); err == nil {
		if body := e.readFile("history.toml"); strings.Contains(body, short[0].path) {
			t.Fatalf("history.toml keeps entries after clear:\n%s", body)
		}
	}
}

// TestRepeatModes checks repeat one, repeat all and the shuffle flag.
func TestRepeatModes(t *testing.T) {
	short := fx.short
	t.Run("one", func(t *testing.T) {
		e := newEnv(t)
		e.startDaemon("--auto-play", "--repeat", "one", fx.shortDir)
		first := e.sink.waitTone(t, 0, short[0].freq, 10*time.Second)
		// Two loops of the first track.
		time.Sleep(5500 * time.Millisecond)
		s := e.state()
		if s.Index != 0 || s.State != "playing" || s.Repeat != "One" {
			t.Fatalf("after 2 loops: %s", s)
		}
		for i, w := range e.sink.since(first) {
			if w.audible() && !w.tone(short[0].freq) && w.freq > short[1].freq*0.95 {
				t.Fatalf("window %d plays another track: %v", i, w)
			}
		}
	})
	t.Run("all", func(t *testing.T) {
		e := newEnv(t)
		e.startDaemon("--auto-play", "--repeat", "all", fx.shortDir)
		i := e.sink.waitTone(t, 0, short[0].freq, 10*time.Second)
		i = e.sink.waitTone(t, i, short[2].freq, 10*time.Second)
		e.sink.waitTone(t, i, short[0].freq, 10*time.Second)
		if s := e.state(); s.State != "playing" || s.Repeat != "All" {
			t.Fatalf("after the wrap: %s", s)
		}
	})
	t.Run("shuffle flag", func(t *testing.T) {
		e := newEnv(t)
		e.startDaemon("--shuffle", fx.libraryDir)
		if s := e.state(); !s.Shuffle || s.Total != 4 {
			t.Fatalf("snapshot = %s, want shuffle on", s)
		}
	})
}
