package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/external/local"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/playlist"
)

// welcomeMarkerFile in the config directory records that welcome_track has
// played, or how many launches have tried it without it starting.
const welcomeMarkerFile = "welcome_played"

// welcomeTries is how many launches try a welcome track that never starts,
// so a dead URL cannot take over every launch.
const welcomeTries = 3

// welcomeDue reports how many launches have already tried the welcome track
// in configDir, and whether this launch should try it again.
func welcomeDue(configDir string) (tried int, due bool) {
	data, err := os.ReadFile(filepath.Join(configDir, welcomeMarkerFile))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, true
	}
	if err != nil {
		return 0, false
	}
	if _, err := fmt.Sscanf(string(data), "tried %d", &tried); err != nil {
		return 0, false
	}
	return tried, tried < welcomeTries
}

// markWelcomeTried records that tried launches have tried the welcome track.
func markWelcomeTried(configDir string, tried int) error {
	note := fmt.Sprintf("tried %d\ncliamp tried welcome_track on %d of %d launches and it did not start. Delete this file to start over.\n", tried, tried, welcomeTries)
	return writeWelcomeMarker(configDir, note)
}

// markWelcomePlayed records that the welcome track started, so it never plays
// again.
func markWelcomePlayed(configDir string) error {
	return writeWelcomeMarker(configDir, "cliamp played welcome_track. Delete this file to hear it again on the next launch.\n")
}

func writeWelcomeMarker(configDir, note string) error {
	return fileutil.WriteFileAtomic(filepath.Join(configDir, welcomeMarkerFile), []byte(note), 0o600)
}

// watchWelcome returns the track-start hook of a welcome launch. It marks the
// welcome track played when one of tracks starts, and ignores anything else
// the listener plays first.
func watchWelcome(configDir string, tracks []playlist.Track) func(playlist.Track) bool {
	paths := make(map[string]bool, len(tracks))
	for _, t := range tracks {
		paths[t.Path] = true
	}
	return func(t playlist.Track) bool {
		if !paths[t.Path] {
			return false
		}
		if err := markWelcomePlayed(configDir); err != nil {
			applog.Warn("welcome_track: %v", err)
		}
		return true
	}
}

// welcomeResolved reports whether arg, which welcomeArg returned, resolved to
// itself. The stream URL of a configured media server resolves to its
// playlist.StableTrack path.
func welcomeResolved(tracks []playlist.Track, arg string) bool {
	return len(tracks) == 1 && tracks[0].Path == playlist.StableTrack(playlist.Track{Path: arg}).Path
}

// welcomeArg turns welcome_track into a path or URL, expanded as the shell
// would, with a relative path taken from configDir rather than wherever
// cliamp happens to start.
func welcomeArg(track, configDir string) string {
	if playlist.IsURL(track) {
		return track
	}
	path := local.ExpandPath(track)
	if playlist.IsURL(path) {
		return path
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(configDir, path)
	}
	// configDir can be relative, and the resolved track has an absolute path.
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return filepath.Clean(path)
}
