// Package resolve converts CLI arguments (files, directories, globs, URLs,
// M3U playlists, and RSS feeds) into a flat list of playlist tracks.
package resolve

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/httpclient"
	"github.com/bjarneo/cliamp/internal/sshurl"
	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/internal/ytdlcookies"
	"github.com/bjarneo/cliamp/playlist"

	"github.com/kkdai/youtube/v2"
)

// ExpandYTPlaylist controls whether YouTube (Music) URLs with a list=
// parameter expand the full playlist or resolve as a single video.
// Default true preserves backward compatibility.
var ExpandYTPlaylist = true

// SetYTDLCookiesForHost configures yt-dlp to use browser cookies when
// resolving or playing URLs for host. Passing an empty browser disables it.
func SetYTDLCookiesForHost(host, browser string) {
	ytdlcookies.SetForHost(host, browser)
}

// SetYTDLCookiesFileForHost configures yt-dlp to read cookies from a
// Netscape-format file when resolving or playing URLs for host. It takes
// precedence over browser cookies. Passing an empty path disables it.
func SetYTDLCookiesFileForHost(host, path string) {
	ytdlcookies.SetFileForHost(host, path)
}

// httpClient is used for feed, M3U and YouTube page resolution. It has a
// generous but finite timeout to prevent hanging on unresponsive servers.
// httpclient.NewAPI sends the cliamp User-Agent and follows the proxy
// variables.
var httpClient = httpclient.NewAPI(30 * time.Second)

// sniffClient probes content types during Args classification, which runs on
// the startup path before the TUI launches. It uses a short timeout so a slow
// or unresponsive server can stall startup by at most a few seconds rather
// than the 30s the feed/M3U client allows.
var sniffClient = httpclient.NewAPI(5 * time.Second)

// Result holds the output of Args: instantly-resolved tracks and
// remote URLs (feeds, M3U) that need async HTTP fetching.
type Result struct {
	Tracks  []playlist.Track // local files, dirs, plain stream URLs
	Pending []string         // feed/M3U URLs to resolve asynchronously
	Skipped []string         // why an argument or a folder in it gave no track
}

// remoteKind names the resolver that Remote uses for a URL.
type remoteKind int

const (
	kindStream remoteKind = iota // no resolver claims the URL: play it as is
	kindXiaoyuzhou
	kindYouTubeMusic
	kindYouTube
	kindYTDL
	kindFeed
	kindM3U
	kindPLS
)

// classifyRemote picks the resolver for the URL u from its form alone. It is
// the one list that both Args and Remote use. The case order matters:
// IsYTDL also matches YouTube and YouTube Music URLs, and a yt-dlp site wins
// over a playlist or feed file extension.
func classifyRemote(u string) remoteKind {
	switch {
	case playlist.IsXiaoyuzhouEpisode(u):
		return kindXiaoyuzhou
	case playlist.IsYouTubeMusicURL(u):
		return kindYouTubeMusic
	case playlist.IsYouTubeURL(u):
		return kindYouTube
	case playlist.IsYTDL(u):
		return kindYTDL
	case playlist.IsFeed(u):
		return kindFeed
	case playlist.IsM3U(u):
		return kindM3U
	case playlist.IsPLS(u):
		return kindPLS
	}
	return kindStream
}

// Args separates CLI arguments into immediately-resolved local tracks
// and pending remote URLs (feeds, M3U) that require HTTP fetching.
func Args(args []string) (Result, error) {
	return argsContext(context.Background(), args)
}

// argsContext is Args with caller-controlled cancellation of the feed sniff.
func argsContext(ctx context.Context, args []string) (Result, error) {
	var r Result
	var files []string
	// addFiles reads the tags of the files so far. It runs before the tracks of
	// a playlist file are added, so the tracks keep the order of the arguments.
	addFiles := func() {
		r.Tracks = append(r.Tracks, scanTracks(files)...)
		files = nil
	}
	skip := func(err error) {
		applog.Warn("resolve: %v", err)
		r.Skipped = append(r.Skipped, err.Error())
	}

	sniffed := sniffFeedURLs(ctx, args)

	for i, arg := range args {
		if playlist.IsProviderURI(arg) {
			files = append(files, arg)
			continue
		}
		if playlist.IsURL(arg) {
			if classifyRemote(arg) != kindStream || sniffed[i] {
				r.Pending = append(r.Pending, arg)
			} else {
				files = append(files, arg)
			}
			continue
		}
		if strings.HasPrefix(arg, sshScheme) {
			if err := checkSSHFile(arg); err != nil {
				return r, err
			}
			files = append(files, arg)
			continue
		}
		if path, ok := fileURIPath(arg); ok {
			arg = path
		}
		// A path that exists is taken as is. Its brackets or other glob
		// metacharacters could otherwise match a sibling instead of itself.
		matches := []string{arg}
		if _, err := os.Lstat(arg); err != nil {
			matches, _ = filepath.Glob(arg)
			slices.SortFunc(matches, ComparePaths)
		}
		for i, path := range matches {
			matches[i] = absolutePath(path)
		}
		if len(matches) == 0 {
			// The scan below reports the missing path as the user typed it.
			matches = []string{arg}
		}
		for _, path := range matches {
			if playlist.IsLocalM3U(path) {
				tracks, err := resolveLocalM3U(path)
				if err != nil {
					return r, fmt.Errorf("loading m3u %s: %w", path, err)
				}
				if len(tracks) == 0 {
					skip(fmt.Errorf("no playable audio in %s", path))
				}
				addFiles()
				r.Tracks = append(r.Tracks, tracks...)
				continue
			}
			if playlist.IsLocalPLS(path) {
				tracks, err := resolveLocalPLS(path)
				if err != nil {
					return r, fmt.Errorf("loading pls %s: %w", path, err)
				}
				addFiles()
				r.Tracks = append(r.Tracks, tracks...)
				continue
			}
			resolved, err := audioFiles(path, true, skip)
			if err != nil {
				return r, fmt.Errorf("scanning %s: %w", path, err)
			}
			if len(resolved) == 0 {
				skip(fmt.Errorf("no playable audio in %s", path))
			}
			files = append(files, resolved...)
		}
	}

	addFiles()
	return r, nil
}

