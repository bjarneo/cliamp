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

// queuePage is a page of queue.list. Index and Revision are those of the
// queue.
type queuePage struct {
	page[trackInfo]
	Index    int    `json:"index"`
	Revision uint64 `json:"revision"`
}

func (e *env) queueTitles() []string {
	e.t.Helper()
	var list queuePage
	e.doInto("queue.list", map[string]any{"limit": 100}, &list)
	titles := make([]string, len(list.Items))
	for i, tr := range list.Items {
		titles[i] = tr.Title
	}
	return titles
}

func (e *env) playNext() []trackInfo {
	e.t.Helper()
	var list page[trackInfo]
	e.doInto("playnext.list", map[string]any{"limit": 100}, &list)
	if list.total() != len(list.Items) {
		e.t.Fatalf("playnext.list total %d, %d tracks", list.total(), len(list.Items))
	}
	return list.Items
}

func sameList(a, b []string) bool {
	return strings.Join(a, "|") == strings.Join(b, "|")
}

// TestQueueOperations edits the queue and the play-next order.
func TestQueueOperations(t *testing.T) {
	e := newEnv(t)
	lib := fx.library
	e.startDaemon(fx.libraryDir)
	if s := e.state(); s.Player.State != "stopped" || s.Queue.Length != 4 {
		t.Fatalf("start state = %s, want 4 stopped tracks", s)
	}

	t.Log("queue.list pages the queue")
	var list queuePage
	e.doInto("queue.list", map[string]any{"offset": 0, "limit": 3}, &list)
	if list.total() != 4 || list.NextOffset == nil || *list.NextOffset != 3 || len(list.Items) != 3 || list.Index != 0 {
		t.Fatalf("first page = %+v", list)
	}
	for i, tr := range list.Items {
		if tr.Index != i || tr.Title != lib[i].title || tr.Path != lib[i].path {
			t.Fatalf("track %d = %+v, want %s", i, tr, lib[i].title)
		}
	}
	e.doInto("queue.list", map[string]any{"offset": 3, "limit": 3}, &list)
	if list.NextOffset != nil || len(list.Items) != 1 || list.Items[0].Index != 3 || list.Offset != 3 {
		t.Fatalf("last page = %+v", list)
	}

	t.Log("cliamp queue add sends the absolute path of a relative file")
	copyFile(t, fx.stereo.path, filepath.Join(e.root, "rel", "Stereo.wav"))
	if out := e.ok("queue", "add", "rel/Stereo.wav"); !strings.Contains(out, "Added 1 track.") {
		t.Fatalf("queue add printed %q", out)
	}
	e.doInto("queue.list", map[string]any{"offset": 4, "limit": 1}, &list)
	if list.total() != 5 || list.Items[0].Path != filepath.Join(e.root, "rel", "Stereo.wav") {
		t.Fatalf("queued track = %+v", list)
	}
	if err := os.Mkdir(filepath.Join(e.root, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.fails("queue", "add", "rel/missing.wav")
	e.fails("queue", "add", "empty")
	if f := e.reject("queue.add", map[string]any{"paths": []string{"relative.wav"}}); f.Code != "invalid_params" {
		t.Fatalf("queue.add of a relative path error = %s, want invalid_params", f.Code)
	}
	if s := e.state(); s.Queue.Length != 5 {
		t.Fatalf("a failed queue add changed the queue: %s", s)
	}

	t.Log("queue.move moves a track, and a stale revision fails with conflict")
	rev := e.state().Queue.Revision
	e.do("queue.move", map[string]any{"from": 0, "to": 1, "if_revision": rev})
	want := []string{lib[1].title, lib[0].title, lib[2].title, lib[3].title, "Stereo"}
	if got := e.queueTitles(); !sameList(got, want) {
		t.Fatalf("order after move = %v, want %v", got, want)
	}
	if f := e.reject("queue.move", map[string]any{"from": 0, "to": 1, "if_revision": rev}); f.Code != "conflict" {
		t.Fatalf("stale move error = %s, want conflict", f.Code)
	}
	// A move to a far index shifts the tracks between the two indexes.
	e.do("queue.move", map[string]any{"from": 0, "to": 3})
	if got, moved := e.queueTitles(), []string{lib[0].title, lib[2].title, lib[3].title, lib[1].title, "Stereo"}; !sameList(got, moved) {
		t.Fatalf("order after a far move = %v, want %v", got, moved)
	}
	e.do("queue.move", map[string]any{"from": 3, "to": 0})
	if got := e.queueTitles(); !sameList(got, want) {
		t.Fatalf("order after the move back = %v, want %v", got, want)
	}
	e.ok("shuffle", "on")
	if f := e.reject("queue.move", map[string]any{"from": 0, "to": 1}); f.Code != "conflict" {
		t.Fatalf("move while shuffled error = %s, want conflict", f.Code)
	}
	e.ok("shuffle", "off")
	if f := e.reject("queue.move", map[string]any{"from": 0, "to": 9}); f.Code != "invalid_params" {
		t.Fatalf("move to a missing index error = %s, want invalid_params", f.Code)
	}

	t.Log("queue.remove removes one track")
	e.do("queue.remove", map[string]any{"index": 4})
	want = want[:4]
	if got := e.queueTitles(); !sameList(got, want) {
		t.Fatalf("order after remove = %v, want %v", got, want)
	}

	t.Log("queue.play plays a track of the queue")
	mark := e.sink.mark()
	e.do("queue.play", map[string]any{"index": 2})
	e.waitState("queue.play", func(s state) bool {
		return s.Player.State == "playing" && s.Queue.Index == 2 && s.title() == lib[2].title
	})
	e.sink.waitTone(t, mark, lib[2].freq, 5*time.Second)

	t.Log("playnext.add builds the play-next order, and next plays it first")
	e.do("playnext.add", map[string]any{"index": 0})
	e.do("playnext.add", map[string]any{"index": 3})
	next := e.playNext()
	if len(next) != 2 || next[0].Title != lib[1].title || next[1].Title != lib[3].title {
		t.Fatalf("play-next = %+v, want %s then %s", next, lib[1].title, lib[3].title)
	}
	if next[0].PlayNext != 1 || next[1].PlayNext != 2 || next[0].Index != 0 || next[1].Index != 3 {
		t.Fatalf("play-next positions = %+v, want 1 and 2 at queue indexes 0 and 3", next)
	}
	e.do("playnext.move", map[string]any{"from": 0, "to": 1})
	if next = e.playNext(); next[0].Title != lib[3].title {
		t.Fatalf("play-next after move = %+v", next)
	}
	e.do("playnext.remove", map[string]any{"index": 1})
	if next = e.playNext(); len(next) != 1 || next[0].Title != lib[3].title {
		t.Fatalf("play-next after remove = %+v", next)
	}
	mark = e.sink.mark()
	e.ok("next")
	e.waitState("next plays the play-next track", func(s state) bool { return s.title() == lib[3].title && s.Queue.PlayNext == 0 })
	e.sink.waitTone(t, mark, lib[3].freq, 5*time.Second)
	e.do("playnext.add", map[string]any{"index": 0})
	e.do("playnext.clear", nil)
	if next = e.playNext(); len(next) != 0 {
		t.Fatalf("play-next after clear = %+v", next)
	}

	t.Log("queue.add takes track objects, with play or next")
	mark = e.sink.mark()
	var added struct {
		Added int         `json:"added"`
		Index int         `json:"index"`
		Items []trackInfo `json:"items"`
		State state       `json:"state"`
	}
	e.doInto("queue.add", map[string]any{"tracks": []map[string]any{{"path": fx.stereo.path, "title": "Supplied"}}, "play": true}, &added)
	if added.Added != 1 || added.Index != 4 || len(added.Items) != 1 || added.Items[0].Title != "Supplied" || added.State.Queue.Length != 5 {
		t.Fatalf("queue.add with play = %+v", added)
	}
	e.waitState("queue.add with play", func(s state) bool { return s.Player.State == "playing" && s.title() == "Supplied" })
	e.sink.waitTone(t, mark, fx.stereo.freq, 5*time.Second)
	e.do("queue.add", map[string]any{"tracks": []map[string]any{{"path": lib[0].path, "title": "Queued object"}}, "next": true})
	if next = e.playNext(); len(next) != 1 || next[0].Title != "Queued object" {
		t.Fatalf("play-next after queue.add with next = %+v", next)
	}

	t.Log("queue.clear empties the queue")
	e.do("queue.clear", nil)
	s := e.waitState("clear", func(s state) bool { return s.Queue.Length == 0 })
	if s.Queue.PlayNext != 0 || s.Queue.Index != -1 || s.Player.State != "stopped" {
		t.Fatalf("state after clear = %s", s)
	}
	if f := e.reject("queue.play", map[string]any{"index": 0}); f.Code != "invalid_params" {
		t.Fatalf("queue.play on an empty queue error = %s, want invalid_params", f.Code)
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
	e.waitState("the end of the playlist", func(s state) bool { return s.Player.State == "stopped" })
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
	var viaIPC page[struct {
		Track    trackInfo `json:"track"`
		PlayedAt string    `json:"played_at"`
	}]
	e.doInto("history.list", map[string]any{"limit": 2}, &viaIPC)
	if len(viaIPC.Items) != 2 || viaIPC.Items[0].Track.Title != short[2].title || viaIPC.Items[0].PlayedAt == "" {
		t.Fatalf("history.list with limit 2 = %+v", viaIPC)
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
		if s.Queue.Index != 0 || s.Player.State != "playing" || s.Queue.Repeat != "one" {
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
		if s := e.state(); s.Player.State != "playing" || s.Queue.Repeat != "all" {
			t.Fatalf("after the wrap: %s", s)
		}
	})
	t.Run("shuffle flag", func(t *testing.T) {
		e := newEnv(t)
		e.startDaemon("--shuffle", fx.libraryDir)
		if s := e.state(); !s.Queue.Shuffle || s.Queue.Length != 4 {
			t.Fatalf("state = %s, want shuffle on", s)
		}
	})
}
