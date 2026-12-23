package pluginmgr

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/internal/pluginservice"
	"github.com/bjarneo/cliamp/internal/termtext"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/sdk"
)

func Update(id string, all, yes bool) error { return update(id, all, yes, false) }

// CheckUpdates compares a plugin with its install source, or each plugin with
// all. It names a new version and installs nothing.
func CheckUpdates(id string, all bool) error { return update(id, all, false, true) }

func update(id string, all, yes, check bool) error {
	dir, err := appdir.PluginDir()
	if err != nil {
		return err
	}
	if all {
		files, err := plugin.Discover(dir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if len(files) == 0 {
			fmt.Fprintln(output, "No plugins installed.")
		}
		var errs []error
		for _, f := range files {
			err := update(f.Name, false, yes, check)
			if errors.Is(err, errNoSource) {
				fmt.Fprintf(output, "Skipped: %v\n", err)
			} else if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", f.Name, err))
			}
		}
		return errors.Join(errs...)
	}
	if err := validateName(id); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dir, id+".wasm")); errors.Is(err, os.ErrNotExist) {
		return notInstalled(id)
	}
	b, err := pluginservice.ReadRegular(filepath.Join(dir, "."+id+".source"), 8192)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w for %s. Replace its file in %s, then run cliamp plugins trust %s", errNoSource, id, dir, id)
	}
	if err != nil {
		return fmt.Errorf("read install source: %w", err)
	}
	return install(string(b), id, yes, check)
}

// errNoSource marks a plugin that the user copied to the plugin directory.
var errNoSource = errors.New("no install source is recorded")

func notInstalled(id string) error { return fmt.Errorf("plugin %q is not installed", id) }

func stem(path string) string { return strings.TrimSuffix(filepath.Base(path), ".wasm") }

// namesFile reports that the argument of check names a file. A plugin ID names
// the installed plugin, unless a file with this name exists.
func namesFile(arg string) bool {
	info, err := os.Stat(arg)
	return err == nil && info.Mode().IsRegular() || !wasm.ID.MatchString(arg)
}

func Manage(command, id string) error {
	path := id
	if command != "check" || !namesFile(id) {
		if err := validateName(id); err != nil {
			return err
		}
		dir, err := appdir.PluginDir()
		if err != nil {
			return err
		}
		if command == "logs" {
			return showLogs(dir, id)
		}
		path = filepath.Join(dir, id+".wasm")
	}
	data, err := pluginservice.ReadRegular(path, maxPluginSize)
	if path != id && errors.Is(err, os.ErrNotExist) {
		return notInstalled(id)
	}
	if err != nil {
		return err
	}
	if command == "disable" || command == "enable" {
		if err := config.SaveSection("plugins."+id, []config.KeyValue{{Key: "enabled", Value: strconv.FormatBool(command == "enable")}}, nil); err != nil {
			return err
		}
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if command == "enable" && globallyDisabled(cfg, id) {
			fmt.Fprintln(output, disabledHint(cfg, id))
			return nil
		}
		fmt.Fprintf(output, "%s is %sd at the next start of cliamp.\n", id, command)
		return nil
	}
	m, err := wasm.Inspect(data, stem(path))
	if err != nil {
		return err
	}
	if command == "permissions" {
		fmt.Fprintln(output, displayPermissions(m.Permissions))
		return nil
	}
	if command == "check" {
		if path != id && m.ID != id {
			return fmt.Errorf("manifest ID %q does not match %q, and cliamp does not load this plugin", m.ID, id)
		}
		if err := checkProvider(m); err != nil {
			return err
		}
	}
	return termtext.PrintJSON(output, struct {
		wasm.Manifest
		Guide wasm.Setup `json:"setup,omitzero"`
	}{m, m.Setup})
}

