package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	cli "github.com/urfave/cli/v3"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/resolve"
	"github.com/bjarneo/cliamp/theme"
)

func TestInverseBoolFlags(t *testing.T) {
	tests := []struct {
		flag string
		get  func(config.Overrides) *bool
		want bool
	}{
		{"--shuffle", func(ov config.Overrides) *bool { return ov.Shuffle }, true},
		{"--no-shuffle", func(ov config.Overrides) *bool { return ov.Shuffle }, false},
		{"--mono", func(ov config.Overrides) *bool { return ov.Mono }, true},
		{"--no-mono", func(ov config.Overrides) *bool { return ov.Mono }, false},
		{"--auto-play", func(ov config.Overrides) *bool { return ov.Play }, true},
		{"--no-auto-play", func(ov config.Overrides) *bool { return ov.Play }, false},
		{"--simplified", func(ov config.Overrides) *bool { return ov.Simplified }, true},
		{"--no-simplified", func(ov config.Overrides) *bool { return ov.Simplified }, false},
		{"--help-bar", func(ov config.Overrides) *bool { return ov.HideHelpBar }, false},
		{"--no-help-bar", func(ov config.Overrides) *bool { return ov.HideHelpBar }, true},
		{"--expanded", func(ov config.Overrides) *bool { return ov.Expanded }, true},
		{"--no-expanded", func(ov config.Overrides) *bool { return ov.Expanded }, false},
		{"--expand-playlist", func(ov config.Overrides) *bool { return ov.ExpandPlaylist }, true},
		{"--no-expand-playlist", func(ov config.Overrides) *bool { return ov.ExpandPlaylist }, false},
		{"--low-power", func(ov config.Overrides) *bool { return ov.LowPower }, true},
		{"--no-low-power", func(ov config.Overrides) *bool { return ov.LowPower }, false},
	}

	for _, tt := range tests {
		t.Run(tt.flag, func(t *testing.T) {
			app := buildApp()
			var got config.Overrides
			app.Action = func(_ context.Context, c *cli.Command) error {
				var err error
				got, err = overridesFromFlags(c)
				return err
			}

			if err := app.Run(context.Background(), []string{"cliamp", tt.flag}); err != nil {
				t.Fatalf("Run: %v", err)
			}
			value := tt.get(got)
			if value == nil || *value != tt.want {
				t.Errorf("value = %v, want %t", value, tt.want)
			}
		})
	}
}

// The help of each --[no-] flag shows the default that docs/cli.md names.
// --expand-playlist shows the default of the resolve package.
func TestInverseBoolFlagDefaults(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("docs", "cli.md"))
	if err != nil {
		t.Fatalf("read docs/cli.md: %v", err)
	}
	code := map[string]bool{"expand-playlist": resolve.ExpandYTPlaylist}
	for _, f := range buildApp().Flags {
		bf, ok := f.(*cli.BoolWithInverseFlag)
		if !ok {
			continue
		}
		t.Run(bf.Name, func(t *testing.T) {
			name := regexp.QuoteMeta(bf.Name)
			row := regexp.MustCompile("(?m)^\\| `--" + name + "` / `--no-" + name + "` \\| bool \\| (true|false) \\|")
			m := row.FindStringSubmatch(string(data))
			if m == nil {
				t.Fatalf("docs/cli.md has no row for --%s", bf.Name)
			}
			if got := strconv.FormatBool(bf.Value); got != m[1] {
				t.Errorf("--%s help shows default %s, docs/cli.md says %s", bf.Name, got, m[1])
			}
			if want, ok := code[bf.Name]; ok && bf.Value != want {
				t.Errorf("--%s help shows default %t, the code uses %t", bf.Name, bf.Value, want)
			}
		})
	}
}

