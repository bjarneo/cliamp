// Package resume persists the last-played track and position so playback
// can be resumed on the next launch.
package resume

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/playlist"
)

// State holds enough information to resume a previous playback session.
type State struct {
	Path         string           `json:"path"`
	PositionSec  int              `json:"position_sec"`
	Context      []playlist.Track `json:"context,omitempty"`
	ContextIndex int              `json:"context_index,omitempty"`
}

const (
	stateFile = "resume.json"
	// positionFile holds a newer position of the track in stateFile. Its
	// context_index tells 2 entries with the same track apart.
	positionFile = "resume_position.json"
)

func file(name string) (string, error) {
	dir, err := appdir.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// Saver saves the state of a session that plays. A context can hold thousands
// of tracks, so Save writes the complete state only when the track or the
// context changes. Between 2 changes it writes only the position. Another cliamp
// process can write the same files. Save then writes the complete state again.
type Saver struct {
	saved State       // the state in stateFile, or zero
	file  os.FileInfo // stateFile after the write of saved
}

// Save saves state. Load then returns it.
func (s *Saver) Save(state State) {
	if state.Path != "" && state.Path == s.saved.Path && state.ContextIndex == s.saved.ContextIndex && reflect.DeepEqual(state.Context, s.saved.Context) && s.ownsFile() {
		state.Context = nil
		_ = write(positionFile, state)
		return
	}
	s.saved, s.file = State{}, nil
	if saveState(state) {
		s.saved, s.file = state, statState()
	}
}

// ownsFile reports whether stateFile is still the file that s wrote.
func (s *Saver) ownsFile() bool {
	info := statState()
	return s.file != nil && info != nil && info.Size() == s.file.Size() && info.ModTime().Equal(s.file.ModTime())
}

// statState returns the size and the time of stateFile, or nil.
func statState() os.FileInfo {
	f, err := file(stateFile)
	if err != nil {
		return nil
	}
	info, err := os.Stat(f)
	if err != nil {
		return nil
	}
	return info
}

// Save writes the resume state to disk. No-ops for empty path or zero/negative
// position to avoid overwriting a valid resume file with useless data.
func Save(path string, positionSec int) {
	SaveState(State{Path: path, PositionSec: positionSec})
}

// SaveState writes a complete resume state, including its playback context.
// Errors are silently ignored so a failed write never disrupts normal exit.
func SaveState(state State) {
	saveState(state)
}

// saveState writes a complete state and reports whether the file holds it.
func saveState(state State) bool {
	if state.Path == "" || state.PositionSec < 0 || (state.PositionSec == 0 && len(state.Context) == 0) {
		return false
	}
	if err := write(stateFile, state); err != nil {
		return false
	}
	// The position in the other file is older than this state.
	if f, err := file(positionFile); err == nil {
		_ = os.Remove(f)
	}
	return true
}

func write(name string, state State) error {
	f, err := file(name)
	if err != nil {
		return err
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return fileutil.WriteFileAtomic(f, data, 0o600)
}

// read returns the state in a file, or a zero State.
func read(name string) State {
	f, err := file(name)
	if err != nil {
		return State{}
	}
	data, err := os.ReadFile(f)
	if err != nil {
		return State{}
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}
	}
	return s
}

// Load reads the resume state from disk. Returns a zero State if the file
// does not exist or cannot be parsed. A stream URL of a media server that an
// older version saved gets its playlist.StableTrack form.
func Load() State {
	s := read(stateFile)
	if last := read(positionFile); last.Path == s.Path && last.ContextIndex == s.ContextIndex && last.Path != "" {
		s.PositionSec = last.PositionSec
	}
	s.Path = playlist.StableTrack(playlist.Track{Path: s.Path}).Path
	for i, track := range s.Context {
		s.Context[i] = playlist.StableTrack(track)
	}
	return s
}
