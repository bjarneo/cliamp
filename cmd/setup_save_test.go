package cmd

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/config"
)

// TestSetupRewriteKeepsUserLines runs setup over an existing config file and
// compares the whole file. Setup edits only the keys that it owns.
func TestSetupRewriteKeepsUserLines(t *testing.T) {
	tests := []struct {
		name    string
		section string
		values  map[string]string
		initial string // "" means no config file
		want    string
	}{
		{
			name:    "navidrome keeps browse_sort, format and comments",
			section: "navidrome",
			values:  map[string]string{"url": "https://new", "user": "bob", "password": "pw2"},
			initial: "volume = -6\n\n# Home server\n[navidrome]\nurl = \"https://old\"\nuser = \"alice\"\npassword = \"pw\"\n# byYear is the default\nbrowse_sort = \"alphabeticalByName\"\nformat = \"mp3\"\n\n[plex]\nurl = \"http://plex\"\n",
			want:    "volume = -6\n\n# Home server\n[navidrome]\nurl = \"https://new\"\nuser = \"bob\"\npassword = \"pw2\"\n# byYear is the default\nbrowse_sort = \"alphabeticalByName\"\nformat = \"mp3\"\n\n[plex]\nurl = \"http://plex\"\n",
		},
		{
			name:    "a rewritten key line drops its end comment",
			section: "navidrome",
			values:  map[string]string{"url": "https://new", "user": "bob", "password": "pw"},
			initial: "[navidrome]\nurl = \"https://old\" # old box\nuser = \"bob\"\npassword = \"pw\"\nformat = \"mp3\" # keep\n",
			want:    "[navidrome]\nurl = \"https://new\"\nuser = \"bob\"\npassword = \"pw\"\nformat = \"mp3\" # keep\n",
		},
		{
			name:    "jellyfin moves from token to password",
			section: "jellyfin",
			values:  map[string]string{keyJellyfinAuth: "password", "url": "https://jf", "user": "bob", "password": "pw"},
			initial: "[jellyfin]\nurl = \"https://jf\"\ntoken = \"t\"\nuser_id = \"u1\"\n",
			want:    "[jellyfin]\nurl = \"https://jf\"\nuser = \"bob\"\npassword = \"pw\"\n",
		},
		{
			name:    "spotify setup turns the provider on",
			section: "spotify",
			values:  map[string]string{keySpotifyMode: "default", "bitrate": "320"},
			initial: "[spotify]\nenabled = false\nclient_id = \"old\"\nbitrate = 160\n",
			want:    "[spotify]\nbitrate = 320\n",
		},
		{
			name:    "plex manual setup keeps client_id and drops server_id",
			section: "plex",
			values:  map[string]string{keyPlexAuth: "manual", "url": "http://plex.local:32400", "token": "manual-token", "client_id": "client-1"},
			initial: "[plex]\nurl = \"https://old.plex.direct:32400\"\ntoken = \"account-token\"\nclient_id = \"client-1\"\nserver_id = \"server-1\"\n",
			want:    "[plex]\nurl = \"http://plex.local:32400\"\ntoken = \"manual-token\"\nclient_id = \"client-1\"\n",
		},
		{
			name:    "no config file",
			section: "spotify",
			values:  map[string]string{keySpotifyMode: "default", "bitrate": "160"},
			want:    "[spotify]\nbitrate = 160\n",
		},
		{
			name:    "native setup keeps plugin settings",
			section: "spotify",
			values:  map[string]string{keySpotifyMode: "default", "bitrate": "160"},
			initial: "[spotify]\nbitrate = 320\n\n[plugins.example]\nurl = \"$SERVER\"\n",
			want:    "[spotify]\nbitrate = 160\n\n[plugins.example]\nurl = \"$SERVER\"\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			path := filepath.Join(dir, "config.toml")
			if tt.initial != "" {
				if err := os.WriteFile(path, []byte(tt.initial), 0o600); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
			}
			saveSetup(t, tt.section, tt.values)
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("config =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// TestSetupUserIDFollowsTheAccount runs the wizard over a config with user_id.
// The key selects the account of an API key, so a save must keep it for the
// same account and remove it for another one. The forms do not show it.
func TestSetupUserIDFollowsTheAccount(t *testing.T) {
	const (
		token    = "url = \"https://nas/\"\ntoken = \"key\"\nuser_id = \"u1\"\n"
		named    = "url = \"https://nas\"\ntoken = \"key\"\nuser = \"alice\"\nuser_id = \"u1\"\n"
		password = "url = \"https://nas\"\nuser = \"alice\"\npassword = \"pw\"\nuser_id = \"u1\"\n"
	)
	for _, tt := range []struct {
		name   string
		config string
		auth   string
		edit   map[string]string
		want   string
	}{
		{"token without a change", token, "token", nil, "u1"},
		{"another token", token, "token", map[string]string{"token": "key2"}, "u1"},
		{"token and user name without a change", named, "token", nil, "u1"},
		{"password without a change", password, "password", nil, "u1"},
		{"another password", password, "password", map[string]string{"password": "pw2"}, "u1"},
		{"another server", token, "token", map[string]string{"url": "https://other"}, ""},
		{"another user name", password, "password", map[string]string{"user": "bob"}, ""},
		{"from token to password", named, "password", map[string]string{"password": "pw"}, ""},
		{"from password to token", password, "token", map[string]string{"token": "key"}, ""},
	} {
		for section, authKey := range map[string]string{"jellyfin": keyJellyfinAuth, "emby": keyEmbyAuth} {
			t.Run(section+"/"+tt.name, func(t *testing.T) {
				dir := t.TempDir()
				t.Setenv("CLIAMP_CONFIG_DIR", dir)
				if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("["+section+"]\n"+tt.config), 0o600); err != nil {
					t.Fatal(err)
				}
				m := newSetupModel()
				if err := m.openTarget(section); err != nil {
					t.Fatal(err)
				}
				m.values[authKey] = tt.auth
				m.refreshVisibleFields()
				maps.Copy(m.values, tt.edit)
				m.submitForm()
				if m.stage != stageValidating {
					t.Fatalf("stage = %v, form error %v, want stageValidating", m.stage, m.formErr)
				}
				m.onValidateDone(nil)
				if m.saveFailed != nil {
					t.Fatal(m.saveFailed)
				}
				if got := rawSection(section)["user_id"]; got != tt.want {
					t.Errorf("user_id = %q, want %q", got, tt.want)
				}
			})
		}
	}
}

// TestSetupChecksTheShownLogin runs the wizard over a config that can hold the
// other sign-in type. The form hides those values, so the check must not use
// them. The server has the API key "key" and the accounts anna and bob.
func TestSetupChecksTheShownLogin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("X-Emby-Token")
		switch {
		case r.URL.Path == "/Users/AuthenticateByName":
			var login struct{ Username, Pw string }
			if err := json.NewDecoder(r.Body).Decode(&login); err != nil || login.Username != "bob" || login.Pw != "pw" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			io.WriteString(w, `{"User":{"Id":"u-bob"},"AccessToken":"session"}`)
		case token != "key" && token != "session":
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/Users/Me" && token == "key":
			w.WriteHeader(http.StatusBadRequest) // an API key has no user
		case r.URL.Path == "/Users/Me":
			io.WriteString(w, `{"Id":"u-bob","Name":"bob"}`)
		case r.URL.Path == "/Users":
			io.WriteString(w, `[{"Id":"u-anna","Name":"anna"},{"Id":"u-bob","Name":"bob"}]`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	defer srv.Close()

	const (
		savedToken    = "token = \"key\"\n"
		savedPassword = "user = \"bob\"\npassword = \"pw\"\n"
	)
	for _, tt := range []struct {
		name    string
		config  string
		auth    string
		edit    map[string]string
		wantErr string
		want    map[string]string
	}{
		{name: "token", auth: "token",
			edit: map[string]string{"token": "key"},
			want: map[string]string{"token": "key"}},
		{name: "token and user name", auth: "token",
			edit: map[string]string{"token": "key", "user": "bob"},
			want: map[string]string{"token": "key", "user": "bob"}},
		{name: "token and unknown user name", auth: "token",
			edit:    map[string]string{"token": "key", "user": "bbo"},
			wantErr: `user "bbo" not found`},
		{name: "token over a password", config: savedPassword, auth: "token",
			edit: map[string]string{"token": "key"},
			want: map[string]string{"token": "key", "user": "bob"}},
		{name: "wrong token over a password", config: savedPassword, auth: "token",
			edit:    map[string]string{"token": "no"},
			wantErr: "http status 401"},
		{name: "password over a token", config: savedToken, auth: "password",
			edit: map[string]string{"user": "bob", "password": "pw"},
			want: map[string]string{"user": "bob", "password": "pw"}},
		{name: "wrong password over a token", config: savedToken, auth: "password",
			edit:    map[string]string{"user": "bob", "password": "no"},
			wantErr: "http status 401"},
	} {
		for section, authKey := range map[string]string{"jellyfin": keyJellyfinAuth, "emby": keyEmbyAuth} {
			t.Run(section+"/"+tt.name, func(t *testing.T) {
				t.Setenv("HOME", t.TempDir()) // the sign-in creates the device ID
				dir := t.TempDir()
				t.Setenv("CLIAMP_CONFIG_DIR", dir)
				saved := "[" + section + "]\nurl = \"" + srv.URL + "\"\n" + tt.config
				if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(saved), 0o600); err != nil {
					t.Fatal(err)
				}
				m := newSetupModel()
				if err := m.openTarget(section); err != nil {
					t.Fatal(err)
				}
				m.values[authKey] = tt.auth
				m.refreshVisibleFields()
				maps.Copy(m.values, tt.edit)

				err := m.provs[m.pidx].validate(m.values)
				if tt.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
						t.Fatalf("check error = %v, want %q", err, tt.wantErr)
					}
					return
				}
				if err != nil {
					t.Fatalf("check error = %v", err)
				}
				m.persistAndDone(false)
				got := rawSection(section)
				delete(got, "url")
				if !maps.Equal(got, tt.want) {
					t.Errorf("saved %v, want %v", got, tt.want)
				}
			})
		}
	}
}

// TestSetupOwnsEveryBodyKey checks that owned lists each key that a body
// writes in any picker mode. A key that one mode writes and another mode
// leaves out must be owned, or its old value stays after a mode change.
func TestSetupOwnsEveryBodyKey(t *testing.T) {
	for _, spec := range providers() {
		t.Run(spec.section, func(t *testing.T) {
			values := map[string]string{"user_id": "u"}
			for _, f := range spec.fields {
				values[f.key] = "x"
			}
			modes := []string{""}
			if spec.picker != nil {
				modes = modes[:0]
				for _, o := range spec.picker.options {
					modes = append(modes, o.value)
				}
			}
			for _, mode := range modes {
				if spec.picker != nil {
					values[spec.picker.key] = mode
				}
				for _, e := range spec.body(values) {
					if !slices.Contains(spec.owned, e.Key) {
						t.Errorf("mode %q writes %s, but owned does not list it", mode, e.Key)
					}
				}
			}
		})
	}
}

// menuIndexForSection locates the menu entry for provider section.
func menuIndexForSection(t *testing.T, m *setupModel, section string) int {
	t.Helper()
	for i, e := range m.menuEntries {
		if e.kind == menuProvider && m.provs[e.provIdx].section == section {
			return i
		}
	}
	t.Fatalf("no menu entry for provider section [%s]", section)
	return -1
}

// saveSetup saves values for section the way the wizard does after a
// successful probe.
func saveSetup(t *testing.T, section string, values map[string]string) {
	t.Helper()
	m := newSetupModel()
	m.pidx = -1
	for i, p := range m.provs {
		if p.section == section {
			m.pidx = i
			break
		}
	}
	if m.pidx < 0 {
		t.Fatalf("no provider spec for [%s]", section)
	}
	m.values = values
	m.persistAndDone(false)
	if m.saveFailed != nil {
		t.Fatalf("save [%s]: %v", section, m.saveFailed)
	}
}

// bodyValues returns a setup body as a map from key to TOML value.
func bodyValues(body []config.KeyValue) map[string]string {
	values := make(map[string]string, len(body))
	for _, e := range body {
		values[e.Key] = e.Value
	}
	return values
}

// checkBody reports each key of want that body lacks or sets to another value.
func checkBody(t *testing.T, body []config.KeyValue, want map[string]string) {
	t.Helper()
	got := bodyValues(body)
	for key, value := range want {
		if v, ok := got[key]; !ok || v != value {
			t.Errorf("body %s = %q, want %q\nbody: %q", key, v, value, body)
		}
	}
}
