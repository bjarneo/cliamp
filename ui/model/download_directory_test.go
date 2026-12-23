package model

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/tracksave"
)

func TestSaveUsesConfiguredDirectory(t *testing.T) {
	for _, viaIPC := range []bool{false, true} {
		name := "keyboard"
		if viaIPC {
			name = "ipc"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(env, filepath.Join(root, "tmp"))
			}
			source := filepath.Join(root, "tmp", "source.mp3")
			if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(source, []byte("synthetic audio"), 0600); err != nil {
				t.Fatal(err)
			}
			destination := filepath.Join(root, "downloads")
			tracks := playlist.New()
			tracks.Add(playlist.Track{Path: source, Title: "Song", Artist: "Artist"})
			m := Model{player: &playbackFakeEngine{playing: true}, playlist: tracks}
			m.SetDownloadsDirectory(destination)
			if viaIPC {
				handleIPC(t, &m, "track.save", ipc.Params{}).mustOK(t)
			} else {
				if cmd := m.saveTrack(); cmd != nil {
					cmd()
				}
			}
			data, err := os.ReadFile(filepath.Join(destination, "Artist - Song.mp3"))
			if err != nil || string(data) != "synthetic audio" {
				t.Fatalf("data=%q err=%v", data, err)
			}
		})
	}
}

// The s key saves through tracksave.SaveTo in a tea.Cmd, so it follows the
// same file name and temp-dir rules as IPC save and never copies on the
// Update goroutine.
func TestSaveTrackKeyUsesTrackSaveRules(t *testing.T) {
	for _, tc := range []struct {
		name       string
		source     string // relative to the test root
		track      playlist.Track
		wantFile   string // relative to the download directory, "" for none
		wantStatus string
	}{
		{
			name:       "titled download",
			source:     "tmp/dl/source.mp3",
			track:      playlist.Track{Title: "Song", Artist: "Artist"},
			wantFile:   "Artist - Song.mp3",
			wantStatus: "Saved to ",
		},
		{
			name:       "empty title uses the file name",
			source:     "tmp/dl/clip.mp3",
			track:      playlist.Track{Artist: "Artist"},
			wantFile:   "Artist - clip.mp3",
			wantStatus: "Saved to ",
		},
		{
			name:       "sibling of the temp dir",
			source:     "tmpx/own.mp3",
			track:      playlist.Track{Title: "Own"},
			wantStatus: "Save failed: only yt-dlp tracks, such as YouTube, can be saved",
		},
		{
			name:       "stream",
			source:     "tmp/dl/live.mp3",
			track:      playlist.Track{Title: "Live", Stream: true},
			wantStatus: "Save failed: only yt-dlp tracks, such as YouTube, can be saved",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			// os.TempDir reads TMPDIR on Unix and TMP or TEMP on Windows.
			for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
				t.Setenv(name, filepath.Join(root, "tmp"))
			}
			source := filepath.Join(root, tc.source)
			if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(source, []byte("synthetic audio"), 0o600); err != nil {
				t.Fatal(err)
			}
			destination := filepath.Join(root, "downloads")
			track := tc.track
			track.Path = source
			tracks := playlist.New()
			tracks.Add(track)
			m := Model{playlist: tracks}
			m.SetDownloadsDirectory(destination)

			cmd := m.saveTrack()
			if cmd == nil {
				t.Fatal("saveTrack returned no command")
			}
			if entries, _ := os.ReadDir(destination); len(entries) != 0 {
				t.Fatalf("saveTrack wrote %d files before the command ran", len(entries))
			}
			if m.save.pendingDownloads != 0 {
				t.Fatalf("pendingDownloads = %d, want 0 for a file copy", m.save.pendingDownloads)
			}
			next, _ := m.Update(cmd())
			m = next.(Model)

			if !strings.HasPrefix(m.status.text, tc.wantStatus) {
				t.Fatalf("status = %q, want prefix %q", m.status.text, tc.wantStatus)
			}
			entries, _ := os.ReadDir(destination)
			if tc.wantFile == "" {
				if len(entries) != 0 {
					t.Fatalf("saved %v, want no file", entries)
				}
				return
			}
			data, err := os.ReadFile(filepath.Join(destination, tc.wantFile))
			if err != nil || string(data) != "synthetic audio" {
				t.Fatalf("data=%q err=%v", data, err)
			}
		})
	}
}

