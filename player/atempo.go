package player

// This file derives from the audio tempo filter of the aeyae project,
// yae/ffmpeg/yae_audio_tempo_filter.h and yae/ffmpeg/yae_audio_fragment.h.
// The FFT is original Go code.
//
// Copyright (c) Pavel Koshevoy
//
// License: MIT, http://www.opensource.org/licenses/mit-license.php
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to
// deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or
// sell copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS
// IN THE SOFTWARE.

import (
	"math"
	"math/bits"
	"sync/atomic"

	"github.com/gopxl/beep/v2"
)

const (
	atempoMinSpeed = 0.25
	atempoMaxSpeed = 2.0
	// atempoMinWindow is the smallest fragment length in frames.
	atempoMinWindow = 64
	// atempoBufferWindows is the input buffer size in windows.
	atempoBufferWindows = 4
)

// atempoWindow returns the fragment length for a sample rate. It is the
// smallest power of 2 that is not below rate / 24.
func atempoWindow(rate int) int {
	w := atempoMinWindow
	for w < rate/24 {
		w <<= 1
	}
	return w
}

// atempoStreamer changes the playback speed and keeps the pitch. It cuts the
// input into overlapping fragments, moves each fragment to the best match with
// the previous one and cross fades the overlap. At 1.0x it passes the audio
// through. The buffers exist only after the first stretched call.
type atempoStreamer struct {
	s     beep.Streamer
	speed *atomic.Uint64 // ratio as Float64bits, 1.0 is normal speed
	rate  int
	st    *atempoState

	realTime bool // the source plays only at 1.0x, guarded by the speaker lock
}

func newAtempoStreamer(s beep.Streamer, speed *atomic.Uint64, rate int) *atempoStreamer {
	return &atempoStreamer{s: s, speed: speed, rate: rate}
}

// Stream fills samples. At speed 1.0 and for a RealTime source, it reads the
// source directly when it holds no buffered state.
func (a *atempoStreamer) Stream(samples [][2]float64) (int, bool) {
	speed := math.Float64frombits(a.speed.Load())
	if speed <= 0 || speed == 1.0 || a.realTime {
		if a.st == nil || a.st.idle() {
			return a.s.Stream(samples)
		}
		return a.leave(samples)
	}

	st := a.st
	if st == nil {
		st = newAtempoState(atempoWindow(a.rate))
		a.st = st
	}
	st.leaving = false
	st.setTempo(speed)
	n := 0
	for n < len(samples) {
		if st.outRd == st.outWr && !st.hop(a.s) {
			break
		}
		c := copy(samples[n:], st.out[st.outRd:st.outWr])
		st.outRd += c
		n += c
	}
	return n, n > 0
}

// leave plays out the buffered state after a change to 1.0x. It sends the
// queued output, then the input after the last fragment middle, then it reads
// the source again from the matching position.
func (a *atempoStreamer) leave(samples [][2]float64) (int, bool) {
	st := a.st
	n := copy(samples, st.out[st.outRd:st.outWr])
	st.outRd += n
	if n == len(samples) {
		return n, true
	}
	if !st.leaving {
		st.leaving = true
		st.resPos = st.prevPos + int64(st.w/2)
		if st.done {
			st.resPos = st.base + int64(st.inN)
		}
	}
	end := st.base + int64(st.inN)
	if st.eof {
		end = min(end, st.length)
	}
	if st.resPos < end {
		i := int(st.resPos - st.base)
		c := copy(samples[n:], st.in[i:int(end-st.base)])
		st.resPos += int64(c)
		n += c
		if n == len(samples) {
			return n, true
		}
	}
	eof := st.eof
	st.clear()
	if eof {
		return n, n > 0
	}
	m, ok := a.s.Stream(samples[n:])
	n += m
	return n, ok || n > 0
}

// Reset discards the buffered state after a track change or seek.
func (a *atempoStreamer) Reset() {
	if a == nil || a.st == nil {
		return
	}
	a.st.clear()
}

func (a *atempoStreamer) Err() error {
	return a.s.Err()
}

