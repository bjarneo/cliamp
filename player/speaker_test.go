package player

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// testOutput stands in for oto under the speaker. As the oto player does, it
// reads ahead from the mixer and keeps what it read while the device is
// suspended. Seek empties the queue and fills it again at once, as oto does.
type testOutput struct {
	t         *testing.T
	src       *mixerReader
	queued    []float32 // the left channel of each queued frame
	suspended bool
	err       error // a failed device write. As in oto, it stays for good
}

func (o *testOutput) Suspend() error {
	if o.err == nil {
		o.suspended = true
	}
	return o.err
}

func (o *testOutput) Resume() error {
	if o.err == nil {
		o.suspended = false
	}
	return o.err
}

func (o *testOutput) Err() error { return o.err }

func (o *testOutput) Seek(int64, int) (int64, error) {
	frames := len(o.queued)
	o.queued = o.queued[:0]
	o.readAhead(frames)
	return 0, nil
}

// outputSample returns the first sample of the PCM data that the mixer wrote.
func outputSample(pcm []byte) float32 {
	return math.Float32frombits(binary.LittleEndian.Uint32(pcm))
}

// readAhead reads frames from the mixer into the queue.
func (o *testOutput) readAhead(frames int) {
	o.t.Helper()
	buf := make([]byte, frames*outputBytesPerFrame)
	if n, err := o.src.Read(buf); err != nil || n != len(buf) {
		o.t.Fatalf("Read = %d, %v, want %d, nil", n, err, len(buf))
	}
	for i := 0; i < len(buf); i += outputBytesPerFrame {
		o.queued = append(o.queued, outputSample(buf[i:]))
	}
}

// play returns the next frames that the device plays: the queue first, then
// new reads from the mixer.
func (o *testOutput) play(frames int) []float32 {
	o.t.Helper()
	if o.suspended {
		o.t.Fatal("the device plays while it is suspended")
	}
	if missing := frames - len(o.queued); missing > 0 {
		o.readAhead(missing)
	}
	played := o.queued[:frames]
	o.queued = o.queued[frames:]
	return played
}

// useTestOutput puts a suspended testOutput under the speaker until the test
// ends. New suspends the speaker in the same way.
func useTestOutput(t *testing.T) *testOutput {
	t.Helper()
	out := &testOutput{t: t, src: &mixerReader{out: speaker}, suspended: true}
	speaker.device, speaker.queue = out, out
	t.Cleanup(func() {
		speaker.Clear()
		speaker.device, speaker.queue = nil, nil
	})
	return out
}

// levelDecoder streams frames at one level. A negative left streams without
// end.
type levelDecoder struct {
	level float64
	left  int
}

func (d *levelDecoder) Stream(samples [][2]float64) (int, bool) {
	n := len(samples)
	if d.left >= 0 {
		n = min(n, d.left)
		d.left -= n
	}
	for i := range samples[:n] {
		samples[i] = [2]float64{d.level, d.level}
	}
	return n, n > 0
}

func (*levelDecoder) Err() error     { return nil }
func (*levelDecoder) Len() int       { return 0 }
func (*levelDecoder) Position() int  { return 0 }
func (*levelDecoder) Seek(int) error { return nil }
func (*levelDecoder) Close() error   { return nil }

// levelTrack returns a pipeline that plays frames at level.
func levelTrack(level float64, frames int) *trackPipeline {
	d := &levelDecoder{level: level, left: frames}
	return &trackPipeline{decoder: d, stream: d}
}

// When a track ends, the speaker buffer still holds its last samples. The
// speaker plays them before it suspends. A start in that time keeps it running.
func TestSpeakerPlaysTheEndOfTheTrack(t *testing.T) {
	for _, next := range []bool{false, true} {
		t.Run(fmt.Sprintf("next track %v", next), func(t *testing.T) {
			out := useTestOutput(t)
			p := &Player{sr: 1000, gapless: &gaplessStreamer{}, tapBufferFrames: 4096, suspended: true, speakerBufferFrames: 100}
			p.speed.Store(math.Float64bits(1))
			suspended := func() bool {
				p.suspendMu.Lock()
				defer p.suspendMu.Unlock()
				return out.suspended
			}
			if err := p.playPipelineForGeneration(levelTrack(0.5, 32), 0); err != nil {
				t.Fatal(err)
			}
			out.readAhead(64)
			if !p.Drained() {
				t.Fatal("the track did not end")
			}
			p.Stop()
			if suspended() {
				t.Fatal("the speaker suspended before it played the end of the track")
			}
			if got := out.play(32); slices.Min(got) != 0.5 {
				t.Errorf("the end of the track = %v, want 0.5", got)
			}
			if !next {
				for deadline := time.Now().Add(10 * time.Second); !suspended(); time.Sleep(5 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal("the speaker did not suspend after the end of the track")
					}
				}
				return
			}
			if err := p.playPipelineForGeneration(levelTrack(0.25, -1), 0); err != nil {
				t.Fatal(err)
			}
			time.Sleep(200 * time.Millisecond)
			if suspended() {
				t.Error("the end of the last track suspended the speaker during the next track")
			}
			p.Stop()
			if !suspended() {
				t.Error("a stop in the middle of a track did not suspend the speaker")
			}
		})
	}
}

