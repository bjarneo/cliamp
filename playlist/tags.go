package playlist

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dhowden/tag"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/internal/tags"
)

const (
	albumArtCacheDir      = "album-art"
	albumArtCacheMaxBytes = 100 << 20
)

var supportedPictureExts = map[string]bool{
	"jpg":  true,
	"jpeg": true,
	"png":  true,
	"gif":  true,
	"webp": true,
	"bmp":  true,
	"tiff": true,
}

// RefreshEmbeddedMetadata returns track with embedded local-file lyrics and
// album art populated from its current Path. Existing non-embedded fields are
// preserved so saved playlist metadata and provider fields remain stable.
func RefreshEmbeddedMetadata(track Track) Track {
	if track.Path == "" || track.Stream || IsURL(track.Path) || strings.HasPrefix(track.Path, "ssh://") {
		return track
	}

	fresh, ok := readTagsWithOptions(track.Path, true)
	if !ok {
		return track
	}
	track.EmbeddedLyrics = fresh.EmbeddedLyrics
	track.AlbumArtURL = fresh.AlbumArtURL
	return track
}

// readTags reads embedded metadata (ID3v2, Vorbis comments, MP4 atoms, WAV
// INFO lists) from a local audio file and returns a Track. The name of the file
// gives the title when tag reading fails or the tags contain no title.
func readTags(path string) Track {
	t, _ := readTagsWithOptions(path, false)
	if t.Title != "" {
		return t
	}
	named := TrackFromFilename(path)
	if t.Artist == "" {
		t.Artist, t.Title = named.Artist, named.Title
	} else {
		t.Title = strings.TrimPrefix(named.DisplayName(), t.Artist+" - ")
	}
	if t.TrackNumber == 0 {
		t.TrackNumber = named.TrackNumber
	}
	return t
}

// TrackFromTitledFile creates a Track for a local file that a playlist file
// lists with a title. The tags of the file win, and title is for a file that
// has no title tag.
func TrackFromTitledFile(path, title string) Track {
	t, _ := readTagsWithOptions(path, false)
	if t.Title == "" {
		t.Title = strings.TrimPrefix(title, t.Artist+" - ")
	}
	return t
}

// readTagsWithOptions reads the tags of the file at path. The title is empty
// when the file has no title tag. It returns false when the file does not open.
// It does not open a pipe or a device, because the read could wait for data
// without end.
func readTagsWithOptions(path string, cacheArt bool) (Track, bool) {
	t := Track{Path: path}
	info, err := os.Stat(path)
	if err != nil || info.Mode()&(os.ModeNamedPipe|os.ModeDevice|os.ModeSocket) != 0 {
		return t, false
	}
	if cached, ok := tagCacheGet(path, info, cacheArt); ok {
		return cached, true
	}
	f, err := os.Open(path)
	if err != nil {
		return t, false
	}
	defer f.Close()

	m, err := tags.Read(f, cacheArt)
	if err != nil || m == nil {
		if wav, ok := readWAVInfo(f, path); ok {
			tagCachePut(path, info, cacheArt, wav)
			return wav, true
		}
		return t, true
	}

	t.EmbeddedLyrics = sanitizeTag(strings.TrimSpace(m.Lyrics()))
	if cacheArt {
		t.AlbumArtURL = cacheAlbumArt(m.Picture())
	}

	t.Title = strings.TrimSpace(m.Title())
	t.Artist = strings.TrimSpace(m.Artist())
	t.Album = strings.TrimSpace(m.Album())
	t.Genre = strings.TrimSpace(m.Genre())
	sanitizeNames(&t)
	t.Year = m.Year()
	trackNum, _ := m.Track()
	t.TrackNumber = trackNum
	if disc, _ := m.Disc(); disc > 1 {
		t.DiscNumber = disc
	}
	tagCachePut(path, info, cacheArt, t)
	return t, true
}

// runAlbumArtCleanup evicts old cache files after a write. Tests can replace it.
var runAlbumArtCleanup = cleanupAlbumArtCache

