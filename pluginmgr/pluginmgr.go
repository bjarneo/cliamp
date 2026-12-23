// Package pluginmgr implements the `cliamp plugins` CLI subcommands:
// list, install, and remove.
package pluginmgr

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/internal/pluginipc"
	"github.com/bjarneo/cliamp/internal/pluginservice"
	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/termtext"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/plugin"
)

// httpClient downloads plugins. A client timeout also covers the body read, so
// this client has none and a slow connection can finish the download.
// downloadIdleTimeout ends a download that stops sending.
var httpClient = httpclient.NewAPI(0)

// downloadIdleTimeout is the longest wait of a download for the response
// headers or for the next body bytes.
var downloadIdleTimeout = 30 * time.Second

const maxPluginSize = wasm.MaxFile

const InstallNotice = "You install plugins at your own risk. Review the source and permissions before you approve a plugin."

// showApproval prints what the user approves. approved holds the permissions of
// the last approval, or nil without one. The prompt marks each other permission.
func showApproval(hash string, permissions, approved []string) {
	fmt.Fprintf(output, "SHA-256: %s\nDeclared permissions: %s\n", hash, displayPermissions(permissions))
	added := slices.DeleteFunc(slices.Clone(permissions), func(p string) bool { return slices.Contains(approved, p) })
	if approved != nil && len(added) > 0 {
		fmt.Fprintf(output, "New since your last approval: %s\n", strings.Join(added, ", "))
	}
	var ipcPatterns []string
	for _, permission := range permissions {
		if strings.HasPrefix(permission, pluginipc.Prefix) {
			ipcPatterns = append(ipcPatterns, permission)
		}
	}
	if len(ipcPatterns) > 0 {
		fmt.Fprintf(output, "High-risk local IPC access: %s\n", strings.Join(ipcPatterns, ", "))
		fmt.Fprintln(output, "This plugin can open raw byte streams to local endpoints that match the exact ipc pattern above.")
		fmt.Fprintln(output, "A bare pattern matches direct children of every allowed Unix root, and on Windows also single-component named pipes (case-insensitively).")
		fmt.Fprintln(output, "Connections also need a matching entry in [plugins] allowed_ipc in config.toml.")
	}
	fmt.Fprintln(output, "Implicit access: playback state, plugin config, storage and IPC events")
	fmt.Fprintln(output, InstallNotice)
}

var (
	input  io.Reader = os.Stdin
	output io.Writer = os.Stdout
)

// readLine returns the next line of input without its line break. It reads
// 1 byte at a time, so the rest of a piped input stays for the next prompt.
// The last line needs no line break.
func readLine() (string, error) {
	var line strings.Builder
	b := []byte{0}
	for {
		n, err := input.Read(b)
		end := n > 0 && b[0] == '\n'
		if n > 0 && !end {
			line.WriteByte(b[0])
		}
		if end || err == io.EOF && line.Len() > 0 {
			return strings.TrimSuffix(line.String(), "\r"), nil
		}
		if err != nil {
			return "", err
		}
	}
}

// pluginInfo holds metadata from the cliamp section.
type pluginInfo struct {
	wasm.Manifest
	Type  string
	id    string // installed name, as plugin.Discover reports it
	path  string
	trust string
	err   error
}

