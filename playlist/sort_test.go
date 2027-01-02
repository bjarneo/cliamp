package playlist

import "testing"

func TestSortByKeepsCurrentTrackAndRestores(t *testing.T) {
	p := New()
	p.Replace([]Track{{Title: "c", Artist: "x"}, {Title: "a", Artist: "z"}, {Title: "b", Artist: "y"}})
	p.SetIndex(1)
	titles := func() (s string) {
		for _, tr := range p.Tracks() {
			s += tr.Title
		}
		return
	}
	for key, want := range map[string]string{"title": "abc", "artist": "cba"} {
		p.SortBy(key)
		if got := titles(); got != want {
			t.Fatalf("%s: got %s, want %s", key, got, want)
		}
		if cur, _ := p.Current(); cur.Title != "a" {
			t.Fatalf("%s: current = %s", key, cur.Title)
		}
	}
	p.SortBy("")
	if got := titles(); got != "cab" {
		t.Fatalf("original: got %s", got)
	}
}

// A removal of the last track while a queued track plays leaves pos past the end.
func TestSortByPosPastEnd(t *testing.T) {
	p := New()
	p.Add(Track{Path: "c", Title: "c"}, Track{Path: "b", Title: "b"}, Track{Path: "a", Title: "a"})
	p.SetIndex(2)
	p.Queue(0)
	p.Next()
	p.Remove(2)
	p.SortBy("title")
	if got := p.Tracks(); got[0].Path != "b" || got[1].Path != "c" {
		t.Errorf("tracks = %v, %v, want b, c", got[0].Path, got[1].Path)
	}
}
