package pluginmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/internal/pluginservice"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/sdk"
)

func Update(id string, all, yes bool) error {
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
			err := Update(f.Name, false, yes)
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
	return install(string(b), id, yes)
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
		return config.SaveSection("plugins."+id, []config.KeyValue{{Key: "enabled", Value: strconv.FormatBool(command == "enable")}}, nil)
	}
	m, err := wasm.Inspect(data, stem(path))
	if err != nil {
		return err
	}
	if command == "permissions" {
		fmt.Fprintln(output, displayPermissions(m.Permissions))
		return nil
	}
	enc := json.NewEncoder(output)
	enc.SetIndent("", "  ")
	return enc.Encode(struct {
		wasm.Manifest
		Guide wasm.Setup `json:"setup,omitzero"`
	}{m, m.Setup})
}

// showLogs prints the recent log lines of a plugin. The lines of a plugin stay
// in the log after its removal.
func showLogs(dir, id string) error {
	var data []byte
	f, err := os.Open(filepath.Join(filepath.Dir(dir), "plugins.log"))
	if err == nil {
		defer f.Close()
		if info, err := f.Stat(); err == nil && info.Size() > 1<<20 {
			_, _ = f.Seek(-1<<20, io.SeekEnd)
		}
		data, err = io.ReadAll(io.LimitReader(f, 1<<20))
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	found := false
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.Contains(line, "["+id+"]") {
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
	if _, err := os.Stat(filepath.Join(dir, "Cargo.toml")); err == nil {
		cmd = exec.CommandContext(ctx, "cargo", "build", "--lib", "--release", "--target", "wasm32-unknown-unknown", "--target-dir", tmp)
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
		paths, err := filepath.Glob(filepath.Join(tmp, "wasm32-unknown-unknown", "release", "*.wasm"))
		if err != nil || len(paths) != 1 {
			return "", errors.New("expected one Rust cdylib")
		}
		module = paths[0]
	}
	return Package(module, filepath.Join(dir, "plugin.json"))
}
