package spotify

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/internal/httpclient"
)

const (
	// SoloistDefaultDeviceName is the Spotify Connect device name used when
	// soloist_device is unset.
	SoloistDefaultDeviceName = "cliamp"

	// SoloistDefaultQuality is the default Soloist streaming quality ceiling.
	SoloistDefaultQuality = "lossless"

	// SoloistExitExpired is the exit code Spotify Soloist returns when a build
	// is older than its 90-day lifetime.
	SoloistExitExpired = 10

	// SoloistBuildLifetime is the documented 90-day lifetime of a Soloist build.
	SoloistBuildLifetime = 90 * 24 * time.Hour

	// SoloistExpiryWarnWindow is when cliamp starts warning about upcoming build expiry.
	SoloistExpiryWarnWindow = 7 * 24 * time.Hour

	// SoloistTermsURL links to the Spotify Terms and Conditions of Use.
	SoloistTermsURL = "https://www.spotify.com/legal/end-user-agreement/"

	// SoloistDashboardURL links to the Spotify Soloist API Key page.
	SoloistDashboardURL = "https://developer.spotify.com/dashboard/soloist"

	soloistDefaultBaseURL  = "https://soloist-builds.spotifycdn.com"
	soloistMaxArchiveBytes = 256 << 20 // 256 MiB cap on downloaded archives
	soloistMaxBinaryBytes  = 256 << 20 // 256 MiB cap on extracted binary
	soloistCacheSizeMB     = 512       // bounded cache size (>= 100 MB per Soloist docs)
)

// Sentinel errors for Spotify Soloist setup and runtime diagnostics.
var (
	ErrSoloistNotInstalled        = errors.New("spotify: Soloist binary not found; run 'cliamp spotify soloist install' or 'cliamp setup spotify'")
	ErrSoloistExpired             = errors.New("spotify: Soloist build expired (90-day limit)")
	ErrSoloistNoAPIKey            = errors.New("spotify: Soloist API key is missing; set soloist_api_key in [spotify] or SOLOIST_API_KEY in the environment")
	ErrSoloistNotPaired           = errors.New("spotify: Soloist is not paired; run 'cliamp spotify soloist pair' or 'cliamp setup spotify'")
	ErrSoloistUnsupportedPlatform = errors.New("spotify: Spotify does not publish a Soloist build for this OS and CPU architecture")
	ErrSoloistBusy                = errors.New("spotify: another Soloist process is already using cliamp's Soloist data directory")
)

// soloistDownloadBaseURL is overridden in tests to point at an httptest.Server.
var soloistDownloadBaseURL = soloistDefaultBaseURL

// soloistDownloadClient downloads Soloist archives with a generous timeout.
var soloistDownloadClient = httpclient.NewAPI(5 * time.Minute)

// SoloistOptions configures the Spotify Soloist playback controller.
type SoloistOptions struct {
	APIKey      string
	BinaryPath  string
	DeviceName  string
	Quality     string
	Capture     *bool
	AudioDevice string
	DataDir     string // optional override (empty uses SoloistDataDir)
	CacheDir    string // optional override (empty uses SoloistCacheDir)
}

// SoloistBuildInfo holds version and expiry metadata parsed from `soloist --version`.
type SoloistBuildInfo struct {
	Raw          string
	BuildTime    time.Time
	ExpiresAt    time.Time
	Expired      bool
	ExpiringSoon bool
	DaysLeft     int
}

// SoloistStatusInfo summarizes Soloist readiness without exposing secrets.
type SoloistStatusInfo struct {
	SupportedPlatform bool
	BinaryPath        string
	BinaryErr         error
	BuildInfo         SoloistBuildInfo
	APIKeySource      string // "config", "SOLOIST_API_KEY", or ""
	DataDir           string
	Paired            bool
	DeviceName        string
	Quality           string
	AudioMode         string // "pipewire-capture", "coreaudio-tap", or "direct"
	AudioHint         string // what the user can do to get PCM capture, if anything
}

