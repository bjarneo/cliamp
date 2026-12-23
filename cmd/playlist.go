// Package cmd implements CLI subcommands for cliamp.
package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/favorites"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/audioinfo"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/internal/sshurl"
	"github.com/bjarneo/cliamp/internal/termtext"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/resolve"
)

var (
	probeTimeout           = 15 * time.Second
	playlistFieldSanitizer = strings.NewReplacer("\r", "", "\n", "")
)

// PlaylistList prints all playlists with their track counts.
func PlaylistList() error {
	prov, err := newProvider()
	if err != nil {
		return err
	}

	lists, err := prov.Playlists()
	if err != nil {
		return fmt.Errorf("listing playlists: %w", err)
	}
	if len(lists) == 0 {
		fmt.Println("No playlists found.")
		return nil
	}

	maxName := 0
	for i, pl := range lists {
		lists[i].Name = termtext.Clean(pl.Name)
		maxName = max(maxName, len(lists[i].Name))
	}
	for _, pl := range lists {
		fmt.Printf("  %-*s  %s\n", maxName, pl.Name, countTracks(pl.TrackCount))
	}
	return nil
}

// PlaylistCreate creates a new playlist. dirs are referenced as [[dir]] sources
// (scanned at load time) instead of expanding their files; paths are expanded
// into explicit [[track]] entries. If sshHost is non-empty, paths are walked
// remotely via SSH and cannot be combined with dirs.
func PlaylistCreate(name string, paths []string, sshHost string, dirs []string) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}

	if prov.Exists(name) {
		return fmt.Errorf("playlist %q already exists (use `add` to append)", name)
	}
	if sshHost != "" && len(dirs) > 0 {
		return usageErrorf("--dir cannot be combined with --ssh (SSH playlists do not support directory sources)")
	}
	dirs, err = playlistDirs(dirs)
	if err != nil {
		return err
	}
	if len(paths) == 0 && sshHost == "" && len(dirs) == 0 {
		if _, err := prov.CreatePlaylist(context.Background(), name); err != nil {
			return fmt.Errorf("creating playlist: %w", err)
		}
		fmt.Printf("Created empty playlist %q.\n", name)
		return nil
	}

	// Directories-only creation needs no audio collection.
	if len(paths) == 0 && sshHost == "" {
		if err := prov.CreateDirPlaylist(name, dirs); err != nil {
			return fmt.Errorf("creating playlist: %w", err)
		}
		if len(dirs) == 1 {
			fmt.Printf("Created playlist %q referencing directory %s.\n", name, termtext.Clean(dirs[0]))
		} else {
			fmt.Printf("Created playlist %q referencing %d directories.\n", name, len(dirs))
		}
		return nil
	}

	// Collect explicit audio paths before any mutation, so a failure (no audio
	// found, invalid directory) leaves no partially-created playlist behind.
	var audioPaths []string
	if sshHost != "" {
		remotePaths, err := sshFindAudio(sshHost, paths)
		if err != nil {
			return err
		}
		audioPaths = playableOverSSH(remotePaths)
	} else {
		collected, err := collectLocalAudio(paths)
		if err != nil {
			return err
		}
		audioPaths = collected
	}

	if len(audioPaths) == 0 {
		return fmt.Errorf("no audio files found in %s", strings.Join(paths, ", "))
	}

	tracks := make([]playlist.Track, len(audioPaths))
	for i, ap := range audioPaths {
		if sshHost != "" {
			tracks[i] = playlist.TrackFromFilename(ap)
			trackURL, err := buildSSHURL(sshHost, ap)
			if err != nil {
				return fmt.Errorf("building ssh url for %q: %w", ap, err)
			}
			tracks[i].Path = trackURL
		} else {
			tracks[i] = playlist.TrackFromPath(ap)
		}
	}

	albumAwareSort(tracks)
	if len(dirs) > 0 {
		if err := prov.CreateDirPlaylist(name, dirs); err != nil {
			return fmt.Errorf("creating playlist: %w", err)
		}
	}
	added, skipped, err := prov.AddTracks(name, tracks)
	if err != nil {
		return fmt.Errorf("writing playlist: %w", err)
	}

	if len(dirs) > 0 {
		if skipped > 0 {
			fmt.Printf("Created playlist %q with %d director%s and %d explicit track%s (%d duplicate%s skipped).\n", name, len(dirs), plural(len(dirs)), added, pluralS(added), skipped, pluralS(skipped))
		} else {
			fmt.Printf("Created playlist %q with %d director%s and %d explicit track%s.\n", name, len(dirs), plural(len(dirs)), added, pluralS(added))
		}
		return nil
	}
	if skipped > 0 {
		fmt.Printf("Created playlist %q with %d track%s (%d duplicate%s skipped).\n", name, added, pluralS(added), skipped, pluralS(skipped))
	} else {
		fmt.Printf("Created playlist %q with %d track%s.\n", name, added, pluralS(added))
	}
	return nil
}