// atempoState holds the buffers and the position of one stretch run.
type atempoState struct {
	w int // fragment length in frames, a power of 2
	n int // FFT size, 2w

	ramp []float64    // fade in of the new fragment, w/2 values
	tw   []complex128 // FFT twiddle factors
	rev  []int32      // FFT bit reverse table
	z, x []complex128 // FFT work arrays

	prevMono, curMono []float64 // mono mix of the previous and the new fragment

	in     [][2]float64 // input frames from logical index base
	base   int64
	inN    int
	eof    bool
	length int64 // input length in frames, valid when eof

	out          [][2]float64 // output of the last hop
	outRd, outWr int

	tempo     float64
	originIn  int64 // input position at the origin
	originOut int64 // output position at the origin
	prevPos   int64 // input start of the previous fragment
	prevOut   int64 // output start of the previous fragment
	primed    bool  // prevMono holds the first fragment
	done      bool  // the last output frame is queued

	leaving bool  // a change to 1.0x is draining the input
	resPos  int64 // next input frame to send while leaving
}

func newAtempoState(w int) *atempoState {
	n := 2 * w
	st := &atempoState{
		w:        w,
		n:        n,
		ramp:     make([]float64, w/2),
		tw:       make([]complex128, n/2),
		rev:      make([]int32, n),
		z:        make([]complex128, n),
		x:        make([]complex128, n),
		prevMono: make([]float64, w),
		curMono:  make([]float64, w),
		in:       make([][2]float64, atempoBufferWindows*w),
		out:      make([][2]float64, w),
	}
	for i := range st.ramp {
		st.ramp[i] = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(w)))
	}
	for k := range st.tw {
		s, c := math.Sincos(-2 * math.Pi * float64(k) / float64(n))
		st.tw[k] = complex(c, s)
	}
	shift := 32 - bits.Len32(uint32(n-1))
	for i := range st.rev {
		st.rev[i] = int32(bits.Reverse32(uint32(i)) >> shift)
	}
	st.clear()
	return st
}

// clear returns the state to the start of a stream. The buffers stay.
func (a *atempoState) clear() {
	h := int64(a.w / 2)
	// The first fragment starts half a window before the input, so the first
	// output frame is the first input frame.
	a.base = -int64(a.w)
	a.inN = a.w
	clear(a.in[:a.w])
	a.eof = false
	a.length = 0
	a.outRd, a.outWr = 0, 0
	a.prevPos = -h
	a.prevOut = -h
	a.originIn = 0
	a.originOut = 0
	a.primed = false
	a.done = false
	a.leaving = false
}

// idle reports that the state holds no audio, so the source can be read
// directly.
func (a *atempoState) idle() bool {
	return !a.primed && a.outRd == a.outWr
}

// setTempo sets the speed. A change moves the origin to the previous fragment,
// so the input position does not jump.
func (a *atempoState) setTempo(t float64) {
	t = max(atempoMinSpeed, min(atempoMaxSpeed, t))
	if t == a.tempo {
		return
	}
	h := int64(a.w / 2)
	a.originIn = a.prevPos + h
	a.originOut = a.prevOut + h
	a.tempo = t
}

// hop queues the next w/2 output frames. It returns false when the stream is
// at its end and no frame is left.
func (a *atempoState) hop(src beep.Streamer) bool {
	if a.done {
		// The source may hold new audio, for example after a gapless swap.
		a.clear()
	}
	w, h := a.w, a.w/2
	q0 := a.prevOut + int64(h)

	// Nominal input start of the new fragment, on the line of the origin.
	ideal := float64(a.originIn) + float64(q0+int64(h)-a.originOut)*a.tempo
	c := max(int64(math.Round(ideal))-int64(h), a.prevPos)

	a.compact(a.prevPos)
	a.fill(src, max(c+int64(h+w), a.prevPos+int64(w)))

	qmax := int64(math.MaxInt64)
	m := h
	if a.eof {
		qmax = a.originOut + int64(math.Ceil(float64(a.length-a.originIn)/a.tempo))
		if q0 >= qmax {
			a.done = true
			return false
		}
		// The last hop writes m frames. The new fragment must hold real input
		// for all of them, or the tail fades to zero.
		m = int(min(int64(h), qmax-q0))
		c = max(min(c, a.length-int64(m)), a.prevPos)
	}

	if !a.primed {
		a.mono(a.prevMono, a.prevPos)
		a.primed = true
	}
	a.mono(a.curMono, c)
	cp := a.align(c, m)

	prev := a.in[int(a.prevPos-a.base)+h:]
	cur := a.in[int(cp-a.base):]
	// At the end of the source, a fragment is real only up to the length.
	// Where one side has ended, the other side plays alone.
	pv, cv := m, m
	if a.eof {
		pv = int(max(0, min(int64(m), a.length-a.prevPos-int64(h))))
		cv = int(max(0, min(int64(m), a.length-cp)))
	}
	for i := range m {
		p, q := prev[i], cur[i]
		switch r := a.ramp[i]; {
		case cp+int64(i) < 0 || i >= cv:
			a.out[i] = p
		case i >= pv:
			a.out[i] = q
		default:
			a.out[i] = [2]float64{p[0] + r*(q[0]-p[0]), p[1] + r*(q[1]-p[1])}
		}
	}
	a.outRd, a.outWr = 0, m

	if cp == c {
		a.prevMono, a.curMono = a.curMono, a.prevMono
	} else {
		a.mono(a.prevMono, cp)
	}
	a.prevPos = cp
	a.prevOut = q0
	if q0+int64(m) >= qmax {
		a.done = true
	}
	return true
}

