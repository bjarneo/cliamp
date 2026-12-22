package lyrics

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// The part of a title before a dash is the artist on the page of an uploader.
// In the tags of a track it is the song.
func TestLookupSearches(t *testing.T) {
	tests := []struct {
		name  string
		query Query
		want  []string // the searches when nothing is found
	}{
		{"no dash", Query{Artist: "Radiohead", Title: "Videotape"}, []string{"Radiohead Videotape"}},
		{"a live version", Query{Artist: "Johnny Cash", Title: "Hurt - Live"}, []string{"Johnny Cash Hurt"}},
		{"a live version with a place", Query{Artist: "Queen", Title: "Love Of My Life - Live At Wembley Stadium / July 1986"}, []string{"Queen Love Of My Life"}},
		{"a remaster", Query{Artist: "U2", Title: "One - Remastered 2021"}, []string{"U2 One"}},
		{"a remaster with the year first", Query{Artist: "Pink Floyd", Title: "Time - 2011 Remaster"}, []string{"Pink Floyd Time"}},
		{"an edit", Query{Artist: "Lady Gaga", Title: "Shallow - Radio Edit"}, []string{"Lady Gaga Shallow"}},
		{"a dash in brackets", Query{Artist: "Bobby Byrd", Title: "Try Me (Live - 1972)"}, []string{"Bobby Byrd Try Me"}},
		{"another addition, or a file saved from a page", Query{Artist: "7clouds", Title: "Toto - Africa (Lyrics)"}, []string{"7clouds Toto - Africa", "Toto Africa"}},
		{"the artist in the title", Query{Artist: "Body Count", Title: "Body Count - Cop Killer"}, []string{"Body Count Cop Killer"}},
		{"a page", Query{Artist: "Queen Official", Title: "Queen – Bohemian Rhapsody (Official Video)", Uploader: true}, []string{"Queen Bohemian Rhapsody"}},
		{"a page of the artist", Query{Artist: "Coldplay", Title: "Yellow - Live", Uploader: true}, []string{"Coldplay Yellow", "Yellow Live"}},
		{"a page without a dash", Query{Artist: "Lars Demian - Topic", Title: "Pank", Uploader: true}, []string{"Lars Demian Pank"}},
		{"no artist", Query{Title: "Hurt"}, nil},
		{"no title", Query{Artist: "Johnny Cash"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := serveLyrics(t, lyricsAPI{lrclib: reply(`[]`), search: reply(`{"result":{}}`)}, false)
			if _, err := Lookup(context.Background(), "", tt.query); !errors.Is(err, ErrNotFound) {
				t.Fatalf("err = %v, want ErrNotFound", err)
			}
			if !slices.Equal(log.queries, tt.want) {
				t.Fatalf("searches = %q, want %q", log.queries, tt.want)
			}
		})
	}
}

// A service that fails gets no second search, but the other service does.
func TestLookupAsksAFailedServiceOnce(t *testing.T) {
	log := serveLyrics(t, lyricsAPI{lrclib: status(503), search: reply(`{"result":{}}`)}, false)
	_, err := Lookup(context.Background(), "", Query{Artist: "7clouds", Title: "Toto - Africa"})
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want the LRCLIB error", err)
	}
	if want := []string{"/api/search", "/api/search/get", "/api/search/get"}; !slices.Equal(log.paths, want) {
		t.Fatalf("requests = %q, want %q", log.paths, want)
	}
}
