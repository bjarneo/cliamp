package player

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gopxl/beep/v2"
)

const (
	flacTestBlock  = 1024
	flacTestFrames = 50
	flacTestLen    = flacTestBlock*(flacTestFrames-1) + 500 // the last frame is short
)

// flacTestValue is sample i of a test file. The values rise through the whole
// file, so they show the position. In each frame, 2 pairs of samples look like
// the start of a frame.
func flacTestValue(i int) int16 {
	switch i % flacTestBlock {
	case 400:
		return -8 // 0xfff8, the sync code for a fixed block size
	case 420:
		return -7 // 0xfff9, the sync code for a variable block size
	case 401, 421:
		return 0x7008 // the next 2 bytes of a frame of testFLAC
	}
	return int16(i - 32768)
}

// testFLAC returns a mono 16-bit FLAC file without a seek table, and the
// offset of each frame. The frames hold the samples without compression.
func testFLAC(variable bool, total int) (data []byte, frames []int) {
	info := make([]byte, 34)
	binary.BigEndian.PutUint16(info[0:], flacTestBlock)
	binary.BigEndian.PutUint16(info[2:], flacTestBlock)
	binary.BigEndian.PutUint64(info[10:], 44100<<44|(16-1)<<36|uint64(total))
	data = append([]byte("fLaC\x00\x00\x00\x22"), info...)
	data = append(data, "\x82\x00\x00\x08TESTdata"...) // an application block

	for n := range flacTestFrames {
		start := n * flacTestBlock
		size := min(flacTestBlock, flacTestLen-start)
		sync, number := byte(0xf8), n
		if variable {
			sync, number = 0xf9, start
		}
		// The block size follows the number, the sample rate is in STREAMINFO,
		// and the frame has 1 channel with 16 bits.
		frame := utf8.AppendRune([]byte{0xff, sync, 0x70, 0x08}, rune(number))
		frame = binary.BigEndian.AppendUint16(frame, uint16(size-1))
		frame = append(frame, byte(flacTestCRC(frame, 8, 0x07)))
		frame = append(frame, 0x02) // a verbatim subframe
		for i := range size {
			frame = binary.BigEndian.AppendUint16(frame, uint16(flacTestValue(start+i)))
		}
		frame = binary.BigEndian.AppendUint16(frame, uint16(flacTestCRC(frame, 16, 0x8005)))
		frames = append(frames, len(data))
		data = append(data, frame...)
	}
	return data, frames
}

func flacTestCRC(data []byte, bits int, poly uint32) uint32 {
	var crc uint32
	for _, b := range data {
		crc ^= uint32(b) << (bits - 8)
		for range 8 {
			crc <<= 1
			if crc>>bits != 0 {
				crc ^= 1<<bits | poly
			}
		}
	}
	return crc
}

