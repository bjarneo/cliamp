package pluginservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/ipc"
)

const (
	maxFSReadBytes  = 1 << 20
	maxFSWriteBytes = 16 << 20 // 16 MiB

	// maxSymlinkHops caps manual symlink resolution hops in canonicalExistingPath.
	maxSymlinkHops = 40
)

// writeRules bounds the paths that plugins can write. Every entry is
// canonicalized so a symlinked directory cannot bypass prefix checks.
type writeRules struct {
	allow     []string // directories that plugins can write inside
	deny      []string // paths inside allow that plugins cannot write, with their subtrees
	configDir string   // canonical config directory for pattern-based denials
}

// loadWriteRules builds the write rules from the current environment.
func loadWriteRules() writeRules {
	var r writeRules
	add := func(list *[]string, path string) {
		if abs, ok := canonicalExistingPath(path); ok {
			*list = append(*list, abs)
		}
	}
	add(&r.allow, "/tmp")
	add(&r.allow, os.TempDir())
	configDir, configErr := appdir.Dir()
	if configErr == nil {
		if abs, ok := canonicalExistingPath(configDir); ok {
			r.allow = append(r.allow, abs)
			r.configDir = abs
		}
	}
	// Use the same data directory as newPluginStore.
	if dataDir, err := appdir.DataDir(); err == nil {
		add(&r.allow, dataDir)
		add(&r.deny, filepath.Join(dataDir, "telegram.session"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(&r.allow, filepath.Join(home, "Music", "cliamp"))
	}

	// Deny sensitive cliamp configuration, credentials, trust, state, log,
	// lock, and IPC files inside the config directory. A plugin creating a
	// directory at cliamp.sock.lock would prevent IPC startup and cleanup.
	if pluginDir, err := appdir.PluginDir(); err == nil {
		add(&r.deny, pluginDir)
	}
	if configErr == nil {
		for _, name := range []string{
			"config.toml",
			"radios.toml",
			"favorites.toml",
			"history.toml",
			"radio_favorites.toml",
			"radio_countries.toml",
			"resume.json",
			"resume_position.json",
			"cliamp.log",
			"cliamp.log.1",
			"cliamp.log.lock",
			"config.toml.lock",
			"favorites.toml.lock",
			"history.toml.lock",
			"radio_favorites.toml.lock",
			"radio_countries.toml.lock",
			"playlists.lock",
			"spotify_credentials.json.lock",
			"plugins.log",
			"plugins.log.1",
			"plugins.log.lock",
		} {
			add(&r.deny, filepath.Join(configDir, name))
		}
	}
	add(&r.deny, ipc.DefaultSocketPath())
	add(&r.deny, ipc.DefaultSocketPath()+".pid")
	add(&r.deny, ipc.DefaultSocketPath()+".lock")
	return r
}

// canonicalExistingPath resolves symlinks along path, including dangling
// symlinks, and re-attaches any non-existent trailing path segments.
func canonicalExistingPath(path string) (string, bool) {
	return canonicalExistingPathDepth(path, 0)
}

func canonicalExistingPathDepth(rawPath string, depth int) (string, bool) {
	if depth > maxSymlinkHops || rawPath == "" {
		return "", false
	}
	// Make rawPath absolute without calling filepath.Clean, because lexical
	// cleaning collapses "<symlink>/.." before symlinks are resolved.
	full := rawPath
	if !filepath.IsAbs(full) {
		wd, err := os.Getwd()
		if err != nil {
			return "", false
		}
		full = wd + string(os.PathSeparator) + full
	}

	vol := filepath.VolumeName(full)
	rest := full[len(vol):]
	cur := vol + string(os.PathSeparator)

	for _, seg := range splitPathSegments(rest) {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, seg)
		info, err := os.Lstat(next)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			target, rerr := os.Readlink(next)
			if rerr != nil {
				return "", false
			}
			if !filepath.IsAbs(target) {
				target = cur + string(os.PathSeparator) + target
			}
			resolved, ok := canonicalExistingPathDepth(target, depth+1)
			if !ok {
				return "", false
			}
			cur = resolved
			continue
		}
		if err != nil && !os.IsNotExist(err) && !errors.Is(err, syscall.ENOTDIR) {
			return "", false
		}
		cur = next
	}
	return filepath.Clean(cur), true
}

func splitPathSegments(p string) []string {
	if os.PathSeparator == '\\' {
		return strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
	}
	return strings.Split(p, "/")
}