// sshScheme starts the path of a remote file that the player reads over SSH.
const sshScheme = "ssh://"

// checkSSHFile refuses an ssh:// argument that names no song. Only a scan of
// the remote host lists a folder, and Args runs before the TUI starts.
func checkSSHFile(arg string) error {
	remote, err := sshurl.Parse(arg)
	if err != nil {
		return err
	}
	if !playlist.IsAudioFile(remote.Path) {
		return fmt.Errorf("%s is not an audio file: for a remote folder, run \"cliamp playlist create NAME --ssh HOST DIR\"", arg)
	}
	return nil
}

// absolutePath returns the absolute form of a path that exists. Favorites,
// history and saved playlists store the path of a track, so it must name the
// same file from every working directory.
func absolutePath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	wd, err := os.Getwd()
	if err != nil {
		return path
	}
	return cleanLocalPath(wd+string(filepath.Separator)+path, abs)
}

// cleanLocalPath returns clean, the form of the absolute path raw that has no
// "..", when both name the same file. They name 2 files when raw goes through
// a symbolic link, because the system follows ".." from the real folder. The
// result is then the path of the file without links. Windows removes ".." by
// name, so clean is always right there.
func cleanLocalPath(raw, clean string) string {
	if runtime.GOOS == "windows" || !strings.Contains(raw, "..") {
		return clean
	}
	info, err := os.Stat(raw)
	if err != nil {
		return clean
	}
	if other, err := os.Stat(clean); err == nil && os.SameFile(info, other) {
		return clean
	}
	if target, err := filepath.EvalSymlinks(raw); err == nil {
		return target
	}
	return clean
}

// Remote fetches feed and M3U URLs and returns the resolved tracks.
//
// Callers must pass URLs that have already been classified as remote
// playlists, as Args does: a URL that classifyRemote reports as kindStream
// goes to Feed. Use URL for input that has not been classified yet,
// such as an address typed interactively.
func Remote(urls []string) ([]playlist.Track, error) {
	return RemoteContext(context.Background(), urls)
}

// RemoteContext is Remote with caller-controlled cancellation. ctx covers
// each fetch and each yt-dlp run.
func RemoteContext(ctx context.Context, urls []string) ([]playlist.Track, error) {
	var tracks []playlist.Track
	for _, u := range urls {
		switch classifyRemote(u) {
		case kindXiaoyuzhou:
			t, err := resolveXiaoyuzhouEpisode(ctx, u)
			if err != nil {
				return nil, fmt.Errorf("resolving xiaoyuzhou episode %s: %w", u, err)
			}
			tracks = append(tracks, t...)
		case kindYouTubeMusic:
			// YouTube Music requires yt-dlp; the native YouTube API client
			// does not support music.youtube.com playlists.
			//
			// When the URL has a playlist (list=), fetch only the first
			// YTDLRadioInitialItems tracks so the UI can start playing
			// quickly. The UI's incremental batch loader will fetch the
			// remaining tracks in the background. If the playlist fetch
			// fails (e.g. auto-generated mix timed out), fall back to
			// the single video.
			target := u
			if !ExpandYTPlaylist {
				target = stripPlaylistParam(u)
				t, err := resolveYTDL(ctx, target, 0)
				if err != nil {
					return nil, fmt.Errorf("resolving youtube music %s: %w", u, err)
				}
				tracks = append(tracks, t...)
			} else if hasListParam(u) {
				t, err := resolveYTDL(ctx, target, YTDLRadioInitialItems)
				if err != nil && ctx.Err() == nil && hasVideoParam(u) {
					target = stripPlaylistParam(u)
					t, err = resolveYTDL(ctx, target, 0)
				}
				if err != nil {
					return nil, fmt.Errorf("resolving youtube music %s: %w", u, err)
				}
				tracks = append(tracks, t...)
			} else {
				t, err := resolveYTDL(ctx, target, 0)
				if err != nil {
					return nil, fmt.Errorf("resolving youtube music %s: %w", u, err)
				}
				tracks = append(tracks, t...)
			}
		case kindYouTube:
			target := u
			if !ExpandYTPlaylist {
				target = stripPlaylistParam(u)
			}
			t, err := resolveYouTube(ctx, target)
			if err != nil {
				return nil, fmt.Errorf("resolving youtube %s: %w", u, err)
			}
			tracks = append(tracks, t...)
		case kindYTDL:
			t, err := resolveYTDL(ctx, u, 0)
			if err != nil {
				return nil, fmt.Errorf("resolving yt-dlp %s: %w", u, err)
			}
			tracks = append(tracks, t...)
		case kindM3U:
			t, err := resolveM3U(ctx, u)
			if err != nil {
				return nil, fmt.Errorf("resolving m3u %s: %w", u, err)
			}
			tracks = append(tracks, t...)
		case kindPLS:
			t, err := resolvePLS(ctx, u)
			if err != nil {
				return nil, fmt.Errorf("resolving pls %s: %w", u, err)
			}
			tracks = append(tracks, t...)
		default:
			// kindFeed, or kindStream that Args sniffed as a feed.
			t, err := Feed(ctx, u)
			if err != nil {
				return nil, fmt.Errorf("resolving feed %s: %w", u, err)
			}
			tracks = append(tracks, t...)
		}
	}
	return tracks, nil
}