// List prints all installed plugins with their metadata.
func List() error {
	dir, err := appdir.PluginDir()
	if err != nil {
		return err
	}

	// Like the player, treat every plugin as untrusted when the manifest
	// does not load, and return the error after the list.
	manifest, trustErr := plugintrust.Load(dir)
	if trustErr != nil {
		manifest = plugintrust.Manifest{}
	}
	plugins, err := scanPlugins(dir, manifest)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintln(output, "No plugins installed.")
			return nil
		}
		return err
	}
	if len(plugins) == 0 {
		fmt.Fprintln(output, "No plugins installed.")
		return nil
	}

	// The metadata comes from plugin code that may be untrusted. Drop its
	// control characters, so it cannot move the cursor, hide text or reverse it.
	for i := range plugins {
		if plugins[i].Name != plugins[i].id {
			plugins[i].Name = plugins[i].id + " / " + plugins[i].Name
		}
		if plugins[i].err != nil {
			plugins[i].Description = plugins[i].err.Error()
		}
		plugins[i].Name = printable(plugins[i].Name)
		plugins[i].Version = printable(plugins[i].Version)
		plugins[i].Description = printable(plugins[i].Description)
	}

	cfg, cfgErr := config.Load()
	enabled := func(id string) string {
		switch {
		case cfgErr != nil:
			return "unknown"
		case disabledHint(cfg, id) != "":
			return "no"
		}
		return "yes"
	}

	// Calculate column widths.
	nameW, typeW, verW := 9, 4, 7
	for _, p := range plugins {
		if len(p.Name) > nameW {
			nameW = len(p.Name)
		}
		if len(p.Type) > typeW {
			typeW = len(p.Type)
		}
		if len(p.Version) > verW {
			verW = len(p.Version)
		}
	}

	fmt.Fprintf(output, "%-*s  %-*s  %-*s  %-9s  %-7s  %s\n", nameW, "ID / NAME", typeW, "TYPE", verW, "VERSION", "TRUST", "ENABLED", "DESCRIPTION")
	for _, p := range plugins {
		fmt.Fprintf(output, "%-*s  %-*s  %-*s  %-9s  %-7s  %s\n", nameW, p.Name, typeW, p.Type, verW, p.Version, p.trust, enabled(p.id), p.Description)
	}
	if trustErr != nil {
		trustErr = manifestError(dir, trustErr)
	}
	return errors.Join(trustErr, cfgErr)
}

// printable returns s on 1 line, without control characters, such as ESC, and
// without the characters that reverse the direction of the text after them.
func printable(s string) string { return termtext.Clean(s) }

// manifestError explains how to recover from a trust manifest that does not
// load. cliamp plugins trust cannot add to such a file.
func manifestError(dir string, err error) error {
	return fmt.Errorf("%w: delete %s, then run `cliamp plugins trust <name>` for each plugin", err, plugintrust.ManifestPath(dir))
}

// Install downloads a plugin from the given source and saves it to the plugins directory.
func Install(source string, assumeYes ...bool) error {
	return install(source, "", len(assumeYes) > 0 && assumeYes[0], false)
}

