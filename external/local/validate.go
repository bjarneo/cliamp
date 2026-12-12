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
	hasPath := true
	err := tomlutil.CheckFields(data, func(section, key, value string) bool {
		if key == "" {
			complete := hasPath
			hasPath = false
			return complete && (section == "[[track]]" || section == "[[dir]]")
		}
		if section == "" {
			return false
		}
		if key == "path" {
			hasPath = validString(value) && tomlutil.Unquote(value) != ""
			return hasPath
		}
		if section == "[[dir]]" {
			return key == "recursive" && (value == "true" || value == "false")
		}
		switch key {
		case "title", "artist", "album", "genre", "album_art_url", "embedded_lyrics", "podcast_feed", "podcast_guid":
			return validString(value)
		case "stream", "feed", "realtime", "restricted", "bookmark", "favorite":
			return value == "true" || value == "false"
		case "track_number", "duration_secs", "year", "user_rating":
			_, err := strconv.Atoi(value)
			return err == nil
		default:
			meta, ok := strings.CutPrefix(key, "provider_meta.")
			return ok && playlist.ValidMetaKey(meta) && validString(value)
		}
	})
	if err != nil {
		return err
	}
	if !hasPath {
		return fmt.Errorf("the last section has no path")
	}
	return nil
}

func validString(value string) bool {
	if len(value) < 2 {
		return false
	}
	if value[0] == '\'' {
		return value[len(value)-1] == '\'' && !strings.Contains(value[1:len(value)-1], "'")
	}
	_, err := strconv.Unquote(value)
	return value[0] == '"' && err == nil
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
