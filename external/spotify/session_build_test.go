package spotify

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/bjarneo/cliamp/playlist"
)

// Each session build logs in to Spotify and refreshes the stored token. The
// calls that need a session at the same time share 1 build and its result.
func TestSessionBuildIsShared(t *testing.T) {
	// A build that bypasses the fake must not find the sign-in of the developer.
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	errNet := errors.New("dial tcp: no such host")
	tests := []struct {
		name string
		err  error
	}{
		{"build succeeds", nil},
		{"build fails", errNet},
		{"sign-in needed", playlist.ErrNeedsAuth},
	}
	calls := []struct {
		name string
		call func() func() error
	}{
		{"librespot load", func() func() error { return New(nil, "client", 320).ensureSession }},
		{"soloist load", func() func() error {
			p := New(nil, "client", 320)
			p.soloist = &soloistController{}
			return p.ensureSession
		}},
		{"reconnect", func() func() error {
			sess := &Session{clientID: "client"}
			return func() error { return sess.Reconnect(context.Background()) }
		}},
	}
	for _, c := range calls {
		for _, tt := range tests {
			t.Run(c.name+"/"+tt.name, func(t *testing.T) {
				var builds atomic.Int32
				var release chan struct{}
				build := func(context.Context, string) (*Session, error) {
					builds.Add(1)
					<-release
					if tt.err != nil {
						return nil, tt.err
					}
					return &Session{clientID: "client"}, nil
				}
				origSilent, origWebAPI := newSessionSilent, newWebAPISessionSilent
				t.Cleanup(func() { newSessionSilent, newWebAPISessionSilent = origSilent, origWebAPI })
				newSessionSilent, newWebAPISessionSilent = build, build

				synctest.Test(t, func(t *testing.T) {
					release = make(chan struct{})
					call := c.call()
					errs := make(chan error, 3)
					for range cap(errs) {
						go func() { errs <- call() }()
					}
					synctest.Wait()
					if got := builds.Load(); got != 1 {
						t.Errorf("%d calls at the same time started %d builds, want 1", cap(errs), got)
					}
					close(release)
					for range cap(errs) {
						if err := <-errs; !errors.Is(err, tt.err) {
							t.Errorf("error = %v, want %v", err, tt.err)
						}
					}
				})
			})
		}
	}
}

// A failed build must not stay: the next call tries again.
func TestEnsureSessionBuildsAgainAfterFailure(t *testing.T) {
	orig := newSessionSilent
	t.Cleanup(func() { newSessionSilent = orig })
	errNet := errors.New("dial tcp: no such host")
	builds := 0
	want := &Session{clientID: "client"}
	newSessionSilent = func(context.Context, string) (*Session, error) {
		if builds++; builds == 1 {
			return nil, errNet
		}
		return want, nil
	}

	p := New(nil, "client", 320)
	if err := p.ensureSession(); !errors.Is(err, errNet) {
		t.Fatalf("first ensureSession() = %v, want %v", err, errNet)
	}
	for range 2 {
		if err := p.ensureSession(); err != nil {
			t.Fatalf("ensureSession() after the failure = %v", err)
		}
	}
	if p.session != want || builds != 2 {
		t.Errorf("session = %p after %d builds, want %p after 2", p.session, builds, want)
	}
}
