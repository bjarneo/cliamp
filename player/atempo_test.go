package player

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/cmplx"
	"os/exec"
	"sync/atomic"
	"testing"
)

// sliceSource is a finite source. It returns 0 frames at the end.
type sliceSource struct {
	buf [][2]float64
	pos int
}

func (s *sliceSource) Stream(out [][2]float64) (int, bool) {
	n := copy(out, s.buf[s.pos:])
	s.pos += n
	return n, n > 0
}

func (s *sliceSource) Err() error { return nil }

// loopSource repeats its buffer without end.
type loopSource struct {
	buf [][2]float64
	pos int
}

func (l *loopSource) Stream(out [][2]float64) (int, bool) {
	for i := range out {
		out[i] = l.buf[l.pos]
		if l.pos++; l.pos == len(l.buf) {
			l.pos = 0
		}
	}
	return len(out), true
}

func (l *loopSource) Err() error { return nil }

// speechLike makes a stereo signal of voiced syllables. Each syllable is a
// pulse train. Each pulse is a damped tone, as a formant rings after a glottal
// pulse. The pitch moves between 103 and 127 Hz and every syllable has its own
// formant.
func speechLike(rate int, seconds float64) [][2]float64 {
	n := int(seconds * float64(rate))
	out := make([][2]float64, n)
	formants := []float64{500, 800, 1200, 1800, 2400, 700}
	syl := int(0.25 * float64(rate))
	voiced := int(0.18 * float64(rate))
	tau := 0.003 * float64(rate)
	for start, k := 0, 0; start < n; start, k = start+syl, k+1 {
		f := formants[k%len(formants)]
		for pos := 0.0; pos < float64(voiced); {
			t := float64(start) + pos
			f0 := 115 + 12*math.Sin(2*math.Pi*0.9*t/float64(rate))
			for j := 0; j < int(6*tau) && int(t)+j < n; j++ {
				v := 0.8 * math.Exp(-float64(j)/tau) * math.Cos(2*math.Pi*f*float64(j)/float64(rate))
				out[int(t)+j][0] += v
				out[int(t)+j][1] += 0.7 * v
			}
			pos += float64(rate) / f0
		}
	}
	return out
}

func tone(rate int, freq float64, n int) [][2]float64 {
	out := make([][2]float64, n)
	for i := range out {
		v := 0.5 * math.Sin(2*math.Pi*freq*float64(i)/float64(rate))
		out[i] = [2]float64{v, -v}
	}
	return out
}

func newTestAtempo(src beepStreamer, rate int, speed float64) (*atempoStreamer, *atomic.Uint64) {
	sp := new(atomic.Uint64)
	sp.Store(math.Float64bits(speed))
	return newAtempoStreamer(src, sp, rate), sp
}

// beepStreamer is the source interface of the stage under test.
type beepStreamer interface {
	Stream([][2]float64) (int, bool)
	Err() error
}

func renderAtempo(in [][2]float64, rate int, speed float64, chunk int) [][2]float64 {
	a, _ := newTestAtempo(&sliceSource{buf: in}, rate, speed)
	var out [][2]float64
	buf := make([][2]float64, chunk)
	for {
		n, _ := a.Stream(buf)
		if n == 0 {
			return out
		}
		out = append(out, buf[:n]...)
	}
}

func ffmpegAtempo(t *testing.T, in [][2]float64, rate int, speed float64) [][2]float64 {
	t.Helper()
	var raw bytes.Buffer
	for _, f := range in {
		binary.Write(&raw, binary.LittleEndian, float32(f[0]))
		binary.Write(&raw, binary.LittleEndian, float32(f[1]))
	}
	cmd := exec.Command("ffmpeg", "-v", "error", "-f", "f32le", "-ar", fmt.Sprint(rate), "-ac", "2", "-i", "pipe:0",
		"-af", fmt.Sprintf("atempo=%g", speed), "-f", "f32le", "-ar", fmt.Sprint(rate), "-ac", "2", "pipe:1")
	cmd.Stdin = &raw
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, errBuf.String())
	}
	b := out.Bytes()
	res := make([][2]float64, len(b)/8)
	for i := range res {
		res[i][0] = float64(math.Float32frombits(binary.LittleEndian.Uint32(b[i*8:])))
		res[i][1] = float64(math.Float32frombits(binary.LittleEndian.Uint32(b[i*8+4:])))
	}
	return res
}

