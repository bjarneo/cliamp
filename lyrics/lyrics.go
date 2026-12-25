package lyrics

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bjarneo/cliamp/internal/httpclient"
)

// ErrNotFound is returned when no lyrics could be found from any source.
var ErrNotFound = errors.New("no lyrics found")

// Line represents a single timestamped lyrical line.
type Line struct {
	Start time.Duration
	Text  string
}

// httpClient is reused across all lyrics API calls.
var httpClient = httpclient.NewAPI(10 * time.Second)

// The base URLs of the LRCLIB and NetEase APIs. Tests point them at a local
// server.
var (
	lrclibBaseURL  = "https://lrclib.net"
	neteaseBaseURL = "https://music.163.com"
)

// sourceTimeout limits each Source that Lookup calls.
const sourceTimeout = 10 * time.Second

// maxResponseBody limits API responses to 2 MB.
const maxResponseBody = 2 << 20

type lrcResponse struct {
	ArtistName   string  `json:"artistName"`
	TrackName    string  `json:"trackName"`
	Duration     float64 `json:"duration"` // seconds
	Instrumental bool    `json:"instrumental"`
	SyncedLyrics string  `json:"syncedLyrics"`
	PlainLyrics  string  `json:"plainLyrics"`
}

func (r lrcResponse) length() time.Duration {
	return time.Duration(r.Duration * float64(time.Second))
}

type ncmSearchResponse struct {
	Result struct {
		Songs []ncmSong `json:"songs"`
	} `json:"result"`
}

type ncmSong struct {
	Id      int    `json:"id"`
	Name    string `json:"name"`
	Artists []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Duration float64 `json:"duration"` // milliseconds
}

func (s ncmSong) artist() string {
	names := make([]string, len(s.Artists))
	for i, a := range s.Artists {
		names[i] = a.Name
	}
	return strings.Join(names, ", ")
}

func (s ncmSong) length() time.Duration {
	return time.Duration(s.Duration * float64(time.Millisecond))
}

type ncmLyricResponse struct {
	Lrc struct {
		Lyric string `json:"lyric"`
	} `json:"lrc"`
}

// lrcTimeRegex matches one leading time tag, such as [00:12] or [00:12.34].
// Files also write [1:02.30], [00:12:34] and [00:12,34].
var lrcTimeRegex = regexp.MustCompile(`^\[(\d+):(\d{2})(?:[.:,](\d{1,3}))?\]`)

// lrcWordTimeRegex matches the time tag of a word inside a line, such as
// <00:12.60> or [00:12.60].
var lrcWordTimeRegex = regexp.MustCompile(`[<\[]\d+:\d{2}(?:[.:,]\d{1,3})?[>\]]`)

// lrcOffsetRegex matches the tag that moves all lines by milliseconds, such as
// [offset:+250].
var lrcOffsetRegex = regexp.MustCompile(`(?i)^\[offset:\s*([+-]?\d+)\s*\]$`)

// cleanQuery strips noise from a search query: bracketed text like "[Official Video]",
// parenthesized text like "(Lyric Video)", and common video/audio label suffixes.
//
// The label words are only stripped when they form a genuine trailing label
// (after a dash, or as an "official video/audio" / "lyric(s) video" phrase),
// never as a bare substring. Otherwise legitimate titles like "Videotape",
// "Audioslave", or "Video Games" would be erased.
var noiseRegex = regexp.MustCompile(`(?i)(?:` +
	`\[.*?\]` + // [Official Video]
	`|\(.*?\)` + // (Lyric Video)
	`|\s*-\s*(?:official|lyric|audio|video).*` + // - Official Video
	`|\s+official(?:\s+music)?\s+(?:video|audio).*` + // Official Music Video
	`|\s*\b(?:music\s+video|(?:official\s+)?m/?v)\s*$` + // Music Video / MV / M/V
	`|\s+lyrics?\s+video.*` + // Lyric Video / Lyrics Video
	`)`)

func cleanQuery(str string) string {
	s := noiseRegex.ReplaceAllString(str, "")
	return strings.TrimSpace(s)
}

// Source finds the lyrics of one track in one place, such as the API of the
// provider that owns the track. It returns ErrNotFound when it has none.
type Source func(ctx context.Context) ([]Line, error)