// PlaylistAdd appends tracks from the given paths and/or directory sources to
// an existing playlist.
func PlaylistAdd(name string, paths []string, dirs []string) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}

	if !prov.Exists(name) {
		return fmt.Errorf("playlist %q not found", name)
	}
	if len(paths) == 0 && len(dirs) == 0 {
		return usageErrorf("no files or directories given")
	}

	// Resolve explicit audio paths before mutating anything.
	var audioPaths []string
	if len(paths) > 0 {
		var err error
		audioPaths, err = collectLocalAudio(paths)
		if err != nil {
			return err
		}
		if len(audioPaths) == 0 {
			return fmt.Errorf("no audio files found in %s", strings.Join(paths, ", "))
		}
	}

	// Validate and persist all directory sources in one atomic step.
	dirs, err = playlistDirs(dirs)
	if err != nil {
		return err
	}
	addedDirs, err := prov.AddDirSources(name, dirs)
	if err != nil {
		return fmt.Errorf("adding directory sources: %w", err)
	}

	if len(audioPaths) == 0 {
		if len(addedDirs) == 0 {
			fmt.Printf("No new directories added to %q (already present).\n", name)
		} else if len(addedDirs) == 1 {
			fmt.Printf("Added directory %q to %q.\n", addedDirs[0], name)
		} else {
			fmt.Printf("Added %d directories to %q.\n", len(addedDirs), name)
		}
		return nil
	}

	tracks := make([]playlist.Track, len(audioPaths))
	for i, ap := range audioPaths {
		tracks[i] = playlist.TrackFromPath(ap)
	}

	albumAwareSort(tracks)
	added, skipped, err := prov.AddTracks(name, tracks)
	if err != nil {
		return fmt.Errorf("adding tracks: %w", err)
	}

	if len(addedDirs) > 0 {
		fmt.Printf("Added %d director%s and %s to %q.\n", len(addedDirs), plural(len(addedDirs)), countTracks(added), name)
	} else if skipped > 0 {
		fmt.Printf("Added %s to %q (%d duplicate%s skipped).\n", countTracks(added), name, skipped, pluralS(skipped))
	} else {
		fmt.Printf("Added %s to %q.\n", countTracks(added), name)
	}
	return nil
}

// PlaylistDirs lists the directory sources referenced by a playlist.
func PlaylistDirs(name string) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}
	dirs, err := prov.DirSources(name)
	if err != nil {
		return fmt.Errorf("loading playlist %q: %w", name, err)
	}
	if len(dirs) == 0 {
		fmt.Printf("Playlist %q has no directory sources.\n", name)
		return nil
	}
	fmt.Printf("Directory sources for %q:\n", name)
	for i, src := range dirs {
		mode := "recursive"
		if !src.Recursive {
			mode = "non-recursive"
		}
		fmt.Printf("  %d. %s (%s)\n", i+1, termtext.Clean(src.Path), mode)
	}
	return nil
}

func plural(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}

func pluralS(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func countTracks(n int) string { return fmt.Sprintf("%d track%s", n, pluralS(n)) }

// checkIndex returns an error when index is no track number of a playlist
// with length tracks. The numbers of the CLI count from 1.
func checkIndex(name string, index, length int) error {
	if index < 1 {
		return usageErrorf("invalid --index %d: give a number from 1", index)
	}
	if index > length {
		return fmt.Errorf("track %d is out of range: %q has %s", index, name, countTracks(length))
	}
	return nil
}

// PlaylistShow displays the tracks in a playlist. If jsonOutput is true,
// the track list is printed as a JSON array to stdout.
func PlaylistShow(name string, jsonOutput bool) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}

	tracks, err := prov.Tracks(name)
	if err != nil {
		return fmt.Errorf("playlist %q not found", name)
	}
	if len(tracks) == 0 {
		if jsonOutput {
			fmt.Println("[]")
		} else {
			fmt.Printf("Playlist %q is empty.\n", name)
		}
		return nil
	}

	if jsonOutput {
		type jsonTrack struct {
			Path         string `json:"path"`
			Title        string `json:"title"`
			Artist       string `json:"artist,omitempty"`
			Album        string `json:"album,omitempty"`
			Genre        string `json:"genre,omitempty"`
			Year         int    `json:"year,omitempty"`
			TrackNumber  int    `json:"track_number,omitempty"`
			DiscNumber   int    `json:"disc_number,omitempty"`
			DurationSecs int    `json:"duration_secs,omitempty"`
			AlbumArtURL  string `json:"album_art_url,omitempty"`
			Bookmark     bool   `json:"bookmark,omitempty"`
		}
		out := make([]jsonTrack, len(tracks))
		for i, t := range tracks {
			out[i] = jsonTrack{
				Path:         t.Path,
				Title:        t.Title,
				Artist:       t.Artist,
				Album:        t.Album,
				Genre:        t.Genre,
				Year:         t.Year,
				TrackNumber:  t.TrackNumber,
				DiscNumber:   t.DiscNumber,
				DurationSecs: t.KnownDurationSecs(),
				AlbumArtURL:  t.AlbumArtURL,
				Bookmark:     t.Bookmark,
			}
		}
		return termtext.PrintJSON(os.Stdout, out)
	}

	fmt.Printf("Playlist: %s (%s)\n\n", termtext.Clean(name), countTracks(len(tracks)))
	for i, t := range tracks {
		display := t.Title
		if t.Artist != "" {
			display = t.Artist + " - " + t.Title
		}
		fmt.Printf("  %3d. %s\n", i+1, termtext.Clean(display))
	}
	return nil
}

