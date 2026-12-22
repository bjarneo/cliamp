package local

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/internal/tomlutil"
	"github.com/bjarneo/cliamp/playlist"
)

// validateDocument accepts the scalar fields that the playlist writer can
// reproduce. Never discard an unknown field or a broken section on save.
func validateDocument(data []byte) error {
	return tomlutil.CheckFields(data, []string{"track", "dir"}, "path", func(section, key, value string) bool {
		if section == "[[dir]]" {
			return key == "recursive" && (value == "true" || value == "false")
		}
		switch key {
		case "title", "artist", "album", "genre", "album_art_url", "embedded_lyrics", "podcast_feed", "podcast_guid":
			return tomlutil.ValidString(value)
		case "stream", "feed", "realtime", "restricted", "bookmark", "favorite":
			return value == "true" || value == "false"
		case "track_number", "disc_number", "duration_secs", "year", "user_rating":
			_, err := strconv.Atoi(value)
			return err == nil
		default:
			meta, ok := strings.CutPrefix(key, "provider_meta.")
			return ok && playlist.ValidMetaKey(meta) && tomlutil.ValidString(value)
		}
	})
}

func editableDoc(path string) (*playlistDoc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := validateDocument(data); err != nil {
		return nil, fmt.Errorf("cannot edit %s: %w", path, err)
	}
	return parsePlaylistDoc(data), nil
}