// blockMatch returns, for each loud block of a, the best normalised
// correlation with b within maxLag frames. It compares the waveform and
// allows a shift, because 2 splices that differ by a few frames are both right.
func blockMatch(a, b [][2]float64, block, maxLag int) []float64 {
	var corr []float64
	for s := 2 * block; s+block+maxLag < min(len(a), len(b))-2*block; s += block {
		var ea float64
		for i := s; i < s+block; i++ {
			ea += a[i][0] * a[i][0]
		}
		if ea < 0.01*float64(block) {
			continue
		}
		best := -1.0
		for lag := -maxLag; lag <= maxLag; lag += 2 {
			var cr, eb float64
			for i := s; i < s+block; i++ {
				cr += a[i][0] * b[i+lag][0]
				eb += b[i+lag][0] * b[i+lag][0]
			}
			if eb > 0 {
				best = math.Max(best, cr/math.Sqrt(ea*eb))
			}
		}
		corr = append(corr, best)
	}
	return corr
}

func meanMin(v []float64) (mean, lowest float64) {
	lowest = math.Inf(1)
	for _, x := range v {
		mean += x
		lowest = math.Min(lowest, x)
	}
	return mean / float64(len(v)), lowest
}

// pulseStats finds the pulses of a speechLike signal. It returns the number
// of pulses and the number of gaps inside a syllable that are not a pitch
// period. A repeated pulse makes a short gap and a dropped pulse makes a long
// one.
func pulseStats(x [][2]float64, rate int) (count, bad int) {
	tMin := float64(rate) / 130
	tMax := float64(rate) / 100
	last := -1
	for i := 0; i < len(x); {
		if math.Abs(x[i][0]) < 0.3 {
			i++
			continue
		}
		// The pulse peak is the largest sample within 1 ms.
		pk, at := 0.0, i
		for j := i; j < min(i+rate/1000, len(x)); j++ {
			if a := math.Abs(x[j][0]); a > pk {
				pk, at = a, j
			}
		}
		count++
		if gap := float64(at - last); last >= 0 && gap < 2*tMax && (gap < 0.8*tMin || gap > 1.2*tMax) {
			bad++
		}
		last = at
		i = at + int(tMin*0.5)
	}
	return count, bad
}

// naiveOLA stretches without the search for the best match. It fades from one
// fragment to the next at fixed positions. It is the control of the pulse test.
func naiveOLA(in [][2]float64, rate int, speed float64) [][2]float64 {
	w := atempoWindow(rate)
	h := w / 2
	out := append([][2]float64(nil), in[:h]...)
	for k := 1; ; k++ {
		cur := int(math.Round(float64(k*h) * speed))
		prev := int(math.Round(float64((k-1)*h) * speed))
		if cur+w > len(in) {
			return out
		}
		for i := range h {
			a, b := in[prev+h+i], in[cur+i]
			r := 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(w)))
			out = append(out, [2]float64{a[0] + r*(b[0]-a[0]), a[1] + r*(b[1]-a[1])})
		}
	}
}

