package player

import "testing"

func TestMpegFrameSideInfoSize(t *testing.T) {
	tests := []struct {
		name string
		hdr  [4]byte
		want int
	}{
		{"mpeg1 stereo", [4]byte{0xFF, 0xFB, 0x90, 0x00}, 32},
		{"mpeg1 mono", [4]byte{0xFF, 0xFB, 0x90, 0xC0}, 17},
		{"mpeg2 stereo", [4]byte{0xFF, 0xF3, 0x90, 0x00}, 17},
		{"mpeg2 mono", [4]byte{0xFF, 0xF3, 0x90, 0xC0}, 9},
		{"mpeg2.5 mono", [4]byte{0xFF, 0xE3, 0x90, 0xC0}, 9},
		{"layer II", [4]byte{0xFF, 0xFE, 0x90, 0x00}, 0},
		{"bad sync", [4]byte{0x00, 0xFB, 0x90, 0x00}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mpegFrameSideInfoSize(tt.hdr); got != tt.want {
				t.Fatalf("mpegFrameSideInfoSize(%x) = %d, want %d", tt.hdr, got, tt.want)
			}
		})
	}
}

// u32be encodes v as four big-endian bytes.
func u32be(v uint32) []byte {
	return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

// buildXingMP3 returns an in-memory MP3 with a 5-byte ID3v2 tag (audioStart =
// 15), an MPEG1 Layer III stereo frame carrying a Xing/Info header, and the
// audio payload padded to exactly audioBytes bytes. magic selects "Xing" or
// "Info".
func buildXingMP3(toc [100]byte, audioBytes uint32, magic string) []byte {
	data := make([]byte, 0, 15+int(audioBytes))
	// ID3v2.4 header, syncsafe size 5.
	data = append(data, 'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 5)
	data = append(data, 'T', 'A', 'G', 'X', 'X')
	// MPEG1 Layer III stereo frame header (128 kbps, 44.1 kHz).
	data = append(data, 0xFF, 0xFB, 0x90, 0x00)
	data = append(data, make([]byte, 32)...) // side info
	data = append(data, magic...)
	data = append(data, 0, 0, 0, 0x07)        // flags: frames | bytes | toc
	data = append(data, u32be(10000)...)      // frame count
	data = append(data, u32be(audioBytes)...) // byte count
	data = append(data, toc[:]...)
	pad := int(audioBytes) - (len(data) - 15)
	data = append(data, make([]byte, pad)...)
	return data
}

func rampTOC() [100]byte {
	var toc [100]byte
	for i := range toc {
		toc[i] = byte(i)
	}
	return toc
}

func TestXingSeekTable(t *testing.T) {
	nb := newCompletedTestNavBuffer(t, buildXingMP3(rampTOC(), 25600, "Xing"))
	table := nb.xingSeekTable()
	if table == nil {
		t.Fatal("xingSeekTable() = nil, want a parsed table")
	}
	if table.audioBytes != 25600 {
		t.Fatalf("audioBytes = %d, want 25600", table.audioBytes)
	}
	for _, tt := range []struct {
		frac float64
		want int64
	}{
		{0, 0},
		{0.25, 2500},
		{0.5, 5000},
		{0.995, 17750},
		{1, 25600},
	} {
		if got := table.byteOffset(tt.frac); got != tt.want {
			t.Fatalf("byteOffset(%v) = %d, want %d", tt.frac, got, tt.want)
		}
	}
}

func TestXingSeekTableInfoMagic(t *testing.T) {
	// CBR files use the "Info" magic but the header layout is identical.
	nb := newCompletedTestNavBuffer(t, buildXingMP3(rampTOC(), 25600, "Info"))
	if table := nb.xingSeekTable(); table == nil || table.audioBytes != 25600 {
		t.Fatalf("xingSeekTable() = %+v, want a parsed table with audioBytes 25600", table)
	}
}

func TestXingSeekTableAbsent(t *testing.T) {
	// ID3v2 tag followed by raw bytes that are not a valid MPEG frame: the
	// buffer has no Xing header.
	data := append([]byte{'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 0}, make([]byte, 512)...)
	if nb := newCompletedTestNavBuffer(t, data); nb.xingSeekTable() != nil {
		t.Fatal("xingSeekTable() != nil, want nil for a headerless MP3")
	}
}

func TestXingSeekTableUnfilledTOC(t *testing.T) {
	// An all-zero TOC means the encoder could not fill the table; it must not
	// be used.
	var zero [100]byte
	if nb := newCompletedTestNavBuffer(t, buildXingMP3(zero, 25600, "Xing")); nb.xingSeekTable() != nil {
		t.Fatal("xingSeekTable() != nil, want nil for an all-zero TOC")
	}
}

func TestByteOffsetForXing(t *testing.T) {
	nb := newCompletedTestNavBuffer(t, buildXingMP3(rampTOC(), 25600, "Xing"))
	s := &navFFmpegStreamer{nb: nb}
	s.total.Store(10000)
	// frac 0.5 -> byteOffset(0.5) = 5000, plus audioStart 15.
	if got, want := s.byteOffsetFor(5000), int64(15+5000); got != want {
		t.Fatalf("byteOffsetFor(5000) = %d, want %d", got, want)
	}
}

func TestByteOffsetForProportional(t *testing.T) {
	// CBR MP3 with an ID3v2 tag but no Xing header: the proportional mapping
	// within the audio region is the fallback.
	data := append([]byte{'I', 'D', '3', 0x04, 0x00, 0x00, 0, 0, 0, 5}, []byte("TAGXX")...)
	data = append(data, make([]byte, 9985)...)
	nb := newCompletedTestNavBuffer(t, data)
	s := &navFFmpegStreamer{nb: nb}
	s.total.Store(1000)
	// audioStart 15, audioLen 9985, frac 0.5 -> 15 + 4992.
	if got, want := s.byteOffsetFor(500), int64(15+4992); got != want {
		t.Fatalf("byteOffsetFor(500) = %d, want %d", got, want)
	}
}
