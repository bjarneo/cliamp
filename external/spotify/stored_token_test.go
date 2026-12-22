package spotify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/playlist"
)

// tokenServer answers as the token endpoint of Spotify. It replaces each
// refresh token at its first use, so a second use gets invalid_grant.
type tokenServer struct {
	mu       sync.Mutex
	valid    map[string]bool // the refresh tokens that work
	issued   int             // access tokens that the server gave out
	down     bool            // the server answers 503
	onReject func()          // runs before the server rejects a refresh token
}

// newTokenServer makes all token requests of the package go to a tokenServer
// that accepts the refresh tokens valid. The credential file is in a new
// directory.
func newTokenServer(t *testing.T, valid ...string) *tokenServer {
	t.Helper()
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	server := &tokenServer{valid: make(map[string]bool)}
	for _, refreshToken := range valid {
		server.valid[refreshToken] = true
	}
	original := webHTTPClient
	webHTTPClient = &http.Client{Transport: roundTripFunc(server.roundTrip)}
	t.Cleanup(func() { webHTTPClient = original })
	return server
}

func (s *tokenServer) roundTrip(req *http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, err
	}
	answer := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Status: fmt.Sprint(status, " ", http.StatusText(status)),
			Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	}
	if s.down {
		return answer(http.StatusServiceUnavailable, "")
	}
	if form.Get("client_id") == "" {
		return answer(http.StatusBadRequest, `{"error":"invalid_client"}`) // oauth2 tries the form next
	}
	used := form.Get("refresh_token")
	if !s.valid[used] {
		if s.onReject != nil {
			s.onReject()
		}
		return answer(http.StatusBadRequest, `{"error":"invalid_grant"}`)
	}
	delete(s.valid, used)
	s.issued++
	next := fmt.Sprintf("refresh-%d", s.issued)
	s.valid[next] = true
	return answer(http.StatusOK, fmt.Sprintf(`{"access_token":"access-%d","token_type":"Bearer","expires_in":3600,"refresh_token":%q}`, s.issued, next))
}

func (s *tokenServer) setDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

// storedRefreshToken returns the refresh token of the credential file, or
// "no file".
func storedRefreshToken(t *testing.T) string {
	t.Helper()
	creds, err := credsFile.Load()
	if errors.Is(err, fs.ErrNotExist) {
		return "no file"
	}
	if err != nil {
		t.Fatal(err)
	}
	if creds.Username != "user" || !slices.Equal(creds.Data, []byte("playback")) || creds.DeviceID != "device" {
		t.Errorf("the credential file lost the playback login: %+v", creds)
	}
	return creds.RefreshToken
}

func saveTestCreds(t *testing.T, refreshToken string) storedCreds {
	t.Helper()
	creds := storedCreds{Username: "user", Data: []byte("playback"), DeviceID: "device", RefreshToken: refreshToken}
	if err := credsFile.Save(&creds); err != nil {
		t.Fatal(err)
	}
	return creds
}

func TestStoredTokenSource(t *testing.T) {
	tests := []struct {
		name       string
		stored     string // refresh token in the credential file
		down       bool   // the token endpoint does not work at first
		wantErr    error  // of storedTokenSource
		wantBearer error  // of the first request
		wantFile   string // refresh token in the file after the first request
	}{
		{name: "refresh works", stored: "refresh-0", wantFile: "refresh-1"},
		{name: "endpoint down", stored: "refresh-0", down: true, wantBearer: errAny, wantFile: "refresh-0"},
		{name: "refresh token rejected", stored: "revoked", wantErr: playlist.ErrNeedsAuth, wantFile: "no file"},
		{name: "no refresh token", wantBearer: playlist.ErrNeedsAuth},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newTokenServer(t, "refresh-0")
			server.setDown(tt.down)
			creds := saveTestCreds(t, tt.stored)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			source, err := storedTokenSource(ctx, "client", creds, true)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("storedTokenSource() error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil {
				_, err = (&Session{tokenSource: source}).bearer(ctx)
				switch {
				case tt.wantBearer == errAny:
					if err == nil || errors.Is(err, playlist.ErrNeedsAuth) {
						t.Errorf("bearer() error = %v, want an error that does not ask for a sign-in", err)
					}
				case !errors.Is(err, tt.wantBearer):
					t.Errorf("bearer() error = %v, want %v", err, tt.wantBearer)
				}
			}
			if got := storedRefreshToken(t); got != tt.wantFile {
				t.Errorf("stored refresh token = %q, want %q", got, tt.wantFile)
			}
			if !tt.down {
				return
			}

			// The same session has to work when the endpoint works again.
			server.setDown(false)
			token, err := (&Session{tokenSource: source}).bearer(ctx)
			if err != nil || token != "access-1" {
				t.Errorf("bearer() after the endpoint works again = (%q, %v), want access-1", token, err)
			}
			if got := storedRefreshToken(t); got != "refresh-1" {
				t.Errorf("stored refresh token = %q, want refresh-1", got)
			}
		})
	}
}

