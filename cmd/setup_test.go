package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/plex"
)

// keyPress builds a synthetic key event matching what the runtime sends.
func keyPress(code rune, text string) tea.KeyPressMsg {
	return tea.KeyPressMsg(tea.Key{Code: code, Text: text})
}

func TestMenuNavigation(t *testing.T) {
	m := newSetupModel()

	// Down twice from index 0.
	m.handleKey(keyPress(tea.KeyDown, ""))
	m.handleKey(keyPress(tea.KeyDown, ""))
	if m.menuCursor != 2 {
		t.Fatalf("menuCursor = %d, want 2", m.menuCursor)
	}

	// Up once.
	m.handleKey(keyPress(tea.KeyUp, ""))
	if m.menuCursor != 1 {
		t.Fatalf("after up: menuCursor = %d, want 1", m.menuCursor)
	}

	// Down past the end clamps.
	for i := 0; i < 99; i++ {
		m.handleKey(keyPress(tea.KeyDown, ""))
	}
	if want := len(m.menuEntries) - 1; m.menuCursor != want {
		t.Fatalf("clamped menuCursor = %d, want %d", m.menuCursor, want)
	}
}

// TestPickerSelectionFiltersFields verifies that picking the Jellyfin
// "API token" option hides the user/password fields and vice versa.
func TestPickerSelectionFiltersFields(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	m := newSetupModel()

	jfIdx := -1
	for i, p := range m.provs {
		if p.section == "jellyfin" {
			jfIdx = i
			break
		}
	}
	if jfIdx < 0 {
		t.Fatal("jellyfin spec missing")
	}

	m.menuCursor = menuIndexForSection(t, m, "jellyfin")
	m.handleKey(keyPress(tea.KeyEnter, "")) // open picker
	if m.stage != stagePicker {
		t.Fatalf("stage = %v, want stagePicker", m.stage)
	}

	// Pick "API token" (option 0).
	m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.stage != stageForm {
		t.Fatalf("stage = %v, want stageForm", m.stage)
	}

	// Visible fields should be url + token, not user + password.
	visibleKeys := map[string]bool{}
	for _, idx := range m.visible {
		visibleKeys[m.provs[jfIdx].fields[idx].key] = true
	}
	if !visibleKeys["url"] || !visibleKeys["token"] {
		t.Fatalf("token mode missing url/token; got %v", visibleKeys)
	}
	if visibleKeys["user"] || visibleKeys["password"] {
		t.Fatalf("token mode should hide user/password; got %v", visibleKeys)
	}

	// Switch back, pick password mode, verify the inverse.
	m.stage = stagePicker
	m.values = map[string]string{}
	m.pickerCursor = 1
	m.handleKey(keyPress(tea.KeyEnter, ""))
	visibleKeys = map[string]bool{}
	for _, idx := range m.visible {
		visibleKeys[m.provs[jfIdx].fields[idx].key] = true
	}
	if !visibleKeys["user"] || !visibleKeys["password"] {
		t.Fatalf("password mode missing user/password; got %v", visibleKeys)
	}
	if visibleKeys["token"] {
		t.Fatalf("password mode should hide token; got %v", visibleKeys)
	}
}

func TestPlexPickerSelectionFiltersFields(t *testing.T) {
	// No saved token, so the picker offers the two sign-in modes.
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	m := newSetupModel()
	plexIdx := plexSetupIndex(t, m)

	m.startProvider(plexIdx)
	m.pickerCursor = 0
	m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.stage != stageForm || len(m.visible) != 1 || m.provs[plexIdx].fields[m.visible[0]].key != "libraries" {
		t.Fatalf("account mode visible fields = %v", m.visible)
	}

	m.stage = stagePicker
	m.values = map[string]string{}
	m.pickerCursor = 1
	m.handleKey(keyPress(tea.KeyEnter, ""))
	var keys []string
	for _, idx := range m.visible {
		keys = append(keys, m.provs[plexIdx].fields[idx].key)
	}
	if got := strings.Join(keys, ","); got != "url,token,libraries" {
		t.Fatalf("manual mode visible fields = %q", got)
	}
}

func TestPlexAuthServerSelectionSavesAccountConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	m := newSetupModel()
	m.pidx = plexSetupIndex(t, m)
	m.values = map[string]string{keyPlexAuth: "account", "libraries": "Music"}
	m.stage = stageValidating
	m.plex.pending = &plexPendingSignIn{token: "account-token", clientID: "client-1"}

	m.Update(plexAuthDoneMsg{
		clientID: "client-1",
		token:    "account-token",
		servers: []plex.ReachableServer{
			{Name: "Home", ClientIdentifier: "home", URL: "https://home.plex.direct:32400", Owned: true},
			{Name: "Shared", ClientIdentifier: "shared", URL: "https://shared.plex.direct:32400"},
		},
	})
	if m.stage != stagePlexServer {
		t.Fatalf("stage = %v, want stagePlexServer", m.stage)
	}
	m.handleKey(keyPress(tea.KeyDown, ""))
	m.handleKey(keyPress(tea.KeyEnter, ""))

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Plex.URL != "https://shared.plex.direct:32400" || cfg.Plex.Token != "account-token" ||
		cfg.Plex.ClientID != "client-1" || cfg.Plex.ServerID != "shared" {
		t.Fatalf("saved Plex config = %+v", cfg.Plex)
	}
	if got := strings.Join(cfg.Plex.Libraries, ","); got != "Music" {
		t.Fatalf("libraries = %q", got)
	}
}

