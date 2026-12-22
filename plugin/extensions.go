package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/bjarneo/cliamp/lyrics"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
)

func (p *guest) supports(name string) bool { return slices.Contains(p.Extensions, name) }

func (m *Manager) RegisterResolvers(engine *player.Player) {
	for _, p := range m.plugins {
		if p.supports("resolver") {
			s := &Source{guest: p}
			engine.RegisterSourceResolver(s.prefix(), s.Resolve)
		}
	}
}

// TrackLyrics participates in the normal lookup chain after the track provider.
func (m *Manager) TrackLyrics(ctx context.Context, t playlist.Track) ([]lyrics.Line, error) {
	var failures []error
	for _, p := range m.plugins {
		if !p.supports("lyrics") {
			continue
		}
		data, err := p.request(ctx, providerLimit, "lyrics", t.WithoutLogin())
		var text string
		if err == nil {
			err = json.Unmarshal(data, &text)
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if lines := lyrics.ParseEmbedded(text); len(lines) > 0 {
			return lines, nil
		}
	}
	if len(failures) > 0 {
		return nil, errors.Join(failures...)
	}
	return nil, lyrics.ErrNotFound
}

// Enrich runs once at track start. The UI only reads immutable results for
// the matching path, so late replies cannot change a different track.
func (m *Manager) Enrich(t playlist.Track) {
	for _, p := range m.plugins {
		if !p.supports("metadata") && !p.supports("artwork") {
			continue
		}
		p.enriched.Store(nil)
		p.enqueue(func() {
			if err := p.compile(); err != nil {
				p.report("compile", err)
				return
			}
			result := Track{}
			for _, op := range []string{"metadata", "artwork"} {
				if !p.supports(op) {
					continue
				}
				ctx, cancel := context.WithTimeout(m.ctx, hookTimeout)
				data, err := p.invoke(ctx, op, t.WithoutLogin())
				cancel()
				if err == nil {
					if op == "artwork" {
						err = json.Unmarshal(data, &result.ArtURL)
					} else {
						err = json.Unmarshal(data, &result)
					}
				}
				p.report(op, err)
			}
			result.Path = t.Path
			p.enriched.Store(&result)
		})
	}
}

func (m *Manager) Enriched(t playlist.Track) playlist.Track {
	if m == nil || t.Path == "" {
		return t
	}
	for _, p := range m.plugins {
		v := p.enriched.Load()
		if v == nil || v.Path != t.Path {
			continue
		}
		if v.Title != "" {
			t.Title = v.Title
		}
		if v.Artist != "" {
			t.Artist = v.Artist
		}
		if v.Album != "" {
			t.Album = v.Album
		}
		if v.Genre != "" {
			t.Genre = v.Genre
		}
		if v.Year > 0 {
			t.Year = v.Year
		}
		if v.Number > 0 {
			t.TrackNumber = v.Number
		}
		if v.ArtURL != "" {
			t.AlbumArtURL = v.ArtURL
		}
	}
	return t
}

func (p *guest) playlistCommand(ctx context.Context, op string, argv []string) (string, error) {
	params := args{"args": argv}
	m := p.manager
	if op == "export" {
		s := m.state.Load()
		if s == nil {
			return "", errUnavailable
		}
		params["tracks"] = get(s.QueueList)
	} else if err := p.require("control"); err != nil {
		return "", err
	}
	data, err := p.request(ctx, commandLimit, "playlist."+op, params)
	if err != nil {
		return "", err
	}
	if op == "export" {
		var text string
		err := json.Unmarshal(data, &text)
		return text, err
	}
	var tracks []Track
	if err := json.Unmarshal(data, &tracks); err != nil {
		return "", err
	}
	for _, t := range tracks {
		if strings.TrimSpace(t.Path) == "" || t.Duration < 0 {
			return "", errors.New("invalid imported track")
		}
	}
	c := m.control.Load()
	if c == nil || c.QueueAppend == nil {
		return "", errUnavailable
	}
	if len(tracks) > 0 {
		c.QueueAppend(tracks)
	}
	return strconv.Itoa(len(tracks)), nil
}