// A refresh saves the new refresh token only while the credential file still
// holds the sign-in that it belongs to.
func TestTokenRefreshKeepsChangedSignIn(t *testing.T) {
	newSignIn := storedCreds{Username: "user", Data: []byte("playback"), DeviceID: "device", RefreshToken: "new sign-in"}
	tests := []struct {
		name     string
		change   func() error // what happens to the file before the refresh
		wantFile string
	}{
		{"file unchanged", func() error { return nil }, "refresh-1"},
		{"spotify reset", func() error { _, err := DeleteCreds(); return err }, "no file"},
		{"new sign-in", func() error { return credsFile.Save(&newSignIn) }, "new sign-in"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newTokenServer(t, "refresh-0")
			creds := saveTestCreds(t, "refresh-0")
			source := webAPITokenSource("client", &oauth2.Token{RefreshToken: "refresh-0"}, creds)
			if err := tt.change(); err != nil {
				t.Fatal(err)
			}
			token, err := source.Token()
			if err != nil || token.AccessToken != "access-1" {
				t.Fatalf("Token() = (%+v, %v), want access-1", token, err)
			}
			if got := storedRefreshToken(t); got != tt.wantFile {
				t.Errorf("stored refresh token = %q, want %q", got, tt.wantFile)
			}
		})
	}
}

// Another cliamp process can change the stored sign-in. A refresh then starts
// with the refresh token in the file when it is for the same user.
func TestTokenRefreshAfterOtherProcess(t *testing.T) {
	refreshes := []struct {
		name    string
		refresh func(context.Context, storedCreds) (oauth2.TokenSource, error)
	}{
		{"request", func(_ context.Context, creds storedCreds) (oauth2.TokenSource, error) {
			return webAPITokenSource("client", &oauth2.Token{RefreshToken: creds.RefreshToken}, creds), nil
		}},
		{"session build", func(ctx context.Context, creds storedCreds) (oauth2.TokenSource, error) {
			return storedTokenSource(ctx, "client", creds, true)
		}},
	}
	tests := []struct {
		name     string
		valid    []string // refresh tokens that work for this client
		own      string   // refresh token that this process has in memory
		username string   // user that the other process stored
		stored   string   // refresh token that the other process stored
		wantFile string
	}{
		{"token refreshed", []string{"newer"}, "used", "user", "newer", "refresh-1"},
		{"sign-in with another client ID", []string{"own"}, "own", "user", "other", "other"},
		{"sign-in of another user", []string{"own", "other"}, "own", "somebody", "other", "other"},
	}
	for _, r := range refreshes {
		for _, tt := range tests {
			t.Run(r.name+"/"+tt.name, func(t *testing.T) {
				newTokenServer(t, tt.valid...)
				own := saveTestCreds(t, tt.own)
				if err := credsFile.Save(&storedCreds{Username: tt.username, Data: own.Data, RefreshToken: tt.stored}); err != nil {
					t.Fatal(err)
				}

				source, err := r.refresh(t.Context(), own)
				if err != nil {
					t.Fatalf("refresh error = %v", err)
				}
				token, err := source.Token()
				if err != nil || token.AccessToken != "access-1" {
					t.Fatalf("Token() = (%+v, %v), want access-1", token, err)
				}
				got, err := credsFile.Load()
				if err != nil {
					t.Fatal(err)
				}
				if got.Username != tt.username || got.RefreshToken != tt.wantFile {
					t.Errorf("stored sign-in = %s with %q, want %s with %q", got.Username, got.RefreshToken, tt.username, tt.wantFile)
				}
			})
		}
	}
}