// Ctrl+C while servers are being found revokes the approved sign-in, and
// the discovery result that arrives later is not saved.
func TestPlexQuitDuringDiscoveryRevokes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	revoked := ""
	orig := plexSignOut
	plexSignOut = func(_ context.Context, token, clientID string) error {
		revoked = token + "/" + clientID
		return nil
	}
	t.Cleanup(func() { plexSignOut = orig })

	m := newSetupModel()
	m.pidx = plexSetupIndex(t, m)
	m.values = map[string]string{keyPlexAuth: "account"}
	m.stage = stageValidating
	m.Update(plexAuthApprovedMsg{api: plex.NewAccountAPI(), clientID: "client-1", token: "account-token"})
	_, cmd := m.handleKey(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
	if cmd == nil || m.stage != stageValidating {
		t.Fatalf("stage = %v, want the revoke to run", m.stage)
	}
	m.Update(plexAuthDoneMsg{clientID: "client-1", token: "account-token", servers: []plex.ReachableServer{
		{Name: "Home", ClientIdentifier: "home", URL: "https://home.plex.direct:32400", Owned: true},
	}})
	if _, err := os.Stat(filepath.Join(dir, "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("a cancelled sign-in was saved: %v", err)
	}
	var quit bool
	for _, c := range cmd().(tea.BatchMsg) {
		if msg, ok := c().(plexDiscardDoneMsg); ok {
			if _, next := m.Update(msg); next != nil {
				_, quit = next().(tea.QuitMsg)
			}
		}
	}
	if revoked != "account-token/client-1" || !quit {
		t.Fatalf("revoked %q, quit %v; want the approved token revoked, then quit", revoked, quit)
	}
}

func TestPlexAuthApprovalShowsServerDiscovery(t *testing.T) {
	m := newSetupModel()
	m.pidx = plexSetupIndex(t, m)
	m.values = map[string]string{keyPlexAuth: "account"}
	m.stage = stageValidating
	m.plex.authURL = "https://app.plex.tv/auth"

	_, cmd := m.Update(plexAuthApprovedMsg{api: plex.NewAccountAPI(), clientID: "client-1", token: "token"})
	if cmd == nil || m.plex.authURL != "" || m.plex.authStatus != "Finding reachable Plex servers…" {
		t.Fatalf("cmd = %v, authURL = %q, status = %q", cmd != nil, m.plex.authURL, m.plex.authStatus)
	}
	if view := m.viewValidating(); !strings.Contains(view, "Finding reachable Plex servers") {
		t.Fatalf("view = %q", view)
	}
}

func TestPlexSetupReusesClientIdentifier(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[plex]\nurl = \"https://plex\"\ntoken = \"token\"\nclient_id = \"existing-client\"\nserver_id = \"server\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := plexSetupClientID()
	if err != nil {
		t.Fatal(err)
	}
	if got != "existing-client" {
		t.Fatalf("client ID = %q, want existing-client", got)
	}
}

// TestEmbyPickerSelectionFiltersFields mirrors TestPickerSelectionFiltersFields
// for the Emby provider, which uses the same token/password picker shape.
func TestEmbyPickerSelectionFiltersFields(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	m := newSetupModel()

	embyIdx := -1
	for i, p := range m.provs {
		if p.section == "emby" {
			embyIdx = i
			break
		}
	}
	if embyIdx < 0 {
		t.Fatal("emby spec missing")
	}

	tests := []struct {
		name         string
		pickerCursor int
		wantVisible  []string
		wantHidden   []string
	}{
		{"API key", 0, []string{"url", "token", "user"}, []string{"password"}},
		{"password", 1, []string{"url", "user", "password"}, []string{"token"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m.menuCursor = menuIndexForSection(t, m, "emby")
			m.stage = stageMenu
			m.values = map[string]string{}
			m.handleKey(keyPress(tea.KeyEnter, "")) // open picker
			if m.stage != stagePicker {
				t.Fatalf("stage = %v, want stagePicker", m.stage)
			}
			m.pickerCursor = tc.pickerCursor
			m.handleKey(keyPress(tea.KeyEnter, "")) // select picker option
			if m.stage != stageForm {
				t.Fatalf("stage = %v, want stageForm", m.stage)
			}
			visible := map[string]bool{}
			for _, idx := range m.visible {
				visible[m.provs[embyIdx].fields[idx].key] = true
			}
			for _, k := range tc.wantVisible {
				if !visible[k] {
					t.Errorf("field %q not visible; got %v", k, visible)
				}
			}
			for _, k := range tc.wantHidden {
				if visible[k] {
					t.Errorf("field %q should be hidden; got %v", k, visible)
				}
			}
		})
	}
}

// TestRequiredFieldBlocksSubmit ensures pressing Enter on the last field
// without filling required values keeps the user on the form with an inline
// error rather than silently saving or discarding edits.
func TestRequiredFieldBlocksSubmit(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	m := newSetupModel()
	m.menuCursor = menuIndexForSection(t, m, "navidrome")
	m.handleKey(keyPress(tea.KeyEnter, "")) // open form (no picker)
	if m.stage != stageForm {
		t.Fatalf("stage = %v, want stageForm", m.stage)
	}

	// Submit immediately with all fields blank.
	m.submitForm()
	if m.stage != stageForm {
		t.Fatalf("stage = %v, want stageForm (inline error)", m.stage)
	}
	if m.formErr == nil || !strings.Contains(m.formErr.Error(), "required") {
		t.Fatalf("formErr = %v, want a 'required' error", m.formErr)
	}
	if m.formErrKey != "url" {
		t.Fatalf("formErrKey = %q, want url", m.formErrKey)
	}
}

// TestSubmitFormEnvRef checks that setup rejects a $NAME value that names
// an unset or empty variable, which config.Load reads as empty. It also
// checks that the probe gets the value of a set variable and that the form
// keeps the reference for the save. The URL check reads a url variable.
func TestSubmitFormEnvRef(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	t.Setenv("CLIAMP_TEST_SETUP_PASS", "from-env")
	t.Setenv("CLIAMP_TEST_SETUP_EMPTY", "")
	t.Setenv("CLIAMP_TEST_SETUP_URL", "https://env.example.com/")
	t.Setenv("CLIAMP_TEST_SETUP_BAD_URL", "env.example.com")
	t.Setenv("Secret1", "")
	os.Unsetenv("Secret1")

	const typedURL = "https://music.example.com/"
	tests := []struct {
		name         string
		url          string // "" means typedURL
		password     string
		wantErr      string
		wantProbe    string
		wantProbeURL string
		wantURL      string // url that the form keeps for the save
	}{
		{name: "unset variable", password: "$Secret1", wantErr: "environment variable"},
		{name: "unset variable in braces", password: "${CLIAMP_TEST_SETUP_UNSET}", wantErr: "environment variable"},
		{name: "empty variable", password: "$CLIAMP_TEST_SETUP_EMPTY", wantErr: "environment variable"},
		{name: "set variable", password: "${CLIAMP_TEST_SETUP_PASS}", wantProbe: "from-env",
			wantProbeURL: "https://music.example.com", wantURL: "https://music.example.com"},
		{name: "literal dollar", password: "p@$$w0rd", wantProbe: "p@$$w0rd",
			wantProbeURL: "https://music.example.com", wantURL: "https://music.example.com"},
		{name: "url from a variable", url: "${CLIAMP_TEST_SETUP_URL}", password: "pw", wantProbe: "pw",
			wantProbeURL: "https://env.example.com/", wantURL: "${CLIAMP_TEST_SETUP_URL}"},
		{name: "url variable without a scheme", url: "$CLIAMP_TEST_SETUP_BAD_URL", password: "pw", wantErr: "http://"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newSetupModel()
			m.menuCursor = menuIndexForSection(t, m, "navidrome")
			m.handleKey(keyPress(tea.KeyEnter, "")) // open form (no picker)
			probed, probedURL := "not probed", ""
			m.provs[m.pidx].validate = func(v map[string]string) error {
				probed, probedURL = v["password"], v["url"]
				return nil
			}
			m.values["url"] = typedURL
			if tt.url != "" {
				m.values["url"] = tt.url
			}
			m.values["user"] = "alice"
			m.values["password"] = tt.password

			_, cmd := m.submitForm()
			if tt.wantErr != "" {
				if m.stage != stageForm || m.formErr == nil || !strings.Contains(m.formErr.Error(), tt.wantErr) {
					t.Fatalf("stage = %v, formErr = %v, want inline error with %q", m.stage, m.formErr, tt.wantErr)
				}
				if tt.wantErr == "environment variable" {
					if key := m.provs[m.pidx].fields[m.visible[m.fcursor]].key; key != "password" {
						t.Errorf("cursor on %q, want password", key)
					}
				}
				if cmd != nil {
					t.Error("submitForm started a probe")
				}
				return
			}
			if m.stage != stageValidating {
				t.Fatalf("stage = %v, want stageValidating; formErr = %v", m.stage, m.formErr)
			}
			for _, c := range cmd().(tea.BatchMsg) {
				if msg, ok := c().(validateDoneMsg); ok && msg.err != nil {
					t.Fatalf("probe error: %v", msg.err)
				}
			}
			if probed != tt.wantProbe {
				t.Errorf("probe got password %q, want %q", probed, tt.wantProbe)
			}
			if probedURL != tt.wantProbeURL {
				t.Errorf("probe got url %q, want %q", probedURL, tt.wantProbeURL)
			}
			if m.values["password"] != tt.password {
				t.Errorf("form password = %q, want %q for the save", m.values["password"], tt.password)
			}
			if m.values["url"] != tt.wantURL {
				t.Errorf("form url = %q, want %q for the save", m.values["url"], tt.wantURL)
			}
		})
	}
}

// TestPasteIntoActiveField checks that bracketed-paste content lands in
// the focused field, with newlines stripped (Spotify Client IDs sometimes
// arrive with a trailing newline from the source app).
func TestPasteIntoActiveField(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	m := newSetupModel()
	m.menuCursor = menuIndexForSection(t, m, "spotify")
	m.handleKey(keyPress(tea.KeyEnter, "")) // opens picker (custom is first, default cursor)
	if m.stage != stagePicker {
		t.Fatalf("stage = %v, want stagePicker", m.stage)
	}
	m.handleKey(keyPress(tea.KeyEnter, "")) // confirm "custom" → opens form
	if m.stage != stageForm {
		t.Fatalf("stage = %v, want stageForm after picker", m.stage)
	}

	m.handlePaste("abc123def\n")
	if got := m.values["client_id"]; got != "abc123def" {
		t.Fatalf("after paste: client_id = %q, want %q", got, "abc123def")
	}

	// A second paste appends.
	m.handlePaste("XYZ")
	if got := m.values["client_id"]; got != "abc123defXYZ" {
		t.Fatalf("after second paste: client_id = %q", got)
	}

	// Pasting outside the form (e.g. on the menu) is a no-op.
	m.stage = stageMenu
	before := m.values["client_id"]
	m.handlePaste("should not land")
	if m.values["client_id"] != before {
		t.Fatalf("paste leaked across stages: %q", m.values["client_id"])
	}
}

func TestBandcampSetupBody(t *testing.T) {
	spec := providerSpec{}
	for _, p := range providers() {
		if p.section == "bandcamp" {
			spec = p
			break
		}
	}
	if spec.section == "" {
		t.Fatal("bandcamp spec missing")
	}

	// Fan Settings copies credentials with a stray space; the Bandcamp spec
	// trims them itself (the wizard stores other providers' values verbatim).
	body := spec.body(map[string]string{"user": " fan", "password": "secret "})
	checkBody(t, body, map[string]string{"user": `"fan"`, "password": `"secret"`})

	// Bandcamp's ping does not validate credentials, so the spec must define
	// a live validate probe (it uses an authenticated call instead).
	if spec.validate == nil {
		t.Fatal("bandcamp spec must define a validate probe")
	}
}

func TestNetEaseSetupBody(t *testing.T) {
	spec := providerSpec{}
	for _, p := range providers() {
		if p.section == "netease" {
			spec = p
			break
		}
	}
	if spec.section == "" {
		t.Fatal("netease spec missing")
	}
	body := spec.body(map[string]string{
		keyNetEaseBrowser: "chrome",
		"user_id":         "42",
	})
	checkBody(t, body, map[string]string{"enabled": "true", "cookies_from": `"chrome"`, "user_id": `"42"`})
}