// The flag accepts each native key in any case. Help and errors list the keys.
func TestProviderFlag(t *testing.T) {
	isolateProviderEnv(t)
	parse := func(t *testing.T, value string) (config.Overrides, error) {
		t.Helper()
		app := buildApp()
		var got config.Overrides
		var flagErr error
		app.Action = func(_ context.Context, c *cli.Command) error {
			got, flagErr = overridesFromFlags(c)
			return nil
		}
		if err := app.Run(t.Context(), []string{"cliamp", "--provider", value}); err != nil {
			t.Fatalf("Run: %v", err)
		}
		return got, flagErr
	}

	type flagCase struct{ value, want string }
	var cases []flagCase
	for _, pk := range providerKeys {
		cases = append(cases, flagCase{pk.key, pk.key}, flagCase{strings.ToUpper(pk.key), pk.key})
	}
	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			got, err := parse(t, tc.value)
			if err != nil {
				t.Fatalf("--provider %s rejected: %v", tc.value, err)
			}
			if got.Provider == nil || *got.Provider != tc.want {
				t.Fatalf("provider = %v, want %s", got.Provider, tc.want)
			}
		})
	}

	t.Run("unknown", func(t *testing.T) {
		_, err := parse(t, "winamp")
		if err == nil || !strings.HasSuffix(err.Error(), `(got "winamp")`) {
			t.Fatalf("error = %v, want a --provider error", err)
		}
		for _, pk := range providerKeys {
			if !strings.Contains(err.Error(), pk.key) {
				t.Errorf("error %q does not name %s", err, pk.key)
			}
		}
	})

	t.Run("help", func(t *testing.T) {
		var usage string
		for _, f := range buildApp().Flags {
			if sf, ok := f.(*cli.StringFlag); ok && sf.Name == "provider" {
				usage = sf.Usage
			}
		}
		values := strings.Split(strings.TrimPrefix(usage, "default provider: "), ", ")
		for _, pk := range providerKeys {
			if !slices.Contains(values, pk.key) {
				t.Errorf("--provider help %q does not name %s", usage, pk.key)
			}
		}
	})
}

func TestWasmProviderFlags(t *testing.T) {
	isolateProviderEnv(t)
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	for _, id := range []string{"abs", "audiobookshelf", "yt", "youtube", "ytmusic"} {
		if _, err := parseProviderKey(id); err == nil {
			t.Errorf("--provider %s accepted without a plugin", id)
		}
	}
	providers := []struct{ id, name string }{
		{"audiobookshelf", "Audiobookshelf"},
		{"yt", "YouTube (All)"},
		{"youtube", "YouTube"},
		{"ytmusic", "YouTube Music"},
	}
	for _, p := range providers {
		wasmtest.Install(t, filepath.Join(dir, "plugins"), wasm.Manifest{
			ID: p.id, Name: p.name, Permissions: []string{"provider"}, Provider: &wasm.Provider{},
		})
		if got, err := parseProviderKey(strings.ToUpper(p.id)); err != nil || got != p.id {
			t.Errorf("--provider %s = %q, %v", p.id, got, err)
		}
	}
	if got, err := parseProviderKey("ABS"); err != nil || got != "audiobookshelf" {
		t.Errorf("--provider ABS = %q, %v", got, err)
	}
	mgr, err := plugin.New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	var set providerSet
	set.addPlugins(mgr)
	var keys []string
	for _, entry := range set.entries {
		keys = append(keys, entry.Key)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"audiobookshelf", "youtube", "yt", "ytmusic"}) {
		t.Errorf("registered plugin IDs = %v", keys)
	}
}

func TestIsCharDevice(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	file, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	pipe, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	w.Close()

	for _, tc := range []struct {
		name string
		f    *os.File
		want bool
	}{
		{name: "null device", f: null, want: true},
		{name: "regular file", f: file},
		{name: "pipe", f: pipe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isCharDevice(tc.f); got != tc.want {
				t.Fatalf("isCharDevice() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCommandHelpAndUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
		bad  bool
	}{
		{[]string{"--help"}, "cliamp --auto-play ~/Music", false},
		{[]string{"setup", "--help"}, "cliamp plugins setup <id>", false},
		{[]string{"playlist", "show", "--help"}, "--json", false},
		{[]string{"--shufle"}, "--shuffle", true},
		{[]string{"playlist", "show", "--jsn"}, "cliamp playlist show --help", true},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			app := buildApp()
			var out strings.Builder
			app.Writer, app.ErrWriter = &out, &out
			err := app.Run(t.Context(), append([]string{"cliamp"}, tc.args...))
			if tc.bad {
				if err == nil || !strings.Contains(err.Error(), tc.want) || out.Len() != 0 {
					t.Fatalf("expected one scoped error, got %v and %q", err, out.String())
				}
			} else if err != nil || !strings.Contains(out.String(), tc.want) || len(tc.args) > 1 && strings.Contains(out.String(), "--visualizer") {
				t.Fatalf("help: %v\n%s", err, out.String())
			}
		})
	}
}

func TestRadioCommandFlags(t *testing.T) {
	app := buildApp()
	radioCmd := app.Command("radio")
	if radioCmd == nil {
		t.Fatal("radio command not registered")
	}
	for _, name := range []string{"stats", "globe", "json"} {
		if !slices.ContainsFunc(radioCmd.Flags, func(f cli.Flag) bool { return slices.Contains(f.Names(), name) }) {
			t.Errorf("radio command lacks --%s", name)
		}
	}
	// --globe --json is contradictory and must fail before any network call.
	err := app.Run(context.Background(), []string{"cliamp", "radio", "--globe", "--json"})
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Errorf("--globe --json error = %v", err)
	}
}