// ResolveSoloistAPIKey returns the API key from cfgKey, falling back to the
// SOLOIST_API_KEY environment variable. source reports where it came from.
func ResolveSoloistAPIKey(cfgKey string) (key, source string) {
	if k := strings.TrimSpace(cfgKey); k != "" {
		return k, "config"
	}
	if k := strings.TrimSpace(os.Getenv("SOLOIST_API_KEY")); k != "" {
		return k, "SOLOIST_API_KEY"
	}
	return "", ""
}

// SoloistDownloadArchive returns the official Spotify archive filename and
// executable name inside it for goos/goarch.
func SoloistDownloadArchive(goos, goarch string) (archiveName, binaryName string, ok bool) {
	switch goos {
	case "linux":
		switch goarch {
		case "amd64":
			return "soloist_release_x86_64.tar.gz", "soloist", true
		case "arm64":
			return "soloist_release_arm64.tar.gz", "soloist", true
		case "arm":
			return "soloist_release_arm32.tar.gz", "soloist", true
		}
	case "darwin":
		if goarch == "arm64" {
			return "soloist_release_osx_arm64.tar.gz", "soloist", true
		}
	case "windows":
		if goarch == "amd64" {
			return "soloist_release_windows_x86_64.zip", "soloist.exe", true
		}
	}
	return "", "", false
}

// SoloistDownloadURL returns the official Spotify CDN download URL for the
// current operating system and CPU architecture.
func SoloistDownloadURL() (string, error) {
	return soloistDownloadURLFor(runtime.GOOS, runtime.GOARCH)
}

func soloistDownloadURLFor(goos, goarch string) (string, error) {
	archive, _, ok := SoloistDownloadArchive(goos, goarch)
	if !ok {
		return "", fmt.Errorf("%w (%s/%s)", ErrSoloistUnsupportedPlatform, goos, goarch)
	}
	return strings.TrimRight(soloistDownloadBaseURL, "/") + "/" + archive, nil
}

// SoloistSupportedPlatform reports whether Spotify publishes a Soloist binary
// for the current OS and architecture.
func SoloistSupportedPlatform() bool {
	_, _, ok := SoloistDownloadArchive(runtime.GOOS, runtime.GOARCH)
	return ok
}

// SoloistBaseDir returns ~/.local/share/cliamp/soloist.
func SoloistBaseDir() (string, error) {
	dataDir, err := appdir.DataDir()
	if err != nil {
		return "", fmt.Errorf("resolve data directory: %w", err)
	}
	return filepath.Join(dataDir, "soloist"), nil
}

// SoloistManagedBinaryPath returns the path where cliamp installs the managed
// soloist executable.
func SoloistManagedBinaryPath() (string, error) {
	base, err := SoloistBaseDir()
	if err != nil {
		return "", err
	}
	name := "soloist"
	if runtime.GOOS == "windows" {
		name = "soloist.exe"
	}
	return filepath.Join(base, name), nil
}

// SoloistDataDir returns the persistent data directory for Soloist device
// identity, pairing credentials, settings, and runtime files.
func SoloistDataDir() (string, error) {
	base, err := SoloistBaseDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "data"), nil
}

// SoloistCacheDir returns the volatile playback cache directory for Soloist.
func SoloistCacheDir() (string, error) {
	base, err := SoloistBaseDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "cache"), nil
}

func expandSoloistPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p[0] != '~' {
		return p
	}
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p
	}
	home, ok := os.LookupEnv("HOME")
	if !ok || home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil || home == "" {
			return p
		}
	}
	if p == "~" {
		return home
	}
	return filepath.Join(home, p[2:])
}

// ResolveSoloistBinary finds the soloist executable in resolution order:
// configuredPath (if non-empty), cliamp's managed binary path, then PATH.
func ResolveSoloistBinary(configuredPath string) (string, error) {
	if configuredPath = strings.TrimSpace(configuredPath); configuredPath != "" {
		expanded := expandSoloistPath(configuredPath)
		resolved, err := exec.LookPath(expanded)
		if err != nil {
			return "", fmt.Errorf("spotify: configured soloist_path %q is not executable: %w", configuredPath, err)
		}
		return resolved, nil
	}
	if managed, err := SoloistManagedBinaryPath(); err == nil {
		if info, statErr := os.Stat(managed); statErr == nil && !info.IsDir() {
			if resolved, lookErr := exec.LookPath(managed); lookErr == nil {
				return resolved, nil
			}
		}
	}
	if found, err := exec.LookPath("soloist"); err == nil {
		return found, nil
	}
	return "", soloistMissingError(runtime.GOOS, runtime.GOARCH)
}