// saveTrack shows the download activity only for the tracks that
// tracksave.SaveTo downloads with yt-dlp. The command does not run, so no
// yt-dlp process starts.
func TestSaveTrackStartsDownloadForYTDLTracks(t *testing.T) {
	for _, tc := range []struct {
		path string
		want int
	}{
		{path: "https://www.youtube.com/watch?v=abc", want: 1},
		{path: "https://soundcloud.com/artist/track", want: 1},
		{path: "ytsearch1:lofi", want: 1},
		{path: "https://radio.example/live.mp3", want: 0},
		{path: "/music/song.mp3", want: 0},
	} {
		t.Run(tc.path, func(t *testing.T) {
			tracks := playlist.New()
			tracks.Add(playlist.Track{Path: tc.path, Title: "Song"})
			m := Model{playlist: tracks}
			if cmd := m.saveTrack(); cmd == nil {
				t.Fatal("saveTrack returned no command")
			}
			if m.save.pendingDownloads != tc.want {
				t.Errorf("pendingDownloads = %d, want %d", m.save.pendingDownloads, tc.want)
			}
		})
	}
}

// A track that cliamp saves refuses a second save, from the key and from IPC.
// StopSaves ends the first save.
func TestSaveRefusesATrackThatIsBeingSaved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("skipping Unix shell script test on Windows")
	}
	bin := t.TempDir()
	started := filepath.Join(bin, "started")
	if err := os.WriteFile(filepath.Join(bin, "yt-dlp"), []byte("#!/bin/sh\ntouch '"+started+"'\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(ytdlbin.EnvVar, filepath.Join(bin, "yt-dlp"))
	tracks := playlist.New()
	tracks.Add(playlist.Track{Path: "https://www.youtube.com/watch?v=abc", Title: "Song"})
	m, downloads := Model{playlist: tracks}, t.TempDir()
	m.SetDownloadsDirectory(downloads)

	save, saved := m.saveTrack(), make(chan tea.Msg, 1)
	go func() { saved <- save() }()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the download did not start")
		}
	}

	m.handleTrackSaved(m.saveTrack()().(trackSavedMsg))
	if want := tracksave.ErrSaving.Error(); m.status.text != want || m.save.pendingDownloads != 1 {
		t.Errorf("second Ctrl+S: status = %q with %d downloads, want %q with 1", m.status.text, m.save.pendingDownloads, want)
	}
	m.layout.panelWidth = 80
	if line, want := m.renderTransient(), tracksave.ErrSaving.Error(); !strings.Contains(line, want) {
		t.Errorf("status line after the second Ctrl+S = %q, want %q", line, want)
	}
	m.status.Clear()
	if line := m.renderTransient(); !strings.Contains(line, "Downloading...") {
		t.Errorf("status line after the warning = %q, want the running download", line)
	}
	if outcome := handleIPC(t, &m, "track.save", ipc.Params{}); outcome.code() != ipc.CodeConflict {
		t.Errorf("track.save = %s, want %s", outcome.code(), ipc.CodeConflict)
	}

	m.StopSaves(20 * time.Second)
	if left, err := os.ReadDir(downloads); err != nil || len(left) != 0 {
		t.Errorf("download directory after StopSaves = %v, %v, want an empty directory", left, err)
	}
	select {
	case msg := <-saved:
		if err := msg.(trackSavedMsg).err; !errors.Is(err, context.Canceled) {
			t.Errorf("error of the stopped save = %v, want context.Canceled", err)
		}
	case <-time.After(20 * time.Second):
		t.Error("the save still runs after StopSaves")
	}
}