// PlaylistRemove removes a track by index from the named playlist.
// The index is 1-based for the user, converted to 0-based internally.
func PlaylistRemove(name string, index int) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}

	err = prov.RemoveTrack(name, index-1)
	if outside, ok := errors.AsType[*playlist.IndexError](err); ok {
		return checkIndex(name, index, outside.Length)
	}
	if err != nil {
		return fmt.Errorf("removing track %d from %q: %w", index, name, err)
	}

	fmt.Printf("Removed track %d from %q.\n", index, name)
	return nil
}

// PlaylistDelete deletes an entire playlist.
func PlaylistDelete(name string) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}

	if err := prov.DeletePlaylist(name); err != nil {
		return fmt.Errorf("deleting playlist %q: %w", name, err)
	}

	fmt.Printf("Deleted playlist %q.\n", name)
	return nil
}

// PlaylistRename renames a local playlist.
func PlaylistRename(oldName, newName string) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}
	if err := prov.RenamePlaylist(oldName, newName); err != nil {
		return fmt.Errorf("renaming playlist %q to %q: %w", oldName, newName, err)
	}
	fmt.Printf("Renamed playlist %q to %q.\n", oldName, newName)
	return nil
}

// PlaylistCopy duplicates a playlist or saves the current rows as a snapshot.
func PlaylistCopy(source, name string, snapshot bool) error {
	p, err := newProvider()
	if err != nil {
		return err
	}
	if err := p.CopyPlaylist(source, name, snapshot); err != nil {
		return fmt.Errorf("copy playlist: %w", err)
	}
	fmt.Printf("Copied %q to %q.\n", source, name)
	return nil
}

// PlaylistDedupe removes duplicate tracks by exact path, keeping first wins.
func PlaylistDedupe(name string) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}
	var removed []string
	err = prov.UpdatePlaylist(name, func(tracks []playlist.Track) ([]playlist.Track, error) {
		seen := make(map[string]struct{}, len(tracks))
		kept := tracks[:0]
		for _, t := range tracks {
			if _, ok := seen[t.Path]; ok {
				removed = append(removed, t.Path)
				continue
			}
			seen[t.Path] = struct{}{}
			kept = append(kept, t)
		}
		if len(removed) == 0 {
			return nil, playlist.ErrPlaylistUnchanged
		}
		return kept, nil
	})
	if err != nil {
		return fmt.Errorf("deduplicating playlist %q: %w", name, err)
	}
	if len(removed) == 0 {
		fmt.Printf("No duplicates found in %q.\n", name)
		return nil
	}
	for _, path := range removed {
		fmt.Printf("  removed duplicate: %s\n", termtext.Clean(path))
	}
	fmt.Printf("Removed %d duplicate track%s from %q.\n", len(removed), pluralS(len(removed)), name)
	return nil
}

// PlaylistSort sorts a playlist in place by one of the supported metadata keys.
func PlaylistSort(name, by string) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}
	var sortErr error
	err = prov.UpdatePlaylist(name, func(tracks []playlist.Track) ([]playlist.Track, error) {
		sortErr = sortTracks(tracks, by)
		return tracks, sortErr
	})
	if sortErr != nil {
		return sortErr
	}
	if err != nil {
		return fmt.Errorf("sorting playlist %q: %w", name, err)
	}
	fmt.Printf("Sorted %q by %s.\n", name, normalizeSortKey(by))
	if dirs, _ := prov.DirSources(name); len(dirs) > 0 {
		fmt.Println("Note: directory-sourced tracks reload in directory scan order on the next load.")
	}
	return nil
}

