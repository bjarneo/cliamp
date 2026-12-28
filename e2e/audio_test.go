//go:build linux

package e2e

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// sampleRate is the output rate of cliamp on Linux when sample_rate is 0.
const sampleRate = 44100

// The oto ALSA driver writes 32-bit float stereo frames.
const (
	bytesPerFrame = 8
	windowFrames  = 2048 // about 46 ms at 44.1 kHz
	silentPeak    = 0.002
	audibleRMS    = 0.02
)

// window holds the analysis of one block of output frames.
type window struct {
	end  time.Time
	peak float64
	rmsL float64
	rmsR float64
	diff float64 // the largest |L-R|
	freq float64 // the zero-crossing estimate of the left channel in Hz
}

func (w window) silent() bool  { return w.peak < silentPeak }
func (w window) audible() bool { return w.rmsL > audibleRMS || w.rmsR > audibleRMS }

func (w window) tone(freq float64) bool {
	return w.rmsL > audibleRMS && math.Abs(w.freq-freq) <= freq*0.06
}

func (w window) String() string {
	return fmt.Sprintf("{peak:%.3f rms:%.3f/%.3f diff:%.3f freq:%.0f}", w.peak, w.rmsL, w.rmsR, w.diff, w.freq)
}

// sink reads the FIFO that ALSA writes and paces the reads at the real-time
// rate. A full pipe blocks the ALSA writes, so the player runs at the normal
// speed.
type sink struct {
	f        *os.File
	rate     int
	mu       sync.Mutex
	windows  []window
	lastData time.Time
	done     chan struct{}
}

func openSink(path string, rate int) (*sink, error) {
	// O_RDWR keeps a writer open, so a read waits for data and never sees
	// the end of the file when cliamp closes the device.
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	raw, err := f.SyscallConn()
	if err != nil {
		f.Close()
		return nil, err
	}
	// A small pipe keeps the output close to the real-time position.
	raw.Control(func(fd uintptr) {
		unix.FcntlInt(fd, unix.F_SETPIPE_SZ, 4096)
	})
	s := &sink{f: f, rate: rate, done: make(chan struct{})}
	go s.read()
	return s, nil
}

func (s *sink) close() {
	s.f.Close()
	<-s.done
}

func (s *sink) read() {
	defer close(s.done)
	bytesPerSec := float64(s.rate * bytesPerFrame)
	buf := make([]byte, 4096)
	var pending []byte
	left := make([]float64, 0, windowFrames)
	right := make([]float64, 0, windowFrames)
	next := time.Now()
	for {
		n, err := s.f.Read(buf)
		if n > 0 {
			now := time.Now()
			s.mu.Lock()
			s.lastData = now
			s.mu.Unlock()
			pending = append(pending, buf[:n]...)
			for len(pending) >= bytesPerFrame {
				l := math.Float32frombits(binary.LittleEndian.Uint32(pending[0:4]))
				r := math.Float32frombits(binary.LittleEndian.Uint32(pending[4:8]))
				pending = pending[bytesPerFrame:]
				left, right = append(left, float64(l)), append(right, float64(r))
				if len(left) == windowFrames {
					s.add(analyze(left, right, s.rate))
					left, right = left[:0], right[:0]
				}
			}
			// Pace the reads. After a pause, start again from now
			// so the reader does not catch up at full speed.
			next = next.Add(time.Duration(float64(n) / bytesPerSec * float64(time.Second)))
			if d := time.Until(next); d > 0 {
				time.Sleep(d)
			} else if d < -100*time.Millisecond {
				next = time.Now()
			}
		}
		if err != nil {
			return
		}
	}
}

func analyze(left, right []float64, rate int) window {
	w := window{end: time.Now()}
	var sumL, sumR float64
	crossings := 0
	sign := 0
	for i := range left {
		l, r := left[i], right[i]
		w.peak = max(w.peak, math.Abs(l), math.Abs(r))
		w.diff = max(w.diff, math.Abs(l-r))
		sumL += l * l
		sumR += r * r
		if math.Abs(l) > 1e-4 {
			s := 1
			if l < 0 {
				s = -1
			}
			if sign != 0 && s != sign {
				crossings++
			}
			sign = s
		}
	}
	n := float64(len(left))
	w.rmsL = math.Sqrt(sumL / n)
	w.rmsR = math.Sqrt(sumR / n)
	w.freq = float64(crossings) / 2 / (n / float64(rate))
	return w
}

