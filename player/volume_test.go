package player

import (
	"math"
	"sync/atomic"
	"testing"

	"github.com/gopxl/beep/v2"
)

// fakeStreamer produces constant sample values for testing.
type fakeStreamer struct {
	val   [2]float64
	count int
}

func (f *fakeStreamer) Stream(samples [][2]float64) (int, bool) {
	n := min(len(samples), f.count)
	for i := range n {
		samples[i] = f.val
	}
	f.count -= n
	return n, n > 0
}

func (f *fakeStreamer) Err() error { return nil }

func TestMuteConsumesAudioAndRestoresGain(t *testing.T) {
	p := &Player{}
	p.SetVolumeMin(-20)
	p.SetVolume(-6)
	src := &fakeStreamer{val: [2]float64{1, -1}, count: 6}
	v := volumeStreamer{s: src, vol: &p.volume, mono: &p.mono, muted: &p.muted, cachedDB: math.NaN()}
	buf := make([][2]float64, 2)
	v.Stream(buf)
	before := buf[0]
	p.SetMuted(true)
	n, ok := v.Stream(buf)
	if !ok || n != 2 || src.count != 2 || buf[0] != [2]float64{} || buf[1] != [2]float64{} {
		t.Fatalf("mute did not consume two silent frames: %v, %d left", buf, src.count)
	}
	p.SetMuted(false)
	v.Stream(buf)
	if before[0] <= 0 || buf[0] != before || p.Volume() != -6 {
		t.Fatalf("gain after mute: %v, want %v", buf[0], before)
	}
}

func TestVolumeStreamerZeroDB(t *testing.T) {
	src := &fakeStreamer{val: [2]float64{0.5, -0.5}, count: 4}
	var vol atomic.Uint64
	vol.Store(math.Float64bits(0.0))
	var mono atomic.Bool

	vs := &volumeStreamer{
		s:        src,
		vol:      &vol,
		mono:     &mono,
		cachedDB: math.NaN(),
	}

	samples := make([][2]float64, 4)
	n, ok := vs.Stream(samples)
	if n != 4 || !ok {
		t.Fatalf("Stream() = (%d, %v), want (4, true)", n, ok)
	}

	for i := range n {
		if math.Abs(samples[i][0]-0.5) > 1e-9 {
			t.Errorf("samples[%d][0] = %f, want 0.5", i, samples[i][0])
		}
		if math.Abs(samples[i][1]-(-0.5)) > 1e-9 {
			t.Errorf("samples[%d][1] = %f, want -0.5", i, samples[i][1])
		}
	}
}

func TestVolumeStreamerNegativeDB(t *testing.T) {
	// -20 dB should attenuate by factor of 0.1
	src := &fakeStreamer{val: [2]float64{1.0, 1.0}, count: 4}
	var vol atomic.Uint64
	vol.Store(math.Float64bits(-20.0))
	var mono atomic.Bool

	vs := &volumeStreamer{
		s:        src,
		vol:      &vol,
		mono:     &mono,
		cachedDB: math.NaN(),
	}

	samples := make([][2]float64, 4)
	n, _ := vs.Stream(samples)

	expectedGain := math.Pow(10, -20.0/20) // 0.1
	for i := range n {
		if math.Abs(samples[i][0]-expectedGain) > 1e-9 {
			t.Errorf("samples[%d][0] = %f, want %f", i, samples[i][0], expectedGain)
		}
	}
}

func TestVolumeStreamerMono(t *testing.T) {
	src := &fakeStreamer{val: [2]float64{1.0, 0.0}, count: 4}
	var vol atomic.Uint64
	vol.Store(math.Float64bits(0.0))
	var mono atomic.Bool
	mono.Store(true)

	vs := &volumeStreamer{
		s:        src,
		vol:      &vol,
		mono:     &mono,
		cachedDB: math.NaN(),
	}

	samples := make([][2]float64, 4)
	n, _ := vs.Stream(samples)

	for i := range n {
		// Mono should average L and R: (1.0 + 0.0) / 2 = 0.5
		if math.Abs(samples[i][0]-0.5) > 1e-9 {
			t.Errorf("samples[%d][0] = %f, want 0.5", i, samples[i][0])
		}
		if math.Abs(samples[i][1]-0.5) > 1e-9 {
			t.Errorf("samples[%d][1] = %f, want 0.5", i, samples[i][1])
		}
	}
}