// Lookup returns the lyrics of a track. It tries the embedded lyrics first,
// then each source in order, then LRCLIB and NetEase with q. A source that
// fails is skipped. When no step finds lyrics, Lookup returns the last LRCLIB
// or NetEase error, so a network failure does not read as ErrNotFound. When
// both answer that they have none, it returns ErrNotFound.
func Lookup(ctx context.Context, embedded string, q Query, sources ...Source) ([]Line, error) {
	if lines := ParseEmbedded(embedded); len(lines) > 0 {
		return lines, nil
	}
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sourceCtx, cancel := context.WithTimeout(ctx, sourceTimeout)
		lines, err := source(sourceCtx)
		cancel()
		if err == nil && len(lines) > 0 {
			return lines, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return fetch(ctx, q)
}

// errInstrumental is returned when LRCLIB lists the track as one without words.
var errInstrumental = errors.New("instrumental track")

// fetch runs the searches for q on LRCLIB first, then on NetEase Cloud Music.
// After an error it does not ask the same service again. Without both names
// there is no search, because a title alone could find another song.
func fetch(ctx context.Context, q Query) ([]Line, error) {
	if q.Artist == "" || q.Title == "" {
		return nil, ErrNotFound
	}
	lastErr := ErrNotFound
	for _, source := range []func(context.Context, search) ([]Line, error){fetchLRCLIB, fetchNetEase} {
		for _, s := range q.searches() {
			lines, err := source(ctx, s)
			if err == nil && len(lines) > 0 {
				return lines, nil
			}
			if errors.Is(err, errInstrumental) {
				return nil, ErrNotFound
			}
			if err != nil && !errors.Is(err, ErrNotFound) {
				lastErr = err
				break
			}
		}
	}
	return nil, lastErr
}

// maxLRCFileSize limits how much of an .lrc file LRCFile reads.
const maxLRCFileSize = 1 << 20

// LRCFile returns a Source that reads the lyrics of the local audio file at
// audioPath from the .lrc file next to it with the same base name, such as
// song.lrc for song.mp3. The file may hold timestamped LRC lines or plain
// text. The Source returns ErrNotFound when there is no such file.
func LRCFile(audioPath string) Source {
	return func(context.Context) ([]Line, error) {
		base := strings.TrimSuffix(audioPath, filepath.Ext(audioPath))
		for _, ext := range []string{".lrc", ".LRC"} {
			data, err := readLRCFile(base + ext)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if lines := parseLRCText(string(data)); len(lines) > 0 {
				return lines, nil
			}
		}
		return nil, ErrNotFound
	}
}

// lrcIDTagRegex matches an LRC ID tag line such as [ar:Artist] or
// [offset:+250]. A time tag starts with a digit, so it does not match.
var lrcIDTagRegex = regexp.MustCompile(`^\[[A-Za-z#]+:[^\]]*\]$`)

// parseLRCText is ParseEmbedded for the text of an LRC file. In plain text it
// leaves out the ID tag lines, which ParseEmbedded would show.
func parseLRCText(data string) []Line {
	if lines := parseLRC(data); len(lines) > 0 {
		return lines
	}
	return ParseEmbedded(withoutIDTags(data))
}

// lineEndings replaces the line ends of Windows and of old Macs. iTunes also
// ends the lines of the lyrics in a tag with only "\r".
var lineEndings = strings.NewReplacer("\r\n", "\n", "\r", "\n")

// textLines returns the lines of data without their line ends.
func textLines(data string) iter.Seq[string] {
	return strings.SplitSeq(lineEndings.Replace(data), "\n")
}

// withoutIDTags drops the ID tag lines of an LRC file, which are not lyrics.
func withoutIDTags(data string) string {
	var b strings.Builder
	for line := range textLines(data) {
		if lrcIDTagRegex.MatchString(strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))) {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// readLRCFile reads up to maxLRCFileSize bytes of the regular file at path.
// Anything else at path, such as a directory or a FIFO, reads as missing.
// O_NONBLOCK keeps the open of a FIFO without a writer from blocking.
func readLRCFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fs.ErrNotExist
	}
	return io.ReadAll(io.LimitReader(f, maxLRCFileSize))
}

// ParseEmbedded converts lyrics read from local file tags into display lines.
// Timestamped LRC data remains synced; plain text is returned as scrollable
// lines at timestamp 0.
func ParseEmbedded(data string) []Line {
	data = strings.TrimSpace(data)
	if data == "" {
		return nil
	}
	lines := parseLRC(data)
	if len(lines) > 0 {
		return lines
	}
	for raw := range textLines(data) {
		lines = append(lines, Line{Start: 0, Text: strings.TrimSpace(raw)})
	}
	return lines
}

func fetchLRCLIB(ctx context.Context, s search) ([]Line, error) {
	searchURL := lrclibBaseURL + "/api/search?q=" + url.QueryEscape(s.text)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, searchURL, nil)
	if err != nil {
		return nil, err
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("lrclib: %s", resp.Status)
	}

	var results []lrcResponse
	if err := httpclient.ReadJSON(resp.Body, maxResponseBody, &results); err != nil {
		return nil, err
	}

	results = slices.DeleteFunc(results, func(r lrcResponse) bool {
		return !s.accepts(r.ArtistName, r.TrackName, r.length())
	})
	slices.SortStableFunc(results, func(a, b lrcResponse) int {
		return cmp.Compare(s.distance(a.length()), s.distance(b.length()))
	})

	// The results of the same length tell whether the track has words. When
	// it has none, the lyrics of another version are not its lyrics.
	var instrumental, words bool
	for _, r := range results {
		if s.near(r.length()) {
			instrumental = instrumental || r.Instrumental
			words = words || hasText(parseLRC(r.SyncedLyrics)) || strings.TrimSpace(r.PlainLyrics) != ""
		}
	}
	if instrumental && !words {
		return nil, errInstrumental
	}

	// Prefer synced lyrics that contain at least one timestamped line.
	for _, r := range results {
		if lines := parseLRC(r.SyncedLyrics); hasText(lines) {
			return lines, nil
		}
	}

	// Fall back to the first result with non-empty plain lyrics.
	for _, r := range results {
		if strings.TrimSpace(r.PlainLyrics) == "" {
			continue
		}
		var lines []Line
		for raw := range textLines(r.PlainLyrics) {
			lines = append(lines, Line{Start: 0, Text: strings.TrimSpace(raw)})
		}
		return lines, nil
	}

	return nil, ErrNotFound
}