// The bookmark commands stay as aliases of the favorite commands so old
// scripts keep working.
func TestPlaylistBookmarkAliases(t *testing.T) {
	playlistCmd := buildApp().Command("playlist")
	if playlistCmd == nil {
		t.Fatal("playlist command not registered")
	}
	for _, tt := range []struct{ alias, name string }{
		{alias: "bookmark", name: "favorite"},
		{alias: "bookmarks", name: "favorites"},
	} {
		t.Run(tt.alias, func(t *testing.T) {
			got := playlistCmd.Command(tt.alias)
			if got == nil || got.Name != tt.name {
				t.Fatalf("playlist %s = %v, want the %s command", tt.alias, got, tt.name)
			}
		})
	}
}

// The ipc package returns a bare sentinel; the CLI wording is added here.
func TestUserIPCErrorRendersNotRunning(t *testing.T) {
	rendered := userIPCError(fmt.Errorf("dial: %w", ipc.ErrNotRunning))
	want := fmt.Sprintf("cliamp is not running (no socket at %s)", ipc.DefaultSocketPath())
	if rendered.Error() != want {
		t.Errorf("rendered = %q, want %q", rendered.Error(), want)
	}

	other := errors.New("connect: permission denied")
	if got := userIPCError(other); got != other {
		t.Errorf("unrelated error rewritten to %v", got)
	}
}

// captureOutput runs fn with stdout and stderr sent to pipes and returns
// what fn wrote to each.
func captureOutput(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	read := func(f **os.File) func() string {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		orig := *f
		*f = w
		done := make(chan string)
		go func() {
			data, _ := io.ReadAll(r)
			done <- string(data)
		}()
		return func() string {
			*f = orig
			_ = w.Close()
			return <-done
		}
	}
	stopOut := read(&os.Stdout)
	stopErr := read(&os.Stderr)
	fn()
	return stopOut(), stopErr()
}

// cliamp theme list works with no running cliamp. It lists the terminal
// colors first, as the IPC theme list does, and names each theme file that
// it skips on stderr.
func TestThemeListCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	if err := os.MkdirAll(filepath.Join(dir, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "themes", "broken.toml"), []byte(`accent = "blue"`), 0o644); err != nil {
		t.Fatal(err)
	}

	var runErr error
	stdout, stderr := captureOutput(t, func() {
		runErr = buildApp().Run(t.Context(), []string{"cliamp", "theme", "list"})
	})
	if runErr != nil {
		t.Fatal(runErr)
	}
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if len(lines) < 2 || lines[0] != "  "+theme.DefaultName {
		t.Fatalf("theme list = %q, want %q first", lines, theme.DefaultName)
	}
	if !strings.Contains(stderr, "skip broken.toml") {
		t.Errorf("stderr = %q, want the skipped broken.toml", stderr)
	}
}

