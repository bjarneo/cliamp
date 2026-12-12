package local

import (
	"bytes"
	"errors"
	"fmt"
	"os"

	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/playlist"
)

// applyRows keeps the original slots of the surviving explicit rows. Row
// numbers distinguish copies of one path on opposite sides of a directory.
func (doc *playlistDoc) applyRows(rows []int) error {
	keep := make([]bool, len(doc.tracks))
	tracks := make([]playlist.Track, len(rows))
	for i, row := range rows {
		if row < 0 || row >= len(keep) || keep[row] {
			return fmt.Errorf("invalid playlist row %d", row)
		}
		keep[row] = true
		tracks[i] = doc.tracks[row]
	}
	order := doc.order[:0]
	i := 0
	for _, kind := range doc.order {
		if kind == itemDir || keep[i] {
			order = append(order, kind)
		}
		if kind == itemTrack {
			i++
		}
	}
	doc.tracks, doc.order = tracks, order
	return nil
}

// EditPlaylistRows gives edit the current explicit tracks under the write lock.
// It returns an undo that checks the file before it restores the old sections.
// The caller supplies the current name because a rename can follow an edit.
func (p *Provider) EditPlaylistRows(name string, edit func([]playlist.Track) ([]int, error)) (func(string) error, error) {
	if err := writable(name); err != nil {
		return nil, err
	}
	unlock, err := p.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	path, err := p.safePath(name)
	if err != nil {
		return nil, err
	}
	before, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := validateDocument(before); err != nil {
		return nil, err
	}
	doc := parsePlaylistDoc(before)
	rows, err := edit(doc.tracks)
	if err != nil {
		return nil, err
	}
	if err := doc.applyRows(rows); err != nil {
		return nil, err
	}
	after := doc.bytes()
	if err := fileutil.WriteFileAtomicInExistingDir(path, after, 0o600); err != nil {
		return nil, err
	}
	return p.undoDocument(before, after, false), nil
}

// DeletePlaylistWithUndo captures the file and deletes it under one lock.
func (p *Provider) DeletePlaylistWithUndo(name string) (func(string) error, error) {
	if err := writable(name); err != nil {
		return nil, err
	}
	unlock, err := p.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	path, err := p.safePath(name)
	if err != nil {
		return nil, err
	}
	before, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil {
		return nil, err
	}
	return p.undoDocument(before, nil, true), nil
}

func (p *Provider) undoDocument(before, after []byte, deleted bool) func(string) error {
	return func(name string) error {
		if err := writable(name); err != nil {
			return err
		}
		unlock, err := p.lock()
		if err != nil {
			return err
		}
		defer unlock()
		path, err := p.safePath(name)
		if err != nil {
			return err
		}
		restored := before
		if deleted {
			if _, err := os.Lstat(path); err == nil {
				return fmt.Errorf("playlist %q already exists", name)
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		} else {
			current, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			// An append leaves the edited document intact. Keep the new
			// sections verbatim. Any other change makes this undo stale.
			if !bytes.Equal(current, after) {
				tail, ok := bytes.CutPrefix(current, after)
				if !ok || len(after) == 0 || !bytes.HasPrefix(tail, []byte("\n[[")) || validateDocument(tail) != nil {
					return fmt.Errorf("playlist %q changed since the edit", name)
				}
				restored = bytes.Join([][]byte{before, tail}, nil)
			}
		}
		return fileutil.WriteFileAtomicInExistingDir(path, restored, 0o600)
	}
}