func install(source, updateID string, yes, check bool) error {
	var urls []string
	var name string
	var err error
	local := strings.HasSuffix(source, ".wasm") && !strings.Contains(source, "://")
	if local {
		source, err = filepath.Abs(source)
		name = strings.TrimSuffix(filepath.Base(source), ".wasm")
	} else {
		urls, name, err = resolveSource(source)
	}
	if err != nil {
		return err
	}
	if err := validateName(name); err != nil {
		return err
	}

	dir, err := appdir.PluginDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating plugins directory: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("securing plugins directory: %w", err)
	}

	// Check if already installed using Lstat so dangling symlinks are detected.
	dest := filepath.Join(dir, name+".wasm")
	if updateID != "" && updateID != name {
		return errors.New("update source ID differs from installed ID")
	}
	if info, err := os.Lstat(dest); err == nil && (updateID == "" || !info.Mode().IsRegular()) {
		return fmt.Errorf("plugin %q already exists at %s. Install a new build with: cliamp plugins update %s. For another source, remove it first with: cliamp plugins remove %s", name, dest, name, name)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("checking destination %s: %w", dest, err)
	}
	// Approve needs the manifest. Check it before the download and the prompt.
	trust, err := plugintrust.Load(dir)
	if err != nil {
		return manifestError(dir, err)
	}

	// Try each candidate URL.
	var body []byte
	var addresses []string
	if local {
		body, err = pluginservice.ReadRegular(source, maxPluginSize)
		if err != nil {
			return err
		}
	}
	for _, u := range urls {
		fmt.Fprintf(output, "Trying %s...\n", printable(u))
		body, addresses, err = downloadWithURL(u)
		if err == nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("could not download plugin from any of: %s: %w", strings.Join(urls, ", "), err)
	}

	if !local && !bytes.HasPrefix(body, []byte("\x00asm")) {
		return fmt.Errorf("%s is not a Wasm module. Use the address of the .wasm file, or user/repo for a repository", printable(source))
	}
	md, err := wasm.Inspect(body, name)
	if err != nil {
		return fmt.Errorf("inspect plugin metadata: %w", err)
	}
	if md.ID != name {
		return fmt.Errorf("manifest ID %q does not match %q", md.ID, name)
	}
	if err := checkProvider(md); err != nil {
		return err
	}
	hash := plugintrust.Hash(body)
	version := versionText(md.Version)
	var old []byte
	if updateID != "" {
		old, err = pluginservice.ReadRegular(dest, maxPluginSize)
		if err != nil {
			return err
		}
		if plugintrust.VerifyBytes(trust, name, old) == nil {
			if trust.Plugins[name] == hash && slices.Equal(trust.Permissions[name], md.Permissions) {
				fmt.Fprintf(output, "%s is up to date. Version: %s\n", name, version)
				return nil
			}
			if m, ok := wasm.ApprovedManifest(old); ok {
				version = versionText(m.Version) + " → " + version
			}
		}
		if check && bytes.Equal(old, body) {
			fmt.Fprintf(output, "%s is up to date, but it is not trusted. To approve it, run: cliamp plugins trust %s\n", name, name)
			return nil
		}
		if check {
			fmt.Fprintf(output, "%s has an update. Version: %s. To install it, run: cliamp plugins update %s\n", name, version, name)
			return nil
		}
	}
	fmt.Fprintf(output, "Source: %s\n", printable(source))
	if last := len(addresses) - 1; last > 0 {
		fmt.Fprintf(output, "Resolved URL: %s\n", printable(addresses[last]))
	}
	fmt.Fprintf(output, "Version: %s\n", version)
	showApproval(hash, md.Permissions, trust.Permissions[name])
	if slices.ContainsFunc(addresses, func(a string) bool { return strings.HasPrefix(a, "http://") }) {
		fmt.Fprintln(output, "Warning: the download used http://, so another person on the network can change the file. If you do not trust the network, do not approve the plugin.")
	}

	if !yes {
		fmt.Fprint(output, "Trust and install this plugin? [y/N] ")
		answer, err := readLine()
		if err != nil {
			return errors.New("approval required; rerun with --yes for non-interactive installation")
		}
		answer = strings.ToLower(strings.TrimSpace(answer))
		if answer != "y" && answer != "yes" {
			return errors.New("plugin installation not approved")
		}
	}

	if err := fileutil.WriteFileAtomic(dest, body, 0o600); err != nil {
		return fmt.Errorf("writing plugin: %w", err)
	}
	if err := plugintrust.ApproveHash(dir, name, dest, hash, md.Permissions); err != nil {
		if old != nil {
			_ = fileutil.WriteFileAtomic(dest, old, 0600)
		} else {
			_ = os.Remove(dest)
		}
		return fmt.Errorf("recording plugin trust: %w", err)
	}

	if err := fileutil.WriteFileAtomic(filepath.Join(dir, "."+name+".source"), []byte(source), 0600); err != nil {
		return err
	}
	fmt.Fprintf(output, "Installed %s → %s\n", printable(name), printable(dest))
	fmt.Fprintf(output, "Open setup: cliamp setup plugins.%s\n", name)
	fmt.Fprintln(output, loadStep(name, updateID != ""))
	return nil
}

// loadStep names the step that makes a running cliamp load an approved plugin.
// changed reports new code for a plugin that had an approval.
func loadStep(name string, changed bool) string {
	step := "If cliamp runs, restart it to load the plugin."
	if changed {
		step = "If cliamp runs, load the new code with: cliamp plugins reload " + name
	}
	// The switch in config.toml stays after a removal.
	if cfg, err := config.Load(); err == nil {
		step = cmp.Or(disabledHint(cfg, name), step)
	}
	return step
}