// cliamp shuffle and cliamp mono toggle by default and pass on, off or
// toggle in lower case.
func TestSwitchCommands(t *testing.T) {
	var got []string
	var mu sync.Mutex
	startTestIPC(t, ipc.RuntimeSnapshot{}, func(jobs *ipc.JobStore, id string, request ipc.V2Request) {
		var params ipc.Request
		_ = json.Unmarshal(request.Params, &params)
		mu.Lock()
		got = append(got, request.Operation+" "+params.Name)
		mu.Unlock()
		_, _ = jobs.Start(id)
		_ = jobs.Succeed(id, json.RawMessage(`{"ok":true,"shuffle":true,"mono":false}`))
	})

	for _, args := range [][]string{{"shuffle"}, {"shuffle", "OFF"}, {"mono"}, {"mono", "on"}} {
		stdout, _ := captureOutput(t, func() {
			if err := buildApp().Run(t.Context(), append([]string{"cliamp"}, args...)); err != nil {
				t.Errorf("cliamp %v: %v", args, err)
			}
		})
		want := "Shuffle: on\n"
		if args[0] == "mono" {
			want = "Mono: off\n"
		}
		if stdout != want {
			t.Errorf("cliamp %v printed %q, want %q", args, stdout, want)
		}
	}
	want := []string{"shuffle toggle", "shuffle off", "mono toggle", "mono on"}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(got, want) {
		t.Fatalf("operations = %q, want %q", got, want)
	}
}

// TestVersionFlag checks that --version works with and without the
// version that -ldflags sets. go install and go build set none.
func TestVersionFlag(t *testing.T) {
	tests := []struct {
		name    string
		ldflags string
		arg     string
	}{
		{"release long", "v1.2.3", "--version"},
		{"release short", "v1.2.3", "-v"},
		{"plain build long", "", "--version"},
		{"plain build short", "", "-v"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := version
			version = tt.ldflags
			t.Cleanup(func() { version = orig })

			want := buildVersion()
			if want == "" {
				t.Fatal("buildVersion() is empty")
			}
			if tt.ldflags != "" && want != tt.ldflags {
				t.Fatalf("buildVersion() = %q, want %q", want, tt.ldflags)
			}
			var out strings.Builder
			app := buildApp()
			app.Writer = &out
			if err := app.Run(t.Context(), []string{"cliamp", tt.arg}); err != nil {
				t.Fatalf("Run(%s) error = %v", tt.arg, err)
			}
			if got := out.String(); got != "cliamp version "+want+"\n" {
				t.Errorf("Run(%s) printed %q, want version %q", tt.arg, got, want)
			}
		})
	}
}

// cliamp queue sends a local file with an absolute path, because the
// running cliamp has its own working directory. A URL or another URI goes
// as it is. A missing file or a directory is an error and sends nothing.
func TestQueueCommandPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "song.mp3"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	sent := make(chan string, 16)
	startTestIPC(t, ipc.RuntimeSnapshot{}, func(jobs *ipc.JobStore, id string, request ipc.V2Request) {
		var params ipc.Request
		_ = json.Unmarshal(request.Params, &params)
		sent <- params.Path
		_, _ = jobs.Start(id)
		_ = jobs.Succeed(id, json.RawMessage(`{"ok":true}`))
	})

	for _, tt := range []struct {
		name    string
		arg     string
		want    string
		wantErr string
	}{
		{name: "relative file", arg: "./song.mp3", want: filepath.Join(dir, "song.mp3")},
		{name: "bare file name", arg: "song.mp3", want: filepath.Join(dir, "song.mp3")},
		{name: "absolute file", arg: filepath.Join(dir, "song.mp3"), want: filepath.Join(dir, "song.mp3")},
		{name: "URL", arg: "https://example.com/a.mp3", want: "https://example.com/a.mp3"},
		{name: "search", arg: "ytsearch:aphex twin", want: "ytsearch:aphex twin"},
		{name: "SSH", arg: "ssh://host/music/a.flac", want: "ssh://host/music/a.flac"},
		{name: "provider URI", arg: "spotify:track:abc", want: "spotify:track:abc"},
		{name: "missing file", arg: "nope.mp3", wantErr: "nope.mp3"},
		{name: "directory", arg: "album", wantErr: "is a directory"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := buildApp().Run(t.Context(), []string{"cliamp", "queue", tt.arg})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("cliamp queue %s error = %v, want %q", tt.arg, err, tt.wantErr)
				}
				select {
				case got := <-sent:
					t.Fatalf("cliamp queue %s sent %q, want nothing", tt.arg, got)
				default:
				}
				return
			}
			if err != nil {
				t.Fatalf("cliamp queue %s: %v", tt.arg, err)
			}
			if got := <-sent; got != tt.want {
				t.Fatalf("cliamp queue %s sent %q, want %q", tt.arg, got, tt.want)
			}
		})
	}
}