// 779-1: the output matches ffmpeg atempo. The 2 methods share the design and
// differ in the weight of the search and in the fade, so the splices differ by
// a few frames. The test compares the waveform of each 1024 frame block under
// a shift of 1600 frames, and the length within 1 window. The measured mean is
// 0.97 to 0.99 and the lowest value 0.86. A stretch without the search scores
// a mean of 0.69 to 0.78 and a lowest value of 0.31.
func TestAtempoMatchesFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	const rate = 44100
	in := speechLike(rate, 4)
	tests := []struct {
		speed         float64
		minMean, minB float64
	}{
		{0.75, 0.95, 0.75},
		{1.5, 0.95, 0.75},
		{2.0, 0.95, 0.75},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%.2fx", tt.speed), func(t *testing.T) {
			got := renderAtempo(in, rate, tt.speed, 1024)
			want := ffmpegAtempo(t, in, rate, tt.speed)
			if d := len(got) - len(want); d < -atempoWindow(rate) || d > atempoWindow(rate) {
				t.Errorf("length %d, ffmpeg %d, difference above 1 window", len(got), len(want))
			}
			corr := blockMatch(got, want, 1024, 1600)
			if len(corr) < 20 {
				t.Fatalf("only %d blocks compared", len(corr))
			}
			mean, lowest := meanMin(corr)
			t.Logf("blocks %d mean %.3f lowest %.3f length %d ffmpeg %d", len(corr), mean, lowest, len(got), len(want))
			if mean < tt.minMean || lowest < tt.minB {
				t.Errorf("mean %.3f lowest %.3f, want at least %.2f and %.2f", mean, lowest, tt.minMean, tt.minB)
			}
		})
	}
}

// The pulses of a voiced signal keep their period and none repeats or drops.
// The naive stretch fails the same check.
func TestAtempoSpeechNoRepeatOrDrop(t *testing.T) {
	tests := []struct {
		rate  int
		speed float64
	}{
		{44100, 1.5},
		{44100, 2.0},
		{48000, 1.5},
		{22050, 2.0},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%d/%.1fx", tt.rate, tt.speed), func(t *testing.T) {
			in := speechLike(tt.rate, 4)
			inCount, inBad := pulseStats(in, tt.rate)
			if inBad != 0 {
				t.Fatalf("input has %d bad gaps", inBad)
			}
			want := float64(inCount) / tt.speed
			count, bad := pulseStats(renderAtempo(in, tt.rate, tt.speed, 1024), tt.rate)
			t.Logf("pulses %d want %.0f bad %d", count, want, bad)
			if bad != 0 {
				t.Errorf("%d pulse gaps are not a pitch period", bad)
			}
			if math.Abs(float64(count)-want) > 0.1*want {
				t.Errorf("pulses = %d, want %.0f within 10%%", count, want)
			}
			nCount, nBad := pulseStats(naiveOLA(in, tt.rate, tt.speed), tt.rate)
			if nBad < nCount/10 {
				t.Errorf("control: naive stretch has %d bad gaps of %d pulses, want at least 10%%", nBad, nCount)
			}
		})
	}
}

// 779-2 and 779-4: every speed plays, the length follows the speed, and the
// stage keeps the tail and the pitch.
func TestAtempoLengthTailAndPitch(t *testing.T) {
	speeds := []float64{0.25, 0.5, 0.75, 1.25, 1.5, 1.75, 2.0}
	for _, rate := range []int{22050, 44100, 192000} {
		for _, speed := range speeds {
			t.Run(fmt.Sprintf("%d/%.2fx", rate, speed), func(t *testing.T) {
				n := rate * 2
				in := tone(rate, 440, n)
				out := renderAtempo(in, rate, speed, 1000)
				want := int(math.Ceil(float64(n) / speed))
				if len(out) != want {
					t.Fatalf("length = %d, want %d", len(out), want)
				}
				var peak float64
				for _, f := range out {
					if math.IsNaN(f[0]) || math.IsNaN(f[1]) {
						t.Fatal("output has NaN")
					}
					peak = math.Max(peak, math.Abs(f[0]))
				}
				if peak > 0.55 {
					t.Errorf("peak = %.3f, want at most 0.55", peak)
				}
				// Count rising zero crossings in the middle half.
				lo, hi := len(out)/4, 3*len(out)/4
				cross := 0
				for i := lo + 1; i < hi; i++ {
					if out[i-1][0] < 0 && out[i][0] >= 0 {
						cross++
					}
				}
				freq := float64(cross) * float64(rate) / float64(hi-lo)
				if math.Abs(freq-440) > 15 {
					t.Errorf("pitch = %.1f Hz, want 440", freq)
				}
				// The tail keeps its level up to the last 5 ms.
				tail := out[len(out)-rate/200-rate/100 : len(out)-rate/200]
				var e float64
				for _, f := range tail {
					e += f[0] * f[0]
				}
				if rms := math.Sqrt(e / float64(len(tail))); rms < 0.2 {
					t.Errorf("tail rms = %.3f, want at least 0.2 (input 0.354)", rms)
				}
			})
		}
	}
}

