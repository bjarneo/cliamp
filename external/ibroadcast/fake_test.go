package ibroadcast

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/bjarneo/cliamp/config"
)

// docLibrary is the library example of the iBroadcast developer guide,
// extended with a second album, a trashed track, a playlist, two tags and an
// unknown track ID in a playlist.
const docLibrary = `{
  "artists": {
    "22917502": ["Zoe.LeelA", [211504300], false, 0],
    "22917503": ["Guest", [211504302], false, 0],
    "map": {"name": 0, "tracks": 1, "trashed": 2, "rating": 3}
  },
  "tags": {
    "455976": {"name": "Test Tag", "archived": false, "tracks": [211504301]},
    "455977": {"name": "Old Tag", "archived": true, "tracks": [211504300]}
  },
  "tracks": {
    "211504300": [1, 2013, "Pop Up", "Pop", 105, 78903103, 160155, 22917502, 0, "2021-02-17", false, 2573544, "", "", 0, 0, "/128/74c/fdd/10026629", "audio/mpeg3", "-7.9", "18:42:39"],
    "211504301": [2, 2013, "Second", "Pop", 200, 78903103, 0, 22917502, 0, "2021-03-01", false, 1, "", "", 0, 0, "/128/aaa/bbb/10026630", "audio/mpeg3", "0", "09:00:00"],
    "211504302": ["1", "2020", "Feature", "Rock", "150", "78903104", 0, "22917503", 0, "2020-01-01", 0, 1, "", "", 0, 0, "/128/ccc/ddd/10026631", "audio/flac", "0", "08:00:00"],
    "211504399": [3, 2013, "Deleted", "Pop", 90, 78903103, 0, 22917502, 0, "2022-01-01", true, 1, "", "", 0, 0, "/128/eee/fff/10026632", "audio/mpeg3", "0", "10:00:00"],
    "map": {"length": 4, "track": 0, "uploaded_time": 19, "enid": 8, "rating": 14, "path": 12, "uid": 13, "title": 2, "trashed": 10, "type": 17, "replay_gain": 18, "artwork_id": 6, "genre": 3, "file": 16, "plays": 15, "year": 1, "album_id": 5, "uploaded_on": 9, "artist_id": 7, "size": 11, "artists_additional_map": {"artist_id": 0, "phrase": 1, "type": 2}}
  },
  "expires": 1645123362,
  "playlists": {
    "329378": ["Starter Songs", [211504301, 211504300, 999], 1234, false, null, null, null, null, 0],
    "map": {"artwork_id": 7, "sort": 8, "uid": 2, "tracks": 1, "description": 6, "system_created": 3, "name": 0, "public_id": 4, "type": 5}
  },
  "trash": {"0": ["Trash"], "map": {"name": 0, "tracks": 1}},
  "albums": {
    "78903103": ["Digital Guilt", [211504300, 211504301, 211504399], 22917502, false, 0, 0, 2013],
    "78903104": ["Collab", [211504302], 22917503, false, 0, 2, 2020],
    "map": {"rating": 4, "artist_id": 2, "year": 6, "tracks": 1, "disc": 5, "trashed": 3, "name": 0, "artists_additional_map": {"artist_id": 0, "phrase": 1, "type": 2}}
  }
}`

// fakeServer imitates the iBroadcast OAuth server, JSON API and library
// server.
type fakeServer struct {
	t   *testing.T
	srv *httptest.Server

	mu sync.Mutex
	// pending is the number of token polls that answer
	// authorization_pending before the token is issued.
	pending int
	// rejectShortGrant answers unsupported_grant_type to the documented
	// short device-code grant type.
	rejectShortGrant bool
	// expireCode answers expired_token to every device-code poll.
	expireCode bool
	// interval is the poll interval of the device-code response, in
	// pollUnit. Zero sends 1.
	interval int
	// staleTokens are access tokens that the API refuses.
	staleTokens map[string]bool
	// bareUnauthorized refuses a stale token with HTTP 401 and no body, as
	// a proxy might, instead of the API's JSON answer.
	bareUnauthorized bool
	// libraryStarted, when set, receives a value when a library download
	// starts, and the download then waits until libraryRelease is closed.
	libraryStarted chan struct{}
	libraryRelease chan struct{}
	// refreshStarted, when set, receives a value when a refresh_token grant
	// arrives, and the grant then waits until refreshRelease is closed.
	refreshStarted chan struct{}
	refreshRelease chan struct{}
	issued         int // tokens issued so far
	grants         []string
	modes          []string
	libraryHits    int
}