// TestSaveAnywayClearsStaleValidationError covers a regression where
// choosing "Save anyway" after a failed validation probe saved the config
// correctly but left the stale connection error in place, so the result
// screen kept showing "Validation failed" / the raw error instead of the
// intended "Saved without verification" message.
func TestSaveAnywayClearsStaleValidationError(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))

	m := newSetupModel()
	m.pidx = -1
	for i, p := range m.provs {
		if p.section == "navidrome" {
			m.pidx = i
			break
		}
	}
	if m.pidx < 0 {
		t.Fatal("navidrome spec missing")
	}
	m.values = map[string]string{"url": "http://example.com", "user": "alice", "password": "secret"}

	m.onValidateDone(errors.New("dial tcp: connection refused"), nil)
	if !m.awaitingSave || m.resultErr == nil {
		t.Fatalf("onValidateDone(err) should prompt to save anyway; awaitingSave=%v resultErr=%v", m.awaitingSave, m.resultErr)
	}

	m.resultKey(keyPress('y', "y"))
	if m.awaitingSave {
		t.Fatal("pressing y should clear awaitingSave")
	}
	if m.saveFailed != nil {
		t.Fatalf("saveFailed = %v, want nil", m.saveFailed)
	}
	if m.resultErr != nil {
		t.Fatalf("resultErr = %v, want nil after a successful save-anyway", m.resultErr)
	}
	if !m.resultWarning {
		t.Fatal("resultWarning should be true after save-anyway")
	}

	view := m.viewResult()
	if strings.Contains(view, "connection refused") || strings.Contains(view, "Validation failed") {
		t.Fatalf("view still shows the stale validation error: %q", view)
	}
	if !strings.Contains(view, "Saved without verification") {
		t.Fatalf("view missing the save-anyway success message: %q", view)
	}
}

func TestQobuzSetupBody(t *testing.T) {
	spec := providerSpec{}
	for _, p := range providers() {
		if p.section == "qobuz" {
			spec = p
			break
		}
	}
	if spec.section == "" {
		t.Fatal("qobuz spec missing")
	}

	// Explicit quality selection.
	checkBody(t, spec.body(map[string]string{keyQobuzQuality: "27"}), map[string]string{"enabled": "true", "quality": "27"})

	// Default quality when none picked.
	checkBody(t, spec.body(map[string]string{}), map[string]string{"quality": "6"})

	// No live probe (auth happens interactively in the TUI).
	if spec.validate != nil {
		t.Fatal("qobuz spec should not define a validate probe")
	}
}

func TestTidalSetupBody(t *testing.T) {
	spec := providerSpec{}
	for _, p := range providers() {
		if p.section == "tidal" {
			spec = p
			break
		}
	}
	if spec.section == "" {
		t.Fatal("tidal spec missing")
	}

	// Explicit quality selection.
	checkBody(t, spec.body(map[string]string{keyTidalQuality: "hires"}), map[string]string{"enabled": "true", "quality": `"hires"`})

	// Default quality when none picked.
	checkBody(t, spec.body(map[string]string{}), map[string]string{"quality": `"lossless"`})

	// No live probe (auth happens interactively in the TUI).
	if spec.validate != nil {
		t.Fatal("tidal spec should not define a validate probe")
	}
}

func TestTelegramSetupBody(t *testing.T) {
	var spec providerSpec
	for _, p := range providers() {
		if p.section == "telegram" {
			spec = p
			break
		}
	}
	if spec.section == "" {
		t.Fatal("telegram spec missing")
	}

	// The sign-in needs the terminal, so setup offers it after the wizard
	// instead of probing here.
	if spec.validate != nil {
		t.Fatal("telegram spec should not define a validate probe")
	}
	if spec.signIn == nil {
		t.Fatal("telegram spec should offer the sign-in after saving")
	}

	const hash = "0123456789abcdef0123456789abcdef"
	checkBody(t, spec.body(map[string]string{
		"api_id": "123456", "api_hash": hash, "phone": "+5491100000000",
		"password": "pw", "chats": "deezload2bot, @mygroup", "buffer_mb": "4",
	}), map[string]string{
		"api_id":    "123456",
		"api_hash":  `"` + hash + `"`,
		"phone":     `"+5491100000000"`,
		"password":  `"pw"`,
		"chats":     `["deezload2bot", "mygroup"]`,
		"buffer_mb": "4",
	})

	// An id written by the picker survives as typed.
	checkBody(t, spec.body(map[string]string{
		"api_id": "123456", "api_hash": hash, "phone": "+5491100000000",
		"chats": "ch:1:2, @mygroup",
	}), map[string]string{"chats": `["ch:1:2", "mygroup"]`})

	// A t.me link is accepted and reduced to the username.
	checkBody(t, spec.body(map[string]string{
		"api_id": "123456", "api_hash": hash, "phone": "+5491100000000",
		"chats": "https://t.me/deezload2bot",
	}), map[string]string{"chats": `["deezload2bot"]`})

	// The optional keys stay out, and the buffer falls back to 1 MiB.
	checkBody(t, spec.body(map[string]string{
		"api_id": "123456", "api_hash": hash, "phone": "+5491100000000",
	}), map[string]string{
		"api_id":    "123456",
		"api_hash":  `"` + hash + `"`,
		"phone":     `"+5491100000000"`,
		"buffer_mb": "1",
	})

	valid := map[string]string{"api_id": "123456", "api_hash": hash, "phone": "+5491100000000"}
	if err := spec.extraValidate(valid); err != nil {
		t.Fatalf("extraValidate rejected a valid config: %v", err)
	}
	// A number copied with spaces, dashes and parentheses still counts.
	spaced := map[string]string{"api_id": "123456", "api_hash": hash, "phone": "+54 (9) 11 1234-5678"}
	if err := spec.extraValidate(spaced); err != nil {
		t.Fatalf("extraValidate rejected a spaced phone: %v", err)
	}
	withChats := map[string]string{"api_id": "123456", "api_hash": hash, "phone": "+5491100000000", "chats": "deezload2bot, @my_group, ch:1:2"}
	if err := spec.extraValidate(withChats); err != nil {
		t.Fatalf("extraValidate rejected the chat list: %v", err)
	}
	for name, values := range map[string]map[string]string{
		"api_id is not a number": {"api_id": "abc", "api_hash": hash, "phone": "+1"},
		"api_id is zero":         {"api_id": "0", "api_hash": hash, "phone": "+1"},
		"api_hash is short":      {"api_id": "123456", "api_hash": "nope", "phone": "+1"},
		"buffer is zero":         {"api_id": "123456", "api_hash": hash, "phone": "+5491100000000", "buffer_mb": "0"},
		"phone is too short":     {"api_id": "123456", "api_hash": hash, "phone": "+1"},
		"chats has spaces":       {"api_id": "123456", "api_hash": hash, "phone": "+5491100000000", "chats": "my group"},
	} {
		if err := spec.extraValidate(values); err == nil {
			t.Errorf("extraValidate accepted %s", name)
		}
	}

	label, action := spec.signIn(map[string]string{
		"api_id": "123456", "api_hash": hash, "phone": "+5491100000000", "buffer_mb": "4",
	})
	if label == "" || action == nil {
		t.Fatalf("signIn label = %q, action set = %v; want both", label, action != nil)
	}
	cfg := telegramConfigFrom(map[string]string{
		"api_id": "123456", "api_hash": hash, "phone": "+5491100000000", "buffer_mb": "4",
	})
	if cfg.AppID != 123456 || cfg.AppHash != hash || cfg.Phone != "+5491100000000" || cfg.BufferMB != 4 {
		t.Fatalf("telegramConfigFrom = %+v", cfg)
	}

	// Env variable references in string fields expand for validation and runtime config.
	t.Setenv("TEST_TG_HASH", hash)
	t.Setenv("TEST_TG_PHONE", "+5491100000000")
	t.Setenv("TEST_TG_PASS", "top-secret")
	envVals := map[string]string{
		"api_id": "123456", "api_hash": "$TEST_TG_HASH", "phone": "${TEST_TG_PHONE}", "password": "$TEST_TG_PASS", "buffer_mb": "2",
	}
	if err := spec.extraValidate(envVals); err != nil {
		t.Fatalf("extraValidate(env refs) = %v, want nil", err)
	}
	envCfg := telegramConfigFrom(envVals)
	if envCfg.AppHash != hash || envCfg.Phone != "+5491100000000" || envCfg.Password != "top-secret" {
		t.Fatalf("telegramConfigFrom(env refs) = %+v, want expanded values", envCfg)
	}
}