func (s *sink) add(w window) {
	s.mu.Lock()
	s.windows = append(s.windows, w)
	s.mu.Unlock()
}

// mark returns a cursor for the next window.
func (s *sink) mark() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.windows)
}

func (s *sink) since(from int) []window {
	s.mu.Lock()
	defer s.mu.Unlock()
	if from > len(s.windows) {
		return nil
	}
	return append([]window(nil), s.windows[from:]...)
}

func (s *sink) summary(from int) string {
	ws := s.since(from)
	if len(ws) > 6 {
		ws = ws[len(ws)-6:]
	}
	return fmt.Sprintf("%d windows since the mark, last %v", len(s.since(from)), ws)
}

// waitTone waits until 3 windows in a row after from carry a tone of freq.
// It returns the index of the first of them.
func (s *sink) waitTone(t *testing.T, from int, freq float64, timeout time.Duration) int {
	t.Helper()
	found := -1
	waitFor(t, timeout, fmt.Sprintf("a %.0f Hz tone in the audio output", freq), func() (bool, string) {
		ws := s.since(from)
		run := 0
		for i, w := range ws {
			if !w.tone(freq) {
				run = 0
				continue
			}
			if run++; run == 3 {
				found = from + i - 2
				return true, ""
			}
		}
		return false, s.summary(from)
	})
	return found
}

// waitQuiet waits until the output is silent: no data arrives for 400 ms, or
// the last 6 windows are silent.
func (s *sink) waitQuiet(t *testing.T, timeout time.Duration) {
	t.Helper()
	waitFor(t, timeout, "silence in the audio output", func() (bool, string) {
		s.mu.Lock()
		idle := time.Since(s.lastData) > 400*time.Millisecond
		n := len(s.windows)
		s.mu.Unlock()
		if idle {
			return true, ""
		}
		ws := s.since(max(0, n-6))
		if len(ws) < 6 {
			return false, "too few windows"
		}
		for _, w := range ws {
			if !w.silent() {
				return false, s.summary(n - 6)
			}
		}
		return true, ""
	})
}

// level returns the mean left RMS of the audible windows after from that
// carry freq. It waits until it has 8 such windows.
func (s *sink) level(t *testing.T, from int, freq float64) float64 {
	t.Helper()
	var sum float64
	waitFor(t, 10*time.Second, fmt.Sprintf("8 windows of the %.0f Hz tone", freq), func() (bool, string) {
		sum = 0
		n := 0
		for _, w := range s.since(from) {
			if w.tone(freq) {
				sum += w.rmsL
				n++
			}
		}
		if n >= 8 {
			sum /= float64(n)
			return true, ""
		}
		return false, s.summary(from)
	})
	return sum
}

// tone is one generated fixture.
type tone struct {
	path   string
	title  string // the title cliamp shows: the file name without the extension
	freq   float64
	secs   float64
	stereo bool // the right channel plays 1.5 times freq
}

// fixtureSet holds the shared fixtures. Tests copy a file before they change
// or delete it.
type fixtureSet struct {
	dir string
	// library is 4 tones of 60 seconds in one directory. A test on a busy
	// machine must end before its track does.
	library    []tone
	libraryDir string
	// short is 3 tones of 2.5 seconds in one directory.
	short    []tone
	shortDir string
	// stereo is one tone with a different frequency on each channel.
	stereo tone
	// encoded maps a file extension to a tagged 4-second tone. It is
	// empty when ffmpeg is missing.
	encoded map[string]tone
}