// CacheAlbumArt keeps the cover image data of a provider in the album art
// cache, as cliamp does for the cover of a local file. It returns the file URL
// of the image, or "" when data is not an image.
func CacheAlbumArt(data []byte) string {
	mimeType := http.DetectContentType(data)
	if !strings.HasPrefix(mimeType, "image/") {
		return ""
	}
	return cacheAlbumArt(&tag.Picture{MIMEType: mimeType, Data: data})
}

func cacheAlbumArt(picture *tag.Picture) string {
	if picture == nil || len(picture.Data) == 0 {
		return ""
	}
	dir, err := appdir.DataDir()
	if err != nil {
		return ""
	}
	artDir := filepath.Join(dir, albumArtCacheDir)
	if err := os.MkdirAll(artDir, 0o700); err != nil {
		return ""
	}

	sum := sha256.Sum256(picture.Data)
	ext := normalizedPictureExt(picture)
	path := filepath.Join(artDir, hex.EncodeToString(sum[:])+"."+ext)
	if _, err := os.Stat(path); err == nil {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
		return FileURL(path)
	}
	if err := fileutil.WriteFileAtomicInExistingDir(path, picture.Data, 0o600); err != nil {
		return ""
	}
	runAlbumArtCleanup(artDir, albumArtCacheMaxBytes, path)
	return FileURL(path)
}

func normalizedPictureExt(picture *tag.Picture) string {
	ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(picture.Ext), "."))
	if ext == "jpeg" {
		return "jpg"
	}
	if supportedPictureExts[ext] {
		return ext
	}
	switch strings.ToLower(strings.TrimSpace(picture.MIMEType)) {
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/png":
		return "png"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	case "image/bmp":
		return "bmp"
	case "image/tiff":
		return "tiff"
	default:
		return "jpg"
	}
}

func cleanupAlbumArtCache(dir string, maxBytes int64, keepPath string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	type cachedFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	files := make([]cachedFile, 0, len(entries))
	var total int64
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		size := info.Size()
		total += size
		files = append(files, cachedFile{path: path, size: size, modTime: info.ModTime()})
	}
	if total <= maxBytes {
		return
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.Before(files[j].modTime)
	})
	for _, file := range files {
		if total <= maxBytes {
			return
		}
		if file.path == keepPath {
			continue
		}
		if err := os.Remove(file.path); err == nil {
			total -= file.size
		}
	}
}

// FileURL returns the absolute and escaped file:// URL of path.
func FileURL(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	slashed := filepath.ToSlash(abs)
	// Windows drive-letter paths (C:/...) have no leading slash; prepend one so
	// url.URL renders the RFC 8089 form file:///C:/... instead of file://C:/...
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	u := url.URL{Scheme: "file", Path: slashed}
	return u.String()
}

// TrackFromFilename creates a Track by parsing "Artist - Title" from the
// filename, or using the bare filename as the title. The filename can start
// with a track number, as in "01 - Artist - Title".
func TrackFromFilename(path string) Track {
	base := filepath.Base(path)
	name := sanitizeTag(strings.TrimSuffix(base, filepath.Ext(base)))
	t := Track{Path: path}
	if first, rest, ok := strings.Cut(name, " - "); ok && isTrackNumber(first) && strings.TrimSpace(rest) != "" {
		t.TrackNumber, _ = strconv.Atoi(first)
		name = strings.TrimSpace(rest)
	}
	t.Title = name
	if artist, title, ok := strings.Cut(name, " - "); ok {
		t.Artist, t.Title = strings.TrimSpace(artist), strings.TrimSpace(title)
	}
	return t
}

// isTrackNumber reports whether the first part of a filename is a track number.
// A number of 3 digits needs a leading zero, because 112 and 311 are artists.
func isTrackNumber(s string) bool {
	digits := strings.Trim(s, "0123456789") == ""
	return digits && (len(s) == 1 || len(s) == 2 || len(s) == 3 && s[0] == '0')
}
