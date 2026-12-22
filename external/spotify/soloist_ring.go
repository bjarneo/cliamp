package spotify

import (
	"encoding/binary"
	"io"
	"math"
	"sync"
)

// pcmRing is a bounded, thread-safe circular buffer of stereo float64 frames
// fed by a PCM capture reader and drained by Beep's Stream.
// When inactive (paused or idle), incoming frames are discarded so the capture
// pipe never backs up.
type pcmRing struct {
	mu      sync.Mutex
	readyCh chan struct{}
	buf     [][2]float64
	head    int
	count   int
	active  bool
	closed  bool
	eof     bool
	err     error
}

func newPCMRing(capacityFrames int) *pcmRing {
	if capacityFrames < 1024 {
		capacityFrames = 1024
	}
	return &pcmRing{
		readyCh: make(chan struct{}, 1),
		buf:     make([][2]float64, capacityFrames),
	}
}

func (r *pcmRing) signal() {
	select {
	case r.readyCh <- struct{}{}:
	default:
	}
}

// Ready returns a channel signaled whenever frames, EOF, or errors arrive.
func (r *pcmRing) Ready() <-chan struct{} {
	return r.readyCh
}

// SetActive enables or disables capturing incoming PCM frames into the ring.
// Disabling clears buffered frames immediately.
func (r *pcmRing) SetActive(active bool) {
	r.mu.Lock()
	r.active = active
	if !active {
		r.head = 0
		r.count = 0
	}
	r.mu.Unlock()
	r.signal()
}

// Reset discards all buffered frames without changing active state.
func (r *pcmRing) Reset() {
	r.mu.Lock()
	r.head = 0
	r.count = 0
	r.mu.Unlock()
	r.signal()
}

// WriteFloat32LE decodes interleaved stereo float32le bytes (8 bytes per frame)
// and appends them into the ring when active. Overflow drops the oldest frames
// to keep latency tightly bounded.
func (r *pcmRing) WriteFloat32LE(raw []byte) {
	frames := len(raw) / 8
	if frames == 0 {
		return
	}
	r.mu.Lock()
	if r.closed || !r.active {
		r.mu.Unlock()
		return
	}
	capN := len(r.buf)
	for i := range frames {
		off := i * 8
		l := decodeFloat32Bits(binary.LittleEndian.Uint32(raw[off : off+4]))
		ri := decodeFloat32Bits(binary.LittleEndian.Uint32(raw[off+4 : off+8]))
		if r.count == capN {
			r.buf[r.head] = [2]float64{l, ri}
			r.head = (r.head + 1) % capN
		} else {
			tail := (r.head + r.count) % capN
			r.buf[tail] = [2]float64{l, ri}
			r.count++
		}
	}
	r.mu.Unlock()
	r.signal()
}

// readFloat32LE copies interleaved stereo float32le PCM from src into the
// ring until src fails, and returns that error. It keeps a frame that a read
// splits, so the channels stay aligned.
func (r *pcmRing) readFloat32LE(src io.Reader) error {
	const frameBytes = 8 // stereo float32le = 2 * 4 bytes
	buf := make([]byte, 32768)
	var rem [frameBytes]byte
	remN := 0

	for {
		n, err := src.Read(buf[remN:])
		if n > 0 {
			if remN > 0 {
				copy(buf[:remN], rem[:remN])
			}
			total := remN + n
			aligned := total - (total % frameBytes)
			if aligned > 0 {
				r.WriteFloat32LE(buf[:aligned])
			}
			remN = total - aligned
			if remN > 0 {
				copy(rem[:remN], buf[aligned:total])
			}
		}
		if err != nil {
			return err
		}
	}
}

func decodeFloat32Bits(bits uint32) float64 {
	if bits&0x7f800000 == 0x7f800000 {
		return 0 // reject NaN / Inf
	}
	return float64(math.Float32frombits(bits))
}

// ReadFrames copies up to len(dst) frames from the ring without blocking.
func (r *pcmRing) ReadFrames(dst [][2]float64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count == 0 || len(dst) == 0 {
		return 0
	}
	n := min(len(dst), r.count)
	capN := len(r.buf)
	first := min(n, capN-r.head)
	copy(dst[:first], r.buf[r.head:r.head+first])
	if first < n {
		copy(dst[first:n], r.buf[:n-first])
	}
	r.head = (r.head + n) % capN
	r.count -= n
	return n
}

// Buffered returns the number of frames currently stored in the ring.
func (r *pcmRing) Buffered() int {
	r.mu.Lock()
	n := r.count
	r.mu.Unlock()
	return n
}

// Fail marks the capture source failed and wakes any waiters. It returns
// false when cliamp closed the ring before, so the end is no failure.
func (r *pcmRing) Fail(err error) bool {
	r.mu.Lock()
	if r.err == nil && err != nil {
		r.err = err
	}
	r.eof = true
	closed := r.closed
	r.mu.Unlock()
	r.signal()
	return !closed
}

// clearFailure removes the error of an ended capture source, so a new source
// can feed the ring.
func (r *pcmRing) clearFailure() {
	r.mu.Lock()
	r.err = nil
	r.eof = false
	r.mu.Unlock()
}

// Err returns the capture error, if any.
func (r *pcmRing) Err() error {
	r.mu.Lock()
	err := r.err
	r.mu.Unlock()
	return err
}

// Close closes the ring and wakes any waiters.
func (r *pcmRing) Close() {
	r.mu.Lock()
	r.closed = true
	r.active = false
	r.head = 0
	r.count = 0
	r.mu.Unlock()
	r.signal()
}
