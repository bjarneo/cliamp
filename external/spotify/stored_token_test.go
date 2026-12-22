package spotify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/bjarneo/cliamp/playlist"
)

// tokenServer answers as the token endpoint of Spotify. It replaces each
// refresh token at its first use, so a second use gets invalid_grant.
type tokenServer struct {
	mu     sync.Mutex
	valid  string // the refresh token that works
	issued int    // access tokens that the server gave out
	down   bool   // the server answers 503
}

// newTokenServer makes all token requests of the package go to a tokenServer
// that accepts the refresh token valid. The credential file is in a new
// directory.
func newTokenServer(t *testing.T, valid string) *tokenServer {
	t.Helper()
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	server := &tokenServer{valid: valid}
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
	if form.Get("refresh_token") != s.valid {
		return answer(http.StatusBadRequest, `{"error":"invalid_grant"}`)
	}
	s.issued++
	s.valid = fmt.Sprintf("refresh-%d", s.issued)
	return answer(http.StatusOK, fmt.Sprintf(`{"access_token":"access-%d","token_type":"Bearer","expires_in":3600,"refresh_token":%q}`, s.issued, s.valid))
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

// errAny stands for an error without a fixed value.
var errAny = errors.New("any error")