// Trust approves the current contents of an installed plugin.
func Trust(name string, assumeYes bool) error {
	if err := validateName(name); err != nil {
		return err
	}
	dir, err := appdir.PluginDir()
	if err != nil {
		return err
	}
	files, err := plugin.Discover(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	i := slices.IndexFunc(files, func(f plugin.PluginFile) bool { return f.Name == name })
	if i < 0 {
		return notInstalled(name)
	}
	path := files[i].Path
	trust, err := plugintrust.Load(dir)
	if err != nil {
		return manifestError(dir, err)
	}
	// Read the file once, so the permissions and the hash that the prompt
	// shows come from the same content.
	data, err := pluginservice.ReadRegular(path, maxPluginSize)
	if err != nil {
		return err
	}
	md, err := wasm.Inspect(data, name)
	if err != nil {
		return fmt.Errorf("inspect plugin metadata: %w", err)
	}
	if md.ID != name {
		return fmt.Errorf("manifest ID %q does not match %q", md.ID, name)
	}
	if err := checkProvider(md); err != nil {
		return err
	}
	hash := plugintrust.Hash(data)
	fmt.Fprintf(output, "Plugin: %s\nVersion: %s\n", printable(name), versionText(md.Version))
	showApproval(hash, md.Permissions, trust.Permissions[name])
	if !assumeYes {
		fmt.Fprint(output, "Trust this plugin content? [y/N] ")
		answer, readErr := readLine()
		if readErr != nil {
			return errors.New("approval required; rerun with --yes")
		}
		answer = strings.ToLower(strings.TrimSpace(answer))
		if answer != "y" && answer != "yes" {
			return errors.New("plugin trust not approved")
		}
	}
	if err := plugintrust.ApproveHash(dir, name, path, hash, md.Permissions); err != nil {
		if errors.Is(err, plugintrust.ErrHashMismatch) {
			return fmt.Errorf("plugin %q changed after cliamp showed it; run `cliamp plugins trust %s` again", name, name)
		}
		return err
	}
	_, changed := trust.Plugins[name]
	fmt.Fprintf(output, "Approved %s\n%s\n", printable(name), loadStep(name, changed))
	return nil
}

// ReservedProviders holds the IDs and the lower-case names that the provider of
// a plugin cannot use.
var ReservedProviders map[string]bool

// checkProvider refuses a provider that the player skips.
func checkProvider(m wasm.Manifest) error {
	if m.Provider == nil {
		return nil
	}
	for _, name := range []string{m.ID, m.Name} {
		if ReservedProviders[strings.ToLower(name)] {
			return fmt.Errorf("cliamp reserves the provider ID or name %q for its own use and does not load this provider", printable(name))
		}
	}
	return nil
}

func validateName(name string) error {
	if !wasm.ID.MatchString(name) {
		return fmt.Errorf("invalid plugin name %q", printable(name))
	}
	return nil
}

// versionText keeps the characters of a version number. The text comes from the
// plugin, so it must not look like another line of the approval prompt. A
// plugin without a version gives none.
func versionText(version string) string {
	version = strings.Map(func(r rune) rune {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) || strings.ContainsRune(".+-_", r) {
			return r
		}
		return -1
	}, version)
	return cmp.Or(version[:min(len(version), 32)], "none")
}

func displayPermissions(perms []string) string {
	if len(perms) == 0 {
		return "none"
	}
	return strings.Join(perms, ", ")
}

// Remove deletes a plugin by name and revokes its approval.
func Remove(name string) error {
	if err := validateName(name); err != nil {
		return err
	}
	dir, err := appdir.PluginDir()
	if err != nil {
		return err
	}
	// Revoke needs the manifest. Check it before the plugin is gone.
	if _, err := plugintrust.Load(dir); err != nil {
		return manifestError(dir, err)
	}

	filePath := filepath.Join(dir, name+".wasm")
	if err := os.Remove(filePath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return notInstalled(name)
		}
		return err
	}
	_ = os.Remove(filepath.Join(dir, "."+name+".source"))
	fmt.Fprintf(output, "Removed %s\n", printable(filePath))
	fmt.Fprintln(output, "If cliamp runs, restart it to stop the plugin.")
	showSavedData(name)
	// A stale approval would trust a later file with the same content.
	if err := plugintrust.Revoke(dir, name); err != nil {
		return fmt.Errorf("revoke plugin approval: %w", err)
	}
	return nil
}