func newFakeServer(t *testing.T) *fakeServer {
	f := &fakeServer{t: t, staleTokens: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /device/code", f.deviceCode)
	mux.HandleFunc("POST /token", f.token)
	mux.HandleFunc("POST /api/status", f.api)
	mux.HandleFunc("POST /lib/", f.api)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeServer) endpoints() endpoints {
	return endpoints{oauth: f.srv.URL, api: f.srv.URL + "/api", library: f.srv.URL + "/lib"}
}

func (f *fakeServer) deviceCode(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("client_id") != "app-id" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
		return
	}
	f.mu.Lock()
	interval := max(f.interval, 1)
	f.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"device_code": "dev-code", "user_code": "ABCD1234",
		"verification_uri":          "ibroadcast.com/device",
		"verification_uri_complete": "https://oauth.ibroadcast.com/device?user_code=abcd1234",
		"interval":                  interval, "expires_in": 60,
	})
}

func (f *fakeServer) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		f.t.Errorf("parse token form: %v", err)
	}
	f.mu.Lock()
	started, release := f.refreshStarted, f.refreshRelease
	f.mu.Unlock()
	if started != nil && r.PostForm.Get("grant_type") == "refresh_token" {
		started <- struct{}{}
		<-release
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	grant := r.PostForm.Get("grant_type")
	f.grants = append(f.grants, grant)
	switch grant {
	case grantDeviceCode, grantDeviceCodeRFC:
		if f.rejectShortGrant && grant == grantDeviceCode {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
			return
		}
		if f.expireCode {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expired_token"})
			return
		}
		if f.pending > 0 {
			f.pending--
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "authorization_pending"})
			return
		}
	case "refresh_token":
		if r.PostForm.Get("refresh_token") == "revoked" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant", "error_description": "revoked"})
			return
		}
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
		return
	}
	f.issued++
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":  "access-" + string(rune('0'+f.issued)),
		"refresh_token": "refresh-" + string(rune('0'+f.issued)),
		"expires_in":    3600, "token_type": "Bearer",
	})
}

func (f *fakeServer) api(w http.ResponseWriter, r *http.Request) {
	var body map[string]string
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		f.t.Errorf("decode API body: %v", err)
	}
	for _, key := range []string{"client", "version", "device_name", "user_agent", "mode"} {
		if body[key] == "" {
			f.t.Errorf("API request has no %s", key)
		}
	}
	if got, want := body["user_agent"], r.Header.Get("User-Agent"); got != want {
		f.t.Errorf("user_agent %q does not match the header %q", got, want)
	}
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.mu.Lock()
	f.modes = append(f.modes, body["mode"])
	stale := f.staleTokens[tok] || tok == ""
	if body["mode"] == "library" && !stale {
		f.libraryHits++
	}
	bare := f.bareUnauthorized
	started, release := f.libraryStarted, f.libraryRelease
	f.mu.Unlock()
	if stale && bare {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if stale {
		writeJSON(w, http.StatusOK, map[string]any{"result": false, "authenticated": false})
		return
	}
	if body["mode"] == "library" && started != nil {
		started <- struct{}{}
		<-release
	}
	settings := map[string]string{
		"streaming_server": "https://stream.example.test/",
		"artwork_server":   "https://art.example.test",
	}
	switch body["mode"] {
	case "status":
		writeJSON(w, http.StatusOK, map[string]any{
			"result": true, "authenticated": true, "settings": settings,
			"user": map[string]any{"id": 8675309, "token": "legacy"},
		})
	case "library":
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"result":true,"settings":{"streaming_server":"https://stream.example.test"},"library":`+docLibrary+`}`)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"result": false, "message": "unknown mode"})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// testProvider returns a provider against f with its credentials file in a
// temporary config directory.
func testProvider(t *testing.T, f *fakeServer, cfg config.IBroadcastConfig) *Provider {
	t.Helper()
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	if cfg.ClientID == "" {
		cfg.ClientID = "app-id"
	}
	return newProvider(cfg, f.endpoints())
}

// signedInProvider returns a provider that has signed in through the device
// code flow.
func signedInProvider(t *testing.T, f *fakeServer, cfg config.IBroadcastConfig) *Provider {
	t.Helper()
	p := testProvider(t, f, cfg)
	if err := p.Authenticate(); err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	return p
}
