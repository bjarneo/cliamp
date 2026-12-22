package local

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"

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
	return p.undoDocument(before, after, rows, false), nil
}

// undoLink returns the undo of a deleted playlist that was a symbolic link. It
// creates the link again. When the target is gone, it writes a normal file.
func (p *Provider) undoLink(link string, before []byte) func(string) error {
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
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("playlist %q already exists", name)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if os.Symlink(link, path) == nil {
			if _, err := os.Stat(path); err == nil {
				return nil
			}
			_ = os.Remove(path)
		}
		return fileutil.WriteFileAtomicInExistingDir(path, before, 0o600)
	}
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
	if link, err := os.Readlink(path); err == nil {
		if err := os.Remove(path); err != nil {
			return nil, err
		}
		return p.undoLink(link, before), nil
	}
	if err := os.Remove(path); err != nil {
		return nil, err
	}
	return p.undoDocument(before, nil, nil, true), nil
}

// undoDocument returns the undo of an edit that turned before into after. rows
// holds the row of before for each explicit row of after.
func (p *Provider) undoDocument(before, after []byte, rows []int, deleted bool) func(string) error {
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
			// sections verbatim. Other writes can keep the rows and add
			// details, such as a duration. Any other change makes this undo
			// stale.
			if !bytes.Equal(current, after) {
				tail, ok := bytes.CutPrefix(current, after)
				if ok && len(after) > 0 && bytes.HasPrefix(tail, []byte("\n[[")) && validateDocument(tail) == nil {
					restored = bytes.Join([][]byte{before, tail}, nil)
				} else if restored, ok = undoRows(before, after, current, rows); !ok {
					return fmt.Errorf("playlist %q changed since the edit", name)
				}
			}
		}
		return fileutil.WriteFileAtomicInExistingDir(path, restored, 0o600)
	}
}

// undoRows returns before with the details that the rows of after have in
// current, and with the sections that current has after them. It returns false
// when current does not start with the sections of after, or when after is
// empty and names no section to look for.
func undoRows(before, after, current []byte, rows []int) ([]byte, bool) {
	if len(after) == 0 || validateDocument(current) != nil {
		return nil, false
	}
	doc, edited, now := parsePlaylistDoc(before), parsePlaylistDoc(after), parsePlaylistDoc(current)
	tracks, dirs, order := len(edited.tracks), len(edited.dirs), len(edited.order)
	if len(now.order) < order || !slices.Equal(now.order[:order], edited.order) || !slices.Equal(now.dirs[:dirs], edited.dirs) {
		return nil, false
	}
	for i, row := range rows {
		if now.tracks[i].Path != edited.tracks[i].Path {
			return nil, false
		}
		doc.tracks[row] = now.tracks[i]
	}
	doc.tracks = append(doc.tracks, now.tracks[tracks:]...)
	doc.dirs = append(doc.dirs, now.dirs[dirs:]...)
	doc.order = append(doc.order, now.order[order:]...)
	return doc.bytes(), true
}