// SoloistUpdatable reports whether 'cliamp spotify soloist update' replaces the
// binary that cliamp runs. It does not when configuredPath, the soloist_path
// setting, names another file than the managed binary.
func SoloistUpdatable(configuredPath string) bool {
	path := expandSoloistPath(configuredPath)
	if path == "" {
		return true
	}
	if found, err := exec.LookPath(path); err == nil {
		path = found
	}
	managed, err := SoloistManagedBinaryPath()
	return err == nil && realPath(path) == realPath(managed)
}

// realPath follows the symbolic links of path when the file exists.
func realPath(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	return filepath.Clean(path)
}

// SoloistUpdateAdvice tells how to replace the binary that cliamp runs with
// the soloist_path setting configuredPath.
func SoloistUpdateAdvice(configuredPath string) string {
	if SoloistUpdatable(configuredPath) {
		return "Run 'cliamp spotify soloist update' to download a newer build"
	}
	return "Put a newer build at the path in soloist_path, or remove soloist_path and run 'cliamp spotify soloist update'"
}

// soloistExpiredError is ErrSoloistExpired with the advice for configuredPath.
func soloistExpiredError(configuredPath string) error {
	return fmt.Errorf("%w. %s", ErrSoloistExpired, SoloistUpdateAdvice(configuredPath))
}

// soloistMissingError explains a missing Soloist binary. On a platform with
// no official build, the install command cannot help, so the error says so
// and names the librespot backend.
func soloistMissingError(goos, goarch string) error {
	if _, _, ok := SoloistDownloadArchive(goos, goarch); !ok {
		return fmt.Errorf("%w (%s/%s); set backend = \"librespot\" in [spotify]", ErrSoloistUnsupportedPlatform, goos, goarch)
	}
	return ErrSoloistNotInstalled
}

// DownloadSoloist downloads the official Spotify Soloist archive for the
// current OS and architecture, extracts the binary atomically to
// SoloistManagedBinaryPath, and returns the installed path.
func DownloadSoloist(ctx context.Context, onProgress func(downloaded, total int64)) (string, error) {
	return downloadSoloistFor(ctx, runtime.GOOS, runtime.GOARCH, onProgress)
}

func downloadSoloistFor(ctx context.Context, goos, goarch string, onProgress func(downloaded, total int64)) (string, error) {
	archiveName, binaryName, ok := SoloistDownloadArchive(goos, goarch)
	if !ok {
		return "", fmt.Errorf("%w (%s/%s)", ErrSoloistUnsupportedPlatform, goos, goarch)
	}
	rawURL := strings.TrimRight(soloistDownloadBaseURL, "/") + "/" + archiveName

	destPath, err := SoloistManagedBinaryPath()
	if err != nil {
		return "", err
	}
	if goos == "windows" && !strings.HasSuffix(strings.ToLower(destPath), ".exe") {
		destPath += ".exe"
	}
	destDir := filepath.Dir(destPath)
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", fmt.Errorf("spotify: create Soloist directory: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("spotify: build Soloist download request: %w", err)
	}
	resp, err := soloistDownloadClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("spotify: download Soloist: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("spotify: download Soloist: http status %s", resp.Status)
	}

	tmpArchive, err := os.CreateTemp(destDir, "soloist-archive-*")
	if err != nil {
		return "", fmt.Errorf("spotify: create temp archive: %w", err)
	}
	tmpArchivePath := tmpArchive.Name()
	defer os.Remove(tmpArchivePath)

	var reader io.Reader = io.LimitReader(resp.Body, soloistMaxArchiveBytes+1)
	if onProgress != nil {
		reader = &progressReader{r: reader, total: resp.ContentLength, onProgress: onProgress}
	}
	written, err := io.Copy(tmpArchive, reader)
	closeErr := tmpArchive.Close()
	if err != nil {
		return "", fmt.Errorf("spotify: download Soloist archive: %w", err)
	}
	if closeErr != nil {
		return "", fmt.Errorf("spotify: finish temp archive: %w", closeErr)
	}
	if written > soloistMaxArchiveBytes {
		return "", fmt.Errorf("spotify: Soloist archive exceeds size limit")
	}

	var binData []byte
	switch {
	case strings.HasSuffix(archiveName, ".tar.gz"):
		binData, err = extractTarGzBinary(tmpArchivePath, binaryName)
	case strings.HasSuffix(archiveName, ".zip"):
		binData, err = extractZipBinary(tmpArchivePath, binaryName)
	default:
		return "", fmt.Errorf("spotify: unsupported Soloist archive format %q", archiveName)
	}
	if err != nil {
		return "", fmt.Errorf("spotify: extract Soloist binary: %w", err)
	}

	if err := fileutil.WriteFileAtomic(destPath, binData, 0o755); err != nil {
		return "", fmt.Errorf("spotify: install Soloist binary: %w", err)
	}
	return destPath, nil
}