// resolveSafeWriteEntry resolves every parent directory component left to right
// without following a final symlink leaf, verifies the path against write rules,
// and returns the parent-canonicalized path for open/remove. Preserving a final
// symlink leaf lets O_NOFOLLOW reject writes through leaf symlinks and lets
// remove unlink the symlink itself rather than its target.
func (r writeRules) resolveSafeWriteEntry(rawPath string) (string, bool) {
	if rawPath == "" {
		return "", false
	}
	trimmed := trimTrailingSeps(rawPath)
	vol := filepath.VolumeName(trimmed)
	rest := trimmed[len(vol):]
	lastSep := strings.LastIndexByte(rest, '/')
	if os.PathSeparator == '\\' {
		if bs := strings.LastIndexByte(rest, '\\'); bs > lastSep {
			lastSep = bs
		}
	}
	var rawParent, base string
	if lastSep < 0 {
		if vol != "" {
			return r.resolveAllowed(rawPath)
		}
		rawParent = "."
		base = rest
	} else {
		base = rest[lastSep+1:]
		rawParent = trimmed[:len(vol)+lastSep]
		if rawParent == vol {
			rawParent = vol + string(os.PathSeparator)
		}
	}
	if base == "" || base == "." || base == ".." {
		return r.resolveAllowed(rawPath)
	}
	resolvedParent, ok := canonicalExistingPath(rawParent)
	if !ok {
		return "", false
	}
	safePath := filepath.Join(resolvedParent, base)
	if !r.allows(safePath) {
		return "", false
	}
	return safePath, true
}

func trimTrailingSeps(p string) string {
	vol := filepath.VolumeName(p)
	rest := p[len(vol):]
	for len(rest) > 1 {
		last := rest[len(rest)-1]
		if last == '/' || (os.PathSeparator == '\\' && last == '\\') {
			rest = rest[:len(rest)-1]
			continue
		}
		break
	}
	return vol + rest
}

// allows reports whether r permits a write to path.
func (r writeRules) allows(path string) bool {
	_, ok := r.resolveAllowed(path)
	return ok
}

// resolveAllowed resolves path canonically and returns it when r permits writes.
func (r writeRules) resolveAllowed(path string) (string, bool) {
	abs, ok := canonicalExistingPath(path)
	if !ok {
		return "", false
	}
	// An NTFS stream name such as config.toml::$DATA writes to config.toml.
	if runtime.GOOS == "windows" && strings.Contains(abs[len(filepath.VolumeName(abs)):], ":") {
		return "", false
	}
	for _, dir := range r.deny {
		if isWithin(abs, dir) {
			return "", false
		}
	}
	if r.isDeniedConfigPattern(abs) {
		return "", false
	}
	if r.sameAsDenied(abs) {
		return "", false
	}
	for _, dir := range r.allow {
		if isWithin(abs, dir) {
			return abs, true
		}
	}
	return "", false
}

// isDeniedConfigPattern blocks provider credential files in the config directory.
func (r writeRules) isDeniedConfigPattern(abs string) bool {
	if r.configDir == "" || abs == r.configDir || !isWithin(abs, r.configDir) {
		return false
	}
	sep := string(os.PathSeparator)
	cfgParts := strings.Split(r.configDir, sep)
	pathParts := strings.Split(abs, sep)
	if len(pathParts) <= len(cfgParts) {
		return false
	}
	return isCredentialsFileName(pathParts[len(cfgParts)])
}

func isCredentialsFileName(name string) bool {
	const suffix = "_credentials.json"
	if len(name) < len(suffix) {
		return false
	}
	tail := name[len(name)-len(suffix):]
	if caseFolded {
		return strings.EqualFold(tail, suffix)
	}
	return tail == suffix
}

