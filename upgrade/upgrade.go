// Package upgrade implements self-upgrade by downloading the latest
// release binary from GitHub, mirroring the install.sh mechanism.
package upgrade

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/httpclient"
)

const (
	repo         = "bjarneo/cliamp"
	maxRedirects = 10
)

func httpsOnlyRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	if !strings.EqualFold(req.URL.Scheme, "https") {
		return fmt.Errorf("refusing non-HTTPS redirect to %q", req.URL.Scheme)
	}
	return nil
}

func newUpgradeClient(timeout time.Duration) *http.Client {
	c := httpclient.NewAPI(timeout)
	c.CheckRedirect = httpsOnlyRedirect
	return c
}

// httpClient serves the GitHub API and checksum requests.
var httpClient = newUpgradeClient(30 * time.Second)

// downloadClient fetches the release binary. A client timeout also covers the
// body read, so this client has none and a slow connection can finish the
// download. downloadIdleTimeout ends a download that stops sending.
var downloadClient = newUpgradeClient(0)

// downloadIdleTimeout is the longest wait of the binary download for the
// response headers or for the next body bytes.
const downloadIdleTimeout = 30 * time.Second

// errDownloadStalled ends a binary download that got no data within
// downloadIdleTimeout.
var errDownloadStalled = errors.New("download stalled")

// startTimeout is the time that a new binary has to print its version. It is
// long, because a virus scanner can hold the first start of a new file.
var startTimeout = 30 * time.Second

// releaseMaxBytes limits the releases/latest response. releaseListMaxBytes
// limits the list of up to 100 releases. Each release lists its assets, so
// the list is larger than 1 MiB.
const (
	releaseMaxBytes     = 1 << 20
	releaseListMaxBytes = 16 << 20
)

// release is a GitHub release. committed is the time of its commit, which Run
// reads for a source build only. The created_at of GitHub is the time of the
// tag, and that can be hours later.
type release struct {
	TagName   string `json:"tag_name"`
	Draft     bool   `json:"draft"`
	committed time.Time
}

// Run checks for a newer release and replaces the current binary if one is
// found. It returns an error for a binary that a package manager owns.
func Run(currentVersion string, prerelease bool) error {
	found, err := latestRelease(prerelease)
	if err != nil {
		return fmt.Errorf("checking latest version: %w", err)
	}
	latest := found.TagName
	if isSourceBuild(currentVersion) {
		if found.committed, err = commitTime(latest); err != nil {
			return fmt.Errorf("checking the commit of %s: %w", latest, err)
		}
	}

	// A build from source, such as dev-20261220192331-a10f10f5f082,
	// has no release version.
	_, isRelease := parseVersion(currentVersion)
	isDev := !isRelease

	// The user can run a release candidate or a build after the last release.
	// An older release must not replace it.
	order, ok := compareInstalled(currentVersion, found)
	if ok && order > 0 {
		fmt.Printf("The installed version %s is newer than the latest release %s\n", currentVersion, latest)
		fmt.Print(oldSetupHint() + pluginUpdateHint())
		return nil
	}
	if ok && order == 0 || currentVersion == latest {
		fmt.Printf("Already up to date (%s)\n", currentVersion)
		fmt.Print(oldSetupHint() + pluginUpdateHint())
		return nil
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locating current binary: %w", err)
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return fmt.Errorf("resolving binary path: %w", err)
	}
	if owner, command := packageOwner(exe); owner != "" {
		return fmt.Errorf("%s owns %s, so this command does not replace it. To upgrade cliamp, run: %s", owner, exe, command)
	}

	if isDev {
		releaseType := "release"
		if prerelease {
			releaseType = "prerelease"
		}
		fmt.Printf("Latest %s is %s, downloading...\n", releaseType, latest)
	} else {
		fmt.Printf("Upgrading %s → %s\n", currentVersion, latest)
	}

	binaryName := releaseAssetName(runtime.GOOS, runtime.GOARCH)

	baseURL := fmt.Sprintf("https://github.com/%s/releases/download/%s", repo, url.PathEscape(latest))
	checksumURL := baseURL + "/checksums.txt"
	binaryURL := baseURL + "/" + binaryName

	fmt.Printf("Downloading %s...\n", binaryName)

	expectedHash, err := releaseChecksum(checksumURL, binaryName)
	if err != nil {
		return fmt.Errorf("verifying release checksum: %w", err)
	}
	// Ctrl+C ends the download and not the process, so no temp file stays.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := downloadAndReplace(ctx, binaryURL, exe, expectedHash); err != nil {
		return err
	}

	fmt.Printf("Upgraded to %s\n", latest)
	fmt.Print(oldSetupHint() + pluginUpdateHint())
	return nil
}