func TestVolumeStreamerEmptySource(t *testing.T) {
	src := &fakeStreamer{count: 0}
	var vol atomic.Uint64
	vol.Store(math.Float64bits(0.0))
	var mono atomic.Bool

	vs := &volumeStreamer{
		s:        src,
		vol:      &vol,
		mono:     &mono,
		cachedDB: math.NaN(),
	}

	samples := make([][2]float64, 4)
	n, ok := vs.Stream(samples)
	if n != 0 {
		t.Errorf("n = %d, want 0", n)
	}
	if ok {
		t.Error("ok should be false for empty source")
	}
}

func TestVolumeStreamerGainCaching(t *testing.T) {
	src := &fakeStreamer{val: [2]float64{1.0, 1.0}, count: 8}
	var vol atomic.Uint64
	vol.Store(math.Float64bits(0.0))
	var mono atomic.Bool

	vs := &volumeStreamer{
		s:        src,
		vol:      &vol,
		mono:     &mono,
		cachedDB: math.NaN(),
	}

	// First call at 0 dB
	samples := make([][2]float64, 4)
	vs.Stream(samples)
	if math.Abs(samples[0][0]-1.0) > 1e-9 {
		t.Errorf("at 0dB: samples[0][0] = %f, want 1.0", samples[0][0])
	}

	// Change volume to -6 dB
	vol.Store(math.Float64bits(-6.0))
	vs.Stream(samples)
	expectedGain := math.Pow(10, -6.0/20)
	if math.Abs(samples[0][0]-expectedGain) > 1e-4 {
		t.Errorf("at -6dB: samples[0][0] = %f, want ~%f", samples[0][0], expectedGain)
	}
}

func TestVolumeStreamerErr(t *testing.T) {
	src := &fakeStreamer{}
	var vol atomic.Uint64
	var mono atomic.Bool

	vs := &volumeStreamer{
		s:    src,
		vol:  &vol,
		mono: &mono,
	}

	if err := vs.Err(); err != nil {
		t.Errorf("Err() = %v, want nil", err)
	}
}

func TestVolumeStreamerModesTable(t *testing.T) {
	tests := []struct {
		name string
		db   float64
		mono bool
		in   [2]float64
		want [2]float64
	}{
		{
			name: "unity stereo fast path",
			db:   0,
			mono: false,
			in:   [2]float64{0.75, -0.25},
			want: [2]float64{0.75, -0.25},
		},
		{
			name: "attenuated stereo",
			db:   -20,
			mono: false,
			in:   [2]float64{1.0, -0.5},
			want: [2]float64{0.1, -0.05},
		},
		{
			name: "unity mono",
			db:   0,
			mono: true,
			in:   [2]float64{0.8, 0.2},
			want: [2]float64{0.5, 0.5},
		},
		{
			name: "attenuated mono",
			db:   -20,
			mono: true,
			in:   [2]float64{1.0, 0.0},
			want: [2]float64{0.05, 0.05},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var vol atomic.Uint64
			vol.Store(math.Float64bits(tt.db))
			var mono atomic.Bool
			mono.Store(tt.mono)
			vs := &volumeStreamer{
				s:        &fakeStreamer{val: tt.in, count: 8},
				vol:      &vol,
				mono:     &mono,
				cachedDB: math.NaN(),
			}
			out := make([][2]float64, 8)
			n, ok := vs.Stream(out)
			if n != 8 || !ok {
				t.Fatalf("Stream() = (%d, %v), want (8, true)", n, ok)
			}
			for i := range n {
				if math.Abs(out[i][0]-tt.want[0]) > 1e-12 || math.Abs(out[i][1]-tt.want[1]) > 1e-12 {
					t.Fatalf("out[%d] = %v, want %v", i, out[i], tt.want)
				}
			}
		})
	}
}

func BenchmarkVolume(b *testing.B) {
	cases := []struct {
		name string
		db   float64
		mono bool
	}{
		{name: "0dB_stereo", db: 0, mono: false},
		{name: "-6dB_stereo", db: -6, mono: false},
		{name: "-6dB_mono", db: -6, mono: true},
	}
	buf := make([][2]float64, 1024)
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			var vol atomic.Uint64
			vol.Store(math.Float64bits(tc.db))
			var mono atomic.Bool
			mono.Store(tc.mono)
			vs := &volumeStreamer{
				s:        &noopStreamer{},
				vol:      &vol,
				mono:     &mono,
				cachedDB: math.NaN(),
			}
			b.ReportAllocs()
			for b.Loop() {
				vs.Stream(buf)
			}
		})
	}
}

// Ensure fakeStreamer implements beep.Streamer at compile time.
var _ beep.Streamer = (*fakeStreamer)(nil)
