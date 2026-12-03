package ibroadcast

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/config"
)

func TestDeviceCodeSignIn(t *testing.T) {
	f := newFakeServer(t)
	f.pending = 2
	var shown []string
	SetAuthURLObserver(func(u string) { shown = append(shown, u) })
	t.Cleanup(func() { SetAuthURLObserver(nil) })

	p := signedInProvider(t, f, config.IBroadcastConfig{})

	if want := []string{grantDeviceCode, grantDeviceCode, grantDeviceCode}; !slices.Equal(f.grants, want) {
		t.Errorf("grants = %v, want %v", f.grants, want)
	}
	if len(shown) != 1 || shown[0] != "https://oauth.ibroadcast.com/device?user_code=abcd1234" {
		t.Errorf("sign-in URLs = %v", shown)
	}
	creds, err := credsFile.Load()
	if err != nil {
		t.Fatalf("load stored credentials: %v", err)
	}
	if creds.ClientID != "app-id" || creds.AccessToken != "access-1" || creds.RefreshToken != "refresh-1" || creds.UserID != "8675309" || creds.ExpiresAt.IsZero() {
		t.Errorf("stored credentials = %+v", creds)
	}
	// A second Authenticate is a no-op once signed in.
	if err := p.Authenticate(); err != nil || len(f.grants) != 3 {
		t.Errorf("second Authenticate: err %v, grants %v", err, f.grants)
	}
}

func TestDeviceCodeGrantFallback(t *testing.T) {
	f := newFakeServer(t)
	f.rejectShortGrant = true
	signedInProvider(t, f, config.IBroadcastConfig{})
	if want := []string{grantDeviceCode, grantDeviceCodeRFC}; !slices.Equal(f.grants, want) {
		t.Errorf("grants = %v, want %v", f.grants, want)
	}
}

// TestGrantFallbackKeepsInterval checks that the grant-type fallback retries
// once at once and then polls at the server interval again, rather than in a
// tight loop while the user has not approved yet.
func TestGrantFallbackKeepsInterval(t *testing.T) {
	const polls, interval = 5, 10 // pending polls; interval in pollUnit (ms)
	f := newFakeServer(t)
	f.rejectShortGrant = true
	f.pending = polls
	f.interval = interval
	start := time.Now()
	signedInProvider(t, f, config.IBroadcastConfig{})
	// The first poll and the polls after each pending answer wait one
	// interval. Only the fallback retry does not wait.
	if want := (polls + 1) * interval * pollUnit; time.Since(start) < want {
		t.Errorf("sign-in took %v, want at least %v: the poll did not wait after the fallback", time.Since(start), want)
	}
	if got := len(f.grants); got != polls+2 {
		t.Errorf("token polls = %d, want %d", got, polls+2)
	}
}

func TestDeviceCodeRejectsUnknownClient(t *testing.T) {
	f := newFakeServer(t)
	p := testProvider(t, f, config.IBroadcastConfig{ClientID: "wrong"})
	err := p.Authenticate()
	if err == nil || !strings.Contains(err.Error(), "client_id") {
		t.Fatalf("Authenticate err = %v, want a client_id hint", err)
	}
}

func TestSignInCancelledByClose(t *testing.T) {
	f := newFakeServer(t)
	f.pending = 1 << 30
	p := testProvider(t, f, config.IBroadcastConfig{})
	done := make(chan error, 1)
	go func() { done <- p.Authenticate() }()
	// Wait until polling has started, then cancel.
	for {
		f.mu.Lock()
		n := len(f.grants)
		f.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	p.Close()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Authenticate after Close = %v, want context.Canceled", err)
	}
}

func TestNormalizeVerificationURL(t *testing.T) {
	tests := []struct {
		in, want string
		wantErr  bool
	}{
		{in: "ibroadcast.com/device", want: "https://ibroadcast.com/device"},
		{in: " https://oauth.ibroadcast.com/device?user_code=x ", want: "https://oauth.ibroadcast.com/device?user_code=x"},
		{in: "http://oauth.ibroadcast.com/device", wantErr: true},
		{in: "javascript://x", wantErr: true},
		{in: "", wantErr: true},
	}
	for _, tt := range tests {
		got, err := normalizeVerificationURL(tt.in)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("normalizeVerificationURL(%q) = %q, %v; want %q, err %v", tt.in, got, err, tt.want, tt.wantErr)
		}
	}
}

// TestSignInCodeExpired checks that an expired device code reads as an
// expired code, not as a revoked sign-in.
func TestSignInCodeExpired(t *testing.T) {
	f := newFakeServer(t)
	f.expireCode = true
	p := testProvider(t, f, config.IBroadcastConfig{})
	err := p.Authenticate()
	if !errors.Is(err, errCodeExpired) {
		t.Fatalf("Authenticate = %v, want errCodeExpired", err)
	}
	if errors.Is(err, errAuthRevoked) {
		t.Fatalf("Authenticate = %v, an expired code is not a revoked sign-in", err)
	}
}

// TestCloseDropsLateSignIn checks that a sign-in that ends after Close does
// not install its client.
func TestCloseDropsLateSignIn(t *testing.T) {
	orig := signIn
	t.Cleanup(func() { signIn = orig })
	entered := make(chan struct{})
	release := make(chan struct{})
	signIn = func(*Provider, context.Context) (*client, error) {
		close(entered)
		<-release
		return &client{}, nil
	}

	p := testProvider(t, newFakeServer(t), config.IBroadcastConfig{})
	done := make(chan error, 1)
	go func() { done <- p.Authenticate() }()
	<-entered
	p.Close()
	close(release)
	<-done

	p.mu.Lock()
	got := p.client
	p.mu.Unlock()
	if got != nil {
		t.Fatal("a sign-in that ended after Close installed its client")
	}
}

// TestNewerSignInWins runs two overlapping sign-ins. The newer one cancels
// the older one, and the older one must not replace the newer client when it
// returns late.
func TestNewerSignInWins(t *testing.T) {
	type flow struct {
		ctx     context.Context
		c       *client
		release chan struct{}
	}
	started := make(chan flow)
	orig := signIn
	t.Cleanup(func() { signIn = orig })
	signIn = func(_ *Provider, ctx context.Context) (*client, error) {
		f := flow{ctx, &client{}, make(chan struct{})}
		started <- f
		<-f.release
		return f.c, nil // ignore cancellation, as a slow server might
	}

	p := testProvider(t, newFakeServer(t), config.IBroadcastConfig{})
	errs := make(chan error, 2)
	go func() { errs <- p.Authenticate() }()
	older := <-started
	go func() { errs <- p.Authenticate() }()
	newer := <-started
	if older.ctx.Err() == nil {
		t.Fatal("the newer sign-in did not cancel the older one")
	}

	close(newer.release)
	if err := <-errs; err != nil {
		t.Fatalf("newer Authenticate: %v", err)
	}
	close(older.release)
	<-errs

	p.mu.Lock()
	got := p.client
	p.mu.Unlock()
	if got != newer.c {
		t.Fatal("the older sign-in replaced the newer client")
	}
	// A later call reuses the installed client.
	if c, err := p.ensureClient(); err != nil || c != newer.c {
		t.Fatalf("ensureClient = %p, %v; want the newer client", c, err)
	}
}