// URL resolves one interactive URL using the same classification as command-line
// arguments, including raw streams, feeds, remote playlists, and video pages.
func URL(rawURL string) ([]playlist.Track, error) {
	return URLContext(context.Background(), rawURL)
}

// URLContext is URL with caller-controlled cancellation. ctx covers the feed
// sniff of a URL that no resolver claims, and the fetch of a feed, a remote
// playlist or a video page. The sniff also keeps its own 5 s limit.
func URLContext(ctx context.Context, rawURL string) ([]playlist.Track, error) {
	return PathsContext(ctx, []string{rawURL})
}

// PathsContext resolves paths as Args does and then resolves the remote
// entries, so the result holds only tracks. ctx covers the feed sniff and
// the remote fetches.
func PathsContext(ctx context.Context, paths []string) ([]playlist.Track, error) {
	result, err := argsContext(ctx, paths)
	if err != nil {
		return nil, err
	}
	// A cancelled sniff finds no feed. Stop here, so the URL does not come
	// back as a plain stream.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tracks := result.Tracks
	if len(result.Pending) > 0 {
		pending, err := RemoteContext(ctx, result.Pending)
		if err != nil {
			return nil, err
		}
		tracks = append(tracks, pending...)
	}
	return tracks, nil
}

// stripPlaylistParam removes the list= query parameter from a URL, returning
// the original URL unchanged if no list parameter is present. Used when
// ExpandYTPlaylist is false to resolve a single video instead of the playlist.
func stripPlaylistParam(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	if q.Get("list") == "" {
		return rawURL
	}
	q.Del("list")
	u.RawQuery = q.Encode()
	return u.String()
}

// hasListParam reports whether the URL contains a non-empty list= query parameter.
func hasListParam(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return u.Query().Get("list") != ""
}

// hasVideoParam reports whether the URL contains a non-empty v= query parameter.
func hasVideoParam(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return u.Query().Get("v") != ""
}

// sniffFeedURLs probes unclassified URL arguments concurrently when multiple
// candidates require HEAD checks.
func sniffFeedURLs(ctx context.Context, args []string) []bool {
	results := make([]bool, len(args))
	var indices []int
	for i, arg := range args {
		if playlist.IsURL(arg) && classifyRemote(arg) == kindStream {
			indices = append(indices, i)
		}
	}
	if len(indices) == 0 {
		return results
	}
	if len(indices) == 1 {
		idx := indices[0]
		results[idx] = sniffFeedURL(ctx, args[idx])
		return results
	}
	workers := min(len(indices), 8)
	jobs := make(chan int, len(indices))
	for _, idx := range indices {
		jobs <- idx
	}
	close(jobs)
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				results[idx] = sniffFeedURL(ctx, args[idx])
			}
		}()
	}
	wg.Wait()
	return results
}

// sniffFeedURL does a HEAD request under ctx and returns true if the
// Content-Type indicates an RSS/Atom feed. Used as a fallback when the URL has
// no recognizable file extension (e.g. https://feeds.megaphone.fm/GLT1412515089).
func sniffFeedURL(ctx context.Context, rawURL string) bool {
	// URLs with a known audio extension are never feeds — skip the
	// network round-trip to avoid misclassification when CDNs return
	// unexpected Content-Types for HEAD requests.
	if isAudioFileURL(rawURL) {
		return false
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return false
	}
	resp, err := sniffClient.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)
	switch mediaType {
	case "application/rss+xml", "application/atom+xml",
		"application/xml", "text/xml":
		return true
	}
	return false
}

// CollectAudioFiles returns audio file paths for the given argument.
// If path is a directory, it walks it recursively collecting supported files.
// If path is a file with a supported extension, it returns it directly.
func CollectAudioFiles(path string) ([]string, error) {
	return AudioFiles(path, true)
}

// AudioFiles returns the audio file paths under dir in the order of
// ComparePaths. When recursive is false only the directory's immediate children
// are considered. A file path with a supported extension is returned directly.
//
// Entries whose name starts with "." are skipped while scanning a directory,
// matching the file browser. This keeps metadata sidecars such as macOS
// AppleDouble files ("._01 Track.m4a"), which carry an audio extension but
// are not playable, out of the playlist. dir itself is always scanned even
// when its own name is hidden.
func AudioFiles(dir string, recursive bool) ([]string, error) {
	return audioFiles(dir, recursive, func(error) {})
}

// audioFiles is AudioFiles that calls skip for each subfolder it cannot read.
func audioFiles(dir string, recursive bool, skip func(error)) ([]string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("stat audio path %q: %w", dir, err)
	}
	if !info.IsDir() {
		if playlist.IsAudioFile(dir) {
			return []string{dir}, nil
		}
		return nil, nil
	}

	if recursive {
		var files []string
		if err := walkAudioDir(dir, &files, skip); err != nil {
			return nil, fmt.Errorf("walk audio directory %q: %w", dir, err)
		}

		slices.SortFunc(files, ComparePaths)
		return files, nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read audio directory %q: %w", dir, err)
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || isHiddenName(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if !e.Type().IsRegular() {
			tinfo, err := os.Stat(p)
			if err != nil || !tinfo.Mode().IsRegular() {
				continue
			}
		}
		if playlist.IsAudioFile(p) {
			files = append(files, p)
		}
	}
	slices.SortFunc(files, ComparePaths)
	return files, nil
}

