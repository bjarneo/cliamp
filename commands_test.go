package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"testing"

	cli "github.com/urfave/cli/v3"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/plugintrust"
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

// install, trust and remove handle each argument, also after a failure. The
// error names the argument that failed.
func TestPluginCommandsHandleEachArgument(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	plugins := filepath.Join(dir, "plugins")
	var files []string
	for _, id := range []string{"one", "two"} {
		file := filepath.Join(dir, id+".wasm")
		if err := os.WriteFile(file, wasmtest.Module(t, wasm.Manifest{ID: id}), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	for _, step := range []struct {
		args []string
		want []string // the installed and approved plugins
	}{
		{[]string{"install", "--yes", files[0], "nosuch", files[1]}, []string{"one", "two"}},
		{[]string{"trust", "--yes", "one", "nosuch", "two"}, []string{"one", "two"}},
		{[]string{"remove", "one", "nosuch", "two"}, nil},
	} {
		if step.args[0] == "trust" {
			// Only the new approvals count.
			if err := plugintrust.Save(plugins, plugintrust.Manifest{Plugins: map[string]string{}}); err != nil {
				t.Fatal(err)
			}
		}
		_, _, err := runCLI(t, append([]string{"plugins"}, step.args...)...)
		if err == nil || !strings.HasPrefix(err.Error(), "nosuch: ") || strings.Contains(err.Error(), "\n") || exitCode(err) != exitFailed {
			t.Errorf("plugins %v = %v, want only the error of nosuch", step.args, err)
		}
		trust, err := plugintrust.Load(plugins)
		if err != nil {
			t.Fatal(err)
		}
		found, err := plugin.Discover(plugins)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range found {
			if hash, err := plugintrust.HashFile(f.Path); err == nil && trust.Plugins[f.Name] == hash {
				got = append(got, f.Name)
			}
		}
		if !slices.Equal(got, step.want) {
			t.Errorf("plugins after plugins %v = %q, want %q", step.args, got, step.want)
		}
	}
}

// update --check compares each plugin without an ID and installs nothing.
func TestPluginsUpdateCheck(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	source := filepath.Join(dir, "one.wasm")
	module := func(version string) []byte {
		return wasmtest.Module(t, wasm.Manifest{ID: "one", Version: version})
	}
	run := func(args ...string) error {
		t.Helper()
		_, _, err := runCLI(t, append([]string{"plugins"}, args...)...)
		return err
	}
	if err := os.WriteFile(source, module("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run("install", "--yes", source); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, module("2"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--check"}, {"--check", "--all"}, {"--check", "one"}} {
		if err := run(append([]string{"update"}, args...)...); err != nil {
			t.Errorf("update %v = %v", args, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "plugins", "one.wasm")); err != nil || !slices.Equal(data, module("1")) {
		t.Errorf("update --check changed the plugin (%v)", err)
	}
	if err := run("update"); err == nil {
		t.Error("update without an ID and without --all does nothing and gives no error")
	}
}

// The player skips a provider with the ID or the name of a native one, so the
// commands refuse it. Another kind of plugin can use the ID.
func TestPluginCommandsRefuseReservedProviders(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	plugins := filepath.Join(dir, "plugins")
	for _, tt := range []struct {
		name     string
		manifest wasm.Manifest
		reserved string
	}{
		{"alias", wasm.Manifest{ID: "abs", Permissions: []string{"provider"}, Provider: &wasm.Provider{}}, `"abs"`},
		{"native ID", wasm.Manifest{ID: "plex", Name: "Other", Permissions: []string{"provider"}, Provider: &wasm.Provider{}}, `"plex"`},
		{"native name", wasm.Manifest{ID: "stations", Name: "Radio", Permissions: []string{"provider"}, Provider: &wasm.Provider{}}, `"Radio"`},
		{"free ID and name", wasm.Manifest{ID: "stations", Name: "Stations", Permissions: []string{"provider"}, Provider: &wasm.Provider{}}, ""},
		{"no provider", wasm.Manifest{ID: "local", Name: "Local"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			id := tt.manifest.ID
			file, installed := filepath.Join(dir, id+".wasm"), filepath.Join(plugins, id+".wasm")
			for _, path := range []string{file, installed} {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, wasmtest.Module(t, tt.manifest), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			run := func(args ...string) {
				t.Helper()
				_, _, err := runCLI(t, append([]string{"plugins"}, args...)...)
				if tt.reserved == "" && err != nil || tt.reserved != "" && (err == nil || !strings.Contains(err.Error(), "reserves the provider ID or name "+tt.reserved)) {
					t.Errorf("plugins %v = %v, want a refusal of %s", args, err, cmp.Or(tt.reserved, "nothing"))
				}
			}
			run("check", file)
			run("trust", "--yes", id)
			if err := os.Remove(installed); err != nil {
				t.Fatal(err)
			}
			run("install", "--yes", file)
			if _, err := os.Stat(installed); (err == nil) != (tt.reserved == "") {
				t.Errorf("the installed file after install: %v", err)
			}
		})
	}
}

// No user can answer a question on these inputs. The null device is a character
// device, but not a terminal.
func TestStdinIsTerminal(t *testing.T) {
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
	}{
		{name: "null device", f: null},
		{name: "regular file", f: file},
		{name: "pipe", f: pipe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origStdin := os.Stdin
			t.Cleanup(func() { os.Stdin = origStdin })
			os.Stdin = tc.f
			if stdinIsTerminal() {
				t.Fatal("stdinIsTerminal() = true, want false")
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
		{[]string{"plugins", "check", "--help"}, "<id-or-file>", false},
		{[]string{"plugins", "check"}, "cliamp plugins check <id-or-file>", true},
		{[]string{"plugins", "info"}, "cliamp plugins info <id>", true},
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

// A usage error exits with code 2: an unknown option, a bad option value, a
// player option after a command, a help topic that does not exist, and an
// argument that is missing.
func TestUsageErrorsExitWithCode2(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	if _, _, err := runCLI(t, "playlist", "create", "Mix"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--shufle"},
		{"--vol", "loud"},
		{"--repeat", "twice"},
		{"--provider", "nosuch"},
		{"--log-level", "loud"},
		{"eq", "--band", "x", "3"},
		{"next", "--vol", "3"},
		{"queue", "--start-theme", "Nord"},
		{"help", "nosuch"},
		{"open"},
		{"open", "https://example.com/a.mp3"},
		{"open", "cliamp://queue?provider=navidrome&album=a1"},
		{"radio", "--globe", "--json"},
		{"plugins", "info"},
		{"plugins", "test"},
		{"plugins", "new"},
		{"plugins", "new", "demo", "--lang", "python"},
		{"plugins", "package"},
		{"plugins", "setup"},
		{"plugins", "update"},
		{"plugins", "install"},
		{"plugins", "trust"},
		{"plugins", "remove"},
		{"playlist", "create"},
		{"playlist", "create", ""},
		{"playlist", "create", "a/b"},
		{"playlist", "create", "Radio", "https://example.com/a.mp3"},
		{"playlist", "create", "Radio", "--ssh", "nas", "--dir", "/srv"},
		{"playlist", "create", "Radio", "--ssh", "nas:x:y", "/srv"},
		{"playlist", "copy", "Mix"},
		{"playlist", "rename", "Mix"},
		{"playlist", "rename", "Mix", "a/b"},
		{"playlist", "add"},
		{"playlist", "add", "Mix"},
		{"playlist", "dirs"},
		{"playlist", "show"},
		{"playlist", "remove", "--index", "1"},
		{"playlist", "remove", "Mix"},
		{"playlist", "delete"},
		{"playlist", "dedupe"},
		{"playlist", "sort"},
		{"playlist", "sort", "Mix", "--by", "size"},
		{"playlist", "export"},
		{"playlist", "export", "Mix", "--format", "xspf"},
		{"playlist", "import"},
		{"playlist", "favorite", "--index", "1"},
		{"playlist", "enrich"},
		{"playlist", "enrich", "Mix", "--source", "web"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			app := buildApp()
			var out strings.Builder
			app.Writer, app.ErrWriter = &out, &out
			err := app.Run(t.Context(), append([]string{"cliamp"}, args...))
			if err == nil || exitCode(err) != exitUsage {
				t.Fatalf("cliamp %v = %v (exit %d), want exit %d", args, err, exitCode(err), exitUsage)
			}
		})
	}
}

// A start option refuses a value that cliamp does not use as it is. The config
// keeps each value that the option takes.
func TestStartOptionValues(t *testing.T) {
	for _, tc := range []struct {
		flag  string
		get   func(config.Config) any
		valid []string
		wrong []string
	}{
		{"vol", func(c config.Config) any { return c.Volume }, []string{"-90", "-3.5", "0", "6"}, []string{"-90.5", "6.1", "999", "nan", "inf"}},
		{"eq-preset", func(c config.Config) any { return c.EQPreset }, []string{"", "Rock", "bass boost", "custom"}, []string{"nope"}},
		{"sample-rate", func(c config.Config) any { return c.SampleRate }, []string{"0", "22050", "44100", "48000", "96000", "192000"}, []string{"-1", "1", "88200", "384000"}},
		{"buffer-ms", func(c config.Config) any { return c.BufferMs }, []string{"50", "250", "5000"}, []string{"-1", "0", "49", "5001"}},
		{"resample-quality", func(c config.Config) any { return c.ResampleQuality }, []string{"1", "4"}, []string{"0", "5"}},
		{"bit-depth", func(c config.Config) any { return c.BitDepth }, []string{"16", "32"}, []string{"0", "24", "64"}},
		{"visualizer", func(c config.Config) any { return c.Visualizer }, []string{"", "Bars", "wave", "none", "nebula"}, []string{"nope"}},
	} {
		for _, value := range append(slices.Clone(tc.valid), tc.wrong...) {
			cfg := config.Config{VolumeMin: -90}
			app := buildApp()
			app.Action = func(_ context.Context, c *cli.Command) error {
				ov, err := overridesFromFlags(c)
				if err == nil && ov.Visualizer != nil {
					err = checkVisualizer(*ov.Visualizer, []string{"Nebula"})
				}
				ov.Apply(&cfg)
				return err
			}
			err := app.Run(t.Context(), []string{"cliamp", "--" + tc.flag + "=" + value})
			switch {
			case slices.Contains(tc.wrong, value):
				if err == nil || exitCode(err) != exitUsage || !strings.Contains(err.Error(), "--"+tc.flag) {
					t.Errorf("--%s %q: error = %v, want a usage error that names the option", tc.flag, value, err)
				}
			case err != nil:
				t.Errorf("--%s %q: %v", tc.flag, value, err)
			case fmt.Sprint(tc.get(cfg)) != value:
				t.Errorf("--%s %q: the config holds %v", tc.flag, value, tc.get(cfg))
			}
		}
	}
}

// cliamp refuses an unknown visualizer before it opens the audio output. The
// search without a query ends the start when it does not.
func TestStartWithUnknownVisualizer(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", socketDir(t))
	_, _, err := runCLI(t, "--daemon", "--visualizer", "nope", "search")
	if err == nil || !strings.Contains(err.Error(), `no visualizer named "nope"`) || exitCode(err) != exitUsage {
		t.Fatalf("error = %v (exit %d), want a usage error for the visualizer", err, exitCode(err))
	}
}

// The help of a command describes each of its flags.
func TestFlagsHaveAUsageText(t *testing.T) {
	var check func(c *cli.Command, name string)
	check = func(c *cli.Command, name string) {
		for _, flag := range c.VisibleFlags() {
			if doc, ok := flag.(cli.DocGenerationFlag); !ok || doc.GetUsage() == "" {
				t.Errorf("%s --%s has no usage text", name, flag.Names()[0])
			}
		}
		for _, sub := range c.Commands {
			check(sub, name+" "+sub.Name)
		}
	}
	check(buildApp(), "cliamp")
}

// A command refuses an argument that it does not use, and then does nothing. A
// name with a space needs quotes, so cliamp playlist delete Road trip must not
// delete the playlist Road.
func TestUnusedArguments(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	t.Chdir(t.TempDir())
	if _, _, err := runCLI(t, "playlist", "create", "Road"); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"pause now", "toggle now", "stop now", "next 2", "prev 2", "quit now",
		"status now", "keymap all", "save now", "lyrics now", "seek 10 20",
		"volume 3 4", "volume up 3 4", "mute on off", "speed 1 2", "shuffle on off",
		"repeat all one", "mono on off", "eq Bass Boost", "eq --band 0 3 4",
		"eq --bands 0,0,0,0,0,0,0,0,0,0 Rock", "device My DAC", "theme Tokyo Night",
		"vis next 2", "sleep 10 20", "favorite on off", "rate 4 5",
		"queue list all", "queue play 1 2", "playnext ad 3", "playnext list all", "load Road trip",
		"provider list all", "provider playlists local all", "provider tracks local Road trip",
		"provider album navidrome 7 8", "provider artists navidrome all", "provider albums navidrome all",
		"provider favorite radio a b", "provider catalog radio all", "provider refresh navidrome all",
		"remote state all", "remote capabilities all", "remote methods player queue",
		"remote job 1 2", "remote jobs all", "remote wait 1 2", "remote cancel 1 2",
		"open cliamp://play?url=https://example.com/a.mp3 now",
		"playlist list all", "playlist dirs Road trip", "playlist show Road trip",
		"playlist remove Road trip --index 1", "playlist delete Road trip", "playlist dedupe Road trip",
		"playlist sort Road trip", "playlist doctor Road trip", "playlist export Road trip",
		"playlist import road.m3u trip.m3u", "playlist favorite Road trip --index 1",
		"playlist favorites all", "playlist enrich Road trip",
		"history all", "history clear all", "plugins list all", "plugins commands all",
		"plugins reload a b", "plugins dev a b", "plugins test a b", "plugins new a b",
		"plugins build a b", "plugins package a b c",
	} {
		_, _, err := runCLI(t, strings.Fields(line)...)
		if err == nil || exitCode(err) != exitUsage {
			t.Errorf("cliamp %s = %v (exit %d), want exit %d", line, err, exitCode(err), exitUsage)
		}
	}
	if calls := fake.methods(t); len(calls) != 0 {
		t.Errorf("calls = %q, want none", calls)
	}
	if stdout, _, err := runCLI(t, "playlist", "list"); err != nil || !strings.Contains(stdout, "Road") {
		t.Errorf("playlist list = %q, %v, want the playlist Road", stdout, err)
	}

	// The commands of a plugin project take an argument.
	if _, _, err := runCLI(t, "plugins", "new", "demo"); err != nil {
		t.Errorf("cliamp plugins new demo: %v", err)
	}
	for _, line := range []string{"plugins build missing", "plugins update missing"} {
		if _, _, err := runCLI(t, strings.Fields(line)...); err == nil || exitCode(err) != exitFailed {
			t.Errorf("cliamp %s = %v (exit %d), want exit %d", line, err, exitCode(err), exitFailed)
		}
	}
}

// The library trims each argument. A file name that starts with a space still
// reaches each command that takes files, also next to the name without the space.
func TestFileNamesThatStartWithASpace(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	dir := t.TempDir()
	t.Chdir(dir)
	for name, data := range map[string]string{"a.mp3": "", " a.mp3": "", " b.mp3": "", " list.m3u": "a.mp3\n"} {
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(" album", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want []string // the files that the call names
	}{
		{[]string{"play", " a.mp3"}, []string{" a.mp3"}},
		{[]string{"queue", " a.mp3", " b.mp3", "a.mp3"}, []string{" a.mp3", " b.mp3", "a.mp3"}},
		{[]string{"queue", "add", "a.mp3", " a.mp3"}, []string{"a.mp3", " a.mp3"}},
		{[]string{"queue", "add", "--next", "--", " a.mp3"}, []string{" a.mp3"}},
	} {
		want := make([]string, len(tc.want))
		for i, name := range tc.want {
			want[i] = filepath.Join(dir, name)
		}
		paths, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		fake.reset()
		if _, _, err := runCLI(t, tc.args...); err != nil {
			t.Errorf("cliamp %q: %v", tc.args, err)
		} else if got := fake.methods(t); len(got) != 1 || !strings.Contains(got[0], string(paths)) {
			t.Errorf("cliamp %q sent %q, want the paths %s", tc.args, got, paths)
		}
	}

	for _, args := range [][]string{
		{"playlist", "create", "Mix", " a.mp3"},
		{"playlist", "add", "Mix", " b.mp3"},
		{"playlist", "import", " list.m3u"},
		{"playlist", "show", "list"},
	} {
		if _, _, err := runCLI(t, args...); err != nil {
			t.Errorf("cliamp %q: %v", args, err)
		}
	}
	stdout, _, err := runCLI(t, "playlist", "show", "--json", "Mix")
	if err != nil || !strings.Contains(stdout, ` a.mp3"`) || !strings.Contains(stdout, ` b.mp3"`) {
		t.Errorf("playlist Mix = %q, %v, want both files", stdout, err)
	}

	// The player takes the folder and then needs a terminal.
	if _, _, err := runCLI(t, " album"); err == nil || !strings.Contains(err.Error(), "stdout is not a terminal") {
		t.Errorf("cliamp with a folder = %v, want an error for the terminal", err)
	}
}

// A mistyped command names the nearest command, also in a script. The other
// words are files and searches, so they go to the player, which needs a
// terminal.
func TestMistypedCommand(t *testing.T) {
	const starts = "stdout is not a terminal"
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir()) // the player opens its log before it ends
	t.Chdir(t.TempDir())
	if err := os.Mkdir("stats", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"stauts"}, `cliamp: unknown command or file "stauts". Did you mean cliamp status?`},
		{[]string{"plalist", "list"}, `"plalist". Did you mean cliamp playlist?`},
		{[]string{"--shuffle", "paly", "song.mp3"}, `"paly". Did you mean cliamp play?`},
		{[]string{"serach", "night drive"}, `"serach". Did you mean cliamp search?`},
		{[]string{"rock"}, "cliamp: unknown command or file \"rock\"\nRun cliamp --help for usage"},
		{[]string{"x"}, "cliamp: unknown command or file \"x\"\nRun cliamp --help for usage"},
		{[]string{"stats"}, starts},
		{[]string{"stauts.mp3"}, starts},
		{[]string{"./stauts"}, starts},
		{[]string{"spotify:track:1"}, starts},
		{[]string{"search", "night drive"}, starts},
		{nil, starts},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			_, _, err := runCLI(t, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if usage := exitCode(err) == exitUsage; usage != (tc.want != starts) {
				t.Errorf("exit code = %d for %q", exitCode(err), err)
			}
		})
	}
}

// The player options apply to cliamp itself. A command neither lists nor
// takes them, so each one must be local to the root command.
func TestRootFlagsAreLocal(t *testing.T) {
	for _, flag := range buildApp().Flags {
		local, ok := flag.(cli.LocalFlag)
		if !ok || !local.IsLocal() {
			t.Errorf("root flag %v is not local", flag.Names())
		}
	}
}

// A command does not read a player option before its name, so the option is a
// usage error there too. A retired option has no effect on any command.
func TestPlayerFlagBeforeCommand(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--shuffle", "queue", "list"}, "cliamp queue list: --shuffle is an option of the player"},
		{[]string{"--vol", "5", "--repeat", "all", "status"}, "cliamp status: --vol is an option of the player"},
		{[]string{"--no-mono", "mono", "on"}, "cliamp mono: --no-mono is an option of the player"},
		{[]string{"-d", "play"}, "cliamp play: --daemon is an option of the player"},
		{[]string{"--start-theme", "Nord", "theme"}, "cliamp theme: --start-theme is an option of the player"},
		{[]string{"--provider", "radio", "provider", "list"}, "cliamp provider list: --provider is an option of the player"},
		{[]string{"--visualizer-60fps", "status"}, ""},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			fake.reset()
			stdout, _, err := runCLI(t, tc.args...)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || exitCode(err) != exitUsage || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v (exit %d), want %q and exit %d", err, exitCode(err), tc.want, exitUsage)
			}
			if calls := fake.methods(t); stdout != "" || len(calls) != 0 {
				t.Errorf("output = %q, calls = %q, want none", stdout, calls)
			}
		})
	}
}

