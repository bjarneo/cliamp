package local

import (
	"os"
	"slices"
	"testing"

	"github.com/bjarneo/cliamp/playlist"
)

// Same-size edits can share an mtime on Windows. The cache must keep the
// identity of the file it read, not look up the old path after replacement.
func TestDocumentCacheNoticesReplacementWithSameMetadata(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	p := New(nil, nil)
	tracks := []playlist.Track{
		{Path: "https://example.com/a.mp3", Title: "A", Stream: true},
		{Path: "https://example.com/b.mp3", Title: "B", Stream: true},
	}
	if err := p.SavePlaylist("Mix", tracks); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Tracks("Mix"); err != nil {
		t.Fatal(err)
	}
	path, err := p.safePath("Mix")
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []playlist.Track{tracks[1], tracks[0]}
	if err := New(nil, nil).SavePlaylist("Mix", want); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("fixture did not preserve file size and modification time")
	}
	got, err := p.Tracks("Mix")
	if err != nil || !slices.EqualFunc(got, want, func(a, b playlist.Track) bool {
		return a.Path == b.Path && a.Title == b.Title
	}) {
		t.Fatalf("tracks = %+v, %v, want the replacement %+v", got, err, want)
	}
}