type progressReader struct {
	r          io.Reader
	read       int64
	total      int64
	onProgress func(downloaded, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.read += int64(n)
		p.onProgress(p.read, p.total)
	}
	return n, err
}

func extractTarGzBinary(archivePath, binaryName string) ([]byte, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(hdr.Name) != binaryName {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, soloistMaxBinaryBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > soloistMaxBinaryBytes {
			return nil, fmt.Errorf("binary exceeds size limit")
		}
		return data, nil
	}
	return nil, fmt.Errorf("%s not found in archive", binaryName)
}

func extractZipBinary(archivePath, binaryName string) ([]byte, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, fmt.Errorf("zip: %w", err)
	}
	defer zr.Close()

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if !strings.EqualFold(filepath.Base(f.Name), binaryName) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, soloistMaxBinaryBytes+1))
		rc.Close()
		if err != nil {
			return nil, err
		}
		if len(data) > soloistMaxBinaryBytes {
			return nil, fmt.Errorf("binary exceeds size limit")
		}
		return data, nil
	}
	return nil, fmt.Errorf("%s not found in archive", binaryName)
}

var (
	soloistEpochRe = regexp.MustCompile(`\b(1[789]\d{8}|2\d{9})\b`)
	soloistDateRe  = regexp.MustCompile(`\b(20\d{2}-\d{2}-\d{2})\b`)
)

// ParseSoloistVersionOutput parses version text from `soloist --version` into
// build timing and expiry metadata.
func ParseSoloistVersionOutput(raw string, now time.Time) SoloistBuildInfo {
	info := SoloistBuildInfo{Raw: strings.TrimSpace(raw)}
	if m := soloistEpochRe.FindStringSubmatch(info.Raw); m != nil {
		if secs, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			t := time.Unix(secs, 0).UTC()
			if t.Year() >= 2025 && t.Year() <= 2100 {
				info.BuildTime = t
			}
		}
	}
	if info.BuildTime.IsZero() {
		if m := soloistDateRe.FindStringSubmatch(info.Raw); m != nil {
			if t, err := time.Parse("2006-01-02", m[1]); err == nil {
				info.BuildTime = t.UTC()
			}
		}
	}
	if !info.BuildTime.IsZero() {
		info.ExpiresAt = info.BuildTime.Add(SoloistBuildLifetime)
		remaining := info.ExpiresAt.Sub(now)
		if remaining <= 0 {
			info.Expired = true
			info.DaysLeft = 0
		} else {
			info.DaysLeft = int(remaining / (24 * time.Hour))
			info.ExpiringSoon = remaining <= SoloistExpiryWarnWindow
		}
	}
	return info
}

// CheckSoloistVersion runs `<binPath> --version` and parses its build lifetime.
func CheckSoloistVersion(ctx context.Context, binPath string) (SoloistBuildInfo, error) {
	vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(vctx, binPath, "--version").CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == SoloistExitExpired {
			return SoloistBuildInfo{Raw: strings.TrimSpace(string(out)), Expired: true}, ErrSoloistExpired
		}
		err = fmt.Errorf("spotify: run soloist --version: %w", err)
		if detail := strings.TrimSpace(string(out)); detail != "" {
			err = fmt.Errorf("%w. %s", err, firstMeaningfulLine(detail))
		}
		return SoloistBuildInfo{}, err
	}
	info := ParseSoloistVersionOutput(string(out), time.Now())
	if info.Expired {
		return info, ErrSoloistExpired
	}
	return info, nil
}