func TestChatKey(t *testing.T) {
	tests := map[string]string{
		"u:123:456":    "u:123",
		"ch:-100:99":   "ch:-100",
		"c:42":         "c:42",
		"c:42:9":       "",
		"u:123":        "",
		"deezload2bot": "",
		"@mygroup":     "",
	}
	for in, want := range tests {
		if got := chatKey(in); got != want {
			t.Errorf("chatKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckedChatsMatchesStaleHashes(t *testing.T) {
	options := []chatOption{
		{ID: "ch:1:111", Name: "A"},
		{ID: "u:2:222", Name: "B"},
		{ID: "c:3", Name: "C"},
	}
	checked := checkedChats(options, []string{"ch:1:999", "c:3"})
	if !checked[0] || checked[1] || !checked[2] {
		t.Fatalf("checked = %v, want options 0 and 2", checked)
	}
}

func TestApplyChatsAllMeansNoFilter(t *testing.T) {
	m := newSetupModel()
	m.pidx = 0
	m.stage = stageChats
	m.chatItems = []chatOption{{ID: "ch:1:1", Name: "A"}, {ID: "u:2:2", Name: "B"}}

	m.chatChecked = map[int]bool{0: true}
	m.chatTouched = true
	m.applyChats()
	if got := m.values["chats"]; got != "ch:1:1" {
		t.Fatalf("chats = %q, want ch:1:1", got)
	}

	m.chatChecked = map[int]bool{0: true, 1: true}
	m.chatTouched = true
	m.applyChats()
	if got := m.values["chats"]; got != "" {
		t.Fatalf("chats = %q, want empty for every chat", got)
	}
}

// TestApplyChatsWithoutSelectionKeepsTheList covers the trap of opening the
// checklist and pressing enter on a row: it must not clear the saved chats.
func TestApplyChatsWithoutSelectionKeepsTheList(t *testing.T) {
	m := newSetupModel()
	m.pidx = 0
	m.stage = stageChats
	m.chatItems = []chatOption{{ID: "ch:1:1", Name: "A"}, {ID: "u:2:2", Name: "B"}}
	m.values = map[string]string{"chats": "ch:1:1"}

	m.applyChats()

	if got := m.values["chats"]; got != "ch:1:1" {
		t.Fatalf("chats = %q, want the saved list untouched", got)
	}
	if m.chatNote == "" {
		t.Fatal("a no-op apply should explain that space selects")
	}
	if m.stage != stageChats {
		t.Fatalf("stage = %v; an apply with nothing picked should stay in the checklist", m.stage)
	}
}

func TestTypedReplacesPrefilledSecret(t *testing.T) {
	secret := fieldSpec{key: "api_hash", secret: true}
	prefilled := map[string]string{"api_hash": "old"}
	if got := typed(secret, "old", "x", prefilled); got != "x" {
		t.Fatalf("first keystroke = %q, want the new value only", got)
	}
	if got := typed(secret, "x", "y", prefilled); got != "xy" {
		t.Fatalf("second keystroke = %q, want the value appended", got)
	}
	plain := fieldSpec{key: "phone"}
	if got := typed(plain, "+54", "9", map[string]string{"phone": "+54"}); got != "+549" {
		t.Fatalf("plain field = %q, want the value appended", got)
	}
}

func TestTelegramSetupPrefill(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	const hash = "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(path, []byte(`
[telegram]
api_id = 123456
api_hash = "`+hash+`"
phone = "+5491100000000"
password = "pw"
chats = ["ch:1:2"]
buffer_mb = 4
`), 0o600); err != nil {
		t.Fatal(err)
	}

	m := newSetupModel()
	idx := -1
	for i, p := range m.provs {
		if p.section == "telegram" {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatal("telegram spec missing")
	}
	m.startProvider(idx)

	want := map[string]string{
		"api_id":    "123456",
		"api_hash":  hash,
		"phone":     "+5491100000000",
		"password":  "pw",
		"chats":     "ch:1:2",
		"buffer_mb": "4",
	}
	for key, value := range want {
		if got := m.values[key]; got != value {
			t.Errorf("prefill %s = %q, want %q", key, got, value)
		}
	}
}

func TestEscapeWithChangesAsksToSave(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))

	m := newSetupModel()
	m.pidx = -1
	for i, p := range m.provs {
		if p.section == "telegram" {
			m.pidx = i
			break
		}
	}
	if m.pidx < 0 {
		t.Fatal("telegram spec missing")
	}
	m.values = map[string]string{
		"api_id": "123456", "api_hash": "0123456789abcdef0123456789abcdef",
		"phone": "+5491100000000", "buffer_mb": "1",
	}
	m.prefilled = map[string]string{}
	m.refreshVisibleFields()

	m.formKey(keyPress(tea.KeyEscape, ""))
	if m.stage != stageConfirm {
		t.Fatalf("stage = %v, want the save question", m.stage)
	}
	if view := m.viewConfirm(); !strings.Contains(view, "Save the changes") {
		t.Fatalf("confirm view = %q", view)
	}

	// n throws the edits away and goes back to the menu.
	m.confirmKey(keyPress('n', "n"))
	if m.stage != stageMenu {
		t.Fatalf("stage = %v, want the menu after discard", m.stage)
	}
}

func TestEscapeWithChangesSavesOnYes(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))

	m := newSetupModel()
	m.pidx = -1
	for i, p := range m.provs {
		if p.section == "telegram" {
			m.pidx = i
			break
		}
	}
	if m.pidx < 0 {
		t.Fatal("telegram spec missing")
	}
	m.values = map[string]string{
		"api_id": "123456", "api_hash": "0123456789abcdef0123456789abcdef",
		"phone": "+5491100000000", "buffer_mb": "1",
	}
	m.prefilled = map[string]string{}
	m.refreshVisibleFields()

	m.formKey(keyPress(tea.KeyEscape, ""))
	m.confirmKey(keyPress('y', "y"))

	if m.stage != stageResult {
		t.Fatalf("stage = %v, want the result screen", m.stage)
	}
	if m.resultErr != nil || m.saveFailed != nil {
		t.Fatalf("save failed: resultErr=%v saveFailed=%v", m.resultErr, m.saveFailed)
	}
	if !strings.Contains(m.resultText, "Saved [telegram]") {
		t.Fatalf("resultText = %q", m.resultText)
	}
}

func TestEscapeWithoutChangesGoesToTheMenu(t *testing.T) {
	m := newSetupModel()
	m.pidx = 0
	m.values = map[string]string{"api_id": "123456"}
	m.prefilled = map[string]string{"api_id": "123456"}
	m.refreshVisibleFields()

	m.formKey(keyPress(tea.KeyEscape, ""))
	if m.stage != stageMenu {
		t.Fatalf("stage = %v, want the menu for an untouched form", m.stage)
	}
}

// TestTelegramSetupOffersSignInAfterSave checks the success screen offers the
// sign-in and that pressing s asks Setup to run it once the wizard exits.
func TestTelegramSetupOffersSignInAfterSave(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))

	m := newSetupModel()
	m.pidx = -1
	for i, p := range m.provs {
		if p.section == "telegram" {
			m.pidx = i
			break
		}
	}
	if m.pidx < 0 {
		t.Fatal("telegram spec missing")
	}
	m.values = map[string]string{
		"api_id": "123456", "api_hash": "0123456789abcdef0123456789abcdef",
		"phone": "+5491100000000", "buffer_mb": "1",
	}
	m.persistAndDone(false)
	if m.signInAction == nil {
		t.Fatal("a successful save should offer the sign-in")
	}
	if view := m.viewResult(); !strings.Contains(view, "Press s to sign in now") {
		t.Fatalf("result view missing the sign-in hint: %q", view)
	}

	m.resultKey(keyPress('s', "s"))
	if !m.signInRequested {
		t.Fatal("pressing s should request the sign-in after the wizard exits")
	}
}

func TestPlexSetupBody(t *testing.T) {
	var spec providerSpec
	for _, p := range providers() {
		if p.section == "plex" {
			spec = p
			break
		}
	}
	if spec.section == "" {
		t.Fatal("plex spec missing")
	}

	withLibraries := spec.body(map[string]string{
		"url":       "http://192.168.1.10:32400",
		"token":     "tok",
		"libraries": "Music, Jazz",
	})
	checkBody(t, withLibraries, map[string]string{
		"url": `"http://192.168.1.10:32400"`, "token": `"tok"`,
		"libraries": `["Music", "Jazz"]`,
	})

	noFilter := spec.body(map[string]string{"url": "http://x", "token": "tok"})
	if _, ok := bodyValues(noFilter)["libraries"]; ok {
		t.Fatalf("blank libraries field must not write a libraries key: %q", noFilter)
	}
}

func TestMixcloudSetupBody(t *testing.T) {
	var spec providerSpec
	for _, p := range providers() {
		if p.section == "mixcloud" {
			spec = p
			break
		}
	}
	if spec.section == "" {
		t.Fatal("mixcloud spec missing")
	}
	values := map[string]string{
		keyMixcloudBrowser: "firefox",
		"username":         "alice",
		"access_token":     "token",
		"styles":           "ambient, deep-house",
		"max_items":        " 75 ",
	}
	if err := spec.extraValidate(values); err != nil {
		t.Fatalf("extraValidate: %v", err)
	}
	checkBody(t, spec.body(values), map[string]string{
		"enabled": "true", "username": `"alice"`, "access_token": `"token"`,
		"cookies_from": `"firefox"`, "styles": `["ambient", "deep-house"]`,
		"max_items": "75",
	})
	publicOnly := spec.body(map[string]string{
		keyMixcloudBrowser: "none",
		"max_items":        "100",
	})
	if _, ok := bodyValues(publicOnly)["cookies_from"]; ok {
		t.Fatalf("public-only session must not write cookies_from: %q", publicOnly)
	}
	custom := spec.body(map[string]string{
		keyMixcloudBrowser: "custom",
		"cookies_from":     "chrome:Profile 1",
		"max_items":        "100",
	})
	checkBody(t, custom, map[string]string{"cookies_from": `"chrome:Profile 1"`})
	if spec.validate != nil {
		t.Fatal("mixcloud setup should not claim a live validation probe")
	}

	err := spec.extraValidate(map[string]string{"max_items": "bad"})
	if err == nil || !strings.Contains(err.Error(), "items per view") {
		t.Fatalf("validation error = %v, want items per view", err)
	}
}

// TestSetupValidateMatchesDocs checks the providers that docs/configuration.md
// and docs/cli.md name as checked during setup.
func TestSetupValidateMatchesDocs(t *testing.T) {
	want := map[string]bool{
		"navidrome": true, "lyrion": true, "bandcamp": true, "plex": true, "jellyfin": true,
		"emby": true, "audiobookshelf": true, "netease": true, "yandex": true,
		"spotify": false, "qobuz": false, "tidal": false, "ibroadcast": false, "soundcloud": false,
		"mixcloud": false, "ytmusic": false, "telegram": false,
	}
	specs := providers()
	if len(specs) != len(want) {
		t.Fatalf("setup has %d providers, the table has %d", len(specs), len(want))
	}
	for _, spec := range specs {
		t.Run(spec.section, func(t *testing.T) {
			wantValidate, ok := want[spec.section]
			if !ok {
				t.Fatalf("section %q is missing from the table", spec.section)
			}
			if got := spec.validate != nil; got != wantValidate {
				t.Fatalf("validate set = %v, want %v", got, wantValidate)
			}
		})
	}
}

func TestNetEasePickerSelectionFiltersFields(t *testing.T) {
	base := newSetupModel()
	neteaseIdx := -1
	for i, p := range base.provs {
		if p.section == "netease" {
			neteaseIdx = i
			break
		}
	}
	if neteaseIdx < 0 {
		t.Fatal("netease spec missing")
	}

	tests := []struct {
		name        string
		browser     string
		wantVisible int
		wantKey     string
	}{
		{"chrome hides cookies_from", "chrome", 0, ""},
		{"custom shows cookies_from", "custom", 1, "cookies_from"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := newSetupModel()
			m.pidx = neteaseIdx
			m.values = map[string]string{keyNetEaseBrowser: tc.browser}
			m.refreshVisibleFields()
			if len(m.visible) != tc.wantVisible {
				t.Fatalf("visible fields = %d, want %d", len(m.visible), tc.wantVisible)
			}
			if tc.wantVisible == 1 {
				field := m.provs[neteaseIdx].fields[m.visible[0]]
				if field.key != tc.wantKey {
					t.Fatalf("field = %q, want %q", field.key, tc.wantKey)
				}
			}
		})
	}
}

func TestYTMusicCustomModeIncludesOptionalCookies(t *testing.T) {
	var spec providerSpec
	for _, p := range providers() {
		if p.section == "ytmusic" {
			spec = p
			break
		}
	}
	if spec.section == "" {
		t.Fatal("ytmusic spec missing")
	}

	values := map[string]string{
		keyYTMusicMode:  "custom",
		"client_id":     "client",
		"client_secret": "secret",
		"cookies_from":  "firefox",
	}
	visible := make(map[string]bool)
	for _, field := range spec.fields {
		if field.onlyIf == nil || field.onlyIf(values) {
			visible[field.key] = true
		}
	}
	for _, key := range []string{"client_id", "client_secret", "cookies_from"} {
		if !visible[key] {
			t.Fatalf("custom mode hides %q", key)
		}
	}

	checkBody(t, spec.body(values), map[string]string{"cookies_from": `"firefox"`})
}

func TestChatsLoadedIgnoresStaleGeneration(t *testing.T) {
	m := newSetupModel()
	tgIdx := -1
	for i, p := range m.provs {
		if p.section == "telegram" {
			tgIdx = i
			break
		}
	}
	if tgIdx < 0 {
		t.Fatal("telegram spec missing")
	}
	m.pidx = tgIdx

	// Open picker (gen 1), cancel with esc (gen 2), reopen (gen 3).
	m.openChats()
	gen1 := m.chatLoadGen
	m.chatsKey(keyPress(tea.KeyEscape, ""))
	m.openChats()
	genCurrent := m.chatLoadGen
	if genCurrent <= gen1 {
		t.Fatalf("reopened generation = %d, want > %d", genCurrent, gen1)
	}

	tests := []struct {
		name        string
		msg         chatsLoadedMsg
		wantLoading bool
		wantCount   int
		wantFirstID string
	}{
		{
			name:        "stale generation is ignored",
			msg:         chatsLoadedMsg{gen: gen1, options: []chatOption{{ID: "ch:1:1", Name: "Stale"}}},
			wantLoading: true,
			wantCount:   0,
		},
		{
			name:        "wrong future generation is ignored",
			msg:         chatsLoadedMsg{gen: genCurrent + 1, options: []chatOption{{ID: "ch:2:2", Name: "Future"}}},
			wantLoading: true,
			wantCount:   0,
		},
		{
			name:        "current generation populates picker",
			msg:         chatsLoadedMsg{gen: genCurrent, options: []chatOption{{ID: "ch:3:3", Name: "Fresh"}}},
			wantLoading: false,
			wantCount:   1,
			wantFirstID: "ch:3:3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m.Update(tt.msg)
			if m.chatLoading != tt.wantLoading {
				t.Fatalf("chatLoading = %v, want %v", m.chatLoading, tt.wantLoading)
			}
			if len(m.chatItems) != tt.wantCount {
				t.Fatalf("len(chatItems) = %d, want %d", len(m.chatItems), tt.wantCount)
			}
			if tt.wantFirstID != "" && m.chatItems[0].ID != tt.wantFirstID {
				t.Fatalf("chatItems[0].ID = %q, want %q", m.chatItems[0].ID, tt.wantFirstID)
			}
		})
	}
}

func plexSetupIndex(t *testing.T, m *setupModel) int {
	t.Helper()
	for i, p := range m.provs {
		if p.section == "plex" {
			return i
		}
	}
	t.Fatal("plex spec missing")
	return -1
}

func TestPlexPickerOffersSignInOrSignOut(t *testing.T) {
	for _, tt := range []struct {
		name   string
		config string
		want   bool
	}{
		{name: "no config", want: false},
		{name: "signed in", config: "[plex]\nurl = \"https://plex\"\ntoken = \"t\"\n", want: true},
		{name: "signed out", config: "[plex]\nclient_id = \"c\"\nlibraries = [\"Music\"]\n", want: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			if tt.config != "" {
				if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(tt.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			m := newSetupModel()
			m.startProvider(plexSetupIndex(t, m))
			var got []string
			for _, o := range m.pickerOpts {
				got = append(got, o.value)
			}
			want := "account,manual"
			if tt.want {
				want = "libraries,signout"
			}
			if strings.Join(got, ",") != want {
				t.Fatalf("picker options = %v, want %s", got, want)
			}
		})
	}
}

func TestPlexSignOutRemovesCredentials(t *testing.T) {
	const account = "[plex]\nurl = \"https://home.plex.direct:32400\"\ntoken = \"account-token\"\nclient_id = \"client-1\"\nserver_id = \"server-1\"\nlibraries = [\"Music\"]\n"
	const manual = "[plex]\nurl = \"http://192.168.1.10:32400\"\ntoken = \"web-token\"\nlibraries = [\"Music\"]\n"
	for _, tt := range []struct {
		name       string
		config     string
		revokeErr  error
		wantRevoke bool
		wantURL    string
		wantClient string
		wantWarn   bool
		// wantWarnText is part of the warning title.
		wantWarnText string
	}{
		{name: "browser sign-in", config: account, wantRevoke: true, wantClient: "client-1"},
		{name: "revoke unconfirmed", config: account, revokeErr: errors.New("offline"), wantRevoke: true, wantClient: "client-1", wantWarn: true, wantWarnText: "could not confirm that Plex revoked the token"},
		{name: "token still accepted", config: account, revokeErr: plex.ErrTokenStillAccepted, wantRevoke: true, wantClient: "client-1", wantWarn: true, wantWarnText: "Plex did not revoke the token"},
		{name: "manual token", config: manual, wantURL: "http://192.168.1.10:32400"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(tt.config), 0o600); err != nil {
				t.Fatal(err)
			}
			revoked := ""
			orig := plexSignOut
			plexSignOut = func(_ context.Context, token, clientID string) error {
				revoked = token + "/" + clientID
				return tt.revokeErr
			}
			t.Cleanup(func() { plexSignOut = orig })

			m := newSetupModel()
			m.startProvider(plexSetupIndex(t, m))
			m.pickerCursor = slices.IndexFunc(m.pickerOpts, func(o pickerOption) bool { return o.value == "signout" })
			_, cmd := m.handleKey(keyPress(tea.KeyEnter, ""))
			if m.stage != stageValidating || cmd == nil {
				t.Fatalf("stage = %v, want stageValidating; resultErr = %v", m.stage, m.resultErr)
			}
			for _, c := range cmd().(tea.BatchMsg) {
				if msg, ok := c().(plexSignOutDoneMsg); ok {
					m.Update(msg)
				}
			}

			if got := revoked != ""; got != tt.wantRevoke {
				t.Fatalf("revoked = %q, want revoke %v", revoked, tt.wantRevoke)
			}
			if tt.wantRevoke && revoked != "account-token/client-1" {
				t.Fatalf("revoked %q, want the saved token and client", revoked)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Plex.Token != "" || cfg.Plex.ServerID != "" || cfg.Plex.URL != tt.wantURL || cfg.Plex.ClientID != tt.wantClient {
				t.Fatalf("Plex config after sign-out = %+v", cfg.Plex)
			}
			if len(cfg.Plex.Libraries) != 0 {
				t.Fatalf("libraries = %v, want removed", cfg.Plex.Libraries)
			}
			if m.stage != stageResult || m.resultWarning != tt.wantWarn || m.saveFailed != nil {
				t.Fatalf("result stage=%v warning=%v saveFailed=%v", m.stage, m.resultWarning, m.saveFailed)
			}
			if !strings.Contains(m.warnText, tt.wantWarnText) {
				t.Fatalf("warning = %q, want it to say %q", m.warnText, tt.wantWarnText)
			}
			if view := m.viewResult(); !strings.Contains(view, "Restart cliamp") {
				t.Fatalf("result does not mention the restart:\n%s", view)
			}
		})
	}
}

// With a saved login, setup changes the library filter and leaves every
// other key of [plex] as it is in the file. Sign-out still works after it.
func TestPlexChangeLibrariesKeepsLogin(t *testing.T) {
	const account = "[plex]\nurl = \"https://home.plex.direct:32400\"\ntoken = \"account-token\"\nclient_id = \"client-1\"\nserver_id = \"server-1\"\n"
	for _, tt := range []struct {
		name   string
		config string
		typed  string
		want   string
	}{
		{name: "browser sign-in, new filter", config: account + "libraries = [\"Music\"]\n", typed: "Jazz, Live",
			want: account + "libraries = [\"Jazz\", \"Live\"]\n"},
		{name: "browser sign-in, first filter", config: account, typed: "Music",
			want: account + "libraries = [\"Music\"]\n"},
		{name: "browser sign-in, filter removed", config: account + "libraries = [\"Music\"]\n", typed: "",
			want: account},
		{name: "manual token as a reference", config: "[plex]\nurl = \"http://192.168.1.10:32400\"\ntoken = \"$PLEX_TOKEN\"\nlibraries = [\"Music\"]\n", typed: "Jazz",
			want: "[plex]\nurl = \"http://192.168.1.10:32400\"\ntoken = \"$PLEX_TOKEN\"\nlibraries = [\"Jazz\"]\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			t.Setenv("PLEX_TOKEN", "web-token")
			path := filepath.Join(dir, "config.toml")
			if err := os.WriteFile(path, []byte(tt.config), 0o600); err != nil {
				t.Fatal(err)
			}
			revoked := ""
			orig := plexSignOut
			plexSignOut = func(_ context.Context, token, clientID string) error {
				revoked = token + "/" + clientID
				return nil
			}
			t.Cleanup(func() { plexSignOut = orig })

			m := newSetupModel()
			m.startProvider(plexSetupIndex(t, m))
			if got := m.pickerOpts[m.pickerCursor].value; got != "libraries" {
				t.Fatalf("picker starts on %q, want libraries", got)
			}
			m.handleKey(keyPress(tea.KeyEnter, ""))
			if m.stage != stageForm || len(m.visible) != 1 || m.provs[m.pidx].fields[m.visible[0]].key != "libraries" {
				t.Fatalf("stage = %v, visible = %v; want a form with the libraries field only", m.stage, m.visible)
			}
			m.values["libraries"] = tt.typed
			if _, cmd := m.submitForm(); cmd != nil || m.stage != stageResult || m.saveFailed != nil {
				t.Fatalf("stage = %v, cmd = %v, saveFailed = %v; want a saved result without a network call", m.stage, cmd != nil, m.saveFailed)
			}
			if data, _ := os.ReadFile(path); string(data) != tt.want {
				t.Fatalf("config = %q, want %q", data, tt.want)
			}
			if revoked != "" {
				t.Fatalf("changing libraries revoked %q", revoked)
			}
			if view := m.viewResult(); !strings.Contains(view, "Saved the music libraries") || !strings.Contains(view, "Restart cliamp") {
				t.Fatalf("result view:\n%s", view)
			}

			// Back in the menu, the provider offers sign-out, and it
			// removes the login and the new filter.
			m.handleKey(keyPress(tea.KeyEnter, ""))
			if m.stage != stageMenu {
				t.Fatalf("stage = %v, want the menu", m.stage)
			}
			m.startProvider(plexSetupIndex(t, m))
			m.pickerCursor = slices.IndexFunc(m.pickerOpts, func(o pickerOption) bool { return o.value == "signout" })
			_, cmd := m.handleKey(keyPress(tea.KeyEnter, ""))
			if m.stage != stageValidating || cmd == nil {
				t.Fatalf("stage = %v, want the sign-out to run", m.stage)
			}
			for _, c := range cmd().(tea.BatchMsg) {
				if msg, ok := c().(plexSignOutDoneMsg); ok {
					m.Update(msg)
				}
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Plex.Token != "" || len(cfg.Plex.Libraries) != 0 || m.stage != stageResult || m.saveFailed != nil {
				t.Fatalf("after sign-out: config %+v, stage %v, saveFailed %v", cfg.Plex, m.stage, m.saveFailed)
			}
			if strings.Contains(tt.config, "server_id") && revoked != "account-token/client-1" {
				t.Fatalf("revoked %q, want the saved token and client", revoked)
			}
		})
	}
}

// Going from the libraries form back to the picker and signing out there
// runs the sign-out, not a save of the form.
func TestPlexSignOutAfterOpeningLibraries(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[plex]\nurl = \"http://192.168.1.10:32400\"\ntoken = \"web-token\"\nlibraries = [\"Music\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newSetupModel()
	m.startProvider(plexSetupIndex(t, m))
	m.handleKey(keyPress(tea.KeyEnter, ""))
	m.handleKey(keyPress(tea.KeyEscape, ""))
	if m.stage != stagePicker {
		t.Fatalf("stage = %v, want the picker after Esc on an unchanged form", m.stage)
	}
	m.handleKey(keyPress(tea.KeyDown, ""))
	_, cmd := m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.stage != stageValidating || !m.plex.busy || cmd == nil {
		t.Fatalf("stage = %v, busy = %v; want the sign-out to run", m.stage, m.plex.busy)
	}
	for _, c := range cmd().(tea.BatchMsg) {
		if msg, ok := c().(plexSignOutDoneMsg); ok {
			m.Update(msg)
		}
	}
	if data, _ := os.ReadFile(path); string(data) != "[plex]\nurl = \"http://192.168.1.10:32400\"\n" {
		t.Fatalf("config after sign-out = %q", data)
	}
	if !strings.Contains(m.resultText, "Removed the token") {
		t.Fatalf("result = %q, want the sign-out result", m.resultText)
	}
}

// When sign-out cannot write the config, the token stays in the file. The
// result then says what Plex did with the token, and a quit request does
// not close it.
func TestPlexSignOutReportsRevokeWhenSaveFails(t *testing.T) {
	for _, tt := range []struct {
		name    string
		msg     plexSignOutDoneMsg
		want    []string
		wantNot string
	}{
		{name: "revoked", msg: plexSignOutDoneMsg{account: true},
			want: []string{"Plex revoked the token.", "by hand"}, wantNot: "Authorized Devices"},
		{name: "still accepted", msg: plexSignOutDoneMsg{account: true, err: plex.ErrTokenStillAccepted},
			want: []string{"Plex did not revoke the token", "Authorized Devices", "by hand"}},
		{name: "unconfirmed", msg: plexSignOutDoneMsg{account: true, err: errors.New("offline")},
			want: []string{"could not confirm", "offline", "Authorized Devices", "by hand"}},
		{name: "manual token", msg: plexSignOutDoneMsg{},
			want: []string{"by hand"}, wantNot: "revoke"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newSetupModel()
			m.w, m.h = 100, 40
			m.pidx = plexSetupIndex(t, m)
			m.plex.busy = true
			m.plex.quitRequested = true
			notDir := filepath.Join(t.TempDir(), "file")
			if err := os.WriteFile(notDir, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CLIAMP_CONFIG_DIR", notDir)

			_, cmd := m.finishPlexSignOut(tt.msg)
			if cmd != nil || m.saveFailed == nil || m.stage != stageResult {
				t.Fatalf("cmd = %v, saveFailed = %v, stage = %v; want the failed write on screen", cmd != nil, m.saveFailed, m.stage)
			}
			view := ansi.Strip(m.viewResult())
			flat := strings.Join(strings.Fields(strings.NewReplacer("│", " ").Replace(view)), " ")
			if !strings.Contains(flat, "Failed to write config") {
				t.Fatalf("view does not report the write:\n%s", view)
			}
			for _, want := range tt.want {
				if !strings.Contains(flat, want) {
					t.Fatalf("view does not say %q:\n%s", want, view)
				}
			}
			if tt.wantNot != "" && strings.Contains(flat, tt.wantNot) {
				t.Fatalf("view says %q:\n%s", tt.wantNot, view)
			}
		})
	}
}

// A sign-in that Plex approved but setup does not save is revoked, so no
// unused device stays in the account: when no server is reachable, on Esc
// and on Ctrl+C at the server choice.
func TestPlexDiscardsUnsavedSignIn(t *testing.T) {
	servers := []plex.ReachableServer{
		{Name: "Home", ClientIdentifier: "home", URL: "https://home.plex.direct:32400", Owned: true},
		{Name: "Shared", ClientIdentifier: "shared", URL: "https://shared.plex.direct:32400"},
	}
	for _, tt := range []struct {
		name      string
		done      plexAuthDoneMsg
		key       tea.KeyPressMsg
		revokeErr error
		wantErr   string
		wantWarn  string
		wantQuit  bool
	}{
		{name: "no reachable server", done: plexAuthDoneMsg{clientID: "client-1", token: "account-token", err: errors.New("none reachable")}, wantErr: "none reachable"},
		{name: "esc at server choice", done: plexAuthDoneMsg{clientID: "client-1", token: "account-token", servers: servers}, key: keyPress(tea.KeyEscape, "")},
		{name: "ctrl+c at server choice", done: plexAuthDoneMsg{clientID: "client-1", token: "account-token", servers: servers}, key: tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}), wantQuit: true},
		{name: "revoke unconfirmed", done: plexAuthDoneMsg{clientID: "client-1", token: "account-token", servers: servers}, key: keyPress(tea.KeyEscape, ""), revokeErr: errors.New("offline"), wantWarn: "could not confirm"},
		{name: "ctrl+c, revoke unconfirmed", done: plexAuthDoneMsg{clientID: "client-1", token: "account-token", servers: servers}, key: tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}), revokeErr: errors.New("offline"), wantWarn: "could not confirm"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("CLIAMP_CONFIG_DIR", dir)
			revoked := ""
			orig := plexSignOut
			plexSignOut = func(_ context.Context, token, clientID string) error {
				revoked = token + "/" + clientID
				return tt.revokeErr
			}
			t.Cleanup(func() { plexSignOut = orig })

			m := newSetupModel()
			m.pidx = plexSetupIndex(t, m)
			m.values = map[string]string{keyPlexAuth: "account"}
			m.stage = stageValidating
			m.plex.pending = &plexPendingSignIn{token: tt.done.token, clientID: tt.done.clientID}
			_, cmd := m.Update(tt.done)
			if tt.key.Code != 0 {
				if m.stage != stagePlexServer {
					t.Fatalf("stage = %v, want stagePlexServer", m.stage)
				}
				_, cmd = m.handleKey(tt.key)
			}
			if m.stage != stageValidating || cmd == nil {
				t.Fatalf("stage = %v, want the revoke to run", m.stage)
			}
			var quit bool
			for _, c := range cmd().(tea.BatchMsg) {
				if msg, ok := c().(plexDiscardDoneMsg); ok {
					_, next := m.Update(msg)
					if next != nil {
						_, quit = next().(tea.QuitMsg)
					}
				}
			}
			if revoked != "account-token/client-1" {
				t.Fatalf("revoked %q, want the approved token", revoked)
			}
			if quit != tt.wantQuit {
				t.Fatalf("quit = %v, want %v", quit, tt.wantQuit)
			}
			if _, err := os.Stat(filepath.Join(dir, "config.toml")); !os.IsNotExist(err) {
				t.Fatalf("config written: %v", err)
			}
			if tt.wantQuit {
				return
			}
			if m.stage != stageResult {
				t.Fatalf("stage = %v, want stageResult", m.stage)
			}
			view := m.viewResult()
			if tt.wantErr != "" && !strings.Contains(view, tt.wantErr) {
				t.Fatalf("result does not show %q:\n%s", tt.wantErr, view)
			}
			if tt.wantWarn != "" && (!m.resultWarning || !strings.Contains(m.warnText, tt.wantWarn)) {
				t.Fatalf("warning = %v %q, want %q", m.resultWarning, m.warnText, tt.wantWarn)
			}
			if tt.wantWarn == "" && tt.wantErr == "" && !strings.Contains(view, "Plex revoked the new token") {
				t.Fatalf("result does not confirm the revoke:\n%s", view)
			}
		})
	}
}

// A manual setup keeps the client_id of an earlier browser sign-in, so the
// next browser sign-in is the same Plex device.
func TestPlexManualSetupKeepsClientID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"MediaContainer":{"friendlyName":"Home"}}`))
	}))
	defer srv.Close()
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[plex]\nclient_id = \"client-1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := newSetupModel()
	m.startProvider(plexSetupIndex(t, m))
	m.pickerCursor = slices.IndexFunc(m.pickerOpts, func(o pickerOption) bool { return o.value == "manual" })
	m.handleKey(keyPress(tea.KeyEnter, ""))
	m.values["url"] = srv.URL
	m.values["token"] = "manual-token"
	_, cmd := m.submitForm()
	for cmd != nil {
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			cmd = nil
			for _, c := range batch {
				if c == nil {
					continue
				}
				if next := c(); next != nil {
					if _, tick := next.(spinTickMsg); !tick {
						_, cmd = m.Update(next)
					}
				}
			}
			continue
		}
		_, cmd = m.Update(msg)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Plex.URL != srv.URL || cfg.Plex.Token != "manual-token" || cfg.Plex.ClientID != "client-1" || cfg.Plex.ServerID != "" {
		t.Fatalf("Plex config = %+v, want the manual setup with client-1", cfg.Plex)
	}
}

