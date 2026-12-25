package cmd

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/internal/termtext"
)

// HistoryShow prints recently played tracks, newest first. limit <= 0 prints all.
// When jsonOutput is true, output is a JSON array suitable for scripting.
func HistoryShow(limit int, jsonOutput bool) error {
	store := history.New()
	if store == nil {
		return fmt.Errorf("could not resolve config directory")
	}

	entries, err := store.Recent(limit)
	if err != nil {
		return fmt.Errorf("read history: %w", err)
	}
	return writeHistory(os.Stdout, entries, jsonOutput, time.Now())
}

// writeHistory writes entries to w as the text list or, when jsonOutput is
// true, as a JSON array. now is the reference time of the relative times.
func writeHistory(w io.Writer, entries []history.Entry, jsonOutput bool, now time.Time) error {
	if jsonOutput {
		type jsonEntry struct {
			PlayedAt     string            `json:"played_at"`
			Path         string            `json:"path"`
			Title        string            `json:"title"`
			Artist       string            `json:"artist,omitempty"`
			Album        string            `json:"album,omitempty"`
			Genre        string            `json:"genre,omitempty"`
			Year         int               `json:"year,omitempty"`
			TrackNumber  int               `json:"track_number,omitempty"`
			DiscNumber   int               `json:"disc_number,omitempty"`
			DurationSecs int               `json:"duration_secs,omitempty"`
			ProviderMeta map[string]string `json:"provider_meta,omitempty"`
			Restricted   bool              `json:"restricted,omitempty"`
		}
		out := make([]jsonEntry, len(entries))
		for i, e := range entries {
			out[i] = jsonEntry{
				PlayedAt:     e.PlayedAt.UTC().Format(time.RFC3339),
				Path:         e.Track.Path,
				Title:        e.Track.Title,
				Artist:       e.Track.Artist,
				Album:        e.Track.Album,
				Genre:        e.Track.Genre,
				Year:         e.Track.Year,
				TrackNumber:  e.Track.TrackNumber,
				DiscNumber:   e.Track.DiscNumber,
				DurationSecs: e.Track.KnownDurationSecs(),
				ProviderMeta: e.Track.ProviderMeta,
				Restricted:   e.Track.Restricted,
			}
		}
		return termtext.PrintJSON(w, out)
	}

	if len(entries) == 0 {
		_, err := fmt.Fprintln(w, "No history yet. cliamp records a track when it starts to play.")
		return err
	}

	if _, err := fmt.Fprintf(w, "Recently Played (%s)\n\n", countTracks(len(entries))); err != nil {
		return err
	}
	for i, e := range entries {
		line := bidi.Sprintf("  %3d. %s  (%s)\n", i+1, termtext.Clean(e.Track.DisplayName()), formatRelative(now, e.PlayedAt))
		if _, err := io.WriteString(w, Display(w, line)); err != nil {
			return err
		}
	}
	return nil
}

// HistoryClear wipes the history file.
func HistoryClear() error {
	store := history.New()
	if store == nil {
		return fmt.Errorf("could not resolve config directory")
	}
	if err := store.Clear(); err != nil {
		return fmt.Errorf("clear history: %w", err)
	}
	fmt.Println("History cleared.")
	return nil
}

// formatRelative renders a short human-friendly duration like "3m ago" or
// "1d ago". Falls back to the date when older than a week.
func formatRelative(now, then time.Time) string {
	d := now.Sub(then)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
	return then.Local().Format("2006-01-02")
}