// HasSoloistSession reports whether dataDir holds a stored Spotify Connect
// session from a prior pairing.
func HasSoloistSession(dataDir string) bool {
	if dataDir == "" {
		return false
	}
	// Soloist creates a per-user directory under settings/Users after pairing.
	usersDir := filepath.Join(dataDir, "settings", "Users")
	if entries, err := os.ReadDir(usersDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				return true
			}
		}
	}
	// Also detect credential files written at the root of dataDir while
	// ignoring ephemeral runtime files and cliamp's settings directory.
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		switch e.Name() {
		case "soloist.pid", "ws.addr", "ws.port", "settings":
			continue
		default:
			if !strings.HasPrefix(e.Name(), ".") {
				return true
			}
		}
	}
	return false
}

const soloistLosslessValue = 5

// soloistQualityValue maps a quality tier to Spotify's desktop prefs enumeration.
func soloistQualityValue(quality string) int {
	switch NormalizeSoloistQuality(quality) {
	case "normal":
		return 2
	case "high":
		return 3
	case "very_high":
		return 4
	default:
		return soloistLosslessValue
	}
}

// NormalizeSoloistQuality returns a valid Soloist quality name, defaulting to
// "lossless".
func NormalizeSoloistQuality(quality string) string {
	quality = strings.ToLower(strings.TrimSpace(quality))
	switch quality {
	case "normal", "high", "very_high", "lossless":
		return quality
	default:
		return SoloistDefaultQuality
	}
}

// WriteSoloistAudioPrefs writes crossfade, loudness normalization, and audio
// quality preferences into Soloist's global and per-user prefs stores inside
// dataDir before daemon startup.
func WriteSoloistAudioPrefs(dataDir, quality string) error {
	if dataDir == "" {
		return fmt.Errorf("spotify: empty Soloist data directory")
	}
	settingsDir := filepath.Join(dataDir, "settings")
	prefsFiles := []string{filepath.Join(settingsDir, "prefs")}

	usersDir := filepath.Join(settingsDir, "Users")
	// A profile can override the global quality. Only an absent directory is safe to skip.
	entries, err := fileutil.ReadDir(usersDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("spotify: list Soloist profiles: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() {
			prefsFiles = append(prefsFiles, filepath.Join(usersDir, e.Name(), "prefs"))
		}
	}

	qVal := soloistQualityValue(quality)
	managedKeys := map[string]bool{
		"audio.crossfade_v2":                         true,
		"audio.crossfade.time_v2":                    true,
		"audio.normalize_v2":                         true,
		"audio.allow_downgrade":                      true,
		"audio.play_bitrate_enumeration":             true,
		"audio.play_bitrate_non_metered_enumeration": true,
		"audio.play_bitrate_non_metered_migrated":    true,
	}
	managedLines := []string{
		"audio.crossfade_v2=false",
		"audio.normalize_v2=false",
		fmt.Sprintf("audio.play_bitrate_enumeration=%d", qVal),
		fmt.Sprintf("audio.play_bitrate_non_metered_enumeration=%d", qVal),
		"audio.play_bitrate_non_metered_migrated=true",
	}
	if qVal == soloistLosslessValue {
		managedLines = append(managedLines, "audio.allow_downgrade=false")
	}

	for _, path := range prefsFiles {
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("spotify: read Soloist prefs: %w", err)
		}
		var kept []string
		for line := range strings.SplitSeq(string(data), "\n") {
			line = strings.TrimSuffix(line, "\r")
			key, _, _ := strings.Cut(line, "=")
			if !managedKeys[strings.TrimSpace(key)] && strings.TrimSpace(line) != "" {
				kept = append(kept, line)
			}
		}
		kept = append(kept, managedLines...)
		content := strings.Join(kept, "\n") + "\n"
		if err := fileutil.WriteFileAtomic(path, []byte(content), 0o600); err != nil {
			return fmt.Errorf("spotify: write Soloist prefs: %w", err)
		}
	}
	return nil
}