// pluginUpdateHint names the command that updates the plugins. An upgrade
// replaces only the player. Without a plugin that has an install source, the
// hint is empty.
func pluginUpdateHint() string {
	dir, err := appdir.PluginDir()
	if err != nil {
		return ""
	}
	files, _ := fs.Glob(os.DirFS(dir), "*.wasm")
	for _, file := range files {
		if _, err := os.Stat(filepath.Join(dir, "."+strings.TrimSuffix(file, ".wasm")+".source")); err == nil {
			return "To update your plugins, run: cliamp plugins update --all\n"
		}
	}
	return ""
}

// releaseAssetName returns the name of the bare binary that a release holds
// for goos and goarch.
func releaseAssetName(goos, goarch string) string {
	name := fmt.Sprintf("cliamp-%s-%s", goos, goarch)
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

func latestRelease(prerelease bool) (release, error) {
	endpoint := "releases/latest"
	if prerelease {
		endpoint = "releases?per_page=100"
	}
	url := fmt.Sprintf("https://api.github.com/repos/%s/%s", repo, endpoint)
	resp, err := httpClient.Get(url)
	if err != nil {
		return release{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return release{}, fmt.Errorf("GitHub API returned %s", resp.Status)
	}

	if !prerelease {
		var r release
		if err := httpclient.ReadJSON(resp.Body, releaseMaxBytes, &r); err != nil {
			return release{}, fmt.Errorf("parsing response: %w", err)
		}
		_, err := validTag(r.TagName)
		return r, err
	}

	var releases []release
	if err := httpclient.ReadJSON(resp.Body, releaseListMaxBytes, &releases); err != nil {
		return release{}, fmt.Errorf("parsing response: %w", err)
	}
	return newestRelease(releases)
}

// newestRelease returns the release with the highest SemVer version that is
// not a draft. Stable releases count too, so a stable release that follows a
// prerelease wins over it. Tags that are not SemVer versions are skipped.
func newestRelease(releases []release) (release, error) {
	var best release
	var bestVersion version
	for _, r := range releases {
		v, ok := parseVersion(r.TagName)
		if r.Draft || !ok {
			continue
		}
		if best.TagName == "" || v.compare(bestVersion) > 0 {
			best, bestVersion = r, v
		}
	}
	if best.TagName == "" {
		return best, errors.New("no releases found")
	}
	_, err := validTag(best.TagName)
	return best, err
}

// commitTime returns the time of the commit that tag names.
func commitTime(tag string) (time.Time, error) {
	resp, err := httpClient.Get(fmt.Sprintf("https://api.github.com/repos/%s/commits?per_page=1&sha=%s", repo, url.QueryEscape(tag)))
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return time.Time{}, fmt.Errorf("GitHub API returned %s", resp.Status)
	}
	var commits []struct {
		Commit struct {
			Committer struct {
				Date time.Time `json:"date"`
			} `json:"committer"`
		} `json:"commit"`
	}
	if err := httpclient.ReadJSON(resp.Body, releaseMaxBytes, &commits); err != nil {
		return time.Time{}, fmt.Errorf("parsing response: %w", err)
	}
	if len(commits) == 0 || commits[0].Commit.Committer.Date.IsZero() {
		return time.Time{}, errors.New("the response names no commit time")
	}
	return commits[0].Commit.Committer.Date, nil
}

func validTag(tag string) (string, error) {
	if tag == "" || tag == "." || tag == ".." ||
		strings.Contains(tag, "..") ||
		strings.ContainsAny(tag, "/\\?#%") ||
		strings.IndexFunc(tag, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return "", errors.New("release response contains an invalid tag")
	}
	return tag, nil
}

func releaseChecksum(url, binaryName string) (string, error) {
	resp, err := httpClient.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("checksum download failed: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20+1))
	if err != nil {
		return "", err
	}
	if len(data) > 1<<20 {
		return "", errors.New("checksum file is too large")
	}
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != binaryName {
			continue
		}
		if len(fields[0]) != sha256.Size*2 {
			return "", fmt.Errorf("invalid SHA-256 entry for %s", binaryName)
		}
		if _, err := hex.DecodeString(fields[0]); err != nil {
			return "", fmt.Errorf("invalid SHA-256 entry for %s", binaryName)
		}
		return strings.ToLower(fields[0]), nil
	}
	return "", fmt.Errorf("no SHA-256 entry for %s", binaryName)
}

// downloadAndReplace installs the release file at url as destPath. When ctx
// ends first, the installed file stays.
func downloadAndReplace(ctx context.Context, url, destPath, expectedHash string) error {
	if len(expectedHash) != sha256.Size*2 {
		return errors.New("valid expected SHA-256 is required")
	}
	request, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(downloadIdleTimeout, func() {
		cancel(fmt.Errorf("%w: no data for %s", errDownloadStalled, downloadIdleTimeout))
	})
	defer idle.Stop()
	req, err := http.NewRequestWithContext(request, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("downloading: %w", err)
	}
	resp, err := downloadClient.Do(req)
	if err != nil {
		// The error of a canceled request does not name the reason.
		if cause := context.Cause(request); cause != nil {
			err = cause
		}
		return fmt.Errorf("downloading: %w", err)
	}
	defer resp.Body.Close()
	// The headers arrived, so the first body bytes get a full idle window.
	idle.Reset(downloadIdleTimeout)

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", resp.Status)
	}

	// Write to a temp file in the same directory as the target so
	// os.Rename works (same filesystem). Windows starts a file only with
	// the extension of a program.
	dir := filepath.Dir(destPath)
	removeOldDownloads(dir)
	tmp, err := os.CreateTemp(dir, "cliamp-upgrade-*"+filepath.Ext(destPath))
	if err != nil {
		return fmt.Errorf("creating temp file: %w (try running with sudo)", err)
	}
	tmpPath := tmp.Name()
	// After the rename there is no file to remove.
	defer os.Remove(tmpPath)
	defer tmp.Close()

	// Limit download to 200 MB to prevent unbounded disk usage from a
	// rogue redirect or compromised CDN.
	const maxBinarySize = 200 << 20
	h := sha256.New()
	body := &idleReader{r: resp.Body, timer: idle, timeout: downloadIdleTimeout}
	written, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(body, maxBinarySize+1))
	if err != nil {
		if cause := context.Cause(request); cause != nil {
			return fmt.Errorf("downloading: %w", cause)
		}
		return fmt.Errorf("writing binary: %w", err)
	}
	if written == 0 || written > maxBinarySize {
		return errors.New("download is empty or exceeds maximum size")
	}
	if resp.ContentLength >= 0 && written != resp.ContentLength {
		return fmt.Errorf("truncated download: received %d of %d bytes", written, resp.ContentLength)
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, expectedHash) {
		return fmt.Errorf("SHA-256 mismatch: got %s", got)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("syncing binary: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing binary: %w", err)
	}

	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return fmt.Errorf("setting permissions: %w", err)
	}

	err = checkStart(ctx, tmpPath)
	// Ctrl+C ends the new program too, and then its error tells nothing.
	if ctx.Err() != nil {
		return fmt.Errorf("installing: %w", context.Cause(ctx))
	}
	if err != nil {
		return fmt.Errorf("the new version does not start on this system, so the installed version stays: %w\n"+
			"Install the library that is missing, or build cliamp from source", err)
	}

	if err := replaceExecutable(tmpPath, destPath); err != nil {
		if runtime.GOOS != "windows" {
			return fmt.Errorf("replacing binary: %w (try running with sudo)", err)
		}
		return fmt.Errorf("replacing binary: %w", err)
	}

	return nil
}