// showSavedData names the data that stays after the removal of a plugin. The
// data belongs to the ID, so another plugin with the same ID can read it.
func showSavedData(id string) {
	var kept []string
	credentials, data := pluginservice.SavedFiles(id)
	if credentials != "" {
		kept = append(kept, "Passwords and tokens: "+credentials)
	}
	if data != "" {
		kept = append(kept, "Plugin data: "+data)
	}
	if section, err := config.LoadRawSection("plugins." + id); err == nil && len(section) > 0 {
		if path, err := config.Path(); err == nil {
			kept = append(kept, fmt.Sprintf("Settings: the section [plugins.%s] in %s", id, path))
		}
	}
	if len(kept) == 0 {
		return
	}
	fmt.Fprintf(output, "The saved data of %s stays on the disk. A later plugin with this ID can read it. To remove the data, delete:\n", id)
	for _, line := range kept {
		fmt.Fprintf(output, "  %s\n", printable(line))
	}
}

// downloadWithURL fetches rawURL and returns the body along with the address of
// each request: rawURL, then the target of each redirect.
func downloadWithURL(rawURL string) ([]byte, []string, error) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	idle := time.AfterFunc(downloadIdleTimeout, func() {
		cancel(fmt.Errorf("download stalled: no data for %s", downloadIdleTimeout))
	})
	defer idle.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, context.Cause(ctx)
		}
		if e, ok := errors.AsType[*url.Error](err); ok {
			// The query of a redirect target is long and would hide the cause.
			e.URL, _, _ = strings.Cut(e.URL, "?")
		}
		return nil, nil, err
	}
	defer resp.Body.Close()
	// The headers arrived, so the first body bytes get a full idle window.
	idle.Reset(downloadIdleTimeout)

	var addresses []string
	// The request of a redirect holds the response that caused it.
	for r := resp; r != nil && r.Request != nil; r = r.Request.Response {
		addresses = append(addresses, r.Request.URL.String())
	}
	slices.Reverse(addresses)

	if resp.StatusCode != http.StatusOK {
		return nil, addresses, fmt.Errorf("HTTP %s", printable(resp.Status))
	}

	body, err := io.ReadAll(io.LimitReader(idleReader{resp.Body, idle}, maxPluginSize+1))
	if err != nil {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return nil, addresses, err
	}
	if len(body) > maxPluginSize {
		return nil, addresses, fmt.Errorf("plugin too large (max %d bytes)", maxPluginSize)
	}
	if len(body) == 0 {
		return nil, addresses, fmt.Errorf("empty response body")
	}
	return body, addresses, nil
}

// idleReader restarts the idle timer of a download each time a read returns
// data.
type idleReader struct {
	io.Reader
	idle *time.Timer
}

func (r idleReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.idle.Reset(downloadIdleTimeout)
	}
	return n, err
}

// scanPlugins lists the plugins that plugin.Discover finds in dir, with
// the metadata and the trust of each one.
func scanPlugins(dir string, trust plugintrust.Manifest) ([]pluginInfo, error) {
	files, err := plugin.Discover(dir)
	if err != nil {
		return nil, err
	}
	plugins := make([]pluginInfo, 0, len(files))
	for _, f := range files {
		info := extractMetadata(f, trust)
		if info.Name == "" {
			info.Name = f.Name
		}
		plugins = append(plugins, info)
	}
	return plugins, nil
}

// extractMetadata reads the plugin file once. An approval follows a compile of
// the same bytes, so an approved file needs no second one.
func extractMetadata(f plugin.PluginFile, trust plugintrust.Manifest) pluginInfo {
	info := pluginInfo{Type: "invalid", id: f.Name, path: f.Path, trust: "untrusted"}
	data, err := pluginservice.ReadRegular(f.Path, maxPluginSize)
	if err != nil {
		info.err = err
		return info
	}
	approval := plugintrust.VerifyBytes(trust, f.Name, data)
	found := false
	if approval == nil {
		info.Manifest, found = wasm.ApprovedManifest(data)
	}
	if !found {
		info.Manifest, info.err = wasm.Inspect(data, f.Name)
	}
	switch {
	case approval == nil && info.err == nil && info.ID == f.Name && slices.Equal(trust.Permissions[f.Name], info.Permissions):
		info.trust = "trusted"
	case approval == plugintrust.ErrHashMismatch:
		info.trust = "changed"
	}
	switch {
	case info.err != nil:
	case info.Provider != nil:
		info.Type = "provider"
	case info.Visualizer:
		info.Type = "visualizer"
	default:
		info.Type = "hook"
	}
	return info
}