// The server list shows the rows that fit the card, two lines per server,
// with the cursor always among them.
func TestPlexServerWindow(t *testing.T) {
	for _, tt := range []struct {
		count, cursor, lines int
		first, last          int
	}{
		{count: 3, cursor: 2, lines: 40, first: 0, last: 3},
		{count: 3, cursor: 2, lines: 0, first: 2, last: 3},
		{count: 12, cursor: 0, lines: 12, first: 0, last: 6},
		{count: 12, cursor: 6, lines: 12, first: 3, last: 9},
		{count: 12, cursor: 11, lines: 13, first: 6, last: 12},
		{count: 12, cursor: 5, lines: 2, first: 5, last: 6},
	} {
		first, last := plexServerWindow(tt.count, tt.cursor, tt.lines)
		if first != tt.first || last != tt.last {
			t.Errorf("plexServerWindow(%d, %d, %d) = %d, %d; want %d, %d", tt.count, tt.cursor, tt.lines, first, last, tt.first, tt.last)
		}
		if tt.cursor < first || tt.cursor >= last {
			t.Errorf("plexServerWindow(%d, %d, %d) hides the cursor", tt.count, tt.cursor, tt.lines)
		}
	}

	m := newSetupModel()
	m.h = 24
	m.stage = stagePlexServer
	for i := range 12 {
		m.plex.servers = append(m.plex.servers, plexServerChoice{server: plex.ReachableServer{
			// A long name or address must not wrap: the window counts two
			// lines per server. The name is wide characters, which take
			// two terminal cells each.
			Name: fmt.Sprintf("Server %02d ", i) + strings.Repeat("界", 120),
			URL:  "https://" + strings.Repeat("a", 120),
		}})
	}
	m.plex.serverCursor = 11
	view := m.View().Content
	if lines := strings.Count(view, "\n") + 1; lines > m.h {
		t.Fatalf("view has %d lines for a %d-line terminal:\n%s", lines, m.h, view)
	}
	if !strings.Contains(view, "Server 11") || strings.Contains(view, "Server 00") {
		t.Fatalf("view does not follow the cursor:\n%s", view)
	}
	if !strings.Contains(view, "(shared)") {
		t.Fatalf("view cut the owner mark off a long name:\n%s", view)
	}

	// In a terminal so narrow that one cell is left for the name, the name
	// is still cut and the rows keep their two lines.
	m.w = 22
	narrow := m.View().Content
	if strings.Contains(narrow, "界") {
		t.Fatalf("narrow view shows a name that does not fit:\n%s", narrow)
	}
	if lines := strings.Count(narrow, "\n") + 1; lines > m.h {
		t.Fatalf("narrow view has %d lines for a %d-line terminal:\n%s", lines, m.h, narrow)
	}
}