// walkAudioDir recursively collects audio files under root, following symlinked
// directories while tracking canonical targets to prevent cycles and duplicate
// scans. Unreadable subdirectories and broken symlinks are skipped. skip gets
// the error of each unreadable subdirectory.
func walkAudioDir(root string, files *[]string, skip func(error)) error {
	visited := make(map[string]struct{})
	var walk func(cur string, isRoot bool) error
	walk = func(cur string, isRoot bool) error {
		if key := canonicalDirKey(cur); key != "" {
			if _, seen := visited[key]; seen {
				return nil
			}
			visited[key] = struct{}{}
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			if isRoot {
				return err
			}
			skip(err)
			return nil
		}
		for _, e := range entries {
			if isHiddenName(e.Name()) {
				continue
			}
			p := filepath.Join(cur, e.Name())
			if e.IsDir() {
				if err := walk(p, false); err != nil {
					return err
				}
				continue
			}
			if !e.Type().IsRegular() {
				tinfo, err := os.Stat(p)
				if err != nil {
					continue
				}
				if tinfo.IsDir() {
					if err := walk(p, false); err != nil {
						return err
					}
					continue
				}
				if tinfo.Mode().IsRegular() && playlist.IsAudioFile(p) {
					*files = append(*files, p)
				}
				continue
			}
			if playlist.IsAudioFile(p) {
				*files = append(*files, p)
			}
		}
		return nil
	}
	return walk(root, true)
}

func canonicalDirKey(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Clean(resolved)
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return filepath.Clean(abs)
	}
	return ""
}

// isHiddenName reports whether a directory entry name is a dotfile.
func isHiddenName(name string) bool {
	return strings.HasPrefix(name, ".")
}

// TracksFromPaths converts file paths to Tracks concurrently with tag
// reading, preserving order.
func TracksFromPaths(files []string) []playlist.Track {
	return scanTracks(files)
}

// LocalPlaylist resolves a local M3U/M3U8 or PLS playlist file into tracks.
// Relative paths are resolved by the underlying parser against the playlist
// file's directory, matching normal playback import behavior.
func LocalPlaylist(path string) ([]playlist.Track, error) {
	if playlist.IsLocalM3U(path) {
		return resolveLocalM3U(path)
	}
	if playlist.IsLocalPLS(path) {
		return resolveLocalPLS(path)
	}
	return nil, fmt.Errorf("unsupported playlist file %q", path)
}

// scanTracks converts file paths to Tracks concurrently, preserving order.
func scanTracks(files []string) []playlist.Track {
	return buildTracks(len(files), func(i int) playlist.Track {
		if strings.HasPrefix(files[i], sshScheme) {
			return sshTrack(files[i])
		}
		return playlist.TrackFromPath(files[i])
	})
}

// sshTrack returns the track that "playlist create --ssh" saves for a remote
// file. Its title comes from the name of the file, because a read of the tags
// needs a connection.
func sshTrack(path string) playlist.Track {
	name := path
	if remote, err := sshurl.Parse(path); err == nil {
		name = remote.Path
	}
	track := playlist.TrackFromFilename(name)
	track.Path = path
	return track
}

// buildTracks calls build concurrently for each index below n and returns the
// tracks in the order of their index.
func buildTracks(n int, build func(i int) playlist.Track) []playlist.Track {
	if n == 0 {
		return nil
	}
	tracks := make([]playlist.Track, n)
	workers := min(n, 8)
	var wg sync.WaitGroup
	ch := make(chan int, n)
	for i := range n {
		ch <- i
	}
	close(ch)
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for i := range ch {
				tracks[i] = build(i)
			}
		}()
	}
	wg.Wait()
	return tracks
}

// httpGet sends a GET request for rawURL with httpClient under ctx.
func httpGet(ctx context.Context, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	return httpClient.Do(req)
}

// maxPlaylistBody caps how much of a remote playlist we read before
// classifying it. HLS/M3U and PLS playlists are tiny (a few KB); 1 MB is a
// generous safety bound.
const maxPlaylistBody = 1 << 20

// maxHLSScan caps how much of an HLS body past maxPlaylistBody
// hasHLSEndList reads to find #EXT-X-ENDLIST.
const maxHLSScan = 16 << 20

// resolveM3U fetches an M3U/M3U8 URL. HLS playlists (master or media) are a
// single live/VOD stream — not a track list — so the original URL is handed to
// the player, where ffmpeg resolves the relative chunklist/segment URIs and
// follows the live segment window. Plain M3U files are parsed as track lists.
func resolveM3U(ctx context.Context, m3uURL string) ([]playlist.Track, error) {
	resp, err := httpGet(ctx, m3uURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http status %s", resp.Status)
	}

	// Read one byte past the cap so that an oversized plain M3U is reported,
	// as in resolvePLS. An HLS body only decides the stream type, and a long
	// VOD media playlist can pass the cap, so an HLS body over the cap still
	// plays.
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylistBody+1))
	if err != nil {
		return nil, err
	}

	if isHLSPlaylist(body) {
		// Parsing an HLS playlist as a track list would extract the relative
		// "chunklist_*.m3u8" URI as a bogus local-file track and fail with
		// "open source: ... no such file or directory".
		t := playlist.TrackFromPath(m3uURL) // Stream=true; title derived from URL
		// #EXT-X-ENDLIST only appears in media playlists, so VOD behind a
		// master playlist is conservatively treated as live.
		t.Realtime = !hasHLSEndList(body, resp.Body)
		return []playlist.Track{t}, nil
	}

	if len(body) > maxPlaylistBody {
		return nil, fmt.Errorf("m3u playlist exceeds %d bytes", maxPlaylistBody)
	}
	// The login page of a network or the page of a moved station answers with
	// status 200 too. Each of its lines would become a track.
	if page := bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")); bytes.HasPrefix(bytes.TrimSpace(page), []byte("<")) {
		return nil, fmt.Errorf("the server sent a web page, not an M3U playlist")
	}
	entries, err := parseM3U(bytes.NewReader(body), "")
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("no entries found in M3U playlist")
	}
	for i := range entries {
		entries[i].Path = resolveAgainstURL(responseBaseURL(resp, m3uURL), entries[i].Path)
	}
	return remoteM3UEntriesToTracks(filterRemoteM3UEntries(entries)), nil
}

