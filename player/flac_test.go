package player

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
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