// Esc while setup waits for the browser drops the sign-in and returns to
// the form. A token that the browser approved in that moment is revoked
// and never saved.
func TestPlexEscCancelsBrowserWait(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	var revoked string
	old := plexSignOut
	plexSignOut = func(_ context.Context, token, clientID string) error {
		revoked = token + "/" + clientID
		return nil
	}
	t.Cleanup(func() { plexSignOut = old })

	m := newSetupModel()
	m.startProvider(plexSetupIndex(t, m))
	m.values[keyPlexAuth] = "account"
	m.refreshVisibleFields()
	if _, cmd := m.submitForm(); cmd == nil || m.stage != stageValidating || !m.plexRunning() {
		t.Fatalf("stage = %v, running = %v; want a running sign-in", m.stage, m.plexRunning())
	}
	gen := m.plex.gen
	if view := m.View().Content; !strings.Contains(view, "Starting Plex sign-in") {
		t.Fatalf("view does not show the sign-in:\n%s", view)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.stage != stageForm || m.plexRunning() {
		t.Fatalf("stage = %v, running = %v; want the form and no sign-in", m.stage, m.plexRunning())
	}

	_, cmd := m.Update(plexAuthApprovedMsg{gen: gen, clientID: "client-1", token: "late-token"})
	if m.stage != stageForm || m.plex.pending != nil {
		t.Fatalf("stage = %v, pending = %v; a cancelled sign-in must stay cancelled", m.stage, m.plex.pending)
	}
	if cmd == nil {
		t.Fatal("the late token is not revoked")
	}
	cmd()
	if revoked != "late-token/client-1" {
		t.Fatalf("revoked %q, want late-token/client-1", revoked)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "config.toml")); err == nil && strings.Contains(string(data), "late-token") {
		t.Fatalf("config holds the cancelled token:\n%s", data)
	}
}