// credentialFiles lets reads and writes check file identity across aliases.
func (r writeRules) credentialFiles() ([]os.FileInfo, error) {
	if r.configDir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(r.configDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []os.FileInfo
	for _, e := range entries {
		if isCredentialsFileName(e.Name()) {
			if info, err := os.Stat(filepath.Join(r.configDir, e.Name())); err == nil {
				files = append(files, info)
			}
		}
	}
	return files, nil
}

// sameAsDenied reports whether path or one of its parents is the same file
// as a denied path. It catches hard links and filesystem case folding.
func (r writeRules) sameAsDenied(path string) bool {
	denied, err := r.credentialFiles()
	if err != nil {
		return true
	}
	for _, dir := range r.deny {
		if info, err := os.Stat(dir); err == nil {
			denied = append(denied, info)
		}
	}
	for cur := path; ; {
		if info, err := os.Stat(cur); err == nil {
			for _, d := range denied {
				if os.SameFile(info, d) {
					return true
				}
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

// caseFolded is true where the default file systems ignore case, so
// plugins/ and Plugins/ name the same dir. It is a var so tests can check
// the folded comparison on each OS.
var caseFolded = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// isWithin reports whether path is dir or lies under dir. Both paths must be
// canonical. When caseFolded is true, it compares each path component with
// strings.EqualFold.
func isWithin(path, dir string) bool {
	if !caseFolded {
		return path == dir || strings.HasPrefix(path, dir+string(os.PathSeparator))
	}
	sep := string(os.PathSeparator)
	pathParts := strings.Split(path, sep)
	dirParts := strings.Split(dir, sep)
	if len(pathParts) < len(dirParts) {
		return false
	}
	for i, part := range dirParts {
		if !strings.EqualFold(pathParts[i], part) {
			return false
		}
	}
	return true
}

// Check the open file before any read, write or truncation. O_NONBLOCK keeps
// a FIFO without a peer from delaying the check.
func openRegular(path string, flags int) (*os.File, os.FileInfo, error) {
	f, err := os.OpenFile(path, flags|syscall.O_NONBLOCK, 0o644)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, fmt.Errorf("%s is not a regular file", path)
	}
	return f, info, nil
}

// ReadRegular rejects special files and files larger than maxBytes. A FIFO
// without a writer cannot block the open.
func ReadRegular(path string, maxBytes int64) ([]byte, error) {
	f, _, err := openRegular(path, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBounded(f, maxBytes)
}

func readBounded(f *os.File, maxBytes int64) ([]byte, error) {
	if maxBytes < 0 {
		return nil, errors.New("negative file size limit")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) == maxBytes {
		var extra [1]byte
		if n, err := f.Read(extra[:]); n > 0 {
			return nil, fmt.Errorf("%s exceeds %d byte limit", f.Name(), maxBytes)
		} else if err != io.EOF {
			return nil, err
		}
	}
	return data, nil
}

func (r writeRules) call(op string, params json.RawMessage) (any, error) {
	var p struct {
		Path    string
		Content *string
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	if op == "cwd" {
		return os.Getwd()
	}
	if p.Path == "" {
		return nil, errors.New("empty path")
	}
	switch op {
	case "abs":
		return filepath.Abs(p.Path)
	case "exists":
		_, err := os.Stat(p.Path)
		return err == nil, nil
	case "listdir":
		entries, err := os.ReadDir(p.Path)
		if err != nil {
			return nil, err
		}
		names := make([]string, len(entries))
		for i, entry := range entries {
			names[i] = entry.Name()
		}
		return names, nil
	case "read":
		// The store can replace a credential file between open and Stat.
		// Check its name as well as the identity of the open file.
		if path, ok := canonicalExistingPath(p.Path); ok && r.isDeniedConfigPattern(path) {
			return nil, errors.New("credential file reads are not allowed")
		}
		f, info, err := openRegular(p.Path, os.O_RDONLY)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		credentials, err := r.credentialFiles()
		if err != nil {
			return nil, err
		}
		for _, other := range credentials {
			if os.SameFile(info, other) {
				return nil, errors.New("credential file reads are not allowed")
			}
		}
		data, err := readBounded(f, maxFSReadBytes)
		if err != nil {
			return nil, err
		}
		return string(data), nil
	case "mkdir":
		target, ok := r.resolveAllowed(p.Path)
		if !ok {
			return nil, errors.New("mkdir not allowed for this path")
		}
		return success(os.MkdirAll(target, 0o755))
	case "write", "append", "remove":
		target, ok := r.resolveSafeWriteEntry(p.Path)
		if !ok {
			return nil, fmt.Errorf("%s not allowed for this path", op)
		}
		if op == "remove" {
			return success(os.Remove(target))
		}
		if p.Content == nil {
			return nil, errors.New("missing content")
		}
		return success(writeFile(target, *p.Content, op == "append"))
	}
	return nil, fmt.Errorf("unknown fs method %q", op)
}

func writeFile(target, content string, appendMode bool) error {
	if len(content) > maxFSWriteBytes {
		return errors.New("content exceeds 16 MiB write limit")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	flags := os.O_CREATE | os.O_WRONLY | writeOpenFlags
	if appendMode {
		flags |= os.O_APPEND
	}
	f, info, err := openRegular(target, flags)
	if err != nil {
		return err
	}
	if appendMode {
		if info.Size() > maxFSWriteBytes-int64(len(content)) {
			f.Close()
			return errors.New("file exceeds 16 MiB write limit")
		}
	} else if err := f.Truncate(0); err != nil {
		f.Close()
		return err
	}
	_, err = f.WriteString(content)
	return errors.Join(err, f.Close())
}