func openTestFLAC(t *testing.T, data []byte) beep.StreamSeekCloser {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.flac")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := decodeWithExt(f, ".flac")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// checkFLACAt checks that d plays from sample want.
func checkFLACAt(t *testing.T, d beep.StreamSeekCloser, want int) {
	t.Helper()
	if got := d.Position(); got != want {
		t.Fatalf("Position() = %d, want %d", got, want)
	}
	buf := make([][2]float64, min(100, flacTestLen-want))
	if n, ok := d.Stream(buf); n != len(buf) || !ok {
		t.Fatalf("Stream() at %d = (%d, %v), want (%d, true)", want, n, ok, len(buf))
	}
	for i := range buf {
		if got := int(buf[i][0] * 32768); got != int(flacTestValue(want+i)) {
			t.Fatalf("sample %d = %d, want %d", want+i, got, flacTestValue(want+i))
		}
	}
}

// A seek needs only the frame at its target. A damaged frame at another place,
// a tag at the end or an unknown length made the seek fail, and playback went
// on from another position.
func TestFLACSeek(t *testing.T) {
	const damaged = 20 // frame number
	tests := []struct {
		name     string
		variable bool
		total    int
		edit     func(data []byte, frames []int) []byte
	}{
		{name: "fixed block size", total: flacTestLen},
		{name: "variable block size", variable: true, total: flacTestLen},
		{name: "unknown length"},
		{name: "tag at the end", total: flacTestLen, edit: func(data []byte, _ []int) []byte {
			return append(append(data, "TAG"...), make([]byte, 125)...)
		}},
		{name: "tag at the start", total: flacTestLen, edit: func(data []byte, _ []int) []byte {
			// The FLAC library opens the file only when this tag ends at a
			// multiple of 4096 bytes.
			return append(append([]byte("ID3\x04\x00\x00\x00\x00\x1f\x76"), make([]byte, 4086)...), data...)
		}},
		{name: "damaged frame", total: flacTestLen, edit: func(data []byte, frames []int) []byte {
			data[frames[damaged]+200] ^= 0x10
			return data
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, frames := testFLAC(tt.variable, tt.total)
			if tt.edit != nil {
				data = tt.edit(data, frames)
			}
			d := openTestFLAC(t, data)
			checkFLACAt(t, d, 0)
			for _, p := range []int{
				flacTestBlock * 40, // the first sample of a frame
				flacTestBlock*10 + 7,
				flacTestBlock*damaged - 100, // the last samples before the damage
				flacTestBlock * (damaged + 1),
				flacTestBlock*(flacTestFrames-1) - 1,
				flacTestLen - 1, // the last sample
				1,
				0,
			} {
				if err := d.Seek(p); err != nil {
					t.Fatalf("Seek(%d) error = %v", p, err)
				}
				checkFLACAt(t, d, p)
			}
		})
	}
}

// A seek to a place without audio moves to the next frame. A cut without a new
// encode keeps the positions of the original file, so the first frame then has
// a position above 0.
func TestFLACSeekLandsOnTheNextFrame(t *testing.T) {
	const first, damaged = 10, 20 // frame numbers
	data, frames := testFLAC(false, flacTestLen)
	data[frames[damaged]+200] ^= 0x10
	d := openTestFLAC(t, slices.Delete(data, frames[0], frames[first]))
	checkFLACAt(t, d, flacTestBlock*first)
	for _, tt := range []struct{ seek, want int }{
		{flacTestBlock*damaged + 5, flacTestBlock * (damaged + 1)},
		{0, flacTestBlock * first},
	} {
		if err := d.Seek(tt.seek); err != nil {
			t.Fatalf("Seek(%d) error = %v", tt.seek, err)
		}
		checkFLACAt(t, d, tt.want)
	}
}

// A seek after the end of the audio leaves playback where it was. Only a file
// with an unknown or a wrong length gets such a seek.
func TestFLACFailedSeekKeepsPlaying(t *testing.T) {
	data, _ := testFLAC(false, 0)
	d := openTestFLAC(t, data)
	const position = 3000
	if err := d.Seek(position); err != nil {
		t.Fatal(err)
	}
	for _, p := range []int{flacTestLen + 1, flacTestLen * 2} {
		if err := d.Seek(p); err == nil {
			t.Errorf("Seek(%d) error = nil, want an error", p)
		}
	}
	checkFLACAt(t, d, position)
}

// playFLAC streams d to its end and returns the samples.
func playFLAC(d beep.StreamSeekCloser) []int16 {
	var got []int16
	buf := make([][2]float64, 700)
	for {
		n, ok := d.Stream(buf)
		for _, sample := range buf[:n] {
			got = append(got, int16(sample[0]*32768))
		}
		if !ok {
			return got
		}
	}
}

// The FLAC library ends the track at a damaged frame. In a local file only the
// audio of that frame, and of the read that holds its start, may get lost.
func TestFLACPlaysPastDamagedFrames(t *testing.T) {
	data, frames := testFLAC(false, flacTestLen)
	var want []int16
	for i := range flacTestLen {
		want = append(want, flacTestValue(i))
	}
	damaged := []int{20, 30, 31} // frame numbers
	for _, n := range damaged {
		data[frames[n]+200] ^= 0x10
	}
	d := openTestFLAC(t, data)

	got := playFLAC(d)
	if err := d.Err(); err != nil || d.Position() != flacTestLen {
		t.Fatalf("the track ended at %d with error %v, want %d and no error", d.Position(), err, flacTestLen)
	}
	pos := 0
	for _, part := range []struct{ damage, next int }{{20, 21}, {30, 32}, {flacTestFrames, flacTestFrames}} {
		end := min(part.damage*flacTestBlock, flacTestLen)
		n := len(got)
		if part.next < flacTestFrames {
			n = slices.Index(got, want[part.next*flacTestBlock])
		}
		if lost := end - pos - n; lost < 0 || lost >= flacReadFrames || !slices.Equal(got[:n], want[pos:pos+n]) {
			t.Fatalf("from sample %d to the damage at %d: %d samples played", pos, end, n)
		}
		got, pos = got[n:], part.next*flacTestBlock
	}
}

// The FLAC library reads a lost part of zeros as 1 value, so a limit for each
// frame ends that read. The file is longer than this limit.
func TestFLACPlaysPastALostPart(t *testing.T) {
	limit := flacMaxFrame
	flacMaxFrame = 8 << 10
	t.Cleanup(func() { flacMaxFrame = limit })

	const lost, next = 20, 25 // frame numbers
	data, frames := testFLAC(false, flacTestLen)
	// The subframe header after the 8 bytes of the frame header announces a
	// number that ends at the next bit with the value 1.
	cut := append(data[:frames[lost]+8:frames[lost]+8], 0x03)
	data = append(append(cut, make([]byte, 64<<10)...), data[frames[next]:]...)

	path := filepath.Join(t.TempDir(), "lost.flac")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := decodeFLAC(f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	d := s.(*flacDecoder)

	if _, err := d.decoderAt(int64(frames[lost])); err == nil || !strings.Contains(err.Error(), "a frame has no end") {
		t.Errorf("the decoder at the lost part gives the error %v, want the limit", err)
	}
	got := playFLAC(d)
	if want := flacTestLen - (next-lost)*flacTestBlock; len(got) > want || len(got) <= want-flacReadFrames || d.Err() != nil {
		t.Errorf("%d samples played with error %v, want %d", len(got), d.Err(), want)
	}
	if last := got[len(got)-1]; last != flacTestValue(flacTestLen-1) {
		t.Errorf("the last sample is %d, want %d", last, flacTestValue(flacTestLen-1))
	}
	for _, tt := range []struct{ seek, want int }{
		{flacTestBlock*lost + 5, flacTestBlock * next},
		{flacTestBlock*lost - 5, flacTestBlock*lost - 5},
	} {
		if err := d.Seek(tt.seek); err != nil || d.Position() != tt.want {
			t.Errorf("Seek(%d) = %v at %d, want %d", tt.seek, err, d.Position(), tt.want)
		}
	}
}

// A source that ends in mid-track reports the place, so that a reconnect or a
// report uses it. The FLAC library reports the end of the track.
func TestFLACPositionAfterAnError(t *testing.T) {
	const last = 20 // number of the frame that fails
	data, frames := testFLAC(false, flacTestLen)
	cut := data[:frames[last]+200]
	damaged := slices.Clone(data)
	damaged[frames[last]+200] ^= 0x10

	stream := func(data []byte) beep.StreamSeekCloser {
		t.Helper()
		d, _, err := decodeWithExt(io.NopCloser(bytes.NewReader(data)), ".flac")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	for _, tt := range []struct {
		name string
		d    beep.StreamSeekCloser
	}{
		{"cut file", openTestFLAC(t, cut)},
		{"cut stream", stream(cut)},
		{"damaged stream", stream(damaged)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			played := len(playFLAC(tt.d))
			if tt.d.Err() == nil {
				t.Error("Err() = nil, want an error")
			}
			if lost := last*flacTestBlock - played; lost < 0 || lost >= flacReadFrames {
				t.Errorf("%d samples played, want the %d before the failed frame", played, last*flacTestBlock)
			}
			if got := tt.d.Position(); got != played {
				t.Errorf("Position() = %d after %d samples", got, played)
			}
		})
	}
}