// The setup wizard and the globe read --start-theme. No other command runs
// with a player option before its name.
func TestCommandsThatReadTheTheme(t *testing.T) {
	var paths [][]string
	var walk func(path []string, commands []*cli.Command)
	walk = func(path []string, commands []*cli.Command) {
		for _, c := range commands {
			path := append(slices.Clone(path), c.Name)
			if c.Action != nil {
				paths = append(paths, path)
			}
			walk(path, c.Commands)
		}
	}
	walk(nil, buildApp().Commands)
	paths = append(paths, []string{"radio", "--globe"})

	var got []string
	for _, path := range paths {
		for _, flag := range []string{"--start-theme", "--playlist"} {
			// The stub keeps this test away from the real actions.
			app := buildApp()
			c, ran := app, false
			for _, name := range path {
				if sub := c.Command(name); sub != nil {
					c = sub
				}
			}
			c.Action = func(context.Context, *cli.Command) error { ran = true; return nil }
			refusePlayerFlags([]*cli.Command{c}, app.Flags)

			err := app.Run(t.Context(), append([]string{"cliamp", flag, "Nord"}, path...))
			if ran != (err == nil) || err != nil && exitCode(err) != exitUsage {
				t.Errorf("cliamp %s Nord %v: ran = %v, error = %v", flag, path, ran, err)
			}
			if ran {
				got = append(got, flag+" "+strings.Join(path, " "))
			}
		}
	}
	want := []string{"--start-theme setup", "--start-theme plugins setup", "--start-theme radio --globe"}
	if !slices.Equal(got, want) {
		t.Errorf("commands that run with a player option = %q, want %q", got, want)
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

// go build and go install count a commit from the last v1 tag, because the
// module path has no major version suffix. Such a build names its commit.
func TestSourceVersion(t *testing.T) {
	if got := sourceVersion(nil); got != "dev" {
		t.Errorf("sourceVersion(nil) = %q, want dev", got)
	}
	for _, tt := range []struct{ module, want string }{
		{"", "dev"},
		{"(devel)", "dev"},
		{"v1.63.2", "v1.63.2"},
		{"v1.5.0-rc.1", "v1.5.0-rc.1"},
		{"v1.63.3-0.20261220192331-a10f10f5f082", "dev-20261220192331-a10f10f5f082"},
		{"v1.63.3-0.20261220192331-a10f10f5f082+dirty", "dev-20261220192331-a10f10f5f082-dirty"},
		{"v1.5.0-rc.1.0.20261220192331-a10f10f5f082", "dev-20261220192331-a10f10f5f082"},
		{"v0.0.0-20261220192331-a10f10f5f082", "dev-20261220192331-a10f10f5f082"},
	} {
		info := &debug.BuildInfo{Main: debug.Module{Version: tt.module}}
		if got := sourceVersion(info); got != tt.want {
			t.Errorf("sourceVersion(%q) = %q, want %q", tt.module, got, tt.want)
		}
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

// cliamp remote call prints the error of a failed call as JSON on stderr and
// exits with code 1. A call that does not finish in time names the limit.
func TestRemoteCallFailures(t *testing.T) {
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	startFakeModel(t, false, func(call ipc.Call) (any, *ipc.Error) {
		switch call.Method {
		case "player.next":
			return nil, ipc.Errorf(ipc.CodeConflict, "the queue is empty")
		case "player.play":
			<-block
		}
		return nil, nil
	})
	for _, tc := range []struct {
		args []string
		code string
		want string
	}{
		{args: []string{"queue.remove"}, code: "invalid_params"},
		{args: []string{"volume.adjust"}, code: "unknown_method"},
		{args: []string{"player.next"}, code: "conflict"},
		{args: []string{"player.play", "--timeout", "200ms"}, want: "player.play did not finish within 200ms"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			_, stderr, err := runCLI(t, append([]string{"remote", "call"}, tc.args...)...)
			if err == nil || exitCode(err) != exitFailed {
				t.Fatalf("error = %v (exit %d), want exit %d", err, exitCode(err), exitFailed)
			}
			if tc.want != "" {
				if !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("error = %v, want %q", err, tc.want)
				}
				return
			}
			var failure ipc.Error
			if err := json.Unmarshal([]byte(stderr), &failure); err != nil || failure.Code != tc.code {
				t.Fatalf("stderr = %q, want the error %s as JSON", stderr, tc.code)
			}
		})
	}
}

// cliamp remote call sends the params of --params-file, --params-stdin or
// key=value arguments, and prints the result as JSON. --async prints the job.
func TestRemoteCallSendsParams(t *testing.T) {
	fake := startFakeModel(t, false, nil)
	paramsFile := filepath.Join(t.TempDir(), "request.json")
	if err := os.WriteFile(paramsFile, []byte(`{"db": 3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := remoteStdin
	t.Cleanup(func() { remoteStdin = orig })

	for _, tc := range []struct {
		args  []string
		stdin string
		want  string
	}{
		{args: []string{"player.volume", "--params-file", paramsFile}, want: `player.volume {"db":3}`},
		{args: []string{"player.volume", "--params-stdin"}, stdin: `{"db": -3}`, want: `player.volume {"db":-3}`},
		{args: []string{"player.volume", "--params", `{"delta":1}`}, want: `player.volume {"delta":1}`},
		{args: []string{"queue.add", "paths=[\"https://example.com/a.mp3\"]", "play=true"}, want: `queue.add {"paths":["https://example.com/a.mp3"],"play":true}`},
		{args: []string{"theme.set", "name=Nord"}, want: `theme.set {"name":"Nord"}`},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			fake.reset()
			remoteStdin = strings.NewReader(tc.stdin)
			stdout, stderr, err := runCLI(t, append([]string{"remote", "call"}, tc.args...)...)
			if err != nil {
				t.Fatalf("remote call: %v (stderr %q)", err, stderr)
			}
			if got := fake.methods(t); !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("calls = %q, want %q", got, tc.want)
			}
			if !json.Valid([]byte(stdout)) {
				t.Fatalf("stdout = %q, want JSON", stdout)
			}
		})
	}

	stdout, _, err := runCLI(t, "remote", "call", "--async", "player.next")
	if err != nil {
		t.Fatal(err)
	}
	var accepted struct {
		Job ipc.Job `json:"job"`
	}
	if err := json.Unmarshal([]byte(stdout), &accepted); err != nil || accepted.Job.ID == "" || accepted.Job.Method != "player.next" {
		t.Fatalf("remote call --async = %q, want a job of player.next", stdout)
	}

	for _, args := range [][]string{
		{"remote", "call", "theme.set", "name"},
		{"remote", "call", "theme.set", "name=a", "name=b"},
		{"remote", "call", "theme.set", "--params", `{}`, "name=a"},
		{"remote", "call", "player.play", "--timeout", "0s"},
	} {
		if _, _, err := runCLI(t, args...); err == nil || exitCode(err) != exitUsage {
			t.Errorf("cliamp %v = %v, want a usage error", args, err)
		}
	}
}