// hasText reports whether 1 of the lines has text.
func hasText(lines []Line) bool {
	return slices.ContainsFunc(lines, func(l Line) bool { return l.Text != "" })
}

func fetchNetEase(ctx context.Context, s search) ([]Line, error) {
	data := url.Values{}
	data.Set("s", s.text)
	data.Set("type", "1")
	data.Set("limit", "10")

	// /api/search/get/web answers with an opaque encrypted result string;
	// /api/search/get returns result.songs, which ReadJSON can decode.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, neteaseBaseURL+"/api/search/get", strings.NewReader(data.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", neteaseBaseURL)

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("netease: %s", resp.Status)
	}

	var searchRes ncmSearchResponse
	if err := httpclient.ReadJSON(resp.Body, maxResponseBody, &searchRes); err != nil {
		// NetEase answers some searches with a result that is not a song
		// list, such as a string. That reply has no song for the query.
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	songs := slices.DeleteFunc(searchRes.Result.Songs, func(r ncmSong) bool {
		return !s.accepts(r.artist(), r.Name, r.length())
	})
	if len(songs) == 0 {
		return nil, ErrNotFound
	}
	// A song of the same length comes first. It can be a copy without lyrics,
	// so the best known song, which is the first one, is next.
	if i := slices.IndexFunc(songs, func(r ncmSong) bool { return s.near(r.length()) }); i > 0 {
		if lines, err := fetchNetEaseLyrics(ctx, songs[i].Id); !errors.Is(err, ErrNotFound) {
			return lines, err
		}
	}
	return fetchNetEaseLyrics(ctx, songs[0].Id)
}

func fetchNetEaseLyrics(ctx context.Context, songID int) ([]Line, error) {
	lyricURL := fmt.Sprintf("%s/api/song/lyric?id=%d&lv=1&kv=1&tv=-1", neteaseBaseURL, songID)

	lreq, err := http.NewRequestWithContext(ctx, http.MethodGet, lyricURL, nil)
	if err != nil {
		return nil, err
	}
	lresp, err := httpClient.Do(lreq)
	if err != nil {
		return nil, err
	}
	defer lresp.Body.Close()

	if lresp.StatusCode != 200 {
		return nil, fmt.Errorf("netease: %s", lresp.Status)
	}

	var lyricRes ncmLyricResponse
	if err := httpclient.ReadJSON(lresp.Body, maxResponseBody, &lyricRes); err != nil {
		return nil, err
	}

	if lyricRes.Lrc.Lyric == "" {
		return nil, ErrNotFound
	}

	lines := parseLRCText(lyricRes.Lrc.Lyric)
	if len(lines) == 0 {
		return nil, ErrNotFound
	}
	return lines, nil
}

// parseLRC converts standard LRC string blocks into a slice of timestamped Lines.
// A line can carry several time tags ("[00:12.00][00:45.00]Chorus"); it is
// shown at each of them, and the result is sorted by time. A positive offset
// tag shows all lines sooner, and a negative one shows them later.
func parseLRC(data string) []Line {
	var lines []Line
	var offset time.Duration
	for raw := range textLines(data) {
		rest := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
		if m := lrcOffsetRegex.FindStringSubmatch(rest); m != nil {
			if ms, err := strconv.ParseInt(m[1], 10, 32); err == nil {
				offset = time.Duration(ms) * time.Millisecond
			}
			continue
		}
		var starts []time.Duration
		for {
			matches := lrcTimeRegex.FindStringSubmatch(rest)
			if matches == nil {
				break
			}
			mins, _ := strconv.Atoi(matches[1])
			secs, _ := strconv.Atoi(matches[2])
			start := time.Duration(mins)*time.Minute + time.Duration(secs)*time.Second
			if frac := matches[3]; frac != "" {
				// tenths, hundredths or milliseconds
				n, _ := strconv.Atoi(frac)
				for range 3 - len(frac) {
					n *= 10
				}
				start += time.Duration(n) * time.Millisecond
			}
			starts = append(starts, start)
			rest = rest[len(matches[0]):]
		}
		text := strings.TrimSpace(rest)
		if len(starts) > 0 && lrcWordTimeRegex.MatchString(text) {
			// Tags between words can leave more than 1 space.
			text = strings.Join(strings.Fields(lrcWordTimeRegex.ReplaceAllString(text, "")), " ")
		}
		for _, start := range starts {
			lines = append(lines, Line{Start: start, Text: text})
		}
	}
	for i := range lines {
		lines[i].Start = max(0, lines[i].Start-offset)
	}
	slices.SortStableFunc(lines, func(a, b Line) int { return cmp.Compare(a.Start, b.Start) })
	return lines
}