// PlaylistDoctor reports missing local files and optionally prunes them.
// fix prunes only playlist files. It reports a missing favorite and keeps
// it, because Favorites is a virtual playlist. It also keeps a file whose
// folder is missing or empty, because its drive can come back.
func PlaylistDoctor(name string, fix bool) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}
	names := []string{name}
	if name == "" {
		lists, err := prov.Playlists()
		if err != nil {
			return fmt.Errorf("listing playlists: %w", err)
		}
		names = names[:0]
		for _, pl := range lists {
			if pl.Name != history.PlaylistName {
				names = append(names, pl.Name)
			}
		}
	}

	totalMissing, totalUnavailable := 0, 0
	for _, plName := range names {
		label := termtext.Clean(plName)
		if plName != favorites.PlaylistName && plName != history.PlaylistName {
			dirs, err := prov.DirSources(plName)
			if err != nil {
				if name != "" {
					return fmt.Errorf("check playlist %q: %w", plName, err)
				}
				fmt.Printf("  [%s] %s\n", label, termtext.Clean(err.Error()))
				totalMissing++
				continue
			}
			for _, dir := range dirs {
				if info, err := os.Stat(local.ExpandPath(dir.Path)); err != nil || !info.IsDir() {
					fmt.Printf("  [%s] unavailable directory: %s\n", label, termtext.Clean(dir.Path))
					totalMissing++
				}
			}
		}
		tracks, err := prov.Tracks(plName)
		if err != nil {
			return fmt.Errorf("loading playlist %q: %w", plName, err)
		}
		missing, unavailable := 0, 0
		gone := make(map[string]bool)
		for _, t := range tracks {
			if !missingLocalFile(t) {
				continue
			}
			totalMissing++
			path := termtext.Clean(t.Path)
			switch {
			case !filepath.IsAbs(t.Path):
				fmt.Printf("  [%s] kept unresolved relative path: %s\n", label, path)
			case unavailableFile(t.Path):
				unavailable++
				fmt.Printf("  [%s] kept unavailable file: %s\n", label, path)
			default:
				missing++
				gone[t.Path] = true
				fmt.Printf("  [%s] missing: %s\n", label, path)
			}
		}
		if fix && missing+unavailable > 0 && plName == favorites.PlaylistName {
			fmt.Println("Kept the missing favorites. To remove one, press f on it in the player or run cliamp playlist favorite Favorites --index N.")
			continue
		}
		totalUnavailable += unavailable
		if fix && missing > 0 {
			// Prune only the tracks from the check above. A check of the files can
			// be slow, so it must not hold the playlist lock.
			err := prov.UpdatePlaylist(plName, func(tracks []playlist.Track) ([]playlist.Track, error) {
				kept := slices.DeleteFunc(tracks, func(t playlist.Track) bool { return gone[t.Path] })
				missing = len(tracks) - len(kept)
				if missing == 0 {
					return nil, playlist.ErrPlaylistUnchanged
				}
				return kept, nil
			})
			if err != nil {
				return fmt.Errorf("saving playlist %q: %w", plName, err)
			}
			fmt.Printf("Pruned %d missing track%s from %q.\n", missing, pluralS(missing), plName)
		}
	}
	if fix && totalUnavailable > 0 {
		files := "1 unavailable file. Its folder is"
		if totalUnavailable > 1 {
			files = fmt.Sprintf("%d unavailable files. Their folders are", totalUnavailable)
		}
		fmt.Printf("Kept %s missing or empty, as on a disconnected drive. To remove one, run cliamp playlist remove \"Name\" --index N.\n", files)
	}
	if totalMissing == 0 {
		fmt.Println("No missing local files found.")
	}
	return nil
}

// PlaylistExport writes a playlist as M3U or PLS.
func PlaylistExport(name, format, output string) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}
	tracks, err := prov.Tracks(name)
	if err != nil {
		return fmt.Errorf("loading playlist %q: %w", name, err)
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "m3u"
	}
	switch format {
	case "m3u", "m3u8", "pls":
	default:
		return usageErrorf("unsupported export format %q (use m3u or pls)", format)
	}

	var out bytes.Buffer
	if format == "pls" {
		err = writePLS(&out, tracks)
	} else {
		err = writeM3U(&out, tracks)
	}
	if err == nil && output == "" {
		_, err = os.Stdout.Write(out.Bytes())
	}
	if err != nil {
		return fmt.Errorf("writing playlist: %w", err)
	}
	if output == "" {
		return nil
	}
	if err := writeExport(output, out.Bytes()); err != nil {
		return fmt.Errorf("writing %q: %w", output, err)
	}
	fmt.Printf("Exported %q to %s.\n", name, termtext.Clean(output))
	return nil
}

// writeExport replaces the file at path in one step, so a failed write keeps its
// old content. A pipe or a device gets the data directly. So does a file in a
// folder that takes no new file.
func writeExport(path string, data []byte) error {
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			return os.WriteFile(path, data, 0o666)
		}
		// The new file would also replace a file that the user cannot write.
		old, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_ = old.Close()
	}
	err := fileutil.WriteFileAtomicInExistingDir(path, data, 0o666)
	if errors.Is(err, os.ErrPermission) {
		return os.WriteFile(path, data, 0o666)
	}
	return err
}

