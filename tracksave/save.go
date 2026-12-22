// Package tracksave persists downloaded tracks in the user's music directory.
package tracksave

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/resolve"
)

const (
	maxSaveCollisionAttempts = 1000

	// Most file systems hold 255 bytes in a file name.
	maxArtistBytes = 60
	maxTitleBytes  = 150
)

// Directory resolves the configured directory, falling back to ~/Music/cliamp.
// It expands a leading ~ to the home directory of the user.
func Directory(directory string) (string, error) {
	if directory == "" {
		directory = "~/Music/cliamp"
	}
	if rest, ok := strings.CutPrefix(directory, "~"); ok && (rest == "" || os.IsPathSeparator(rest[0])) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		directory = filepath.Join(home, rest)
	}
	if !filepath.IsAbs(directory) {
		return "", fmt.Errorf("the download directory %q must be an absolute path or start with ~/", directory)
	}
	return filepath.Clean(directory), nil
}

// SaveTo downloads or copies a track to the configured directory. A cancel of
// ctx stops a yt-dlp download.
func SaveTo(ctx context.Context, track playlist.Track, directory string) (string, error) {
	saveDir, err := Directory(directory)
	if err != nil {
		return "", err
	}
	saveDir = filepath.Clean(saveDir)
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		return "", err
	}
	if NeedsDownload(track) {
		return download(ctx, track.Path, saveDir)
	}
	resolvedSource, srcInfo, ok := insideTempDir(track.Path)
	if track.Stream || !ok {
		return "", fmt.Errorf("only yt-dlp tracks, such as YouTube, can be saved")
	}

	title := cleanNamePart(track.Title, maxTitleBytes)
	if title == "" {
		base := filepath.Base(resolvedSource)
		title = cleanNamePart(strings.TrimSuffix(base, filepath.Ext(base)), maxTitleBytes)
	}
	artist := cleanNamePart(track.Artist, maxArtistBytes)
	name := title
	if artist != "" {
		if name != "" {
			name = artist + " - " + name
		} else {
			name = artist
		}
	}
	if name == "" || name == "." || name == ".." {
		name = "track"
	}
	return saveAs(saveDir, name, cleanExt(filepath.Ext(resolvedSource)), func(destination string) error {
		err := copyFileExclusive(resolvedSource, destination)
		if errors.Is(err, os.ErrExist) {
			if dstInfo, statErr := os.Stat(destination); statErr == nil && os.SameFile(srcInfo, dstInfo) {
				return fmt.Errorf("source and destination are the same file")
			}
		}
		return err
	})
}

// download saves pageURL with yt-dlp. Each download gets its own folder in
// saveDir. Two downloads then never write to one file, and a download that
// fails leaves no file behind.
func download(ctx context.Context, pageURL, saveDir string) (string, error) {
	dir, err := os.MkdirTemp(saveDir, ".cliamp-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	file, err := resolve.DownloadYTDLContext(ctx, pageURL, dir)
	if err != nil {
		return "", err
	}
	saved, moved, err := moveFile(file, saveDir)
	if err != nil || !moved {
		return saved, err
	}
	// The yt-dlp config of the user can ask for more files, such as a cover.
	others, _ := os.ReadDir(dir)
	for _, other := range others {
		_, _, _ = moveFile(filepath.Join(dir, other.Name()), saveDir)
	}
	return saved, nil
}

// saveAs passes a path in saveDir to put, which creates the file and fails
// with os.ErrExist for a taken name. saveAs then adds a number to the name. It
// returns the path that put accepts.
func saveAs(saveDir, name, ext string, put func(destination string) error) (string, error) {
	for attempt := 0; attempt <= maxSaveCollisionAttempts; attempt++ {
		candidateName := name + ext
		if attempt > 0 {
			candidateName = fmt.Sprintf("%s (%d)%s", name, attempt, ext)
		}
		destination := filepath.Join(saveDir, candidateName)
		if filepath.Dir(destination) != saveDir {
			return "", fmt.Errorf("invalid destination filename")
		}
		err := put(destination)
		if err == nil {
			return destination, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("destination file already exists")
}

// NeedsDownload reports whether SaveTo downloads track with yt-dlp, which can
// take minutes. SaveTo copies every other track that it can save.
func NeedsDownload(track playlist.Track) bool {
	return playlist.IsYouTubeURL(track.Path) || playlist.IsYTDL(track.Path)
}

// cleanNamePart removes the characters that a file name cannot hold and cuts s
// at limit bytes.
func cleanNamePart(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return -1
		}
		if strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) > limit {
		// ToValidUTF8 drops the character that the cut breaks.
		s = strings.TrimSpace(strings.ToValidUTF8(s[:limit], ""))
	}
	return s
}

func cleanExt(ext string) string {
	ext = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return -1
		}
		return r
	}, ext)
	if ext == "." {
		return ""
	}
	return ext
}

// copyFileExclusive copies src into a new file at dst without overwriting an
// existing file or following a symlink.
func copyFileExclusive(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}

	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	return nil
}

// moveFile moves src into saveDir and returns its new path. When saveDir holds
// the same file already, moveFile returns the path of that file and moves
// nothing.
func moveFile(src, saveDir string) (path string, moved bool, err error) {
	base := filepath.Base(src)
	ext := filepath.Ext(base)
	path, err = saveAs(saveDir, strings.TrimSuffix(base, ext), ext, func(destination string) error {
		// os.Rename replaces a file, so an empty file reserves the name.
		out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) && sameContent(src, destination) {
			return nil
		}
		if err != nil {
			return err
		}
		_ = out.Close()
		if err := os.Rename(src, destination); err != nil {
			_ = os.Remove(destination)
			return err
		}
		moved = true
		return nil
	})
	return path, moved, err
}

// sameContent reports whether b is a regular file with the bytes of a.
func sameContent(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	if errA != nil || errB != nil || !infoB.Mode().IsRegular() || infoA.Size() != infoB.Size() {
		return false
	}
	sumA, errA := fileSum(a)
	sumB, errB := fileSum(b)
	return errA == nil && errB == nil && bytes.Equal(sumA, sumB)
}

func fileSum(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

func insideTempDir(path string) (string, os.FileInfo, bool) {
	tempDir, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return "", nil, false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", nil, false
	}
	relative, err := filepath.Rel(tempDir, resolved)
	if err != nil || relative == "." || relative == ".." ||
		strings.HasPrefix(relative, ".."+string(filepath.Separator)) ||
		filepath.IsAbs(relative) {
		return "", nil, false
	}
	return resolved, info, true
}