func makeFixtures(dir string) (*fixtureSet, error) {
	f := &fixtureSet{dir: dir, encoded: map[string]tone{}}
	f.libraryDir = filepath.Join(dir, "library")
	f.shortDir = filepath.Join(dir, "short")
	for _, spec := range []struct {
		name string
		freq float64
	}{{"01 Alpha", 300}, {"02 Bravo", 450}, {"03 Charlie", 675}, {"04 Delta", 1000}} {
		f.library = append(f.library, tone{path: filepath.Join(f.libraryDir, spec.name+".wav"), title: spec.name, freq: spec.freq, secs: 60})
	}
	for _, spec := range []struct {
		name string
		freq float64
	}{{"Echo", 350}, {"Foxtrot", 525}, {"Golf", 790}} {
		f.short = append(f.short, tone{path: filepath.Join(f.shortDir, spec.name+".wav"), title: spec.name, freq: spec.freq, secs: 2.5})
	}
	f.stereo = tone{path: filepath.Join(dir, "stereo", "Stereo.wav"), title: "Stereo", freq: 400, secs: 20, stereo: true}
	all := append(append([]tone{}, f.library...), f.short...)
	all = append(all, f.stereo)
	for _, tn := range all {
		if err := writeTone(tn); err != nil {
			return nil, err
		}
	}
	if !haveFFmpeg {
		return f, nil
	}
	src := tone{path: filepath.Join(dir, "encoded", "source.wav"), freq: 600, secs: 4}
	if err := writeTone(src); err != nil {
		return nil, err
	}
	for _, ext := range []string{"mp3", "flac", "ogg", "opus", "m4a", "wv", "mka", "mkv"} {
		tn := tone{path: filepath.Join(dir, "encoded", "tone."+ext), title: "Format " + ext, freq: src.freq, secs: src.secs}
		args := []string{"-loglevel", "error", "-y", "-i", src.path,
			"-metadata", "title=" + tn.title, "-metadata", "artist=E2E Artist",
			"-metadata", "album=E2E Album", "-metadata", "track=3"}
		switch ext {
		case "ogg":
			args = append(args, "-c:a", "libvorbis")
		case "opus":
			args = append(args, "-c:a", "libopus", "-ar", "48000")
		case "m4a":
			args = append(args, "-c:a", "aac")
		case "wv":
			args = append(args, "-c:a", "wavpack")
		}
		if out, err := exec.Command("ffmpeg", append(args, tn.path)...).CombinedOutput(); err != nil {
			// An ffmpeg build can lack an encoder. Skip that format.
			fmt.Fprintf(os.Stderr, "e2e: no %s fixture: %v: %s\n", ext, err, out)
			continue
		}
		f.encoded[ext] = tn
	}
	return f, nil
}

// writeTone writes a 16-bit stereo WAV file with a sine of half the full scale.
func writeTone(tn tone) error {
	if err := os.MkdirAll(filepath.Dir(tn.path), 0o755); err != nil {
		return err
	}
	frames := int(tn.secs * sampleRate)
	data := make([]byte, 44+frames*4)
	le := binary.LittleEndian
	copy(data[0:], "RIFF")
	le.PutUint32(data[4:], uint32(36+frames*4))
	copy(data[8:], "WAVEfmt ")
	le.PutUint32(data[16:], 16)
	le.PutUint16(data[20:], 1) // PCM
	le.PutUint16(data[22:], 2) // channels
	le.PutUint32(data[24:], sampleRate)
	le.PutUint32(data[28:], sampleRate*4)
	le.PutUint16(data[32:], 4)
	le.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	le.PutUint32(data[40:], uint32(frames*4))
	rightFreq := tn.freq
	if tn.stereo {
		rightFreq = tn.freq * 1.5
	}
	for i := 0; i < frames; i++ {
		ts := float64(i) / sampleRate
		l := 0.5 * math.Sin(2*math.Pi*tn.freq*ts)
		r := 0.5 * math.Sin(2*math.Pi*rightFreq*ts)
		le.PutUint16(data[44+i*4:], uint16(int16(l*32767)))
		le.PutUint16(data[46+i*4:], uint16(int16(r*32767)))
	}
	return os.WriteFile(tn.path, data, 0o644)
}

// requireFFmpeg skips a test that needs the encoded fixtures.
func requireFFmpeg(t *testing.T) {
	t.Helper()
	if !haveFFmpeg {
		t.Skip("ffmpeg is not installed")
	}
}