// PlaylistImport converts a local M3U/PLS file into a TOML playlist.
func PlaylistImport(path, name string) error {
	prov, err := newProvider()
	if err != nil {
		return err
	}
	if name == "" {
		// The command line cannot name a playlist that starts with a space.
		base := filepath.Base(path)
		name = strings.TrimSpace(strings.TrimSuffix(base, filepath.Ext(base)))
	}
	if prov.Exists(name) {
		return fmt.Errorf("playlist %q already exists", name)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolve playlist path: %w", err)
	}
	tracks, err := resolve.LocalPlaylist(abs)
	if err != nil {
		return fmt.Errorf("importing %q: %w", path, err)
	}
	if err := prov.CreateTrackPlaylist(name, tracks); err != nil {
		return fmt.Errorf("saving playlist %q: %w", name, err)
	}
	fmt.Printf("Imported %s into %q.\n", countTracks(len(tracks)), name)
	return nil
}

// PlaylistFavorite toggles the ♥ favorite of a track by index. The
// "playlist bookmark" command is an alias of this command.
func PlaylistFavorite(name string, index int) error {
	prov, favs, err := newFavoritesProvider()
	if err != nil {
		return err
	}

	tracks, err := prov.Tracks(name)
	if err != nil {
		return fmt.Errorf("loading playlist %q: %w", name, err)
	}
	if err := checkIndex(name, index, len(tracks)); err != nil {
		return err
	}
	track := tracks[index-1]

	favorite, err := favs.Toggle(track)
	if err != nil {
		return fmt.Errorf("toggling favorite: %w", err)
	}
	display := termtext.Clean(track.DisplayName())
	if favorite {
		fmt.Printf("♥ %s\n", display)
	} else {
		fmt.Printf("Removed ♥ %s\n", display)
	}
	return nil
}

// PlaylistFavorites lists the ♥ favorites. The "playlist bookmarks" command
// is an alias of this command.
func PlaylistFavorites() error {
	_, favs, err := newFavoritesProvider()
	if err != nil {
		return err
	}

	tracks, err := favs.Tracks()
	if err != nil {
		return fmt.Errorf("loading favorites: %w", err)
	}
	if len(tracks) == 0 {
		fmt.Println("No favorites yet. Press f on a track to favorite it.")
		return nil
	}
	for i, t := range tracks {
		fmt.Printf("  ♥ %d. %s\n", i+1, termtext.Clean(t.DisplayName()))
	}
	fmt.Printf("\n  %d favorite%s.\n", len(tracks), pluralS(len(tracks)))
	return nil
}