// After a pause or a stop, the device must not play the samples of the old
// track before a new track. A plain resume plays them, because they continue
// the track. The last samples of a track that played to its end also play.
func TestQueuedSamplesAfterPauseOrStop(t *testing.T) {
	const queued = 64 // frames that the device holds when the action starts
	start := func(t *testing.T, p *Player, tp *trackPipeline) {
		t.Helper()
		if err := p.playPipelineForGeneration(tp, 0); err != nil {
			t.Fatalf("playPipelineForGeneration: %v", err)
		}
	}
	tests := []struct {
		name      string
		oldFrames int // frames of the old track. -1 streams without end
		act       func(t *testing.T, p *Player, next *trackPipeline)
		wantOld   bool // the queued samples of the old track play first
	}{
		{
			name:      "resume after pause",
			oldFrames: -1,
			act: func(t *testing.T, p *Player, _ *trackPipeline) {
				p.TogglePause()
				p.TogglePause()
			},
			wantOld: true,
		},
		{
			name:      "new track after pause",
			oldFrames: -1,
			act: func(t *testing.T, p *Player, next *trackPipeline) {
				p.TogglePause()
				start(t, p, next)
			},
		},
		{
			name:      "new track after stop",
			oldFrames: -1,
			act: func(t *testing.T, p *Player, next *trackPipeline) {
				p.Stop()
				start(t, p, next)
			},
		},
		{
			name:      "new track after pause and stop",
			oldFrames: -1,
			act: func(t *testing.T, p *Player, next *trackPipeline) {
				p.TogglePause()
				p.Stop()
				start(t, p, next)
			},
		},
		{
			name:      "new track after the old track played to its end",
			oldFrames: queued / 2,
			act: func(t *testing.T, p *Player, next *trackPipeline) {
				if !p.Drained() {
					t.Fatal("the old track did not drain")
				}
				p.Stop()
				start(t, p, next)
			},
			wantOld: true,
		},
		{
			name:      "new track while playing",
			oldFrames: -1,
			act: func(t *testing.T, p *Player, next *trackPipeline) {
				start(t, p, next)
			},
			wantOld: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := useTestOutput(t)
			p := &Player{sr: 1000, gapless: &gaplessStreamer{}, tapBufferFrames: 4096, suspended: true}
			p.speed.Store(math.Float64bits(1.0))
			start(t, p, levelTrack(0.5, tt.oldFrames))
			out.readAhead(queued) // oto keeps its queue full while it plays

			tt.act(t, p, levelTrack(-0.5, -1))

			played := out.play(2 * queued)
			if gotOld := played[0] > 0; gotOld != tt.wantOld {
				t.Fatalf("the first frame is from the old track: %v, want %v. Frames: %v", gotOld, tt.wantOld, played)
			}
			if tt.wantOld {
				return
			}
			for i, v := range played {
				if v > 0 {
					t.Fatalf("frame %d is from the old track. Frames: %v", i, played)
				}
			}
			if played[len(played)-1] >= 0 {
				t.Fatalf("the new track did not play. Frames: %v", played)
			}
		})
	}
}