// Short and empty streams end with the exact length. The chunk size of the
// caller does not change the output.
func TestAtempoShortStreamsAndChunks(t *testing.T) {
	const rate = 44100
	for _, n := range []int{0, 1, 100, 1024, 2048, 5000} {
		for _, speed := range []float64{0.25, 1.5, 2.0} {
			in := tone(rate, 440, n)
			out := renderAtempo(in, rate, speed, 777)
			if want := int(math.Ceil(float64(n) / speed)); len(out) != want {
				t.Errorf("n=%d speed=%.2f: length %d, want %d", n, speed, len(out), want)
			}
		}
	}
	in := speechLike(rate, 1)
	a := renderAtempo(in, rate, 1.5, 1)
	b := renderAtempo(in, rate, 1.5, 5000)
	if len(a) != len(b) {
		t.Fatalf("chunk 1 gives %d frames, chunk 5000 gives %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("output differs at frame %d", i)
		}
	}
}

// 779-3: at 1.0x the stage reads the source and allocates nothing.
func TestAtempoPassthroughNoAlloc(t *testing.T) {
	for _, speed := range []float64{1.0, 0} {
		src := &loopSource{buf: speechLike(44100, 1)}
		a, _ := newTestAtempo(src, 44100, speed)
		buf := make([][2]float64, 512)
		a.Stream(buf)
		want := make([][2]float64, 512)
		ref := &loopSource{buf: src.buf, pos: src.pos}
		ref.Stream(want)
		a.Stream(buf)
		for i := range buf {
			if buf[i] != want[i] {
				t.Fatalf("speed %v: frame %d = %v, want %v", speed, i, buf[i], want[i])
			}
		}
		if allocs := testing.AllocsPerRun(100, func() { a.Stream(buf) }); allocs != 0 {
			t.Errorf("speed %v: %v allocations per call, want 0", speed, allocs)
		}
		if a.st != nil {
			t.Errorf("speed %v: buffers exist", speed)
		}
	}
}

// 779-3: after a change from 2x to 1.0x the stream continues from the
// matching input frame, with no gap and no repeat.
func TestAtempoReturnTo1xContinues(t *testing.T) {
	const rate = 44100
	const total = rate * 3
	ramp := make([][2]float64, total)
	for i := range ramp {
		ramp[i] = [2]float64{float64(i), float64(i)}
	}
	for _, speed := range []float64{2.0, 1.5, 0.5} {
		for _, pre := range []int{1000, 5000, 7777} {
			a, sp := newTestAtempo(&sliceSource{buf: ramp}, rate, speed)
			first := make([][2]float64, pre)
			if n, _ := a.Stream(first); n != pre {
				t.Fatalf("first stream = %d", n)
			}
			pending := a.st.outWr - a.st.outRd
			wantNext := float64(a.st.prevPos + int64(a.st.w/2))
			sp.Store(math.Float64bits(1.0))
			var rest [][2]float64
			buf := make([][2]float64, 999)
			for {
				n, _ := a.Stream(buf)
				if n == 0 {
					break
				}
				rest = append(rest, buf[:n]...)
			}
			if len(rest) <= pending {
				t.Fatalf("speed %v pre %d: only %d frames after the change", speed, pre, len(rest))
			}
			lastStretched := first[pre-1][0]
			if pending > 0 {
				lastStretched = rest[pending-1][0]
			}
			cont := rest[pending:]
			if math.Abs(cont[0][0]-wantNext) > 0.5 {
				t.Errorf("speed %v pre %d: continues at %v, want %v", speed, pre, cont[0][0], wantNext)
			}
			if math.Abs(cont[0][0]-lastStretched-1) > 0.5 {
				t.Errorf("speed %v pre %d: last stretched frame %v, continues at %v", speed, pre, lastStretched, cont[0][0])
			}
			for i := 1; i < len(cont); i++ {
				if cont[i][0] != cont[i-1][0]+1 {
					t.Fatalf("speed %v pre %d: frame %d = %v after %v", speed, pre, i, cont[i][0], cont[i-1][0])
				}
			}
			if last := cont[len(cont)-1][0]; last != total-1 {
				t.Errorf("speed %v pre %d: last frame %v, want %d", speed, pre, last, total-1)
			}
			if !a.st.idle() {
				t.Errorf("speed %v pre %d: state not idle after return", speed, pre)
			}
		}
	}
}