// newFavoritesProvider returns the local provider and the favorites store
// that it lists, after the one-time copy of old bookmarks into favorites.
func newFavoritesProvider() (*local.Provider, *favorites.Store, error) {
	favs := favorites.New()
	prov, err := newProviderWith(favs)
	if err != nil {
		return nil, nil, err
	}
	if _, err := prov.MigrateBookmarks(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
	return prov, favs, nil
}

// PlaylistEnrich probes duration and derives album metadata for SSH tracks.
func PlaylistEnrich(name string, source string) error {
	src := normalizeSortKey(source)
	switch src {
	case "path", "metadata":
	default:
		return usageErrorf("unsupported source key %q (use path or metadata)", source)
	}

	prov, err := newProvider()
	if err != nil {
		return err
	}
	// The save fails for a virtual playlist such as Favorites. Stop before
	// the probes.
	if !prov.CanAddToPlaylist(playlist.PlaylistInfo{ID: name}) {
		return fmt.Errorf("enriching playlist %q: a virtual playlist cannot be modified", name)
	}

	tracks, err := prov.Tracks(name)
	if err != nil {
		return fmt.Errorf("loading playlist %q: %w", name, err)
	}

	// The probes can take long, so they run before the locked update. found
	// holds each enriched track by path.
	found := make(map[string]playlist.Track)
	dirSourced := 0
	for i, t := range tracks {
		if t.DirSourced {
			dirSourced++
			continue
		}
		changed := false

		if t.KnownDurationSecs() == 0 {
			dur := probeDuration(t.Path)
			if dur > 0 {
				tracks[i].DurationSecs = dur
				changed = true
				fmt.Fprintf(os.Stderr, "  %s: %ds\n", termtext.Clean(t.DisplayName()), dur)
			}
		}

		if t.Album == "" {
			if src == "path" {
				if dir := albumFromPath(t.Path); dir != "" {
					tracks[i].Album = dir
					changed = true
				}
			} else if src == "metadata" {
				if album := probeAlbum(t.Path); album != "" {
					tracks[i].Album = album
					changed = true
				}
			}
		}
		if t.Year == 0 {
			if year := probeYear(t.Path); year != 0 {
				tracks[i].Year = year
				changed = true
				fmt.Fprintf(os.Stderr, "  %s: %d\n", termtext.Clean(t.DisplayName()), year)
			}
		}

		if changed {
			found[t.Path] = tracks[i]
		}
	}

	updated := len(found)
	if updated == 0 {
		if dirSourced > 0 {
			fmt.Println("All explicit tracks already enriched; directory-sourced tracks are read from their files at load time.")
		} else {
			fmt.Println("All tracks already enriched.")
		}
		return nil
	}

	// Fill only the fields that are still empty, so a change that another
	// writer made during the probes is kept.
	err = prov.UpdatePlaylist(name, func(current []playlist.Track) ([]playlist.Track, error) {
		for i := range current {
			e, ok := found[current[i].Path]
			if !ok || current[i].DirSourced {
				continue
			}
			if current[i].KnownDurationSecs() == 0 {
				current[i].DurationSecs = e.DurationSecs
			}
			if current[i].Album == "" {
				current[i].Album = e.Album
			}
			if current[i].Year == 0 {
				current[i].Year = e.Year
			}
		}
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("saving playlist %q: %w", name, err)
	}

	if dirSourced > 0 {
		fmt.Printf("Enriched %s in %q (%d directory-sourced track%s left to their files).\n", countTracks(updated), name, dirSourced, pluralS(dirSourced))
		return nil
	}
	fmt.Printf("Enriched %s in %q.\n", countTracks(updated), name)
	return nil
}

// sshCommand returns an ssh command that runs remoteCmd on the host of parsed,
// with the same options and port that playback uses.
func sshCommand(parsed sshurl.Parsed, remoteCmd string) *exec.Cmd {
	return exec.Command("ssh", append(parsed.SSHArgs(), remoteCmd)...)
}

func sshCommandContext(ctx context.Context, parsed sshurl.Parsed, remoteCmd string) *exec.Cmd {
	return exec.CommandContext(ctx, "ssh", append(parsed.SSHArgs(), remoteCmd)...)
}

func probeRemoteDuration(parsed sshurl.Parsed) int {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	// Pass -i before the remote path so ffprobe does not parse leading dashes as flags.
	probeCmd := fmt.Sprintf("ffprobe -v error -show_entries format=duration -of default=noprint_wrappers=1:nokey=1 -i %s 2>/dev/null", shellQuote(parsed.Path))
	out, err := sshCommandContext(ctx, parsed, probeCmd).Output()
	if err != nil {
		return 0
	}
	return parseProbeDuration(out)
}

func probeDuration(path string) int {
	if strings.HasPrefix(path, "ssh://") {
		parsed, err := sshurl.Parse(path)
		if err != nil {
			return 0
		}
		return probeRemoteDuration(parsed)
	}
	if path == "" || playlist.IsURL(path) || playlist.IsProviderURI(path) {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	return audioinfo.Duration(ctx, path)
}

func parseProbeDuration(out []byte) int {
	s := strings.TrimSpace(string(out))
	if s == "" {
		return 0
	}
	var dur float64
	fmt.Sscanf(s, "%f", &dur)
	if !(dur > 0 && dur <= playlist.MaxDurationSecs) {
		return 0
	}
	return int(dur)
}

func probeYear(path string) int {
	t := playlist.TrackFromPath(path)
	return t.Year
}

func probeAlbum(path string) string {
	t := playlist.TrackFromPath(path)
	return t.Album
}

func albumFromPath(path string) string {
	if path == "" || playlist.IsURL(path) || playlist.IsProviderURI(path) {
		return ""
	}
	if strings.HasPrefix(path, "ssh://") {
		parsed, err := sshurl.Parse(path)
		if err != nil {
			return ""
		}
		path = parsed.Path
	}
	dir := filepath.Base(filepath.Dir(path))
	if dir == "." || dir == string(filepath.Separator) {
		return ""
	}
	return dir
}

// Keep portable references such as ~/Music when they expand to absolute paths.
func playlistDirs(dirs []string) ([]string, error) {
	paths := slices.Clone(dirs)
	for i, dir := range paths {
		expanded := local.ExpandPath(dir)
		if expanded == "" || filepath.IsAbs(expanded) {
			continue
		}
		abs, err := filepath.Abs(expanded)
		if err != nil {
			return nil, fmt.Errorf("resolve directory %q: %w", dir, err)
		}
		paths[i] = abs
	}
	return paths, nil
}

// collectLocalAudio resolves file/directory paths into audio file paths
// using the canonical supported extensions from the player package.
func collectLocalAudio(paths []string) ([]string, error) {
	var all []string
	for _, p := range paths {
		if playlist.IsURL(p) || strings.HasPrefix(p[len(resolve.URIScheme(p)):], "://") {
			return nil, usageErrorf("%s is a URL, and this command takes only files and folders. To save a stream, play it and press w", p)
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, fmt.Errorf("resolve path %q: %w", p, err)
		}
		files, err := resolve.CollectAudioFiles(abs)
		if err != nil {
			return nil, fmt.Errorf("scanning %q: %w", p, err)
		}
		all = append(all, files...)
	}
	return all, nil
}

// albumAwareSort sorts tracks by artist, album, disc and track number. It does
// nothing when a track has no album or no number. An album that uses a number
// twice keeps the order of its paths, because its discs have no disc tag.
func albumAwareSort(tracks []playlist.Track) {
	type album struct{ artist, title string }
	type place struct {
		album        album
		disc, number int
	}
	albumOf := func(t playlist.Track) album {
		return album{strings.ToLower(t.Artist), strings.ToLower(t.Album)}
	}
	used := make(map[place]bool, len(tracks))
	repeats := make(map[album]bool)
	for _, t := range tracks {
		if t.Album == "" || t.TrackNumber == 0 {
			return
		}
		p := place{albumOf(t), t.DiscNumber, t.TrackNumber}
		if used[p] {
			repeats[p.album] = true
		}
		used[p] = true
	}
	sort.SliceStable(tracks, func(i, j int) bool {
		a, b := tracks[i], tracks[j]
		if repeats[albumOf(a)] && albumOf(a) == albumOf(b) {
			return false
		}
		return playlist.CompareTracks(a, b, "artist+album") < 0
	})
}

func normalizeSortKey(by string) string {
	switch strings.ToLower(strings.TrimSpace(by)) {
	case "", "title":
		return "title"
	case "track", "track#", "track_number", "track-number":
		return "track"
	case "artist":
		return "artist"
	case "album":
		return "album"
	case "artist+album", "artist_album", "artist-album":
		return "artist+album"
	case "path":
		return "path"
	default:
		return by
	}
}

func sortTracks(tracks []playlist.Track, by string) error {
	key := normalizeSortKey(by)
	switch key {
	case "title", "track", "artist", "album", "artist+album", "path":
	default:
		return usageErrorf("unsupported sort key %q (use track, title, artist, album, artist+album, or path)", by)
	}
	sort.SliceStable(tracks, func(i, j int) bool {
		return playlist.CompareTracks(tracks[i], tracks[j], key) < 0
	})
	return nil
}

func missingLocalFile(t playlist.Track) bool {
	if t.Path == "" || t.Stream || playlist.IsURL(t.Path) || playlist.IsProviderURI(t.Path) || strings.HasPrefix(t.Path, "ssh://") {
		return false
	}
	_, err := os.Stat(t.Path)
	return errors.Is(err, os.ErrNotExist)
}

// unavailableFile reports whether a missing file can come back. The folder of
// a file on an unmounted drive is missing, or it is a mount point with no
// visible file. A link that is still there can lead to such a drive.
func unavailableFile(path string) bool {
	if _, err := os.Lstat(path); err == nil {
		return true
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return true
	}
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(32)
		for _, name := range names {
			if !strings.HasPrefix(name, ".") {
				return false
			}
		}
		if err != nil {
			return true
		}
	}
}

func sanitizePlaylistField(s string) string {
	return playlistFieldSanitizer.Replace(s)
}

func writeM3U(w io.Writer, tracks []playlist.Track) error {
	if _, err := fmt.Fprintln(w, "#EXTM3U"); err != nil {
		return err
	}
	for _, t := range tracks {
		path := sanitizePlaylistField(t.Path)
		title := sanitizePlaylistField(t.DisplayName())
		if title == "" {
			title = path
		}
		duration := t.KnownDurationSecs()
		if duration <= 0 {
			duration = -1
		}
		if _, err := fmt.Fprintf(w, "#EXTINF:%d,%s\n", duration, title); err != nil {
			return err
		}
		if _, err := fmt.Fprintln(w, path); err != nil {
			return err
		}
	}
	return nil
}

func writePLS(w io.Writer, tracks []playlist.Track) error {
	if _, err := fmt.Fprintln(w, "[playlist]"); err != nil {
		return err
	}
	for i, t := range tracks {
		n := i + 1
		path := sanitizePlaylistField(t.Path)
		if _, err := fmt.Fprintf(w, "File%d=%s\n", n, path); err != nil {
			return err
		}
		if title := sanitizePlaylistField(t.DisplayName()); title != "" {
			if _, err := fmt.Fprintf(w, "Title%d=%s\n", n, title); err != nil {
				return err
			}
		}
		length := t.KnownDurationSecs()
		if length <= 0 {
			// A length of -1 marks a web track as live, so a web song of
			// unknown length gets no length.
			if t.Stream && !t.Realtime {
				continue
			}
			length = -1
		}
		if _, err := fmt.Fprintf(w, "Length%d=%d\n", n, length); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "NumberOfEntries=%d\nVersion=2\n", len(tracks))
	return err
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// buildSSHURL builds a percent-encoded ssh:// URL from host and remotePath.
func buildSSHURL(sshHost, remotePath string) (string, error) {
	base, err := url.Parse("ssh://" + sshHost + "/")
	if err != nil {
		return "", err
	}
	u := url.URL{
		Scheme: "ssh",
		User:   base.User,
		Host:   base.Host,
		Path:   remotePath,
	}
	return u.String(), nil
}

// parseSSHHost reads a --ssh value such as nas, me@nas or nas:2222 with the
// rules that playback uses for the ssh:// track paths built from it.
func parseSSHHost(host string) (sshurl.Parsed, error) {
	parsed, err := sshurl.Parse("ssh://" + host + "/")
	if err != nil || parsed.Host == "" || parsed.Path != "/" {
		return sshurl.Parsed{}, usageErrorf("invalid --ssh host %q: use host, user@host or host:port", host)
	}
	return parsed, nil
}

// sshFindAudio returns the absolute paths of the audio files at paths on host.
// As in a scan of a local folder, an extension can have any case and a name
// that starts with a dot is left out. A path without a leading slash starts in
// the home folder of the remote user, because the remote command runs there.
func sshFindAudio(host string, paths []string) ([]string, error) {
	parsed, err := parseSSHHost(host)
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		if p == "" || strings.HasPrefix(p, "-") || p == "!" || p == "(" || p == ")" {
			return nil, usageErrorf("invalid remote path %q: path must not be empty or start with a find operator", p)
		}
	}

	var nameArgs []string
	first := true
	for _, ext := range playlist.AudioExtensions() {
		if !first {
			nameArgs = append(nameArgs, "-o")
		}
		nameArgs = append(nameArgs, "-iname", "'*"+ext+"'")
		first = false
	}

	var allFiles []string
	for _, p := range paths {
		where, root := "", p
		if !strings.HasPrefix(p, "/") {
			where, root = "pwd; ", "./"+strings.TrimPrefix(p, "~/")
		}
		// -H opens a folder that a symbolic link names.
		findCmd := fmt.Sprintf("%sfind -H %s -type f \\( %s \\)",
			where, shellQuote(root), strings.Join(nameArgs, " "))

		out, err := sshCommand(parsed, findCmd).Output()
		files := foundFiles(string(out), root)
		if err != nil {
			reason, partial := findFailure(err)
			err = fmt.Errorf("scan %s:%s: %w", host, p, reason)
			if !partial || len(files) == 0 {
				return nil, err
			}
			fmt.Fprintf(os.Stderr, "warning: %v\n", err)
		}
		allFiles = append(allFiles, files...)
	}

	return allFiles, nil
}

// playableOverSSH returns the files that play from an ssh:// path. It prints a
// warning about the other ones.
func playableOverSSH(files []string) []string {
	var playable, formats []string
	for _, file := range files {
		if player.PlaysOverSSH(file) {
			playable = append(playable, file)
			continue
		}
		if ext := strings.ToLower(pathpkg.Ext(file)); !slices.Contains(formats, ext) {
			formats = append(formats, ext)
		}
	}
	if skipped := len(files) - len(playable); skipped > 0 {
		slices.Sort(formats)
		fmt.Fprintf(os.Stderr, "warning: skipped %d file%s, because SSH playback does not support %s\n",
			skipped, pluralS(skipped), strings.Join(formats, ", "))
	}
	return playable
}

// foundFiles returns the sorted absolute paths of the files that find printed
// for root. It leaves out each file with a hidden name below root. For a
// relative root, pwd prints the home folder before the files.
func foundFiles(out, root string) []string {
	var files []string
	home := ""
	for line := range strings.SplitSeq(out, "\n") {
		below, ok := strings.CutPrefix(line, root)
		switch {
		case !ok:
			if !strings.HasPrefix(root, "/") && strings.HasPrefix(line, "/") {
				home = line
			}
		case !strings.HasPrefix(below, ".") && !strings.Contains(below, "/."):
			files = append(files, pathpkg.Join(home, line))
		}
	}
	slices.SortFunc(files, resolve.ComparePaths)
	return files
}

// findFailure returns the reason of a failed remote find. partial reports that
// find ran and did not read each folder. Code 255 is a failure of ssh itself.
func findFailure(err error) (reason error, partial bool) {
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return err, false
	}
	if message := sshurl.LastMessage(string(exit.Stderr)); message != "" {
		err = errors.New(message)
	}
	return err, exit.ExitCode() > 0 && exit.ExitCode() != 255
}

// newProvider returns the local provider. It lists Favorites and Recently
// Played from their stores, as the player does.
func newProvider() (*local.Provider, error) {
	return newProviderWith(favorites.New())
}

// newProviderWith returns the local provider that lists favs as Favorites.
func newProviderWith(favs *favorites.Store) (*local.Provider, error) {
	p := local.New(favs, history.New())
	if p == nil {
		return nil, fmt.Errorf("failed to initialize local playlist provider")
	}
	if err := p.MigrateFavoritesFile(); err != nil {
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
	return p, nil
}