// A seek in a pause moves the track, so the resume must not play the samples
// that the device queued before the seek.
func TestSeekInPauseDropsQueuedSamples(t *testing.T) {
	const queued = 64
	tests := []struct {
		name string
		seek func(t *testing.T, p *Player, cur *trackPipeline)
	}{
		{"local file", func(t *testing.T, p *Player, cur *trackPipeline) {
			cur.decoder.(*levelDecoder).level = -0.5
			if err := p.Seek(time.Second); err != nil {
				t.Fatal(err)
			}
		}},
		{"yt-dlp", func(t *testing.T, p *Player, cur *trackPipeline) {
			if !p.commitYTDLSeek(cur, levelTrack(-0.5, -1), p.ytdl.seekGeneration()) {
				t.Fatal("the player refused the seek")
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := useTestOutput(t)
			p := &Player{sr: 1000, gapless: &gaplessStreamer{}, tapBufferFrames: 4096, suspended: true}
			p.speed.Store(math.Float64bits(1.0))
			tp := levelTrack(0.5, -1)
			tp.seekable, tp.format.SampleRate = true, 1000
			if err := p.playPipelineForGeneration(tp, 0); err != nil {
				t.Fatal(err)
			}
			out.readAhead(queued)

			p.TogglePause()
			tt.seek(t, p, tp)
			p.TogglePause()

			played := out.play(2 * queued)
			for i, v := range played[:queued] {
				if v != 0 {
					t.Fatalf("frame %d is %v, want the silence that fills the queue", i, v)
				}
			}
			if last := played[len(played)-1]; last != -0.5 {
				t.Fatalf("the last frame is %v, want the audio at the new position", last)
			}
		})
	}
}

// oto ends its output for good after a failed device write, and it opens only
// one context for each process. The player must report the loss, also after a
// stop, and it must refuse each new start.
func TestLostOutputIsReported(t *testing.T) {
	out := useTestOutput(t)
	p := &Player{sr: 1000, gapless: &gaplessStreamer{}, tapBufferFrames: 4096, suspended: true}
	p.speed.Store(math.Float64bits(1.0))
	if err := p.playPipelineForGeneration(levelTrack(0.5, -1), 0); err != nil {
		t.Fatalf("playPipelineForGeneration: %v", err)
	}
	if err := p.StreamErr(); err != nil {
		t.Fatalf("StreamErr with a working output = %v, want nil", err)
	}

	out.err = errors.New("ALSA error at snd_pcm_writei: No such device")
	check := func(when string, err error) {
		t.Helper()
		if !errors.Is(err, ErrOutputLost) || !strings.Contains(err.Error(), out.err.Error()) {
			t.Errorf("%s: err = %v, want ErrOutputLost with the cause", when, err)
		}
	}
	playing := p.current
	check("StreamErr while playing", p.StreamErr())
	check("start of a ready pipeline", p.playPipelineForGeneration(levelTrack(-0.5, -1), 0))
	if p.current != playing {
		t.Error("the refused start replaced the current pipeline")
	}
	check("PlayAt", p.PlayAt(filepath.Join(t.TempDir(), "missing.mp3"), 0, 0))

	p.Stop()
	check("StreamErr after a stop", p.StreamErr())
	check("start after a stop", p.playPipelineForGeneration(levelTrack(-0.5, -1), 0))
	if p.IsPlaying() {
		t.Error("IsPlaying after a refused start = true, want false")
	}
}

// An external player has its own output, so a lost cliamp output does not
// stop it.
func TestLostOutputLeavesExternalPlayer(t *testing.T) {
	out := useTestOutput(t)
	out.err = errors.New("ALSA error at snd_pcm_writei: No such device")
	ext := &fakeExternalPlayer{}
	p := newTestPlayer()
	p.gapless = &gaplessStreamer{}
	p.RegisterExternalPlayer("ext:", ext)
	if err := p.PlayAt("ext:track", 0, 0); err != nil {
		t.Fatalf("PlayAt of an external player: %v", err)
	}
	if err := p.StreamErr(); err != nil {
		t.Fatalf("StreamErr of an external player = %v, want nil", err)
	}
}

// The mixer reader encodes the samples as 32-bit little-endian stereo float
// PCM, clamped to [-1, 1]. A 24-bit sample keeps all its bits.
func TestMixerReaderEncodesPCM(t *testing.T) {
	const bit24 = 1.0 / (1 << 23)
	tests := []struct {
		level float64
		want  float32
	}{
		{0, 0},
		{0.5, 0.5},
		{-0.5, -0.5},
		{bit24, bit24},
		{0.5 + bit24, 0.5 + bit24},
		{bit24 - 1, bit24 - 1},
		{1, 1},
		{-1, -1},
		{2, 1},
		{-2, -1},
		{math.NaN(), 0},
		{math.Inf(1), 1},
		{math.Inf(-1), -1},
	}
	for _, tt := range tests {
		out := &audioOutput{}
		out.Play(&levelDecoder{level: tt.level, left: -1})
		buf := make([]byte, 2*outputBytesPerFrame)
		n, err := (&mixerReader{out: out}).Read(buf)
		if err != nil || n != len(buf) {
			t.Fatalf("level %v: Read = %d, %v, want %d, nil", tt.level, n, err, len(buf))
		}
		for i := 0; i < len(buf); i += outputBytesPerFrame / 2 {
			if got := outputSample(buf[i:]); got != tt.want {
				t.Errorf("level %v: sample at byte %d = %v, want %v", tt.level, i, got, tt.want)
			}
		}
	}
	if _, err := (&mixerReader{out: &audioOutput{}}).Read(make([]byte, 3)); err == nil {
		t.Error("Read of a partial frame: got no error")
	}
}

type callCountingStreamer struct {
	calls int
	val   [2]float64
	left  int
}

func (s *callCountingStreamer) Stream(samples [][2]float64) (int, bool) {
	s.calls++
	n := len(samples)
	if s.left >= 0 {
		n = min(n, s.left)
		s.left -= n
	}
	for i := range samples[:n] {
		samples[i] = s.val
	}
	return n, n > 0
}

func (*callCountingStreamer) Err() error { return nil }

func TestMixerReaderSingleSlotDirectAndMultiFallback(t *testing.T) {
	t.Run("single streamer bypasses 512-frame chunking", func(t *testing.T) {
		out := &audioOutput{}
		src := &callCountingStreamer{val: [2]float64{0.5, -0.25}, left: -1}
		out.Play(src)
		r := &mixerReader{out: out}
		buf := make([]byte, 1024*outputBytesPerFrame)
		n, err := r.Read(buf)
		if err != nil || n != len(buf) {
			t.Fatalf("Read = (%d, %v), want (%d, nil)", n, err, len(buf))
		}
		if src.calls != 1 {
			t.Fatalf("single streamer Stream calls = %d, want 1", src.calls)
		}
		if gotL, gotR := outputSample(buf), outputSample(buf[4:]); gotL != 0.5 || gotR != -0.25 {
			t.Fatalf("first stereo frame = (%v, %v), want (0.5, -0.25)", gotL, gotR)
		}
	})

	t.Run("partial drain pads trailing silence and removes streamer", func(t *testing.T) {
		out := &audioOutput{}
		src := &callCountingStreamer{val: [2]float64{0.5, 0.5}, left: 2}
		out.Play(src)
		r := &mixerReader{out: out}
		buf := make([]byte, 4*outputBytesPerFrame)
		for i := range buf {
			buf[i] = 0x7f
		}
		n, err := r.Read(buf)
		if err != nil || n != len(buf) {
			t.Fatalf("Read = (%d, %v), want (%d, nil)", n, err, len(buf))
		}
		for frame := range 4 {
			got := outputSample(buf[frame*outputBytesPerFrame:])
			want := float32(0.5)
			if frame >= 2 {
				want = 0
			}
			if got != want {
				t.Fatalf("frame %d = %v, want %v", frame, got, want)
			}
		}
		if out.single != nil {
			t.Fatal("drained single streamer stayed registered")
		}
	})

	t.Run("multiple streamers mix and collapse back to single slot", func(t *testing.T) {
		out := &audioOutput{}
		short := &callCountingStreamer{val: [2]float64{0.25, 0.25}, left: 2}
		steady := &callCountingStreamer{val: [2]float64{0.25, -0.25}, left: -1}
		out.Play(short, steady)
		r := &mixerReader{out: out}

		buf := make([]byte, 4*outputBytesPerFrame)
		if _, err := r.Read(buf); err != nil {
			t.Fatalf("first Read error = %v", err)
		}
		// Frames 0..1 mix short + steady: L=0.5, R=0.
		if gotL, gotR := outputSample(buf), outputSample(buf[4:]); gotL != 0.5 || gotR != 0 {
			t.Fatalf("mixed frame 0 = (%v, %v), want (0.5, 0)", gotL, gotR)
		}
		// Frames 2..3 carry only steady: L=0.25, R=-0.25.
		if gotL := outputSample(buf[2*outputBytesPerFrame:]); gotL != 0.25 {
			t.Fatalf("frame 2 left = %v, want 0.25", gotL)
		}
		if out.single != steady || len(out.multi) != 0 {
			t.Fatalf("after short drained: single=%v len(multi)=%d, want steady and 0", out.single, len(out.multi))
		}
	})
}

func BenchmarkSpeakerRead(b *testing.B) {
	out := &audioOutput{}
	out.Play(&levelDecoder{level: 0.5, left: -1})
	r := &mixerReader{out: out}
	pcm := make([]byte, 1024*outputBytesPerFrame)
	b.ReportAllocs()
	for b.Loop() {
		_, _ = r.Read(pcm)
	}
}
