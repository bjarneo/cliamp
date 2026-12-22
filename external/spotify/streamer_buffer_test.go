package spotify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	librespotPlayer "github.com/devgianlu/go-librespot/player"

	"github.com/bjarneo/cliamp/player"
)

var _ player.LockFreeStatus = (*spotifyStreamer)(nil)

// pagedSource stands in for the Vorbis decoder and its download. Each sample
// holds its track position plus 1, so silence is 0. As in the decoder,
// PositionMs is the end of the last decoded page, and a seek decodes the page
// that it lands on. A seek takes io.EOF as the end of the track, also when the
// server closed the connection.
type pagedSource struct {
	length   int                // frames in the track
	pageSize int                // frames in a page
	drift    int                // frames from the target of a seek to its page
	network  func(at int) error // waits for the page at a track position
	seeks    []int64            // the targets of all seeks
	at, end  int                // the next frame, and the end of its page
	decoded  int                // the end of the last decoded page
}

func (s *pagedSource) decodePage() error {
	if s.end >= s.length {
		return io.EOF
	}
	if s.network != nil {
		if err := s.network(s.end); err != nil {
			return err
		}
	}
	s.end = min(s.end+s.pageSize, s.length)
	s.decoded = s.end
	return nil
}

func (s *pagedSource) Read(p []float32) (int, error) {
	n := 0
	for n+1 < len(p) {
		if s.at == s.end {
			if err := s.decodePage(); err != nil {
				return n, err
			}
		}
		s.at++
		p[n], p[n+1] = float32(s.at), float32(s.at)
		n += 2
	}
	return n, nil
}

func (s *pagedSource) SetPositionMs(ms int64) error {
	s.seeks = append(s.seeks, ms)
	s.at = max(msToFrames(ms)+s.drift, 0)
	s.end = s.at
	if err := s.decodePage(); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func (s *pagedSource) PositionMs() int64 { return framesToMs(s.decoded) }

func streamOf(source *pagedSource) *librespotPlayer.Stream {
	return &librespotPlayer.Stream{Source: source}
}

// waitForNetwork blocks a download until ready closes. A cancelled stream ends
// the wait with net.ErrClosed, as streamContextTransport does.
func waitForNetwork(stream context.Context, ready <-chan struct{}) error {
	select {
	case <-ready:
		return nil
	case <-stream.Done():
		return net.ErrClosed
	}
}

// playBlock takes 1 block as the audio callback does, after fill has done all
// that it can do without the network. It returns the track positions of the
// audio in the block and reports whether the track goes on.
func playBlock(t *testing.T, s *spotifyStreamer) (frames []int, more bool) {
	t.Helper()
	synctest.Wait()
	block := make([][2]float64, 2205)
	n, ok := s.Stream(block)
	for _, frame := range block[:n] {
		if frame[0] != frame[1] {
			t.Fatalf("channels differ: %v", frame)
		}
		if frame[0] != 0 {
			frames = append(frames, int(frame[0])-1)
		}
	}
	return frames, ok && n == len(block)
}

// playAudio plays until the track ends or a block has silence. It fails when
// the audio does not start at the track position from or has a gap in it.
// It returns the track position after the last frame.
func playAudio(t *testing.T, s *spotifyStreamer, from int) (to int, more bool) {
	t.Helper()
	for to, more = from, true; more; {
		var frames []int
		frames, more = playBlock(t, s)
		for _, frame := range frames {
			if frame != to {
				t.Fatalf("played frame %d, want %d", frame, to)
			}
			to++
		}
		if len(frames) < 2205 {
			break
		}
	}
	return to, more
}

func TestSpotifyStreamerPlaysSilenceDuringNetworkLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const lossAt = 2 * spotifySampleRate
		back := make(chan struct{})
		ctx, cancel := context.WithCancel(t.Context())
		source := &pagedSource{length: 10 * spotifySampleRate, pageSize: 4000}
		source.network = func(at int) error {
			if at < lossAt {
				return nil
			}
			return waitForNetwork(ctx, back)
		}
		s := newSpotifyStreamer(streamOf(source), cancel)
		defer s.Close()
		s.start()

		played, more := playAudio(t, s, 0)
		if !more || played < lossAt {
			t.Fatalf("played %d frames, more = %v, want the %d loaded frames and silence", played, more, lossAt)
		}
		for range 3 {
			if frames, more := playBlock(t, s); len(frames) != 0 || !more {
				t.Fatalf("a block during the loss has %d frames, more = %v, want silence", len(frames), more)
			}
			if got := s.Position(); got != played {
				t.Fatalf("Position() during the loss = %d, want %d", got, played)
			}
			if err := s.Err(); err != nil {
				t.Fatalf("Err() during the loss = %v, want nil", err)
			}
		}

		close(back)
		if end, more := playAudio(t, s, played); more || end != source.length {
			t.Fatalf("the track ended at frame %d, more = %v, want all %d frames", end, more, source.length)
		}
		if got := s.Position(); got != source.length {
			t.Errorf("Position() at the end = %d, want %d", got, source.length)
		}
	})
}