// Each refresh ends the refresh token of the one before it, so a refresh has
// to wait until the new refresh token is in the file.
func TestTokenRefreshesRunOneAtATime(t *testing.T) {
	newTokenServer(t, "refresh-0")
	creds := saveTestCreds(t, "refresh-0")
	var wg sync.WaitGroup
	for range 4 {
		source := webAPITokenSource("client", &oauth2.Token{RefreshToken: "refresh-0"}, creds)
		wg.Go(func() {
			if _, err := source.Token(); err != nil {
				t.Errorf("request: %v", err)
			}
		})
		wg.Go(func() {
			if _, err := storedTokenSource(t.Context(), "client", creds, true); err != nil {
				t.Errorf("librespot session build: %v", err)
			}
		})
		wg.Go(func() {
			if _, err := NewWebAPISessionSilent(t.Context(), "client"); err != nil {
				t.Errorf("soloist session build: %v", err)
			}
		})
	}
	wg.Wait()
	if got := storedRefreshToken(t); got != "refresh-12" {
		t.Errorf("stored refresh token = %q, want refresh-12", got)
	}
}

func TestTokenRefreshWaitsForOtherProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fileutil.LockFile does not lock on Windows")
	}
	server := newTokenServer(t, "refresh-0")
	creds := saveTestCreds(t, "used")
	rejected := make(chan struct{}, 4)
	server.onReject = func() { rejected <- struct{}{} }
	path, err := CredsPath()
	if err != nil {
		t.Fatal(err)
	}
	// The other process holds the lock while it refreshes the token.
	unlock, err := fileutil.LockFile(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := webAPITokenSource("client", &oauth2.Token{RefreshToken: "used"}, creds).Token()
		done <- err
	}()
	select {
	case <-rejected:
		t.Error("the refresh did not wait for the other process")
	case <-time.After(100 * time.Millisecond):
	}
	saveTestCreds(t, "refresh-0")
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("Token() error = %v", err)
	}
	if got := storedRefreshToken(t); got != "refresh-1" {
		t.Errorf("stored refresh token = %q, want refresh-1", got)
	}
}

// A rejected refresh token clears the stored sign-in, but not a new one that
// replaced it.
func TestRejectedTokenClearsStoredSignIn(t *testing.T) {
	librespot := func(ctx context.Context, creds storedCreds) error {
		_, err := storedTokenSource(ctx, "client", creds, true)
		return err
	}
	soloist := func(ctx context.Context, _ storedCreds) error {
		_, err := NewWebAPISessionSilent(ctx, "client")
		return err
	}
	tests := []struct {
		name      string
		build     func(context.Context, storedCreds) error
		data      string // playback login in the file
		newSignIn bool   // another process signs in during the refresh
		want      string // refresh token in the file
	}{
		{"librespot", librespot, "playback", false, "no file"},
		{"librespot and a new sign-in", librespot, "playback", true, "new sign-in"},
		{"soloist", soloist, "", false, "no file"},
		{"soloist with a playback login", soloist, "playback", false, ""},
		{"soloist and a new sign-in", soloist, "playback", true, "new sign-in"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newTokenServer(t)
			creds := storedCreds{Username: "user", Data: []byte(tt.data), DeviceID: "device", RefreshToken: "revoked"}
			if err := credsFile.Save(&creds); err != nil {
				t.Fatal(err)
			}
			if tt.newSignIn {
				server.onReject = func() { saveTestCreds(t, "new sign-in") }
			}
			if err := tt.build(t.Context(), creds); !errors.Is(err, playlist.ErrNeedsAuth) {
				t.Errorf("error = %v, want ErrNeedsAuth", err)
			}
			if got := storedRefreshToken(t); got != tt.want {
				t.Errorf("stored refresh token = %q, want %q", got, tt.want)
			}
		})
	}
}

// errAny stands for an error without a fixed value.
var errAny = errors.New("any error")
