package spotify

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestSpotifyTrackPageSizeRespectsAPILimit asserts spotifyTrackPageSize stays
// within the Spotify Web API's silent 50-item cap; see the constant's comment
// in provider.go for why exceeding it silently drops tracks.
func TestSpotifyTrackPageSizeRespectsAPILimit(t *testing.T) {
	tests := []struct {
		name string
		got  int
		max  int
	}{
		{"spotifyTrackPageSize within /v1/playlists/{id}/items cap", spotifyTrackPageSize, 50},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got > tt.max {
				t.Fatalf("page size = %d, want <= %d (Spotify Web API cap)", tt.got, tt.max)
			}
		})
	}
}

// TestTrackFromItem verifies the playlist-item to Track mapping, especially
// that podcast episodes keep their spotify:episode: URI (regression for the
// 404 when episodes were forced to spotify:track:). See issue #228.
func TestTrackFromItem(t *testing.T) {
	playable := true
	unplayable := false

	t.Run("music track", func(t *testing.T) {
		item := &spotifyItem{
			ID: "abc", Name: "Aerodynamic", Type: "track",
			URI: "spotify:track:abc", DurationMs: 212000, TrackNumber: 3,
			IsPlayable: &playable,
			Artists:    []spotifyArtist{{Name: "Daft Punk"}},
		}
		item.Album.Name = "Discovery"
		item.Album.ReleaseDate = "2001-03-12"

		got := trackFromItem(item)
		if got.Path != "spotify:track:abc" {
			t.Errorf("Path = %q, want spotify:track:abc", got.Path)
		}
		if got.Artist != "Daft Punk" || got.Album != "Discovery" || got.Year != 2001 {
			t.Errorf("got %q / %q / %d, want Daft Punk / Discovery / 2001", got.Artist, got.Album, got.Year)
		}
		if got.DurationSecs != 212 {
			t.Errorf("DurationSecs = %d, want 212", got.DurationSecs)
		}
	})

	t.Run("podcast episode keeps episode uri", func(t *testing.T) {
		item := &spotifyItem{
			ID: "ep1", Name: "Episode 42", Type: "episode",
			URI: "spotify:episode:ep1", DurationMs: 3600000, ReleaseDate: "2024-06-01",
		}
		item.Show.Name = "The Show"

		got := trackFromItem(item)
		if got.Path != "spotify:episode:ep1" {
			t.Errorf("Path = %q, want spotify:episode:ep1 (not spotify:track:)", got.Path)
		}
		if got.Artist != "The Show" || got.Album != "The Show" {
			t.Errorf("episode artist/album = %q / %q, want show name", got.Artist, got.Album)
		}
		if got.Year != 2024 {
			t.Errorf("Year = %d, want 2024 (from top-level release_date)", got.Year)
		}
	})

	t.Run("search episode without show name", func(t *testing.T) {
		// /v1/search returns simplified episode objects with no show field.
		item := &spotifyItem{
			ID: "ep2", Name: "JRE #2000", Type: "episode",
			URI: "spotify:episode:ep2", DurationMs: 10800000, ReleaseDate: "2023-08-01",
		}
		got := trackFromItem(item)
		if got.Path != "spotify:episode:ep2" {
			t.Errorf("Path = %q, want spotify:episode:ep2", got.Path)
		}
		if got.Title != "JRE #2000" {
			t.Errorf("Title = %q, want JRE #2000", got.Title)
		}
	})

	t.Run("missing uri falls back to track id", func(t *testing.T) {
		got := trackFromItem(&spotifyItem{ID: "xyz", Name: "No URI"})
		if got.Path != "spotify:track:xyz" {
			t.Errorf("Path = %q, want spotify:track:xyz fallback", got.Path)
		}
	})

	t.Run("unplayable track flagged", func(t *testing.T) {
		got := trackFromItem(&spotifyItem{ID: "u", URI: "spotify:track:u", IsPlayable: &unplayable})
		if !got.Unplayable {
			t.Error("Unplayable = false, want true")
		}
	})
}

func TestAlbumFromItemYear(t *testing.T) {
	tests := []struct {
		releaseDate string
		want        int
	}{
		{releaseDate: "1994-02-01", want: 1994},
		{releaseDate: "1994-02", want: 1994},
		{releaseDate: "1994", want: 1994},
		{releaseDate: "", want: 0},
		{releaseDate: "n/a", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.releaseDate, func(t *testing.T) {
			got := albumFromItem(&spotifyAlbumItem{ID: "al", Name: "Album", ReleaseDate: tt.releaseDate})
			if got.Year != tt.want {
				t.Errorf("Year = %d, want %d", got.Year, tt.want)
			}
		})
	}
}