// compact drops the input frames before keep.
func (a *atempoState) compact(keep int64) {
	d := int(keep - a.base)
	if d <= 0 {
		return
	}
	d = min(d, a.inN)
	copy(a.in, a.in[d:a.inN])
	a.inN -= d
	a.base += int64(d)
}

// fill reads the source until the input buffer holds frames up to the logical
// index end. At the end of the source it pads zeros.
func (a *atempoState) fill(src beep.Streamer, end int64) {
	want := min(int(end-a.base), len(a.in))
	for !a.eof && a.inN < want {
		n, _ := src.Stream(a.in[a.inN:want])
		if n <= 0 {
			a.eof = true
			a.length = a.base + int64(a.inN)
			break
		}
		a.inN += n
	}
	if a.eof && a.inN < want {
		clear(a.in[a.inN:want])
		a.inN = want
	}
}

// mono writes the mono mix of the window at logical index pos. Each frame
// takes the channel with the larger amplitude.
func (a *atempoState) mono(dst []float64, pos int64) {
	src := a.in[int(pos-a.base):]
	for i := range dst {
		l, r := src[i][0], src[i][1]
		if math.Abs(r) > math.Abs(l) {
			l = r
		}
		dst[i] = l
	}
}

// align returns the start of the new fragment, from w/2 - w/16 frames before to
// w/2 frames after the nominal start c, that best continues the previous
// fragment. The score is the cross correlation of the two windows, weighted to
// prefer a small move.
func (a *atempoState) align(c int64, m int) int64 {
	w, h := a.w, a.w/2
	lo := max(c-int64(h)+int64(w/16), a.prevPos)
	hi := c + int64(h)
	if a.eof {
		hi = max(min(hi, a.length-int64(m)), a.prevPos)
	}
	if lo >= hi {
		return hi
	}

	// One FFT carries both signals: previous in the real part, new in the
	// imaginary part.
	z, x := a.z, a.x
	for i := range w {
		z[i] = complex(a.prevMono[i], a.curMono[i])
	}
	clear(z[w:])
	a.fft(z)

	// Conjugate of the cross spectrum, so a forward FFT gives the correlation.
	mask := a.n - 1
	for k := 0; k <= a.n/2; k++ {
		zk, zm := z[k], z[(a.n-k)&mask]
		a2 := complex(real(zk)+real(zm), -imag(zk)+imag(zm))
		b2 := complex(real(zk)-real(zm), imag(zk)+imag(zm))
		v := a2 * complex(imag(b2), -real(b2))
		x[k] = v
		x[(a.n-k)&mask] = complex(real(v), -imag(v))
	}
	a.fft(x)

	best := max(lo, min(c, hi))
	bestScore := 0.0
	r := float64(h + 1)
	for cc := lo; cc <= hi; cc++ {
		d := float64(cc-c) / r
		score := real(x[int(c-cc)+h]) * (1 - d*d)
		if score > bestScore {
			bestScore = score
			best = cc
		}
	}
	return best
}

// fft is an in place radix 2 FFT of size n.
func (a *atempoState) fft(d []complex128) {
	n := a.n
	for i, j := range a.rev {
		if i < int(j) {
			d[i], d[j] = d[j], d[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size / 2
		step := n / size
		for start := 0; start < n; start += size {
			lo := d[start : start+half]
			hi := d[start+half : start+size]
			for k := range lo {
				t := hi[k] * a.tw[k*step]
				lo[k], hi[k] = lo[k]+t, lo[k]-t
			}
		}
	}
}
