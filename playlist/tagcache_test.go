package playlist

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func taggedWAV(title string) []byte {
	format := riffChunk("fmt ", make([]byte, 16))
	full := infoList("INFO", "INAM", title)
	return wavFile(format, full)
}

func TestTagCachePersistsAndInvalidates(t *testing.T) {
	store := filepath.Join(t.TempDir(), "tags.json")
	ConfigureTagCache(store)
	t.Cleanup(func() { ConfigureTagCache("") })
	path := filepath.Join(t.TempDir(), "song.wav")

	first := taggedWAV("Song One")
	second := taggedWAV("Song Two")
	if len(first) != len(second) {
		t.Fatal("test titles must have the same length")
	}
	if err := os.WriteFile(path, first, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := TrackFromPath(path).Title; got != "Song One" {
		t.Fatalf("first title = %q, want Song One", got)
	}
	FlushTagCache()
	if _, err := os.Stat(store); err != nil {
		t.Fatalf("tag cache store: %v", err)
	}

	// Same size and mtime with an edited file is a cache hit after a reload.
	if err := os.WriteFile(path, second, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	ConfigureTagCache(store)
	if got := TrackFromPath(path).Title; got != "Song One" {
		t.Fatalf("cached title = %q, want the persisted Song One", got)
	}

	// A new mtime invalidates the entry and reads the file again.
	later := info.ModTime().Add(time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if got := TrackFromPath(path).Title; got != "Song Two" {
		t.Fatalf("changed title = %q, want Song Two", got)
	}
}
