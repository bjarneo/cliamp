package resolve

import (
	"bufio"
	"io"
	"math"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/unicode"
	"golang.org/x/text/transform"

	"github.com/bjarneo/cliamp/playlist"
)

// m3uEntry holds a single parsed M3U entry with optional EXTINF metadata.
type m3uEntry struct {
	Path     string
	Title    string
	Duration int // seconds, -1 if unknown
}

// parseM3U reads an M3U stream and extracts entries with EXTINF metadata.
// Relative paths are resolved against baseDir (empty for remote M3U).
// Handles UTF-8 BOM, UTF-16, Windows-1252, \r\n line endings, missing #EXTM3U
// header, and bare entries without EXTINF lines.
// scannerInitBufSize and scannerMaxLineSize configure bufio.Scanners
// for parsing M3U playlists and yt-dlp JSON output.
const (
	scannerInitBufSize = 64 * 1024   // initial scanner buffer
	scannerMaxLineSize = 1024 * 1024 // max line length — handles large EXTINF/JSON metadata
)

func parseM3U(r io.Reader, baseDir string) ([]m3uEntry, error) {
	scanner := bufio.NewScanner(listReader(r))
	scanner.Buffer(make([]byte, 0, scannerInitBufSize), scannerMaxLineSize)
	var entries []m3uEntry
	var pending *m3uEntry // EXTINF parsed, waiting for path line

	for scanner.Scan() {
		line := scanner.Text()
		// Strip UTF-8 BOM if present (common in Windows-created M3U files).
		line = strings.TrimPrefix(line, "\xef\xbb\xbf")
		line = strings.TrimSpace(line)

		if line == "" {
			continue
		}

		// Skip the #EXTM3U header.
		if strings.HasPrefix(line, "#EXTM3U") {
			continue
		}

		// Parse #EXTINF:duration [key="value" ...],title
		if after, ok := strings.CutPrefix(line, "#EXTINF:"); ok {
			dur, title := parseEXTINF(decodeText(after))
			pending = &m3uEntry{Duration: dur, Title: title}
			continue
		}

		// Skip other comment/directive lines.
		if strings.HasPrefix(line, "#") {
			continue
		}

		// This is a path/URL line.
		path := line
		if baseDir != "" && !playlist.IsURL(path) {
			path = resolveM3UPath(baseDir, path)
		}

		if pending != nil {
			pending.Path = path
			entries = append(entries, *pending)
			pending = nil
		} else {
			entries = append(entries, m3uEntry{Path: path, Duration: -1})
		}
	}

	return entries, scanner.Err()
}

// listReader returns the text of a playlist file. A file that starts with a
// UTF-16 mark becomes UTF-8. A UTF-8 mark at the start is left out.
func listReader(r io.Reader) io.Reader {
	return transform.NewReader(r, unicode.BOMOverride(transform.Nop))
}

// decodeText returns s as UTF-8. Older Windows players write the code page of
// Windows, so text that is not valid UTF-8 is read as Windows-1252.
func decodeText(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	decoded, err := charmap.Windows1252.NewDecoder().String(s)
	if err != nil {
		return s
	}
	return decoded
}

// parseEXTINF splits the text after "#EXTINF:" into the duration in seconds
// (-1 if unknown) and the title. The title starts after the first comma
// outside quotes: IPTV and radio lists put attributes such as
// group-title="Jazz, Blues" between the two. Durations may have decimals.
func parseEXTINF(info string) (int, string) {
	split := -1
	inQuotes := false
	for i := 0; i < len(info); i++ {
		if info[i] == '"' {
			inQuotes = !inQuotes
		} else if info[i] == ',' && !inQuotes {
			split = i
			break
		}
	}
	if split < 0 && inQuotes {
		// Unclosed quote: fall back to the first comma.
		split = strings.IndexByte(info, ',')
	}
	if split < 0 {
		return -1, ""
	}
	dur := -1
	if fields := strings.Fields(info[:split]); len(fields) > 0 {
		if d, err := strconv.ParseFloat(fields[0], 64); err == nil && d >= -1 && d <= math.MaxInt32 {
			dur = int(d)
		}
	}
	return dur, strings.TrimSpace(info[split+1:])
}

// isAudioFileURL reports whether the path of rawURL ends in an audio
// extension. A list entry with such a URL and no length is a song of unknown
// length, not a live stream. The player still finds a station with such a URL
// by its ICY headers.
func isAudioFileURL(rawURL string) bool {
	if u, err := url.Parse(rawURL); err == nil {
		rawURL = u.Path
	}
	return playlist.IsAudioFile(rawURL)
}

// m3uEntryToTrackWithOptions converts a parsed M3U entry to a playlist.Track.
func m3uEntryToTrackWithOptions(e m3uEntry, allowLocalFS bool) playlist.Track {
	isURL := playlist.IsURL(e.Path)
	if !isURL {
		scheme := URIScheme(e.Path)
		isURL = scheme == "http" || scheme == "https"
	}
	duration := max(e.Duration, 0)
	realtime := isURL && e.Duration <= 0 && !isAudioFileURL(e.Path)
	stream := isURL || playlist.IsProviderURI(e.Path)

	var t playlist.Track
	switch {
	case e.Title != "":
		t = titledTrack(e.Path, e.Title, stream, allowLocalFS)
	case allowLocalFS:
		t = playlist.TrackFromPath(e.Path)
	default:
		t = remoteTrackFromPath(e.Path)
	}
	t.Title = decodeText(t.Title) // the title can come from the path
	t.Realtime = realtime
	t.DurationSecs = duration
	return t
}