// The sign-in address is longer than the card. It must not wrap, since a
// terminal opens a wrapped address only up to the line break: the screen
// links to the whole address, and c copies it.
func TestPlexSignInAddressStaysUsable(t *testing.T) {
	const address = "https://app.plex.tv/auth#?clientID=0123456789abcdef0123456789abcdef&code=abcdefghijklmnopqrstuvwxyz&context%5Bdevice%5D%5Bproduct%5D=cliamp"
	for _, width := range []int{120, 80, 40} {
		m := newSetupModel()
		m.w, m.h = width, 30
		m.pidx = plexSetupIndex(t, m)
		m.values = map[string]string{keyPlexAuth: "account"}
		m.stage = stageValidating
		_, cancel := context.WithCancel(context.Background())
		m.plex.cancel = cancel
		m.plex.authURL = address
		m.plex.authStatus = "Waiting for Plex browser sign-in…"

		view := m.View().Content
		if n := strings.Count(view, ansi.SetHyperlink(address)); n != 2 {
			t.Fatalf("width %d: %d links to the whole address, want 2:\n%q", width, n, view)
		}
		plain := ansi.Strip(view)
		if strings.Contains(plain, address) {
			t.Fatalf("width %d: the address is shown in full, so it wraps:\n%s", width, plain)
		}
		for _, line := range strings.Split(plain, "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Fatalf("width %d: a line is %d cells wide:\n%s", width, w, plain)
			}
		}
		if rows := strings.Count(plain, "https://app.plex.tv"); rows != 1 {
			t.Fatalf("width %d: the address takes %d rows, want 1:\n%s", width, rows, plain)
		}

		_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
		if cmd == nil {
			t.Fatalf("width %d: c does not copy the address", width)
		}
		if got := fmt.Sprint(cmd()); !strings.Contains(got, address) {
			t.Fatalf("width %d: c copies %q, want the whole address", width, got)
		}
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Sent the address") {
			t.Fatalf("width %d: the view does not confirm the copy:\n%s", width, view)
		}
		m.stopPlexWait()
	}
}