// resolvePLS fetches a PLS playlist URL and returns tracks.
func resolvePLS(ctx context.Context, plsURL string) ([]playlist.Track, error) {
	resp, err := httpGet(ctx, plsURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("http status %s", resp.Status)
	}

	// Read one byte past the cap so an oversized playlist is reported rather
	// than silently truncated: io.LimitReader alone would cut mid-line and
	// hand parsePLS a partial "FileN=https:/", which becomes a bogus track.
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylistBody+1))
	if err != nil {
		return nil, fmt.Errorf("reading pls playlist: %w", err)
	}
	if len(body) > maxPlaylistBody {
		return nil, fmt.Errorf("pls playlist exceeds %d bytes", maxPlaylistBody)
	}

	entries, err := parsePLS(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for i := range entries {
		entries[i].File = resolveAgainstURL(responseBaseURL(resp, plsURL), entries[i].File)
	}
	return remotePLSEntriesToTracks(filterRemotePLSEntries(entries)), nil
}

// responseBaseURL returns the final URL that produced resp, following any
// redirects, and falls back to requested when the response carries no request.
func responseBaseURL(resp *http.Response, requested string) string {
	if resp != nil && resp.Request != nil && resp.Request.URL != nil {
		return resp.Request.URL.String()
	}
	return requested
}

// resolveAgainstURL resolves an entry of a remote playlist against the playlist
// URL, as players do for a playlist served next to its files. "song.mp3" and
// "/music/song.mp3" then become streams instead of local paths. An entry with a
// scheme gets the scheme in lower case. An absolute Windows path names nothing
// on a web server. It stays as it is, and the remote filters drop it.
//
// Many lists hold plain file names, not encoded URLs. The marks of such a name
// belong to it, as in "Mozart: Requiem.mp3", "Song #1.mp3" and "100% Pure.mp3".
func resolveAgainstURL(playlistURL, entry string) string {
	text := entry
	if scheme := URIScheme(entry); scheme != "" {
		rest := entry[len(scheme)+1:]
		if scheme == "http" || scheme == "https" || strings.HasPrefix(rest, "/") || !playlist.IsAudioFile(rest) {
			return scheme + ":" + rest
		}
		text = "./" + entry
	}
	if entry == "" || isWindowsAbsolutePath(entry) {
		return entry
	}
	base, err := url.Parse(playlistURL)
	if err != nil {
		return entry
	}
	if _, name, _ := strings.Cut(text, "#"); playlist.IsAudioFile(name) {
		text = strings.ReplaceAll(text, "#", "%23")
	}
	ref, err := url.Parse(text)
	if err != nil {
		ref = &url.URL{Path: entry}
	}
	return base.ResolveReference(ref).String()
}

// hasHLSEndList reports whether an HLS body holds #EXT-X-ENDLIST. head is the
// part of the body already read, and rest is the unread part. A long VOD
// media playlist puts the tag past maxPlaylistBody, so the check reads up to
// maxHLSScan bytes of rest in chunks and does not keep them. A read error
// ends the scan, and the stream then counts as live.
func hasHLSEndList(head []byte, rest io.Reader) bool {
	tag := []byte("#EXT-X-ENDLIST")
	if bytes.Contains(head, tag) {
		return true
	}
	// buf starts with the last len(tag)-1 bytes read so far, so a tag split
	// across two reads is found.
	buf := make([]byte, len(tag)-1+32<<10)
	carry := copy(buf, head[max(0, len(head)-len(tag)+1):])
	rest = io.LimitReader(rest, maxHLSScan)
	for {
		n, err := rest.Read(buf[carry:])
		window := buf[:carry+n]
		if bytes.Contains(window, tag) {
			return true
		}
		if err != nil {
			return false
		}
		carry = copy(buf, window[max(0, len(window)-len(tag)+1):])
	}
}

// isHLSPlaylist reports whether an M3U body is an HLS playlist (master or media)
// rather than a plain list of media URLs. HLS is identified by its #EXT-X-* tags.
func isHLSPlaylist(body []byte) bool {
	return bytes.Contains(body, []byte("#EXT-X-STREAM-INF")) || // master
		bytes.Contains(body, []byte("#EXT-X-TARGETDURATION")) || // media
		bytes.Contains(body, []byte("#EXT-X-MEDIA-SEQUENCE")) // media
}

// ytdlFlatEntry holds JSON fields from yt-dlp --flat-playlist output.
type ytdlFlatEntry struct {
	URL                string  `json:"url"`
	WebpageURL         string  `json:"webpage_url"`
	Title              string  `json:"title"`
	Uploader           string  `json:"uploader"`
	PlaylistUploader   string  `json:"playlist_uploader"`
	WebpageURLBasename string  `json:"webpage_url_basename"`
	Duration           float64 `json:"duration"`
	LiveStatus         string  `json:"live_status"` // "is_live" for streams that are live now
}

// YTDLRadioInitialItems is the number of tracks fetched in the first pass
// for YouTube Radio/Mix playlists. The UI uses this as the batch offset
// when starting incremental loading.
const YTDLRadioInitialItems = 20