// 779-5: the stage allocates nothing in steady state, also when the speed
// changes, and Reset starts a clean run.
func TestAtempoSteadyStateNoAllocs(t *testing.T) {
	for _, rate := range []int{22050, 44100, 192000} {
		src := &loopSource{buf: speechLike(rate, 2)}
		a, sp := newTestAtempo(src, rate, 1.5)
		buf := make([][2]float64, 1024)
		for range 40 {
			a.Stream(buf)
		}
		for _, speed := range []float64{1.5, 2.0, 0.25, 1.75} {
			sp.Store(math.Float64bits(speed))
			a.Stream(buf)
			allocs := testing.AllocsPerRun(50, func() {
				for range 8 {
					a.Stream(buf)
				}
			})
			if allocs != 0 {
				t.Errorf("rate %d speed %v: %v allocations, want 0", rate, speed, allocs)
			}
		}
	}
}

func TestAtempoResetStartsClean(t *testing.T) {
	const rate = 44100
	in := speechLike(rate, 2)
	want := renderAtempo(in, rate, 1.5, 1024)

	src := &sliceSource{buf: in}
	a, _ := newTestAtempo(src, rate, 1.5)
	buf := make([][2]float64, 3000)
	a.Stream(buf)
	a.Reset()
	if !a.st.idle() {
		t.Fatal("state not idle after Reset")
	}
	src.pos = 0
	var got [][2]float64
	chunk := make([][2]float64, 1024)
	for {
		n, _ := a.Stream(chunk)
		if n == 0 {
			break
		}
		got = append(got, chunk[:n]...)
	}
	if len(got) != len(want) {
		t.Fatalf("length after Reset = %d, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("frame %d differs after Reset", i)
		}
	}
	(*atempoStreamer)(nil).Reset()
}

// A change between 2 stretch speeds keeps the input position.
func TestAtempoSpeedChangeKeepsPosition(t *testing.T) {
	const rate = 44100
	const total = rate * 6
	ramp := make([][2]float64, total)
	for i := range ramp {
		ramp[i] = [2]float64{float64(i) / total, float64(i) / total}
	}
	a, sp := newTestAtempo(&sliceSource{buf: ramp}, rate, 2.0)
	buf := make([][2]float64, 1024)
	var out [][2]float64
	for k := 0; ; k++ {
		if k == 40 {
			sp.Store(math.Float64bits(1.0 / 4))
		}
		if k == 80 {
			sp.Store(math.Float64bits(1.5))
		}
		n, _ := a.Stream(buf)
		if n == 0 {
			break
		}
		out = append(out, buf[:n]...)
	}
	// The ramp is the input position. It never jumps and never goes back
	// by more than half a window.
	for i := 1; i < len(out); i++ {
		d := (out[i][0] - out[i-1][0]) * total
		if d > 2*float64(atempoWindow(rate)) || d < -float64(atempoWindow(rate)) {
			t.Fatalf("input position moves by %.0f frames at output frame %d", d, i)
		}
	}
	if last := out[len(out)-1][0]; last < 0.95 {
		t.Errorf("last input position %.3f, want near 1", last)
	}
}

func TestAtempoErrFromSource(t *testing.T) {
	a, _ := newTestAtempo(&fakeStreamer{}, 44100, 1.5)
	if err := a.Err(); err != nil {
		t.Errorf("Err() = %v, want nil", err)
	}
}