// A short terminal cuts the end of the result card. The Authorized Devices
// hint is the one line that says what to do about a token that may still
// work, so it stays visible.
func TestPlexDeviceHintFitsShortTerminal(t *testing.T) {
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		dir    string
		finish func(m *setupModel)
	}{
		{name: "sign-out", dir: t.TempDir(), finish: func(m *setupModel) {
			m.finishPlexSignOut(plexSignOutDoneMsg{account: true, err: errors.New("offline")})
		}},
		{name: "sign-out, config not written", dir: notDir, finish: func(m *setupModel) {
			m.finishPlexSignOut(plexSignOutDoneMsg{account: true, err: errors.New("offline")})
		}},
		{name: "cancelled sign-in", dir: t.TempDir(), finish: func(m *setupModel) {
			m.finishPlexDiscard(plexDiscardDoneMsg{err: errors.New("offline")})
		}},
		{name: "sign-in not saved", dir: t.TempDir(), finish: func(m *setupModel) {
			m.finishPlexDiscard(plexDiscardDoneMsg{cause: errors.New("write config: disk full"), err: errors.New("offline")})
		}},
	} {
		for _, width := range []int{100, 80} {
			t.Run(fmt.Sprintf("%s, %d columns", tt.name, width), func(t *testing.T) {
				t.Setenv("CLIAMP_CONFIG_DIR", tt.dir)
				m := newSetupModel()
				m.w, m.h = width, 17
				m.pidx = plexSetupIndex(t, m)
				tt.finish(m)
				view := ansi.Strip(m.View().Content)
				if !strings.Contains(view, "Authorized Devices") {
					t.Fatalf("the hint is cut off:\n%s", view)
				}
				if lines := strings.Count(view, "\n") + 1; lines > m.h {
					t.Fatalf("view has %d lines for a %d-line terminal:\n%s", lines, m.h, view)
				}
			})
		}
	}
}

// When the config cannot be written, the approved sign-in is revoked and
// the write error stays visible.
func TestPlexRevokesSignInWhenSaveFails(t *testing.T) {
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(notDir, "cliamp"))
	revoked := ""
	orig := plexSignOut
	plexSignOut = func(_ context.Context, token, clientID string) error {
		revoked = token + "/" + clientID
		return nil
	}
	t.Cleanup(func() { plexSignOut = orig })

	m := newSetupModel()
	m.pidx = plexSetupIndex(t, m)
	m.values = map[string]string{keyPlexAuth: "account"}
	m.stage = stageValidating
	m.plex.pending = &plexPendingSignIn{token: "account-token", clientID: "client-1"}
	_, cmd := m.Update(plexAuthDoneMsg{clientID: "client-1", token: "account-token", servers: []plex.ReachableServer{
		{Name: "Home", ClientIdentifier: "home", URL: "https://home.plex.direct:32400", Owned: true},
	}})
	if cmd == nil || m.stage != stageValidating {
		t.Fatalf("stage = %v, saveFailed = %v; want the revoke to run", m.stage, m.saveFailed)
	}
	for _, c := range cmd().(tea.BatchMsg) {
		if msg, ok := c().(plexDiscardDoneMsg); ok {
			m.Update(msg)
		}
	}
	if revoked != "account-token/client-1" {
		t.Fatalf("revoked %q, want the approved token", revoked)
	}
	view := m.viewResult()
	if !strings.Contains(view, "write config") || !strings.Contains(view, "Plex revoked the new token") {
		t.Fatalf("result does not show the write error and the revoke:\n%s", view)
	}
}

// Ctrl+C during sign-out waits for the revoke and the config write, so a
// revoked token does not stay in the config.
func TestPlexSignOutFinishesBeforeQuit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	const account = "[plex]\nurl = \"https://home.plex.direct:32400\"\ntoken = \"account-token\"\nclient_id = \"client-1\"\nserver_id = \"server-1\"\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(account), 0o600); err != nil {
		t.Fatal(err)
	}
	orig := plexSignOut
	plexSignOut = func(context.Context, string, string) error { return nil }
	t.Cleanup(func() { plexSignOut = orig })

	m := newSetupModel()
	m.startProvider(plexSetupIndex(t, m))
	m.pickerCursor = slices.IndexFunc(m.pickerOpts, func(o pickerOption) bool { return o.value == "signout" })
	_, cmd := m.handleKey(keyPress(tea.KeyEnter, ""))
	if _, early := m.handleKey(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl})); early != nil {
		t.Fatal("Ctrl+C quit before the sign-out finished")
	}
	var quit bool
	for _, c := range cmd().(tea.BatchMsg) {
		if msg, ok := c().(plexSignOutDoneMsg); ok {
			if _, next := m.Update(msg); next != nil {
				_, quit = next().(tea.QuitMsg)
			}
		}
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Plex.Token != "" || !quit {
		t.Fatalf("token left = %v, quit = %v; want the token removed, then quit", cfg.Plex.Token != "", quit)
	}
}

// Ctrl+C whose revoke was not confirmed leaves setup open with a warning.
// A later sign-in cancelled with Esc must then stay open too.
func TestPlexQuitRequestDoesNotOutliveItsRun(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	revokeErr := errors.New("offline")
	orig := plexSignOut
	plexSignOut = func(context.Context, string, string) error { return revokeErr }
	t.Cleanup(func() { plexSignOut = orig })
	servers := []plex.ReachableServer{
		{Name: "Home", ClientIdentifier: "home", URL: "https://home.plex.direct:32400", Owned: true},
		{Name: "Shared", ClientIdentifier: "shared", URL: "https://shared.plex.direct:32400"},
	}
	// reachServerChoice approves a sign-in and shows the server choice.
	reachServerChoice := func(m *setupModel) {
		m.values = map[string]string{keyPlexAuth: "account"}
		m.stage = stageValidating
		m.plex.pending = &plexPendingSignIn{token: "account-token", clientID: "client-1"}
		m.Update(plexAuthDoneMsg{clientID: "client-1", token: "account-token", servers: servers})
		if m.stage != stagePlexServer {
			t.Fatalf("stage = %v, want stagePlexServer", m.stage)
		}
	}
	// finish runs the revoke and reports whether setup quit.
	finish := func(m *setupModel, cmd tea.Cmd) (quit bool) {
		for _, c := range cmd().(tea.BatchMsg) {
			if msg, ok := c().(plexDiscardDoneMsg); ok {
				if _, next := m.Update(msg); next != nil {
					_, quit = next().(tea.QuitMsg)
				}
			}
		}
		return quit
	}

	m := newSetupModel()
	plexIdx := plexSetupIndex(t, m)
	m.startProvider(plexIdx)
	reachServerChoice(m)
	_, cmd := m.handleKey(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
	if finish(m, cmd) || !m.resultWarning {
		t.Fatalf("an unconfirmed revoke must keep setup open with a warning; warning = %v", m.resultWarning)
	}

	revokeErr = nil
	m.startProvider(plexIdx)
	reachServerChoice(m)
	_, cmd = m.handleKey(keyPress(tea.KeyEscape, ""))
	if finish(m, cmd) {
		t.Fatal("Esc quit setup: the earlier Ctrl+C was remembered")
	}
	if m.stage != stageResult {
		t.Fatalf("stage = %v, want stageResult", m.stage)
	}
}