// resolveYouTube uses the kkdai/youtube library to resolve YouTube URLs.
// For playlist URLs it enumerates all entries natively; for single video URLs
// it returns a single track with metadata from the YouTube API. When the
// library fails, yt-dlp resolves the URL.
func resolveYouTube(ctx context.Context, pageURL string) ([]playlist.Track, error) {
	// The library sets its own User-Agent on each request.
	client := youtube.Client{HTTPClient: httpClient}

	// Only attempt playlist resolution if the URL contains a "list=" parameter,
	// avoiding a wasted API call for single-video URLs (the common case).
	u, _ := url.Parse(pageURL)
	isList := u != nil && u.Query().Get("list") != ""

	// YouTube Radio/Mix playlists (list=RD...) are dynamically generated and
	// unsupported by the native library. Route them directly to yt-dlp.
	listID := ""
	if u != nil {
		listID = u.Query().Get("list")
	}
	if isList && strings.HasPrefix(listID, "RD") {
		tracks, err := resolveYTDL(ctx, pageURL, YTDLRadioInitialItems)
		if err == nil && len(tracks) > 0 {
			return tracks, nil
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("youtube resolve: %w", ctx.Err())
		}
		if !hasVideoParam(pageURL) {
			if err != nil {
				return nil, fmt.Errorf("youtube resolve: %w", err)
			}
			return nil, fmt.Errorf("youtube resolve: no tracks found")
		}
	} else if isList {
		pl, err := client.GetPlaylistContext(ctx, pageURL)
		if err == nil && len(pl.Videos) > 0 {
			tracks := make([]playlist.Track, 0, len(pl.Videos))
			for _, entry := range pl.Videos {
				tracks = append(tracks, playlist.Track{
					Path:         "https://www.youtube.com/watch?v=" + entry.ID,
					Title:        entry.Title,
					Artist:       entry.Author,
					Stream:       true,
					DurationSecs: int(entry.Duration.Seconds()),
				})
			}
			return tracks, nil
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("youtube resolve: %w", ctx.Err())
		}
		// Native library failed (e.g. YouTube Radio/Mix playlists are dynamic
		// and unsupported). Fall back to yt-dlp which handles them.
		if tracks, err := resolveYTDL(ctx, pageURL, 0); err == nil && len(tracks) > 0 {
			return tracks, nil
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("youtube resolve: %w", ctx.Err())
		}
	}

	// Single video. The library finds the wrong id in a /live/ link.
	id, isVideo := youTubeVideoID(pageURL)
	if isVideo {
		pageURL = "https://www.youtube.com/watch?v=" + id
	}
	video, err := client.GetVideoContext(ctx, pageURL)
	if err != nil {
		// The library cannot sign in, and a change at YouTube can break it.
		// yt-dlp sends the cookies of the user, as playback does.
		if isVideo && ctx.Err() == nil {
			if tracks, err := resolveYTDL(ctx, pageURL, 0); err == nil && len(tracks) > 0 {
				return tracks, nil
			}
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("youtube resolve: %w", ctx.Err())
		}
		return nil, fmt.Errorf("youtube resolve: %w", err)
	}

	return []playlist.Track{{
		Path:         "https://www.youtube.com/watch?v=" + video.ID,
		Title:        video.Title,
		Artist:       video.Author,
		Stream:       true,
		Realtime:     video.Duration == 0 && video.HLSManifestURL != "", // live now
		DurationSecs: int(video.Duration.Seconds()),
	}}, nil
}

// ytdlTimeout bounds one yt-dlp enumeration when the caller sets no limit.
const (
	ytdlTimeout          = 30 * time.Second
	maxYTDLStderrBytes   = 64 << 10
	maxYTDLDownloadBytes = 4 << 20 // of stdout during a download
)

// cappedBuffer stores up to limit bytes and discards additional writes.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if rem := c.limit - c.buf.Len(); rem > 0 {
		if len(p) > rem {
			c.buf.Write(p[:rem])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	return c.buf.String()
}

// isHTTPURL reports whether raw uses the http or https scheme with a host.
func isHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Host != ""
}

// ResolveYTDLBatch is ResolveYTDLBatchContext with a 30 s limit.
func ResolveYTDLBatch(pageURL string, start, count int, browser string) ([]playlist.Track, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ytdlTimeout)
	defer cancel()
	return ResolveYTDLBatchContext(ctx, pageURL, start, count, browser)
}

// ResolveYTDLBatchContext is ResolveYTDLBatchPageContext without the count of
// source entries.
func ResolveYTDLBatchContext(ctx context.Context, pageURL string, start, count int, browser string) ([]playlist.Track, error) {
	tracks, _, err := ResolveYTDLBatchPageContext(ctx, pageURL, start, count, browser)
	return tracks, err
}