// showLogs prints the recent log lines of a plugin. The lines of a plugin stay
// in the log after its removal.
func showLogs(dir, id string) error {
	var data []byte
	for _, name := range []string{"plugins.log.1", "plugins.log"} {
		f, err := os.Open(filepath.Join(filepath.Dir(dir), name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		defer f.Close()
		if info, err := f.Stat(); err == nil && info.Size() > 1<<20 {
			_, _ = f.Seek(-1<<20, io.SeekEnd)
		}
		lines, err := io.ReadAll(io.LimitReader(f, 1<<20))
		if err != nil {
			return err
		}
		data = append(data, lines...)
	}
	found := false
	for line := range strings.SplitSeq(string(data), "\n") {
		// The first bracket holds the ID. A message can name other plugins.
		if _, tag, _ := strings.Cut(line, "["); strings.HasPrefix(tag, id+"]") {
			fmt.Fprintln(output, printable(line))
			found = true
		}
	}
	if found {
		return nil
	}
	if _, err := os.Lstat(filepath.Join(dir, id+".wasm")); errors.Is(err, os.ErrNotExist) {
		return notInstalled(id)
	}
	fmt.Fprintln(output, "No log entries.")
	return nil
}

func Scaffold(id, lang string) error {
	if err := validateName(id); err != nil {
		return err
	}
	files := map[string][]byte{"plugin.json": fmt.Appendf(nil, `{"abi":1,"id":%q,"version":"0.1.0","events":["app.start"],"commands":["ping"]}`+"\n", id)}
	switch lang {
	case "go":
		files["go.mod"] = []byte("module example.org/guest\n\ngo 1.26\n")
		files["sdk/plugin_wasip1.go"] = sdk.Go
		files["main_wasip1.go"] = []byte(`package main

import (
    "encoding/json"
    cliamp "example.org/guest/sdk"
)

func main() {}
func init() {
    cliamp.Handle = func(method string, params json.RawMessage) (any, error) {
        if method == "command.ping" { return "pong", nil }
        return nil, cliamp.Call("log", map[string]string{"level":"info", "message":method}, nil)
    }
}
`)
	case "rust":
		files["sdk/src/lib.rs"] = sdk.Rust
		files["sdk/Cargo.toml"] = sdk.Cargo
		files["Cargo.toml"] = []byte(`[package]
name = "guest"
version = "0.1.0"
edition = "2024"
[lib]
crate-type = ["cdylib"]
[dependencies]
cliamp-plugin = { path = "sdk" }
`)
		files["src/lib.rs"] = []byte(`use cliamp_plugin::{call, json, plugin, Reply, Value};

fn handle(method: &str, _: &Value) -> Reply {
    if method == "command.ping" { return Ok(json!("pong")); }
    call("log", json!({"message":method,"level":"info"}))
}
plugin!(handle);
`)
	default:
		return errors.New("choose go or rust")
	}
	if err := os.Mkdir(id, 0755); err != nil {
		return err
	}
	for name, data := range files {
		path := filepath.Join(id, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			return err
		}
	}
	fmt.Fprintf(output, "Created %s. To build it, run cliamp plugins build %s.\n", id, id)
	return nil
}

func Package(module, manifest string) (string, error) {
	meta, err := pluginservice.ReadRegular(manifest, 64<<10)
	if err != nil {
		return "", err
	}
	b, err := pluginservice.ReadRegular(module, maxPluginSize)
	if err != nil {
		return "", err
	}
	setup, err := pluginservice.ReadRegular(filepath.Join(filepath.Dir(manifest), "setup.json"), 64<<10)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read setup.json: %w", err)
	}
	packed, err := wasm.PackWithSetup(b, meta, setup)
	if err != nil {
		return "", err
	}
	var m wasm.Manifest
	if err := json.Unmarshal(meta, &m); err != nil {
		return "", err
	}
	path := filepath.Join(filepath.Dir(manifest), m.ID+".wasm")
	// The project directory belongs to the author, so its mode stays.
	if err := fileutil.WriteFileAtomicInExistingDir(path, packed, 0644); err != nil {
		return "", err
	}
	fmt.Fprintln(output, path)
	return path, nil
}

// cargoTarget locks and returns the target directory of a Rust project. It
// stays in the user cache directory, so cargo compiles only the changed crates
// of the next build.
func cargoTarget(dir string) (target string, unlock func() error, err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", nil, err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256([]byte(dir))
	target = filepath.Join(cache, "cliamp", "plugin-build", fmt.Sprintf("%s-%x", filepath.Base(dir), sum[:4]))
	if err := os.MkdirAll(target, 0o700); err != nil {
		return "", nil, err
	}
	unlock, err = fileutil.LockFile(filepath.Join(target, ".cliamp-lock"))
	if err != nil {
		return "", nil, err
	}
	// A renamed crate leaves its old module. Cargo writes the current one
	// again, also when no source changed.
	for _, path := range rustModules(target) {
		_ = os.Remove(path)
	}
	return target, unlock, nil
}

// rustModules lists the modules that cargo wrote to target.
func rustModules(target string) (paths []string) {
	release := filepath.Join(target, "wasm32-unknown-unknown", "release")
	names, _ := fs.Glob(os.DirFS(release), "*.wasm")
	for _, name := range names {
		paths = append(paths, filepath.Join(release, name))
	}
	return paths
}

func Build(ctx context.Context, dir string) (string, error) {
	if dir == "" {
		dir = "."
	}
	tmp, err := os.MkdirTemp("", "cliamp-wasm-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	var cmd *exec.Cmd
	module := filepath.Join(tmp, "module.wasm")
	target := tmp // for a Rust build without a cache directory
	if _, err := os.Stat(filepath.Join(dir, "Cargo.toml")); err == nil {
		if kept, unlock, err := cargoTarget(dir); err == nil {
			defer unlock()
			target = kept
		}
		cmd = exec.CommandContext(ctx, "cargo", "build", "--lib", "--release", "--target", "wasm32-unknown-unknown", "--target-dir", target)
		module = ""
	} else {
		cmd = exec.CommandContext(ctx, "go", "build", "-buildmode=c-shared", "-buildvcs=false", "-trimpath", "-ldflags=-s -w", "-o", module, ".")
		cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	}
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("build plugin: %w", err)
	}
	if module == "" {
		paths := rustModules(target)
		if len(paths) != 1 {
			return "", errors.New("expected one Rust cdylib")
		}
		module = paths[0]
	}
	return Package(module, filepath.Join(dir, "plugin.json"))
}
