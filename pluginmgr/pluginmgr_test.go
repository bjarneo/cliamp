package pluginmgr

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/plugin"
)

// redirectTransport rewrites every request's Host to point at target.
type redirectTransport struct {
	target *url.URL
	rt     http.RoundTripper
}

func (t redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = t.target.Scheme
	clone.URL.Host = t.target.Host
	clone.Host = t.target.Host
	return t.rt.RoundTrip(clone)
}

func installTestClient(t *testing.T, serverURL string) {
	t.Helper()
	u, err := url.Parse(serverURL)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	old := httpClient
	httpClient = &http.Client{
		Timeout:   5 * time.Second,
		Transport: redirectTransport{target: u, rt: http.DefaultTransport},
	}
	t.Cleanup(func() { httpClient = old })
}

func withTempHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

func TestScanPluginsEmptyDir(t *testing.T) {
	dir := t.TempDir()
	plugins, err := scanPlugins(dir, plugintrust.Manifest{})
	if err != nil {
		t.Fatalf("scanPlugins: %v", err)
	}
	if len(plugins) != 0 {
		t.Errorf("expected 0 plugins in empty dir, got %d", len(plugins))
	}
}

func TestScanPluginsSingleFile(t *testing.T) {
	dir := t.TempDir()
	src := wasmtest.Module(t, wasm.Manifest{ID: "hello", Version: "1.2", Description: "says hi", Visualizer: true})
	if err := os.WriteFile(filepath.Join(dir, "hello.wasm"), []byte(src), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	plugins, err := scanPlugins(dir, plugintrust.Manifest{})
	if err != nil {
		t.Fatalf("scanPlugins: %v", err)
	}
	if len(plugins) != 1 {
		t.Fatalf("got %d plugins, want 1", len(plugins))
	}
	got := plugins[0]
	if got.Name != "hello" {
		t.Errorf("name = %q, want hello", got.Name)
	}
	if got.Version != "1.2" {
		t.Errorf("version = %q, want 1.2", got.Version)
	}
	if got.Description != "says hi" {
		t.Errorf("description = %q, want 'says hi'", got.Description)
	}
	if got.Type != "visualizer" {
		t.Errorf("type = %q, want visualizer", got.Type)
	}
	if got.id != "hello" || got.path != filepath.Join(dir, "hello.wasm") {
		t.Errorf("id, path = %q, %q, want hello and hello.wasm", got.id, got.path)
	}
}

func TestScanPluginsFallsBackToFilename(t *testing.T) {
	dir := t.TempDir()
	// An invalid module still has an installed name.
	if err := os.WriteFile(filepath.Join(dir, "nameless.wasm"), []byte(`-- nothing`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	plugins, err := scanPlugins(dir, plugintrust.Manifest{})
	if err != nil {
		t.Fatalf("scanPlugins: %v", err)
	}
	if len(plugins) != 1 {
		t.Fatalf("got %d plugins, want 1", len(plugins))
	}
	if plugins[0].Name != "nameless" {
		t.Errorf("name = %q, want 'nameless' (filename fallback)", plugins[0].Name)
	}
}

func TestScanPluginsIgnoresNonWasm(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("nothing"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	plugins, err := scanPlugins(dir, plugintrust.Manifest{})
	if err != nil {
		t.Fatalf("scanPlugins: %v", err)
	}
	if len(plugins) != 0 {
		t.Errorf("non-wasm file should be ignored, got %+v", plugins)
	}
}

func TestListNoPlugins(t *testing.T) {
	withTempHome(t)
	if err := List(); err != nil {
		t.Errorf("List on empty dir should not error, got %v", err)
	}
}

func TestListPluginsShowsInstalled(t *testing.T) {
	home := withTempHome(t)
	plugDir := filepath.Join(home, ".config", "cliamp", "plugins")
	if err := os.MkdirAll(plugDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(plugDir, "x.wasm"), []byte(string(wasmtest.Module(t, wasm.Manifest{ID: "x"}))), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// List writes to stdout — we just verify it doesn't error.
	if err := List(); err != nil {
		t.Errorf("List: %v", err)
	}
}

// An approval follows a compile of the same bytes, so the list only reads the
// manifest of an approved file. The code section of this module is broken, so
// a compile fails.
func TestListReadsApprovedPluginsWithoutCompile(t *testing.T) {
	module := append(wasmtest.Module(t, wasm.Manifest{ID: "p", Version: "1.2.3", Permissions: []string{"provider"}, Provider: &wasm.Provider{}}), 10, 1, 0xff)
	pluginDir, path := installForTest(t, "p", string(module))
	out := silenceOutput(t)
	if err := List(); err != nil || !strings.Contains(out.String(), " invalid ") || !strings.Contains(out.String(), " untrusted ") {
		t.Fatalf("list of a broken module without approval = %v\n%s", err, out)
	}
	if err := plugintrust.ApproveHash(pluginDir, "p", path, plugintrust.Hash(module), []string{"provider"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := List(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{" provider ", " 1.2.3 ", " trusted "} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("list lacks %q:\n%s", want, out)
		}
	}
}

func TestTrustUsesPluginEntryName(t *testing.T) {
	for _, tt := range []struct {
		name string
		path string
	}{
		{name: "single file", path: "hello.wasm"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := withTempHome(t)
			pluginDir := filepath.Join(home, ".config", "cliamp", "plugins")
			path := filepath.Join(pluginDir, tt.path)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(path, []byte(string(wasmtest.Module(t, wasm.Manifest{ID: "hello"}))), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			var out bytes.Buffer
			oldOutput := output
			output = &out
			t.Cleanup(func() { output = oldOutput })

			for _, want := range []string{"restart it to load the plugin.", "load the new code with: cliamp plugins reload hello"} {
				out.Reset()
				if err := Trust("hello", true); err != nil {
					t.Fatalf("Trust: %v", err)
				}
				if want = "\nApproved hello\nIf cliamp runs, " + want + "\n"; !strings.HasSuffix(out.String(), want) {
					t.Errorf("Trust output = %q, want %q at the end", out.String(), want)
				}
			}
			out.Reset()
			if err := List(); err != nil {
				t.Fatalf("List: %v", err)
			}
			if strings.Contains(out.String(), "untrusted") || !strings.Contains(out.String(), "trusted") {
				t.Errorf("List output = %q, want trusted", out.String())
			}
		})
	}
}

func TestRemoveFile(t *testing.T) {
	home := withTempHome(t)
	plugDir := filepath.Join(home, ".config", "cliamp", "plugins")
	if err := os.MkdirAll(plugDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	path := filepath.Join(plugDir, "foo.wasm")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if err := Remove("foo"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("plugin should be removed, stat err=%v", err)
	}
}

func TestRemoveRevokesTrust(t *testing.T) {
	for _, tt := range []struct {
		name string
		path string
	}{
		{"single file", "foo.wasm"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := withTempHome(t)
			pluginDir := filepath.Join(home, ".config", "cliamp", "plugins")
			path := filepath.Join(pluginDir, tt.path)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			module := wasmtest.Module(t, wasm.Manifest{ID: "foo"})
			if err := os.WriteFile(path, module, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := plugintrust.ApproveHash(pluginDir, "foo", path, plugintrust.Hash(module), nil); err != nil {
				t.Fatal(err)
			}
			silenceOutput(t)

			if err := Remove("foo"); err != nil {
				t.Fatalf("Remove: %v", err)
			}
			m, err := plugintrust.Load(pluginDir)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := m.Plugins["foo"]; ok {
				t.Errorf("trust manifest still approves foo after Remove")
			}
		})
	}
}

// remove deletes no saved data. It names the data, because a later plugin with
// the same ID can read it.
func TestRemoveNamesSavedData(t *testing.T) {
	home := withTempHome(t)
	out := silenceOutput(t)
	module := filepath.Join(home, "p.wasm")
	manifest := wasm.Manifest{ID: "p", Permissions: []string{"credentials"}, Fields: []wasm.Field{{Key: "url", Label: "Server"}, {Key: "password", Label: "Password", Secret: true}}}
	if err := os.WriteFile(module, wasmtest.Module(t, manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	remove := func() string {
		t.Helper()
		if err := Install(module, true); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		if err := Remove("p"); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := remove(); !strings.HasPrefix(got, "Removed ") || !strings.HasSuffix(got, "p.wasm\nIf cliamp runs, restart it to stop the plugin.\n") {
		t.Errorf("remove without saved data printed %q", got)
	}

	if err := Install(module, true); err != nil {
		t.Fatal(err)
	}
	setInput(t, "https://example.org\nprivate-value\n")
	if err := Setup(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
	if err := Remove("p"); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(home, ".config", "cliamp")
	credentials, err := filepath.Glob(filepath.Join(config, "plugin_*_credentials.json"))
	if err != nil || len(credentials) != 1 {
		t.Fatalf("credential files after remove = %q, %v, want 1", credentials, err)
	}
	data := filepath.Join(home, ".local", "share", "cliamp", "plugins", "p", "store.json")
	if err := os.MkdirAll(filepath.Dir(data), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(data, []byte(`{"last":"1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := remove()
	for _, want := range []string{credentials[0], data, "[plugins.p]", filepath.Join(config, "config.toml")} {
		if !strings.Contains(got, want) {
			t.Errorf("remove does not name %s:\n%s", want, got)
		}
	}
	for _, path := range []string{credentials[0], data} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("remove deleted saved data: %v", err)
		}
	}
	if strings.Contains(got, "private-value") {
		t.Errorf("remove printed a secret:\n%s", got)
	}
}

func TestRemoveMissing(t *testing.T) {
	withTempHome(t)
	err := Remove("ghost")
	if err == nil {
		t.Error("Remove non-existent plugin should error")
	}
	if !strings.Contains(err.Error(), "is not installed") {
		t.Errorf("error = %q, want to mention 'is not installed'", err.Error())
	}
}

func TestInstallFromRawURL(t *testing.T) {
	home := withTempHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/example.wasm") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(string(wasmtest.Module(t, wasm.Manifest{ID: "example"}))))
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	if err := Install(srv.URL+"/example.wasm", true); err != nil {
		t.Fatalf("Install: %v", err)
	}

	// Verify the installed file exists. Use the temp HOME (not os.UserHomeDir,
	// which ignores HOME on Windows) so this matches where Install wrote it.
	dest := filepath.Join(home, ".config", "cliamp", "plugins", "example.wasm")
	if _, err := os.Stat(dest); err != nil {
		t.Errorf("installed plugin missing: %v", err)
	}
}

// The address of a repository installs its module. Any other web page gives an
// error that names the sources that work.
func TestInstallFromWebPage(t *testing.T) {
	withTempHome(t)
	silenceOutput(t)
	module := wasmtest.Module(t, wasm.Manifest{ID: "lyrion"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cliamp/provider-lyrion/HEAD/lyrion.wasm" {
			_, _ = w.Write(module)
			return
		}
		_, _ = io.WriteString(w, "<!DOCTYPE html>")
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	if err := Install("https://github.com/cliamp/provider-lyrion", true); err != nil {
		t.Errorf("Install of a repository address: %v", err)
	}
	err := Install("https://git.example.org/user/eq", true)
	if err == nil || !strings.Contains(err.Error(), "is not a Wasm module") || !strings.Contains(err.Error(), "user/repo") {
		t.Errorf("Install of a web page = %v, want an error that names the sources", err)
	}
}

func TestInstallAlreadyExists(t *testing.T) {
	home := withTempHome(t)
	plugDir := filepath.Join(home, ".config", "cliamp", "plugins")
	if err := os.MkdirAll(plugDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	existing := filepath.Join(plugDir, "mypl.wasm")
	if err := os.WriteFile(existing, []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`-- ok`))
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	err := Install(srv.URL+"/mypl.wasm", true)
	if err == nil {
		t.Fatal("Install over existing plugin should error")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error = %q, want to mention 'already exists'", err.Error())
	}
}

func TestInstallAllURLsFail(t *testing.T) {
	withTempHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	err := Install(srv.URL+"/nonexistent.wasm", true)
	if err == nil {
		t.Fatal("Install with all failing URLs should error")
	}
	if want := "HTTP 404 Not Found"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want the cause %q", err, want)
	}
}

// TestDownloadIdleTimeout checks that a download has no total time limit, and
// that it fails when the server sends nothing for the idle timeout.
func TestDownloadIdleTimeout(t *testing.T) {
	const module = "MODULE BYTES FOR A SLOW LINK"
	for _, tc := range []struct {
		name     string
		chunks   int // chunks of module that the server sends
		complete bool
		wantErr  string
	}{
		{"slow body that keeps sending", 14, true, ""},
		{"body stops sending", 2, false, "no data for 1s"},
		{"server sends no headers", 0, false, "no data for 1s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// 14 chunks with 100 ms between them take longer than the
				// idle timeout, but no single gap reaches it.
				for i := range tc.chunks {
					_, _ = io.WriteString(w, module[2*i:2*i+2])
					w.(http.Flusher).Flush()
					time.Sleep(100 * time.Millisecond)
				}
				if !tc.complete {
					select {
					case <-r.Context().Done():
					case <-time.After(5 * time.Second):
					}
				}
			}))
			defer srv.Close()
			old := downloadIdleTimeout
			downloadIdleTimeout = time.Second
			t.Cleanup(func() { downloadIdleTimeout = old })

			body, err := download(srv.URL + "/x.wasm")
			if tc.wantErr == "" {
				if err != nil || string(body) != module {
					t.Fatalf("download = %q, %v, want %q", body, err, module)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("download error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestInstallTooLarge(t *testing.T) {
	withTempHome(t)
	big := strings.Repeat("x", maxPluginSize+1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(big))
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)

	err := Install(srv.URL+"/huge.wasm", true)
	if err == nil {
		t.Error("Install of oversized plugin should fail")
	}
}

func TestDownloadErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		wantErr string
	}{
		{"404", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "missing", http.StatusNotFound)
		}, "HTTP"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			installTestClient(t, srv.URL)

			_, err := download(srv.URL + "/x.wasm")
			if err == nil {
				t.Fatal("download should have errored")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want to contain %q", err.Error(), tt.wantErr)
			}
		})
	}
}

// installForTest writes source as <name>.wasm in the plugin dir of a temp HOME.
func installForTest(t *testing.T, name, source string) (pluginDir, path string) {
	t.Helper()
	home := withTempHome(t)
	pluginDir = filepath.Join(home, ".config", "cliamp", "plugins")
	path = filepath.Join(pluginDir, name+".wasm")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	return pluginDir, path
}

// silenceOutput sends the CLI output to a buffer for the rest of the test.
func silenceOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	old := output
	output = &out
	t.Cleanup(func() { output = old })
	return &out
}

// setInput makes text the piped input for the rest of the test.
func setInput(t *testing.T, text string) {
	t.Helper()
	old := input
	input = strings.NewReader(text)
	t.Cleanup(func() { input = old })
}

func TestTrustMatchesRuntime(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		valid        bool
	}{
		{"valid", string(wasmtest.Module(t, wasm.Manifest{ID: "p"})), true},
		{"mismatched ID", string(wasmtest.Module(t, wasm.Manifest{ID: "other"})), false},
		{"invalid", "not wasm", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installForTest(t, "p", tc.source)
			silenceOutput(t)
			err := Trust("p", true)
			if (err == nil) != tc.valid {
				t.Fatalf("Trust: %v", err)
			}
			m, err := plugin.New(nil, nil, nil)
			t.Cleanup(m.Close)
			if (err == nil) != tc.valid || (m.PluginCount() == 1) != tc.valid {
				t.Fatalf("runtime: %v", err)
			}
		})
	}
}

func TestBadTrustManifest(t *testing.T) {
	manifests := []struct {
		name    string
		content func(hash string) string
	}{
		{"not JSON", func(string) string { return "{" }},
		{"unsupported version with a matching hash", func(hash string) string {
			return `{"version":2,"plugins":{"hello":"` + hash + `"}}`
		}},
	}
	cmds := []struct {
		name string
		run  func(t *testing.T, pluginDir string, out *bytes.Buffer) error
	}{
		{"list", func(t *testing.T, _ string, out *bytes.Buffer) error {
			err := List()
			if !strings.Contains(out.String(), " untrusted ") {
				t.Errorf("List output = %q, want hello as untrusted", out.String())
			}
			return err
		}},
		{"trust", func(*testing.T, string, *bytes.Buffer) error { return Trust("hello", false) }},
		{"install", func(t *testing.T, pluginDir string, _ *bytes.Buffer) error {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("Install downloaded %s", r.URL.Path)
				_, _ = w.Write([]byte(string(wasmtest.Module(t, wasm.Manifest{ID: "fresh"}))))
			}))
			t.Cleanup(srv.Close)
			installTestClient(t, srv.URL)
			oldInput := input
			input = strings.NewReader("y\n")
			t.Cleanup(func() { input = oldInput })

			err := Install(srv.URL+"/fresh.wasm", false)
			if _, statErr := os.Stat(filepath.Join(pluginDir, "fresh.wasm")); !os.IsNotExist(statErr) {
				t.Errorf("Install wrote fresh.wasm, stat err = %v", statErr)
			}
			return err
		}},
		{"remove", func(t *testing.T, pluginDir string, _ *bytes.Buffer) error {
			err := Remove("hello")
			if _, statErr := os.Stat(filepath.Join(pluginDir, "hello.wasm")); statErr != nil {
				t.Errorf("Remove deleted hello.wasm, stat err = %v", statErr)
			}
			return err
		}},
	}
	for _, mf := range manifests {
		for _, cmd := range cmds {
			t.Run(mf.name+"/"+cmd.name, func(t *testing.T) {
				pluginDir, path := installForTest(t, "hello", string(wasmtest.Module(t, wasm.Manifest{ID: "hello"})))
				hash, err := plugintrust.HashFile(path)
				if err != nil {
					t.Fatal(err)
				}
				content := mf.content(hash)
				manifest := filepath.Join(pluginDir, ".trust.json")
				if err := os.WriteFile(manifest, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
				out := silenceOutput(t)
				err = cmd.run(t, pluginDir, out)
				if strings.Contains(out.String(), "[y/N]") {
					t.Errorf("%s asked for approval: %q", cmd.name, out.String())
				}
				hint := "delete " + manifest + ", then run `cliamp plugins trust <name>` for each plugin"
				if err == nil || !strings.Contains(err.Error(), hint) {
					t.Fatalf("%s error = %v, want the hint %q", cmd.name, err, hint)
				}
				if data, _ := os.ReadFile(manifest); string(data) != content {
					t.Errorf("manifest = %q, want it unchanged", data)
				}
			})
		}
	}
}

// cliamp plugins list prints metadata from plugin code that may be
// untrusted. It drops control characters, so the metadata cannot clear the
// screen, move the cursor or add lines.
func TestListDropsControlCharacters(t *testing.T) {
	installForTest(t, "evil", string(wasmtest.Module(t, wasm.Manifest{ID: "evil", Name: "a\u202egnp.b\u2066", Description: "hidden\r\x1b]52;c;aGk=\x07", Version: "v1\nline"})))
	out := silenceOutput(t)
	if err := List(); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "\n") != 2 || strings.IndexFunc(out.String(), func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' || unicode.Is(unicode.Bidi_Control, r)
	}) >= 0 {
		t.Fatalf("list: %q", out)
	}
}

// editOnRead stands for an edit of the plugin file while the trust prompt
// waits. At the first read, it writes content to path. Then it answers y.
type editOnRead struct {
	path, content string
	answer        io.Reader
}

func (r *editOnRead) Read(p []byte) (int, error) {
	if r.answer == nil {
		if r.content != "" {
			if err := os.WriteFile(r.path, []byte(r.content), 0o644); err != nil {
				return 0, err
			}
		}
		r.answer = strings.NewReader("y\n")
	}
	return r.answer.Read(p)
}

// cliamp plugins trust approves only the content that it showed. Before, it
// hashed the file again after the prompt, so an edit while the prompt waited
// was approved.
func TestTrustApprovesShownContent(t *testing.T) {
	shown := string(wasmtest.Module(t, wasm.Manifest{ID: "p"}))
	tests := []struct {
		name  string
		edit  string // the content that the file gets while the prompt waits
		trust bool
	}{
		{"unchanged", "", true},
		{"edited while the prompt waits", string(wasmtest.Module(t, wasm.Manifest{ID: "p", Permissions: []string{"exec"}})), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir, path := installForTest(t, "p", shown)
			out := silenceOutput(t)
			oldInput := input
			input = &editOnRead{path: path, content: tt.edit}
			t.Cleanup(func() { input = oldInput })

			err := Trust("p", false)
			if (err == nil) != tt.trust {
				t.Fatalf("Trust() error = %v, want an error: %v", err, !tt.trust)
			}
			if !strings.Contains(out.String(), plugintrust.Hash([]byte(shown))) {
				t.Errorf("Trust output = %q, want the hash of the shown content", out.String())
			}
			m, err := plugintrust.Load(pluginDir)
			if err != nil {
				t.Fatal(err)
			}
			_, approved := m.Plugins["p"]
			if approved != tt.trust {
				t.Errorf("manifest approves p: %v, want %v", approved, tt.trust)
			}
		})
	}
}

// install and trust record the permissions that their prompt showed. The
// player loads the plugin only with these permissions.
func TestApprovalRecordsShownPermissions(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   []string
	}{
		{"no permissions", string(wasmtest.Module(t, wasm.Manifest{ID: "p"})), []string{}},
		{"permissions", string(wasmtest.Module(t, wasm.Manifest{ID: "p", Permissions: []string{"keymap", "control"}})), []string{"keymap", "control"}},
		{"ipc permission", string(wasmtest.Module(t, wasm.Manifest{ID: "p", Permissions: []string{"ipc:$TMPDIR/discord-ipc-*"}})), []string{"ipc:$TMPDIR/discord-ipc-*"}},
	}
	approvals := []struct {
		name    string
		approve func(t *testing.T, source string) string // returns the plugin dir
	}{
		{"trust", func(t *testing.T, source string) string {
			pluginDir, _ := installForTest(t, "p", source)
			if err := Trust("p", true); err != nil {
				t.Fatalf("Trust: %v", err)
			}
			return pluginDir
		}},
		{"install", func(t *testing.T, source string) string {
			home := withTempHome(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(source))
			}))
			t.Cleanup(srv.Close)
			installTestClient(t, srv.URL)
			if err := Install(srv.URL+"/p.wasm", true); err != nil {
				t.Fatalf("Install: %v", err)
			}
			return filepath.Join(home, ".config", "cliamp", "plugins")
		}},
	}
	for _, approval := range approvals {
		for _, tt := range tests {
			t.Run(approval.name+"/"+tt.name, func(t *testing.T) {
				silenceOutput(t)
				pluginDir := approval.approve(t, tt.source)
				m, err := plugintrust.Load(pluginDir)
				if err != nil {
					t.Fatal(err)
				}
				got, ok := m.Permissions["p"]
				if !ok || !slices.Equal(got, tt.want) {
					t.Errorf("recorded permissions = %v, %v, want %v", got, ok, tt.want)
				}
			})
		}
	}
}

func TestValidateNameRejectsControlChars(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{"valid-plugin_1", false},
		{"invalid.topic", true},
		{"", true},
		{".", true},
		{"..", true},
		{"a/b", true},
		{"a\\b", true},
		{"evil\x1b[31m", true},
		{"evil\nname", true},
		{"evil\rname", true},
	}
	for _, tt := range tests {
		err := validateName(tt.name)
		if (err != nil) != tt.wantErr {
			t.Errorf("validateName(%q) err = %v, wantErr = %v", tt.name, err, tt.wantErr)
		}
	}
}

func TestListReturnsNonNotExistScanErrors(t *testing.T) {
	home := withTempHome(t)
	cfgDir := filepath.Join(home, ".config", "cliamp")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A regular file must produce an error even if ReadDir returns no entries.
	if err := os.WriteFile(filepath.Join(cfgDir, "plugins"), []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	silenceOutput(t)
	if err := List(); err == nil {
		t.Fatal("List() = nil when plugins path is a regular file, want error")
	}
}

func TestInstallAndRemoveHandleDanglingSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks require elevated privileges on Windows")
	}

	t.Run("Install refuses to overwrite dangling symlink", func(t *testing.T) {
		home := withTempHome(t)
		plugDir := filepath.Join(home, ".config", "cliamp", "plugins")
		if err := os.MkdirAll(plugDir, 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(home, "outside-target.wasm")
		link := filepath.Join(plugDir, "dangling.wasm")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(string(wasmtest.Module(t, wasm.Manifest{ID: "dangling"}))))
		}))
		defer srv.Close()
		installTestClient(t, srv.URL)
		silenceOutput(t)

		err := Install(srv.URL+"/dangling.wasm", true)
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("Install over dangling symlink = %v, want already exists error", err)
		}
		if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
			t.Fatalf("Install created symlink target %s", target)
		}
	})

	t.Run("Remove deletes dangling symlink and directory symlink safely", func(t *testing.T) {
		home := withTempHome(t)
		plugDir := filepath.Join(home, ".config", "cliamp", "plugins")
		if err := os.MkdirAll(plugDir, 0o700); err != nil {
			t.Fatal(err)
		}

		// Dangling file symlink.
		fileLink := filepath.Join(plugDir, "ghost.wasm")
		if err := os.Symlink(filepath.Join(home, "missing.wasm"), fileLink); err != nil {
			t.Fatal(err)
		}
		silenceOutput(t)
		if err := Remove("ghost"); err != nil {
			t.Fatalf("Remove dangling symlink: %v", err)
		}
		if _, err := os.Lstat(fileLink); !os.IsNotExist(err) {
			t.Fatalf("dangling symlink still exists: %v", err)
		}

		// Symlink to external directory: Remove must delete the link without
		// touching files inside the target directory.
		extDir := filepath.Join(home, "keep-dir")
		if err := os.MkdirAll(extDir, 0o755); err != nil {
			t.Fatal(err)
		}
		keepFile := filepath.Join(extDir, "important.txt")
		if err := os.WriteFile(keepFile, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		dirLink := filepath.Join(plugDir, "linkeddir.wasm")
		if err := os.Symlink(extDir, dirLink); err != nil {
			t.Fatal(err)
		}
		if err := Remove("linkeddir"); err != nil {
			t.Fatalf("Remove dir symlink: %v", err)
		}
		if _, err := os.Lstat(dirLink); !os.IsNotExist(err) {
			t.Fatalf("dir symlink still exists: %v", err)
		}
		if _, err := os.Stat(keepFile); err != nil {
			t.Fatalf("target directory file was deleted: %v", err)
		}
	})
}

func TestInstallShowsResolvedURLOnRedirect(t *testing.T) {
	withTempHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/short.wasm" {
			http.Redirect(w, r, "/final/real-plugin.wasm", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(string(wasmtest.Module(t, wasm.Manifest{ID: "short"}))))
	}))
	defer srv.Close()
	installTestClient(t, srv.URL)
	out := silenceOutput(t)

	if err := Install(srv.URL+"/short.wasm", true); err != nil {
		t.Fatalf("Install: %v", err)
	}
	wantLine := "Resolved URL: " + srv.URL + "/final/real-plugin.wasm"
	if !strings.Contains(out.String(), wantLine) {
		t.Errorf("Install output = %q, want %q", out.String(), wantLine)
	}
}

// Plain HTTP does not protect the download, also when only 1 redirect uses it.
// The user sees this before the approval question.
func TestInstallWarnsAboutPlainHTTP(t *testing.T) {
	withTempHome(t)
	module := wasmtest.Module(t, wasm.Manifest{ID: "p", Version: "1"})
	var plain, secure *httptest.Server
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/to-plain/p.wasm":
			http.Redirect(w, r, plain.URL+"/p.wasm", http.StatusFound)
		case "/to-secure/p.wasm":
			http.Redirect(w, r, secure.URL+"/p.wasm", http.StatusFound)
		default:
			_, _ = w.Write(module)
		}
	})
	plain = httptest.NewServer(handler)
	defer plain.Close()
	secure = httptest.NewTLSServer(handler)
	defer secure.Close()
	old := httpClient
	httpClient = secure.Client()
	t.Cleanup(func() { httpClient = old })
	local := writeModules(t, t.TempDir(), "1", "p")[0]

	for _, tt := range []struct {
		name, source string
		want         bool
	}{
		{"HTTP", plain.URL + "/p.wasm", true},
		{"HTTPS", secure.URL + "/p.wasm", false},
		{"redirect to HTTP", secure.URL + "/to-plain/p.wasm", true},
		{"redirect from HTTP", plain.URL + "/to-secure/p.wasm", true},
		{"redirect over HTTPS", secure.URL + "/to-secure/p.wasm", false},
		{"file", local, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := silenceOutput(t)
			setInput(t, "y\n")
			if err := Install(tt.source); err != nil {
				t.Fatal(err)
			}
			prompt, _, asked := strings.Cut(out.String(), "[y/N]")
			if got := strings.Contains(prompt, "\nWarning: the download used http://"); !asked || got != tt.want {
				t.Errorf("warning before the question = %v, want %v:\n%s", got, tt.want, out)
			}
			if err := Remove("p"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func download(rawURL string) ([]byte, error) {
	body, _, err := downloadWithURL(rawURL)
	return body, err
}