func TestSpotifyStreamerSeekDoesNotWaitForDownload(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		loaded := make(chan struct{})
		ctx, cancel := context.WithCancel(t.Context())
		source := &pagedSource{length: 60 * spotifySampleRate, pageSize: 4000}
		source.network = func(at int) error {
			if at < 20*spotifySampleRate {
				return nil
			}
			return waitForNetwork(ctx, loaded)
		}
		s := newSpotifyStreamer(streamOf(source), cancel)
		defer s.Close()
		s.start()
		playBlock(t, s)

		for _, sec := range []int{30, 40, 50} {
			if err := s.Seek(sec * spotifySampleRate); err != nil {
				t.Fatalf("Seek() = %v", err)
			}
			if frames, more := playBlock(t, s); len(frames) != 0 || !more {
				t.Fatalf("a block during the download has %d frames, more = %v, want silence", len(frames), more)
			}
			if got := s.Position(); got != sec*spotifySampleRate {
				t.Fatalf("Position() during the download = %d, want the target %d", got, sec*spotifySampleRate)
			}
		}
		close(loaded)
		frames, more := playBlock(t, s)
		if !more || len(frames) == 0 || frames[0] != 50*spotifySampleRate {
			t.Fatalf("the audio after the download starts with %v, want frame %d", frames[:min(len(frames), 1)], 50*spotifySampleRate)
		}
		// The seek to 40 s was old before the download of 30 s ended.
		if want := []int64{30_000, 50_000}; !slices.Equal(source.seeks, want) {
			t.Errorf("the source moved to %v ms, want %v", source.seeks, want)
		}
	})
}

// A seek uses a table that estimates the byte offset, so it lands near its
// target. The position has to follow the audio that plays.
func TestSpotifyStreamerPositionFollowsAudio(t *testing.T) {
	tests := []struct {
		name     string
		pageSize int
		drift    int
		seek     int // -1 plays from the start
	}{
		{"from the start", 5000, 0, -1},
		{"seek to a page", 5000, 0, 20 * spotifySampleRate},
		{"seek lands before its target", 5000, -30_000, 20 * spotifySampleRate},
		{"seek lands behind its target", 5000, 30_000, 20 * spotifySampleRate},
		{"pages of 1 second", spotifySampleRate, -40_000, 20 * spotifySampleRate},
		{"rewind", spotifySampleRate, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := &pagedSource{length: 60 * spotifySampleRate, pageSize: tt.pageSize, drift: tt.drift}
				s := newSpotifyStreamer(streamOf(source), nil)
				defer s.Close()
				s.start()
				playBlock(t, s)
				if tt.seek >= 0 {
					if err := s.Seek(tt.seek); err != nil {
						t.Fatalf("Seek() = %v", err)
					}
				}
				for block := range 100 {
					// The first page after a seek can be off by its length.
					limit := spotifyReadFrames
					if tt.seek >= 0 && block*2205 <= tt.pageSize {
						limit = max(tt.pageSize, tt.drift)
					}
					frames, more := playBlock(t, s)
					if !more || len(frames) == 0 {
						t.Fatalf("the track stopped, more = %v", more)
					}
					next := frames[len(frames)-1] + 1
					if got := s.Position(); max(got-next, next-got) > limit {
						t.Fatalf("block %d: Position() = %d while frame %d plays next, a difference of %d", block, got, next, got-next)
					}
				}
			})
		})
	}
}

func TestSpotifyStreamerSeeksBackFromEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &pagedSource{length: 3 * spotifySampleRate, pageSize: 5000}
		s := newSpotifyStreamer(streamOf(source), nil)
		defer s.Close()
		s.start()

		// The decoder reached the end long before the speaker does.
		playBlock(t, s)
		for range 2 {
			if err := s.Seek(spotifySampleRate); err != nil {
				t.Fatalf("Seek() = %v", err)
			}
			if end, more := playAudio(t, s, spotifySampleRate); more || end != source.length {
				t.Fatalf("the track ended at frame %d, more = %v, want frame %d", end, more, source.length)
			}
		}
		// The end of the track holds until a seek.
		if frames, more := playBlock(t, s); len(frames) != 0 || more {
			t.Fatalf("a block after the end has %d frames, more = %v", len(frames), more)
		}
	})
}

func TestSpotifyStreamerPlaysBufferBeforeError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lost := errors.New("connection reset by peer")
		source := &pagedSource{length: 10 * spotifySampleRate, pageSize: spotifySampleRate}
		source.network = func(at int) error {
			if at >= spotifySampleRate {
				return lost
			}
			return nil
		}
		s := newSpotifyStreamer(streamOf(source), nil)
		defer s.Close()
		s.start()

		playBlock(t, s)
		if err := s.Err(); err != nil {
			t.Fatalf("Err() before the buffered audio has played = %v, want nil", err)
		}
		if end, more := playAudio(t, s, 2205); more || end != spotifySampleRate {
			t.Fatalf("the track ended at frame %d, more = %v, want frame %d", end, more, spotifySampleRate)
		}
		if err := s.Err(); !errors.Is(err, lost) {
			t.Fatalf("Err() = %v, want %v", err, lost)
		}
		if err := s.Seek(0); !errors.Is(err, lost) {
			t.Fatalf("Seek() after the track failed = %v, want %v", err, lost)
		}
	})
}

