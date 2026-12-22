package tracksave

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/playlist"
)

// ErrSaving reports that another save of the same track still runs.
var ErrSaving = errors.New("cliamp is saving this track already")

// Saver runs the saves of a session. It runs one save of each track at a time.
// The zero value is ready to use.
type Saver struct {
	mu      sync.Mutex
	running map[string]context.CancelFunc // by track path
	saves   sync.WaitGroup
	stopped bool
}

// Save runs SaveTo. It returns ErrSaving while another save of track runs.
func (s *Saver) Save(ctx context.Context, track playlist.Track, directory string) (string, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := s.start(track.Path, cancel); err != nil {
		return "", err
	}
	defer s.end(track.Path)
	return SaveTo(ctx, track, directory)
}

func (s *Saver) start(path string, cancel context.CancelFunc) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return context.Canceled
	}
	if s.running[path] != nil {
		return ErrSaving
	}
	if s.running == nil {
		s.running = make(map[string]context.CancelFunc)
	}
	s.running[path] = cancel
	s.saves.Add(1)
	return nil
}

func (s *Saver) end(path string) {
	s.mu.Lock()
	delete(s.running, path)
	s.mu.Unlock()
	s.saves.Done()
}

// Stop cancels the saves that still run and refuses new ones. It waits up to
// timeout until they end, so a canceled download can remove its partial file.
func (s *Saver) Stop(timeout time.Duration) {
	s.mu.Lock()
	s.stopped = true
	for _, cancel := range s.running {
		cancel()
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.saves.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
	}
}