// titledTrack returns the track of a playlist entry that has a title. Only a
// local list may name a file of this computer, and such a file keeps its tags.
func titledTrack(path, title string, stream, allowLocalFS bool) playlist.Track {
	if allowLocalFS && !stream && URIScheme(path) == "" {
		return playlist.TrackFromTitledFile(path, title)
	}
	return playlist.Track{Path: path, Title: title, Stream: stream}
}

// entriesToTracks converts parsed M3U entries to playlist tracks.
func entriesToTracks(entries []m3uEntry) []playlist.Track {
	return buildTracks(len(entries), func(i int) playlist.Track {
		return playlist.StableTrack(m3uEntryToTrackWithOptions(entries[i], true))
	})
}

// remoteM3UEntriesToTracks converts filtered remote M3U entries without local file reads.
func remoteM3UEntriesToTracks(entries []m3uEntry) []playlist.Track {
	return buildTracks(len(entries), func(i int) playlist.Track {
		return playlist.StableTrack(m3uEntryToTrackWithOptions(entries[i], false))
	})
}

// resolveLocalM3U opens a local .m3u/.m3u8 file, parses it with EXTINF
// metadata, and returns the resulting tracks. Relative paths in the M3U
// are resolved against the directory containing the M3U file.
func resolveLocalM3U(path string) ([]playlist.Track, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	entries, err := parseM3U(f, filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	return entriesToTracks(entries), nil
}

// resolveM3UPath resolves an entry of a local M3U or PLS file against the
// directory of that file. It returns the entry unchanged for URLs, provider
// URIs or empty paths. The text of the entry is the name of the file when such
// a file exists. Other players also write names in another form, so
// otherSpellings gives the names to try next. When no file exists, the text
// stands, in UTF-8.
func resolveM3UPath(baseDir, entry string) string {
	if entry == "" || playlist.IsURL(entry) || playlist.IsProviderURI(entry) {
		return entry
	}
	if path, ok := fileURIPath(entry); ok {
		if utf8.ValidString(path) || pathExists(path) {
			return path
		}
		return decodeText(path)
	}
	if URIScheme(entry) != "" && strings.Contains(entry, "://") {
		return entry
	}
	path := joinM3UPath(baseDir, entry)
	spellings := otherSpellings(entry)
	if len(spellings) == 0 || pathExists(path) {
		return path
	}
	for _, spelling := range spellings {
		if other := joinM3UPath(baseDir, spelling); pathExists(other) {
			return other
		}
	}
	return joinM3UPath(baseDir, decodeText(entry))
}

// otherSpellings returns the names that a list entry can mean when no file has
// the text of the entry as its name.
func otherSpellings(entry string) []string {
	spellings := []string{entry}
	add := func(change func(string) string) {
		for _, s := range spellings {
			if changed := change(s); changed != s {
				spellings = append(spellings, changed)
			}
		}
	}
	// VLC writes the files next to a list as relative URIs.
	add(func(s string) string {
		if decoded, err := url.PathUnescape(s); err == nil {
			return decoded
		}
		return s
	})
	add(decodeText)
	// Windows players write a backslash between folders. An absolute Windows
	// path names nothing on another system.
	if !isWindowsAbsolutePath(entry) {
		add(func(s string) string { return strings.ReplaceAll(s, `\`, "/") })
	}
	return spellings[1:]
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// joinM3UPath joins a list entry without a scheme to a base directory.
// It checks for explicit Windows or POSIX absolute paths via
// isWindowsAbsolutePath and isPOSIXAbsolutePath, falling back to filepath.IsAbs.
// If usesWindowsPathSemantics(baseDir) is true, it resolves the path with Windows
// filepath semantics (filepath.Join and filepath.FromSlash); otherwise, it uses
// POSIX semantics via pathpkg.Join.
func joinM3UPath(baseDir, entry string) string {
	if isWindowsAbsolutePath(entry) {
		return filepath.Clean(entry)
	}
	if isPOSIXAbsolutePath(entry) {
		return pathpkg.Clean(entry)
	}
	if filepath.IsAbs(entry) {
		return filepath.Clean(entry)
	}
	if usesWindowsPathSemantics(baseDir) {
		return filepath.Join(baseDir, filepath.FromSlash(entry))
	}
	return cleanLocalPath(baseDir+"/"+entry, pathpkg.Join(baseDir, entry))
}

// fileURIPath returns the local path of a file:// entry, the form VLC and
// other players write for tracks outside the playlist's folder. It decodes
// the path by hand: url.Parse would cut a file name at an unescaped # or ?.
func fileURIPath(entry string) (string, bool) {
	if URIScheme(entry) != "file" || !strings.HasPrefix(entry[len("file:"):], "//") {
		return "", false
	}
	rest := entry[len("file://"):]
	slash := strings.IndexByte(rest, '/')
	if slash < 0 {
		return "", false
	}
	if host := rest[:slash]; host != "" && !strings.EqualFold(host, "localhost") {
		return "", false
	}
	path, err := url.PathUnescape(rest[slash:])
	if err != nil {
		// A bare percent sign, as in "100% Pure.mp3", shows that the writer
		// did not encode the path.
		path = rest[slash:]
	}
	if hasWindowsDrivePrefix(path[1:]) {
		path = filepath.FromSlash(path[1:])
	}
	return path, true
}

func usesWindowsPathSemantics(base string) bool {
	return strings.Contains(base, `\`) || hasWindowsDrivePrefix(base)
}

func isPOSIXAbsolutePath(path string) bool {
	return strings.HasPrefix(path, "/")
}

func isWindowsAbsolutePath(path string) bool {
	return strings.HasPrefix(path, `\\`) || hasWindowsDrivePrefix(path)
}

func hasWindowsDrivePrefix(path string) bool {
	if len(path) < 2 || path[1] != ':' {
		return false
	}
	c := path[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