func TestAtempoWindow(t *testing.T) {
	tests := map[int]int{22050: 1024, 44100: 2048, 48000: 2048, 96000: 4096, 192000: 8192, 8000: 512, 1000: 64}
	for rate, want := range tests {
		if got := atempoWindow(rate); got != want {
			t.Errorf("atempoWindow(%d) = %d, want %d", rate, got, want)
		}
	}
}

func TestAtempoFFT(t *testing.T) {
	st := newAtempoState(8)
	d := make([]complex128, st.n)
	for i := range d {
		d[i] = complex(math.Sin(float64(i)*1.3)+0.2*float64(i), math.Cos(float64(i)*0.7))
	}
	want := make([]complex128, st.n)
	for k := range want {
		for i, v := range d {
			want[k] += v * cmplx.Exp(complex(0, -2*math.Pi*float64(k*i)/float64(st.n)))
		}
	}
	st.fft(d)
	for k := range d {
		if cmplx.Abs(d[k]-want[k]) > 1e-9 {
			t.Fatalf("bin %d = %v, want %v", k, d[k], want[k])
		}
	}
}

// The FFT route of align gives the cross correlation of the 2 windows, up to
// one constant factor.
func TestAtempoCorrelation(t *testing.T) {
	st := newAtempoState(64)
	w := st.w
	for i := range w {
		st.prevMono[i] = math.Sin(float64(i)*0.31) + 0.3*math.Cos(float64(i*i)*0.01)
		st.curMono[i] = math.Cos(float64(i)*0.23) - 0.2*float64(i%7)
	}
	st.align(0, w/2)
	var scale float64
	for lag := 0; lag <= w; lag++ {
		var c float64
		for i := 0; i+lag < w; i++ {
			c += st.prevMono[i+lag] * st.curMono[i]
		}
		got := real(st.x[lag])
		if lag == 0 {
			scale = got / c
		}
		if math.Abs(got-scale*c) > 1e-6*math.Abs(scale) {
			t.Fatalf("lag %d: %v, want %v", lag, got, scale*c)
		}
	}
	if scale <= 0 {
		t.Errorf("scale = %v, want positive", scale)
	}
}

func BenchmarkSpeed1x(b *testing.B) {
	var speed atomic.Uint64
	speed.Store(math.Float64bits(1.0))
	ss := newAtempoStreamer(&noopStreamer{}, &speed, 44100)
	buf := make([][2]float64, 1024)
	b.ReportAllocs()
	for b.Loop() {
		ss.Stream(buf)
	}
}

func BenchmarkSpeedNew(b *testing.B) {
	var speed atomic.Uint64
	speed.Store(math.Float64bits(1.0))
	src := &noopStreamer{}
	b.ReportAllocs()
	for b.Loop() {
		_ = newAtempoStreamer(src, &speed, 44100)
	}
}

// BenchmarkAtempo reports the cost of 1 second of audio.
func BenchmarkAtempo(b *testing.B) {
	for _, rate := range []int{44100, 192000} {
		for _, speed := range []float64{1.5, 2.0} {
			b.Run(fmt.Sprintf("rate%d/x%.1f", rate, speed), func(b *testing.B) {
				a, _ := newTestAtempo(&loopSource{buf: speechLike(rate, 2)}, rate, speed)
				out := make([][2]float64, 1024)
				chunks := rate / len(out)
				for range 8 {
					a.Stream(out)
				}
				b.ReportAllocs()
				for b.Loop() {
					for range chunks {
						a.Stream(out)
					}
				}
				audio := float64(chunks*len(out)) / float64(rate)
				b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/audio, "ns/audio-s")
			})
		}
	}
}

// sineStreamer generates a sine wave for tests.
type sineStreamer struct {
	freq  float64
	sr    float64
	pos   int
	count int
}

func (s *sineStreamer) Stream(samples [][2]float64) (int, bool) {
	n := min(len(samples), s.count-s.pos)
	if n <= 0 {
		return 0, false
	}
	for i := range n {
		val := math.Sin(2 * math.Pi * s.freq * float64(s.pos+i) / s.sr)
		samples[i] = [2]float64{val, val}
	}
	s.pos += n
	return n, true
}

func (s *sineStreamer) Err() error { return nil }