// ResolveYTDLBatchPageContext lists the entries of pageURL from offset start
// using yt-dlp. Most URLs use --flat-playlist; Bilibili medialists use full
// extraction so each favorite keeps its own video title and uploader. It
// fetches at most count entries, or all remaining entries when count is 0.
// The tracks keep their page URLs as Path, not direct audio URLs. It also
// returns the number of source entries that yt-dlp emitted, which includes
// entries that give no track. A non-empty browser supplies the cookies.
// Otherwise the cookie source configured for the host of pageURL applies.
func ResolveYTDLBatchPageContext(ctx context.Context, pageURL string, start, count int, browser string) ([]playlist.Track, int, error) {
	if _, err := ytdlbin.LookPath(); err != nil {
		return nil, 0, ytdlbin.NotFoundErrorWithAdvice(err, "see https://github.com/yt-dlp/yt-dlp#installation")
	}

	var cookieArgs []string
	if b := strings.TrimSpace(browser); b != "" {
		cookieArgs = []string{"--cookies-from-browser", b}
	} else {
		var cleanup func()
		var err error
		cookieArgs, cleanup, err = ytdlcookies.Args(pageURL)
		defer cleanup()
		if err != nil {
			return nil, 0, fmt.Errorf("yt-dlp: %w", err)
		}
	}

	rangeArgs := ytdlRangeArgs(start, count)
	if isBilibiliMedialist(pageURL) {
		if len(rangeArgs) > 0 {
			// Slice the outer medialist with --flat-playlist first, then expand
			// only the selected video URLs without range flags so nested
			// multipart Bilibili videos are not filtered out by start/end.
			flatArgs := append([]string{"--flat-playlist", "-j", "--socket-timeout", "15"}, cookieArgs...)
			flatArgs = append(flatArgs, rangeArgs...)
			flatArgs = append(flatArgs, "--", pageURL)
			flatTracks, flatEntries, err := runYTDLTracks(ctx, flatArgs, pageURL, false)
			if err != nil || len(flatTracks) == 0 {
				return flatTracks, flatEntries, err
			}
			expandArgs := append([]string{"-j", "--ignore-errors", "--socket-timeout", "15"}, cookieArgs...)
			expandArgs = append(expandArgs, "--")
			for _, tr := range flatTracks {
				expandArgs = append(expandArgs, tr.Path)
			}
			tracks, _, err := runYTDLTracks(ctx, expandArgs, pageURL, true)
			return tracks, flatEntries, err
		}
		args := append([]string{"-j", "--ignore-errors", "--socket-timeout", "15"}, cookieArgs...)
		args = append(args, "--", pageURL)
		return runYTDLTracks(ctx, args, pageURL, true)
	}

	args := append([]string{"--flat-playlist", "-j", "--socket-timeout", "15"}, cookieArgs...)
	args = append(args, rangeArgs...)
	args = append(args, "--", pageURL)
	return runYTDLTracks(ctx, args, pageURL, false)
}

func ytdlRangeArgs(start, count int) []string {
	var args []string
	if start > 0 {
		args = append(args, "--playlist-start", strconv.Itoa(start+1)) // yt-dlp is 1-based
	}
	if count > 0 {
		args = append(args, "--playlist-end", strconv.Itoa(start+count))
	}
	return args
}

func runYTDLTracks(ctx context.Context, args []string, pageURL string, allowPartial bool) ([]playlist.Track, int, error) {
	cmd := ytdlbin.CommandContext(ctx, args...)
	cmd.WaitDelay = 3 * time.Second
	stderr := cappedBuffer{limit: maxYTDLStderrBytes}
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, fmt.Errorf("yt-dlp: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, 0, fmt.Errorf("yt-dlp: %w", err)
	}
	tracks, entries, enrich, parseErr := parseYTDLTracks(stdout)
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, 0, fmt.Errorf("yt-dlp: resolve %s: %w", pageURL, ctxErr)
		}
		if allowPartial && parseErr == nil && len(tracks) > 0 {
			return tracks, entries, nil
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, 0, fmt.Errorf("yt-dlp: %s", msg)
		}
		return nil, 0, fmt.Errorf("yt-dlp: %w", err)
	}
	if parseErr == nil {
		enrichSoundCloudTracks(ctx, tracks, enrich)
	}
	return tracks, entries, parseErr
}

// isBilibiliMedialist reports whether pageURL is a Bilibili favorite list.
// yt-dlp's flat extraction for those lists exposes only the BV id and the
// playlist owner, so these entries need full extraction for their own metadata.
func isBilibiliMedialist(pageURL string) bool {
	u, err := url.Parse(strings.TrimSpace(pageURL))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return (host == "bilibili.com" || strings.HasSuffix(host, ".bilibili.com")) &&
		strings.HasPrefix(strings.ToLower(u.Path), "/medialist/detail/")
}

// resolveYTDL lists the first maxItems entries of pageURL, or all entries when
// maxItems is 0. Each call gets its own 30 s limit under ctx.
func resolveYTDL(ctx context.Context, pageURL string, maxItems int) ([]playlist.Track, error) {
	ctx, cancel := context.WithTimeout(ctx, ytdlTimeout)
	defer cancel()
	return ResolveYTDLBatchContext(ctx, pageURL, 0, maxItems, "")
}

// parseYTDLTracks parses yt-dlp --flat-playlist JSON lines. The returned map
// holds the SoundCloud api-v2 URL for each track whose playable Path is a
// permalink, so enrichSoundCloudTracks can hydrate it without changing Path.
func parseYTDLTracks(r io.Reader) ([]playlist.Track, int, map[int]string, error) {
	var tracks []playlist.Track
	var enrichURLs map[int]string
	entries := 0
	scanner := bufio.NewScanner(r)
	// yt-dlp JSON can exceed bufio.Scanner's default 64KB token limit
	// (e.g. videos with very long descriptions).
	scanner.Buffer(make([]byte, 0, scannerInitBufSize), scannerMaxLineSize)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		entries++
		var e ytdlFlatEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			continue
		}
		// SoundCloud's flat-playlist entries can expose the track only as an
		// api-v2 URL, while webpage_url is the playable permalink. Keep the
		// permalink as Path so playback still works when enrichment fails, and
		// remember the API URL to hydrate the metadata.
		trackURL := e.WebpageURL
		if trackURL == "" {
			trackURL = e.URL
		}
		if trackURL == "" || !isHTTPURL(trackURL) {
			continue
		}
		if scTrackIDRe.MatchString(e.URL) {
			if enrichURLs == nil {
				enrichURLs = make(map[int]string)
			}
			enrichURLs[len(tracks)] = e.URL
		}
		title := e.Title
		if title == "" {
			title = humanizeBasename(e.WebpageURLBasename)
		}
		if title == "" {
			title = trackURL
		}
		artist := e.Uploader
		if artist == "" {
			artist = e.PlaylistUploader
		}
		tracks = append(tracks, playlist.Track{
			Path:         trackURL,
			Title:        title,
			Artist:       artist,
			Stream:       true,
			Realtime:     e.LiveStatus == "is_live",
			DurationSecs: ytdlDurationSecs(e.Duration),
		})
	}
	return tracks, entries, enrichURLs, scanner.Err()
}