// The buffer holds 4 s of audio, so a faster reconnect makes no gap.
func TestSpotifyStreamerReconnectsWithoutGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const length = 10 * spotifySampleRate
		const dropAt = 5 * 4410 * 10
		source := &pagedSource{length: length, pageSize: 4410}
		source.network = func(at int) error {
			if at >= dropAt {
				return errors.New("connection reset by peer")
			}
			return nil
		}
		released := false
		s := newSpotifyStreamer(streamOf(source), func() { released = true })
		defer s.Close()
		var opened []int64
		s.reopen = func(_ context.Context, positionMs int64) (*librespotPlayer.Stream, context.CancelFunc, error) {
			opened = append(opened, positionMs)
			if len(opened) == 1 {
				return nil, nil, errors.New("no route to host")
			}
			replacement := &pagedSource{length: length, pageSize: 4410}
			return streamOf(replacement), func() {}, replacement.SetPositionMs(positionMs)
		}
		s.start()

		end := 0
		for more := true; more; {
			var frames []int
			frames, more = playBlock(t, s)
			for _, frame := range frames {
				if frame != end {
					t.Fatalf("played frame %d, want %d", frame, end)
				}
				end++
			}
			if more && len(frames) != 2205 {
				t.Fatalf("silence at frame %d", end)
			}
			time.Sleep(50 * time.Millisecond) // the time that the block plays
		}
		if end != length {
			t.Errorf("the track ended at frame %d, want %d", end, length)
		}
		if want := []int64{5000, 5000}; !slices.Equal(opened, want) {
			t.Errorf("the stream reopened at %v ms, want %v", opened, want)
		}
		if !released {
			t.Error("the lost stream was not cancelled")
		}
	})
}

// A loss that ends in io.EOF does not fail the seek, but the next read. The
// new stream has to open at the target of the seek.
func TestSpotifyStreamerReopensAtSeekTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const length = 60 * spotifySampleRate
		const target = 40 * spotifySampleRate
		lost := func(at int) error {
			if at < 10*spotifySampleRate {
				return nil
			}
			return fmt.Errorf("failed downloading chunk 7: %w", io.EOF)
		}
		s := newSpotifyStreamer(streamOf(&pagedSource{length: length, pageSize: 4410, network: lost}), nil)
		defer s.Close()
		var opened []int64
		s.reopen = func(_ context.Context, positionMs int64) (*librespotPlayer.Stream, context.CancelFunc, error) {
			opened = append(opened, positionMs)
			replacement := &pagedSource{length: length, pageSize: 4410}
			if len(opened) == 1 {
				replacement.network = lost // the server closes the new connection too
			}
			return streamOf(replacement), func() {}, replacement.SetPositionMs(positionMs)
		}
		s.start()
		playBlock(t, s)

		if err := s.Seek(target); err != nil {
			t.Fatalf("Seek() = %v", err)
		}
		if end, more := playAudio(t, s, target); more || end != length {
			t.Fatalf("the track ended at frame %d, more = %v, want frame %d", end, more, length)
		}
		if want := []int64{40_000, 40_000}; !slices.Equal(opened, want) {
			t.Errorf("the stream reopened at %v ms, want %v", opened, want)
		}
	})
}

// Close ends a decoder call that waits for the network. The bubble fails when
// fill still runs at its end.
func TestSpotifyStreamerCloseEndsFill(t *testing.T) {
	tests := []struct {
		name string
		use  func(*spotifyStreamer)
	}{
		{"not started", func(*spotifyStreamer) {}},
		{"during a read", func(s *spotifyStreamer) { s.start() }},
		{"during a seek", func(s *spotifyStreamer) { _ = s.Seek(30 * spotifySampleRate) }},
		{"buffer full", func(s *spotifyStreamer) {
			s.source.(*pagedSource).network = nil
			s.start()
		}},
		{"track decoded", func(s *spotifyStreamer) {
			s.source.(*pagedSource).network = nil
			s.source.(*pagedSource).length = spotifySampleRate
			s.start()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				source := &pagedSource{length: 60 * spotifySampleRate, pageSize: 4000}
				source.network = func(int) error { return waitForNetwork(ctx, nil) }
				s := newSpotifyStreamer(streamOf(source), cancel)
				s.reopen = func(context.Context, int64) (*librespotPlayer.Stream, context.CancelFunc, error) {
					t.Error("Close started a reconnect")
					return nil, nil, net.ErrClosed
				}
				tt.use(s)
				synctest.Wait()
				if err := s.Close(); err != nil {
					t.Fatalf("Close() = %v", err)
				}
				if err := s.Err(); err != nil {
					t.Errorf("Err() after Close = %v, want nil", err)
				}
				if s.source != nil || s.buf != nil {
					t.Error("Close() kept the source or the buffer")
				}
			})
		})
	}
}