// idleReader restarts timer each time a read returns data, so the timer
// fires only when the body stops sending for timeout.
type idleReader struct {
	r       io.Reader
	timer   *time.Timer
	timeout time.Duration
}

func (r *idleReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.timer.Reset(r.timeout)
	}
	return n, err
}

// oldDownload matches the name of a downloaded file that waits for its rename.
var oldDownload = regexp.MustCompile(`^cliamp-upgrade-[0-9]+(\.exe)?$`)

// removeOldDownloads removes the files that upgrades left in dir when something
// ended them. A file of the last hour can belong to an upgrade that still runs.
func removeOldDownloads(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if !oldDownload.MatchString(entry.Name()) {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && time.Since(info.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

// checkStart runs a new binary with --version. A release file can need a newer
// C library, or a library that is not installed. Then its loader ends it and
// names what is missing.
var checkStart = func(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.WaitDelay = time.Second // a child process can hold the output open
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		err = fmt.Errorf("no answer within %s", startTimeout)
	}
	return errors.New(strings.TrimSpace(err.Error() + "\n" + string(out)))
}

func replaceExecutable(sourcePath, destPath string) error {
	if runtime.GOOS == "windows" {
		return replaceExecutableOnWindows(sourcePath, destPath)
	}
	return os.Rename(sourcePath, destPath)
}

func replaceExecutableOnWindows(sourcePath, destPath string) error {
	backupPath := filepath.Join(filepath.Dir(destPath), "."+filepath.Base(destPath)+".old")
	if err := os.Remove(backupPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing previous binary backup: %w", err)
	}

	if err := os.Rename(destPath, backupPath); err != nil {
		return fmt.Errorf("moving current binary aside: %w", err)
	}

	if err := os.Rename(sourcePath, destPath); err != nil {
		if rollbackErr := os.Rename(backupPath, destPath); rollbackErr != nil {
			return fmt.Errorf("installing new binary: %w; restoring current binary: %w", err, rollbackErr)
		}
		return fmt.Errorf("installing new binary: %w", err)
	}

	// Windows keeps the running executable locked. A leftover backup is
	// harmless and will be removed before the next upgrade.
	_ = os.Remove(backupPath)
	return nil
}