// DownloadYTDLContext downloads a single track via yt-dlp to saveDir and
// returns the output file path. A cancel of ctx stops yt-dlp. It sets no time
// limit of its own, because a download can take minutes.
func DownloadYTDLContext(ctx context.Context, pageURL, saveDir string) (string, error) {
	if _, err := ytdlbin.LookPath(); err != nil {
		return "", ytdlbin.NotFoundError(err)
	}

	// The limits in bytes keep the name below 255 bytes, also when yt-dlp adds
	// .part-Frag1234.part to it. --trim-filenames of the user is off, because
	// yt-dlp counts the directory in that limit.
	outTemplate := filepath.Join(saveDir, "%(artist,uploader).60B - %(title).150B.%(ext)s")
	args := []string{
		"-f", "bestaudio[protocol=https]/bestaudio[protocol=http]/bestaudio",
		"--no-playlist",
		"--quiet", "--no-progress",
		// The yt-dlp config of the user can convert the file, which changes
		// its name. The path is final only after the last step.
		"--print", "after_move:%(filepath)j",
		"--trim-filenames", "0",
		"-o", outTemplate,
	}
	cookieArgs, cleanup, err := ytdlcookies.Args(pageURL)
	defer cleanup()
	if err != nil {
		return "", fmt.Errorf("yt-dlp: %w", err)
	}
	args = append(args, cookieArgs...)
	args = append(args, "--", pageURL)
	cmd := ytdlbin.CommandContext(ctx, args...)
	cmd.WaitDelay = 3 * time.Second
	stderr := cappedBuffer{limit: maxYTDLStderrBytes}
	cmd.Stderr = &stderr
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("yt-dlp: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("yt-dlp: %w", err)
	}
	stdout, readErr := io.ReadAll(io.LimitReader(stdoutPipe, maxYTDLDownloadBytes))
	_, _ = io.Copy(io.Discard, stdoutPipe)
	if err := cmd.Wait(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("yt-dlp: download %s: %w", pageURL, ctxErr)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("yt-dlp: %s", msg)
		}
		return "", fmt.Errorf("yt-dlp: %w", err)
	}
	if readErr != nil {
		return "", fmt.Errorf("reading yt-dlp output: %w", readErr)
	}

	file := downloadedFile(stdout)
	if file == "" {
		return "", fmt.Errorf("yt-dlp: no file downloaded for %s", pageURL)
	}
	return file, nil
}

// downloadedFile returns the file that the last path in out names. yt-dlp
// prints the path as a JSON string on its own line. The yt-dlp config of the
// user can add other lines, for example with --print or --exec.
func downloadedFile(out []byte) string {
	for _, line := range slices.Backward(bytes.Split(out, []byte("\n"))) {
		var path string
		if json.Unmarshal(line, &path) != nil {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// ytdlDurationSecs converts the yt-dlp duration field to whole seconds. A
// value that is NaN, negative or above the bound gives 0, which is unknown.
func ytdlDurationSecs(d float64) int {
	if !(d >= 0 && d <= playlist.MaxDurationSecs) {
		return 0
	}
	return int(d)
}

// maxItunesSecs is the largest duration that parseItunesDuration returns. It
// is the bound that parseEXTINF uses for an #EXTINF duration. It fits an int
// on every platform, and time.Duration(secs)*time.Second stays in range.
const maxItunesSecs = playlist.MaxDurationSecs

// parseItunesDuration parses an <itunes:duration> value into seconds.
// Accepts "HH:MM:SS", "MM:SS", or a plain seconds string (integer or float).
// Returns 0 for any invalid, negative, non-finite or out-of-range input.
func parseItunesDuration(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	// parseSec handles fractional seconds (e.g. "61.5" → 61). The range check
	// is false for NaN, so it rejects NaN as well as the infinities.
	parseSec := func(s string) (int, error) {
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || !(f >= 0 && f <= maxItunesSecs) {
			return 0, strconv.ErrRange
		}
		return int(f), nil
	}

	parts := strings.Split(s, ":")
	var result int64
	switch len(parts) {
	case 1:
		n, err := parseSec(parts[0])
		if err != nil {
			return 0
		}
		result = int64(n)
	case 2:
		m, err1 := strconv.Atoi(parts[0])
		sec, err2 := parseSec(parts[1])
		if err1 != nil || err2 != nil || m < 0 || m > maxItunesSecs {
			return 0
		}
		result = int64(m)*60 + int64(sec)
	case 3:
		h, err1 := strconv.Atoi(parts[0])
		m, err2 := strconv.Atoi(parts[1])
		sec, err3 := parseSec(parts[2])
		if err1 != nil || err2 != nil || err3 != nil || h < 0 || h > maxItunesSecs || m < 0 || m > maxItunesSecs {
			return 0
		}
		result = int64(h)*3600 + int64(m)*60 + int64(sec)
	default:
		return 0
	}
	if result > maxItunesSecs {
		return 0
	}
	return int(result)
}

// humanizeBasename converts a URL basename like "clr-podcast-467" into "clr podcast 467".
// A trailing known audio extension (e.g. "track.mp3") is dropped so it doesn't
// leak into the title; non-media suffixes (e.g. "3.5-remix") are left intact.
func humanizeBasename(s string) string {
	if playlist.IsAudioFile(s) {
		s = strings.TrimSuffix(s, filepath.Ext(s))
	}
	return strings.ReplaceAll(s, "-", " ")
}