// TestAuthenticateCancelsEarlierFlow runs three overlapping sign-ins. Each
// new call must cancel the one before it, also after an older call returns
// late, and Close must cancel the last one.
func TestAuthenticateCancelsEarlierFlow(t *testing.T) {
	type flow struct {
		ctx     context.Context
		release chan struct{}
	}
	started := make(chan flow)
	orig := signIn
	t.Cleanup(func() { signIn = orig })
	signIn = func(ctx context.Context, _ string, _ *Session) (*Session, error) {
		f := flow{ctx, make(chan struct{})}
		started <- f
		<-f.release
		return nil, ctx.Err()
	}

	p := New(nil, "client", 320)
	errs := make(chan error, 3)
	var flows []flow
	// finish lets flow i return and checks that it ended as canceled.
	finish := func(i int) {
		t.Helper()
		close(flows[i].release)
		if err := <-errs; !errors.Is(err, context.Canceled) {
			t.Fatalf("sign-in %d error = %v, want context.Canceled", i+1, err)
		}
	}
	for i := range 3 {
		go func() { errs <- p.Authenticate() }()
		flows = append(flows, <-started)
		if i == 0 {
			continue
		}
		if flows[i-1].ctx.Err() == nil {
			t.Fatalf("sign-in %d did not cancel sign-in %d", i+1, i)
		}
		// The older call returns after the newer call took over.
		finish(i - 1)
	}
	p.Close()
	if flows[2].ctx.Err() == nil {
		t.Fatal("Close did not cancel the last sign-in")
	}
	finish(2)
}

func TestEnsureSessionKeepsExistingAndClosesRedundant(t *testing.T) {
	first := &Session{clientID: "first"}
	second := &Session{clientID: "second"}

	orig := newSessionSilent
	t.Cleanup(func() { newSessionSilent = orig })

	p := New(nil, "client", 320)
	newSessionSilent = func(context.Context, string) (*Session, error) {
		// Simulate another goroutine installing first while silent auth ran.
		p.mu.Lock()
		p.session = first
		p.mu.Unlock()
		return second, nil
	}

	if err := p.ensureSession(); err != nil {
		t.Fatalf("ensureSession() error = %v", err)
	}
	p.mu.Lock()
	got := p.session
	p.mu.Unlock()
	if got != first {
		t.Fatalf("p.session = %p, want first (%p)", got, first)
	}
}

func TestAuthenticateReplacesOrDiscardsSessionSafely(t *testing.T) {
	orig := signIn
	t.Cleanup(func() { signIn = orig })

	t.Run("replaces concurrently installed session", func(t *testing.T) {
		existing := &Session{clientID: "existing"}
		replacement := &Session{clientID: "replacement"}
		p := New(nil, "client", 320)
		signIn = func(context.Context, string, *Session) (*Session, error) {
			p.mu.Lock()
			p.session = existing
			p.mu.Unlock()
			return replacement, nil
		}
		if err := p.Authenticate(); err != nil {
			t.Fatalf("Authenticate() error = %v", err)
		}
		p.mu.Lock()
		got := p.session
		p.mu.Unlock()
		if got != replacement {
			t.Fatalf("p.session = %p, want replacement (%p)", got, replacement)
		}
	})

	t.Run("discards session if Close ran during Authenticate", func(t *testing.T) {
		stale := &Session{clientID: "stale"}
		p := New(nil, "client", 320)
		signIn = func(context.Context, string, *Session) (*Session, error) {
			p.Close()
			return stale, nil
		}
		if err := p.Authenticate(); err != nil {
			t.Fatalf("Authenticate() error = %v", err)
		}
		p.mu.Lock()
		got := p.session
		p.mu.Unlock()
		if got != nil {
			t.Fatalf("p.session = %p after Close, want nil", got)
		}
	})
}

// A stream setup on a lost connection holds the session lock until go-librespot
// is connected again or gives up after 15 minutes. Quit must not wait for that.
func TestSessionCloseHasTimeLimit(t *testing.T) {
	original := sessionCloseWait
	t.Cleanup(func() { sessionCloseWait = original })
	sessionCloseWait = 20 * time.Millisecond

	s := &Session{}
	s.mu.RLock() // as NewStream does
	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Error("Close() still waits after 5s")
	}
	s.mu.RUnlock()

	// The close goes on in the background when the lock is free.
	<-closed
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		s.mu.RLock()
		done := s.closed
		s.mu.RUnlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the session is not closed after 5s")
		}
	}
}

func TestSessionCloseClearsPointersAndIsIdempotent(t *testing.T) {
	s := &Session{}
	s.Close()
	s.Close()
	if s.player != nil || s.sess != nil {
		t.Fatalf("Session.Close left non-nil pointers: player=%v sess=%v", s.player, s.sess)
	}
}