// PairSoloist runs `soloist --pair` to store Spotify Connect credentials in
// cliamp's Soloist data directory. It exits once the user picks the device in
// a Spotify app on the same local network, or when ctx is cancelled.
// SECURITY: never logs argv because it contains the user's Soloist API key.
func PairSoloist(ctx context.Context, opts SoloistOptions) error {
	apiKey, _ := ResolveSoloistAPIKey(opts.APIKey)
	if apiKey == "" {
		return ErrSoloistNoAPIKey
	}
	binPath, err := ResolveSoloistBinary(opts.BinaryPath)
	if err != nil {
		return err
	}
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir, err = SoloistDataDir()
		if err != nil {
			return err
		}
	}
	cacheDir := opts.CacheDir
	if cacheDir == "" {
		cacheDir, err = SoloistCacheDir()
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("spotify: create Soloist data dir: %w", err)
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return fmt.Errorf("spotify: create Soloist cache dir: %w", err)
	}
	device := strings.TrimSpace(opts.DeviceName)
	if device == "" {
		device = SoloistDefaultDeviceName
	}

	args := []string{
		"--device-name", device,
		"--api-key", apiKey,
		"--data-dir", dataDir,
		"--cache-dir", cacheDir,
		"--pair",
	}
	cmd := exec.CommandContext(ctx, binPath, args...)
	var stderrBuf bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderrBuf, limit: 16 << 10}
	cmd.Stdout = io.Discard

	applog.Info("spotify: starting Soloist Connect pairing (device=%q)", device)
	err = cmd.Run()
	if err == nil {
		applog.Info("spotify: Soloist paired successfully")
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == SoloistExitExpired {
		return soloistExpiredError(opts.BinaryPath)
	}
	detail := strings.TrimSpace(stderrBuf.String())
	if strings.Contains(strings.ToLower(detail), "another session is running") {
		return ErrSoloistBusy
	}
	if detail != "" {
		return fmt.Errorf("spotify: Soloist pairing failed: %s", firstMeaningfulLine(detail))
	}
	return fmt.Errorf("spotify: Soloist pairing failed: %w", err)
}

// SoloistStatus returns sanitized diagnostic information for `cliamp spotify soloist status`.
func SoloistStatus(ctx context.Context, opts SoloistOptions) SoloistStatusInfo {
	device := strings.TrimSpace(opts.DeviceName)
	if device == "" {
		device = SoloistDefaultDeviceName
	}
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir, _ = SoloistDataDir()
	}
	_, keySrc := ResolveSoloistAPIKey(opts.APIKey)
	audioMode, audioHint := "direct", ""
	if soloistCaptureWanted(opts.Capture) {
		if mode, hint := soloistCaptureProbe(false); mode != "" {
			audioMode = mode
		} else {
			audioHint = hint
		}
	}
	st := SoloistStatusInfo{
		SupportedPlatform: SoloistSupportedPlatform(),
		APIKeySource:      keySrc,
		DataDir:           dataDir,
		Paired:            HasSoloistSession(dataDir),
		DeviceName:        device,
		Quality:           NormalizeSoloistQuality(opts.Quality),
		AudioMode:         audioMode,
		AudioHint:         audioHint,
	}
	binPath, err := ResolveSoloistBinary(opts.BinaryPath)
	if err != nil {
		st.BinaryErr = err
		return st
	}
	st.BinaryPath = binPath
	info, vErr := CheckSoloistVersion(ctx, binPath)
	st.BuildInfo = info
	if vErr != nil {
		st.BinaryErr = vErr
	}
	return st
}

// soloistCaptureWanted reports whether soloist_capture permits PCM capture.
func soloistCaptureWanted(pref *bool) bool {
	return pref == nil || *pref
}

type limitedWriter struct {
	w     io.Writer
	limit int
	n     int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	orig := len(p)
	if l.n >= l.limit {
		return orig, nil
	}
	if rem := l.limit - l.n; len(p) > rem {
		p = p[:rem]
	}
	written, err := l.w.Write(p)
	l.n += written
	if err != nil {
		return written, err
	}
	return orig, nil
}

func firstMeaningfulLine(s string) string {
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			return line
		}
	}
	return s
}