// cliamp status --json always prints position, volume and index, because
// 0 is a real value of each. Other fields with no value stay out.
func TestStatusJSONKeepsZeroValues(t *testing.T) {
	for _, tt := range []struct {
		name     string
		snapshot ipc.RuntimeSnapshot
		want     map[string]any
	}{
		{
			name:     "zero values",
			snapshot: ipc.RuntimeSnapshot{State: "playing", Total: 3},
			want:     map[string]any{"ok": true, "state": "playing", "total": 3.0, "position": 0.0, "volume": 0.0, "index": 0.0},
		},
		{
			name:     "set values",
			snapshot: ipc.RuntimeSnapshot{State: "paused", Position: 12.5, Volume: -6, Index: 2, Total: 3},
			want:     map[string]any{"ok": true, "state": "paused", "total": 3.0, "position": 12.5, "volume": -6.0, "index": 2.0},
		},
		{
			name:     "empty playlist",
			snapshot: ipc.RuntimeSnapshot{State: "stopped", Index: -1},
			want:     map[string]any{"ok": true, "state": "stopped", "position": 0.0, "volume": 0.0, "index": -1.0},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			startTestIPC(t, tt.snapshot, func(*ipc.JobStore, string, ipc.V2Request) {})
			var runErr error
			stdout, _ := captureOutput(t, func() {
				runErr = buildApp().Run(t.Context(), []string{"cliamp", "status", "--json"})
			})
			if runErr != nil {
				t.Fatal(runErr)
			}
			var got map[string]any
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("status --json printed %q: %v", stdout, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("status --json = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestReadRemoteCallParams(t *testing.T) {
	tempDir := t.TempDir()
	validFile := filepath.Join(tempDir, "valid.json")
	if err := os.WriteFile(validFile, []byte(`{"value": 42}`), 0o644); err != nil {
		t.Fatal(err)
	}
	emptyFile := filepath.Join(tempDir, "empty.json")
	if err := os.WriteFile(emptyFile, []byte("   \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	invalidFile := filepath.Join(tempDir, "invalid.json")
	if err := os.WriteFile(invalidFile, []byte(`{not json}`), 0o644); err != nil {
		t.Fatal(err)
	}
	arrayFile := filepath.Join(tempDir, "array.json")
	if err := os.WriteFile(arrayFile, []byte(`[1, 2, 3]`), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		args    []string
		stdin   string
		want    string
		wantErr string
	}{
		{
			name: "default when no flags set",
			args: []string{"cliamp", "remote", "call", "test.op"},
			want: "{}",
		},
		{
			name: "params flag valid",
			args: []string{"cliamp", "remote", "call", "test.op", "--params", `{"volume": 5}`},
			want: `{"volume": 5}`,
		},
		{
			name:    "params flag invalid JSON",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params", `not-json`},
			wantErr: "--params must be a JSON object",
		},
		{
			name:    "params flag JSON array",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params", `[1, 2]`},
			wantErr: "parameters must be a JSON object",
		},
		{
			name:    "params flag JSON string",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params", `"text"`},
			wantErr: "parameters must be a JSON object",
		},
		{
			name:    "params flag JSON null",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params", `null`},
			wantErr: "parameters must be a JSON object",
		},
		{
			name: "params stdin false does not read stdin",
			args: []string{"cliamp", "remote", "call", "test.op", "--params-stdin=false"},
			want: `{}`,
		},
		{
			name: "params-file valid path",
			args: []string{"cliamp", "remote", "call", "test.op", "--params-file", validFile},
			want: `{"value": 42}`,
		},
		{
			name:    "params-file missing path",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params-file", filepath.Join(tempDir, "nonexistent.json")},
			wantErr: "opening parameters file",
		},
		{
			name:    "params-file empty file",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params-file", emptyFile},
			wantErr: "parameters file is empty",
		},
		{
			name:    "params-file invalid JSON",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params-file", invalidFile},
			wantErr: "parameters must be valid JSON",
		},
		{
			name:    "params-file array JSON",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params-file", arrayFile},
			wantErr: "parameters must be a JSON object",
		},
		{
			name:  "params-file dash reads stdin",
			args:  []string{"cliamp", "remote", "call", "test.op", "--params-file", "-"},
			stdin: `{"from": "stdin"}`,
			want:  `{"from": "stdin"}`,
		},
		{
			name:    "params-file dash empty stdin",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params-file", "-"},
			stdin:   "  \n",
			wantErr: "parameters input is empty",
		},
		{
			name:  "params-stdin flag reads stdin",
			args:  []string{"cliamp", "remote", "call", "test.op", "--params-stdin"},
			stdin: `{"query": "lofi"}`,
			want:  `{"query": "lofi"}`,
		},
		{
			name:    "params-stdin flag empty stdin",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params-stdin"},
			stdin:   "",
			wantErr: "parameters input is empty",
		},
		{
			name:    "params and params-file mutually exclusive",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params", `{}`, "--params-file", validFile},
			wantErr: "--params, --params-file, and --params-stdin are mutually exclusive",
		},
		{
			name:    "params and params-stdin mutually exclusive",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params", `{}`, "--params-stdin"},
			wantErr: "--params, --params-file, and --params-stdin are mutually exclusive",
		},
		{
			name:    "params-file and params-stdin mutually exclusive",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params-file", validFile, "--params-stdin"},
			wantErr: "--params, --params-file, and --params-stdin are mutually exclusive",
		},
		{
			name:    "stdin exceeds size limit",
			args:    []string{"cliamp", "remote", "call", "test.op", "--params-stdin"},
			stdin:   strings.Repeat("a", maxRemoteParamsSize+2),
			wantErr: "parameters exceed maximum allowed size",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := buildApp()
			var gotParams json.RawMessage
			var gotErr error

			// Intercept Action in call subcommand to test readRemoteCallParamsFrom directly.
			var callCmd *cli.Command
			for _, c := range app.Commands {
				if c.Name == "remote" {
					for _, sub := range c.Commands {
						if sub.Name == "call" {
							callCmd = sub
							break
						}
					}
					break
				}
			}
			if callCmd == nil {
				t.Fatal("remote call command not found")
			}

			callCmd.Action = func(_ context.Context, c *cli.Command) error {
				gotParams, gotErr = readRemoteCallParamsFrom(c, strings.NewReader(tt.stdin))
				return gotErr
			}

			err := app.Run(t.Context(), tt.args)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want substring %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if strings.ReplaceAll(string(gotParams), " ", "") != strings.ReplaceAll(tt.want, " ", "") {
				t.Fatalf("gotParams = %s, want %s", string(gotParams), tt.want)
			}
		})
	}
}

func TestRemoteCallFailureJSON(t *testing.T) {
	startTestIPC(t, ipc.RuntimeSnapshot{}, func(jobs *ipc.JobStore, id string, request ipc.V2Request) {
		_, _ = jobs.Start(id)
		switch request.Operation {
		case "next":
			_ = jobs.Fail(id, ipc.V2Error{Code: ipc.V2ErrorCodeConflict, Message: ipc.V2MessageConflict})
		case "play":
			// Leave the job active past the client deadline.
		default:
			t.Errorf("unexpected dispatch: %s", request.Operation)
		}
	})
	for _, tc := range []struct {
		op, code string
		job      bool
	}{
		{"queue.remove", "invalid_params", false},
		{"next", "conflict", true},
		{"play", "timeout", true},
	} {
		t.Run(tc.op, func(t *testing.T) {
			var runErr error
			stdout, _ := captureOutput(t, func() {
				runErr = buildApp().Run(t.Context(), []string{"cliamp", "remote", "call", tc.op, "--wait", "--timeout", "200ms"})
			})
			var response ipc.V2Response
			if err := json.Unmarshal([]byte(stdout), &response); err != nil || runErr == nil || response.Version != 2 {
				t.Fatalf("stdout=%q error=%v decode=%v", stdout, runErr, err)
			}
			failure := response.Error
			if tc.job {
				if response.Job == nil || response.Job.ID == "" {
					t.Fatalf("missing job ID: %s", stdout)
				}
				if failure == nil {
					failure = response.Job.Error
				}
			}
			if failure == nil || failure.Code != tc.code {
				t.Fatalf("stdout=%q, want %s", stdout, tc.code)
			}
		})
	}
}

func TestRemoteCallParamsIntegration(t *testing.T) {
	tempDir := t.TempDir()
	paramsFile := filepath.Join(tempDir, "request.json")
	if err := os.WriteFile(paramsFile, []byte(`{"value": 3}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var receivedParams json.RawMessage
	var receivedOp string
	var mu sync.Mutex

	startTestIPC(t, ipc.RuntimeSnapshot{}, func(jobs *ipc.JobStore, id string, request ipc.V2Request) {
		mu.Lock()
		receivedOp = request.Operation
		receivedParams = request.Params
		mu.Unlock()
		_, _ = jobs.Start(id)
		_ = jobs.Succeed(id, json.RawMessage(`{"ok": true, "volume": 3}`))
	})

	// Test 1: --params-file
	stdout, _ := captureOutput(t, func() {
		err := buildApp().Run(t.Context(), []string{
			"cliamp", "remote", "call", "volume.adjust",
			"--params-file", paramsFile,
			"--wait",
		})
		if err != nil {
			t.Fatalf("remote call --params-file: %v", err)
		}
	})

	mu.Lock()
	if receivedOp != "volume.adjust" || strings.ReplaceAll(string(receivedParams), " ", "") != `{"value":3}` {
		t.Fatalf("IPC received op=%q params=%s, want volume.adjust and {\"value\":3}", receivedOp, string(receivedParams))
	}
	mu.Unlock()

	if !strings.Contains(stdout, `"ok":true`) && !strings.Contains(stdout, `"ok": true`) {
		t.Errorf("stdout = %q, want response containing ok: true", stdout)
	}

	// Test 2: --params-stdin
	oldStdin := remoteStdin
	defer func() { remoteStdin = oldStdin }()
	remoteStdin = strings.NewReader(`{"value": -3}`)

	stdout, _ = captureOutput(t, func() {
		err := buildApp().Run(t.Context(), []string{
			"cliamp", "remote", "call", "volume.adjust",
			"--params-stdin",
			"--wait",
		})
		if err != nil {
			t.Fatalf("remote call --params-stdin: %v", err)
		}
	})

	mu.Lock()
	if receivedOp != "volume.adjust" || strings.ReplaceAll(string(receivedParams), " ", "") != `{"value":-3}` {
		t.Fatalf("IPC received op=%q params=%s, want volume.adjust and {\"value\":-3}", receivedOp, string(receivedParams))
	}
	mu.Unlock()

	if !strings.Contains(stdout, `"ok":true`) && !strings.Contains(stdout, `"ok": true`) {
		t.Errorf("stdout = %q, want response containing ok: true", stdout)
	}
}

// TestRetiredRootFlags checks that each hidden root flag stays out of --help
// and has no effect. Delete this test with the last retired flag.
func TestRetiredRootFlags(t *testing.T) {
	var names []string
	for _, f := range buildApp().Flags {
		if vf, ok := f.(cli.VisibleFlag); ok && !vf.IsVisible() {
			names = append(names, f.Names()[0])
		}
	}
	if len(names) == 0 {
		t.Fatal("no retired root flag: delete TestRetiredRootFlags")
	}

	run := func(t *testing.T, args ...string) (config.Overrides, []string) {
		t.Helper()
		app := buildApp()
		var ov config.Overrides
		var pos []string
		app.Action = func(_ context.Context, c *cli.Command) error {
			var err error
			ov, err = overridesFromFlags(c)
			pos = c.Args().Slice()
			return err
		}
		if err := app.Run(context.Background(), append([]string{"cliamp"}, args...)); err != nil {
			t.Fatalf("Run %v: %v", args, err)
		}
		return ov, pos
	}

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			var help strings.Builder
			app := buildApp()
			app.Writer = &help
			if err := app.Run(context.Background(), []string{"cliamp", "--help"}); err != nil {
				t.Fatalf("--help: %v", err)
			}
			if strings.Contains(help.String(), "--"+name) {
				t.Errorf("--help shows the retired flag --%s", name)
			}

			wantOv, wantPos := run(t, "track.mp3")
			gotOv, gotPos := run(t, "--"+name, "track.mp3")
			if !reflect.DeepEqual(gotOv, wantOv) || !reflect.DeepEqual(gotPos, wantPos) {
				t.Errorf("--%s changes the overrides or the arguments", name)
			}
		})
	}
}
