package player

import (
	"bytes"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/replaygain"
)

// id3TXXX builds an ID3v2.3 TXXX frame with a Latin-1 description and value.
func id3TXXX(desc, value string) []byte {
	body := append([]byte{0}, desc...)
	body = append(append(body, 0), value...)
	f := append([]byte("TXXX"), 0, 0, 0, 0, 0, 0)
	binary.BigEndian.PutUint32(f[4:8], uint32(len(body)))
	return append(f, body...)
}

// id3Frame builds an ID3v2.3 frame with a raw body.
func id3Frame(id string, body []byte) []byte {
	f := append([]byte(id), 0, 0, 0, 0, 0, 0)
	binary.BigEndian.PutUint32(f[4:8], uint32(len(body)))
	return append(f, body...)
}

// id3Tag wraps frames in an ID3v2.3 header, followed by padding and audio.
func id3Tag(padding int, frames ...[]byte) []byte {
	var body []byte
	for _, f := range frames {
		body = append(body, f...)
	}
	body = append(body, make([]byte, padding)...)
	n := len(body)
	h := []byte{'I', 'D', '3', 3, 0, 0, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
	return append(append(h, body...), bytes.Repeat([]byte{0xff, 0xfb}, 4096)...)
}

// vorbisComments builds a Vorbis comment block holding comments.
func vorbisComments(comments ...string) []byte {
	vc := binary.LittleEndian.AppendUint32(nil, 6)
	vc = append(vc, "cliamp"...)
	vc = binary.LittleEndian.AppendUint32(vc, uint32(len(comments)))
	for _, c := range comments {
		vc = binary.LittleEndian.AppendUint32(vc, uint32(len(c)))
		vc = append(vc, c...)
	}
	return vc
}

// oggFile builds an Ogg stream that holds packets, each on its own pages.
func oggFile(packets ...[]byte) []byte {
	var out []byte
	seq := uint32(0)
	for _, p := range packets {
		// The lacing values of a packet end in one below 255.
		lacing := append(bytes.Repeat([]byte{255}, len(p)/255), byte(len(p)%255))
		for first := true; len(lacing) > 0; first = false {
			segments := lacing[:min(255, len(lacing))]
			lacing = lacing[len(segments):]
			n := 0
			for _, s := range segments {
				n += int(s)
			}
			page := make([]byte, 27, 27+len(segments)+n)
			copy(page, "OggS")
			if !first {
				page[5] = 1 // continues a packet
			}
			binary.LittleEndian.PutUint32(page[18:], seq)
			page[26] = byte(len(segments))
			page = append(append(page, segments...), p[:n]...)
			p = p[n:]
			binary.LittleEndian.PutUint32(page[22:], oggCRC(page))
			out = append(out, page...)
			seq++
		}
	}
	return out
}

// oggCRC is the Ogg page checksum, which hash/crc32 cannot compute because it
// is not bit-reflected.
func oggCRC(page []byte) uint32 {
	var crc uint32
	for _, b := range page {
		crc ^= uint32(b) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// flacFile builds a FLAC stream: STREAMINFO, a padding block, then a Vorbis
// comment block holding comments.
func flacFile(padding int, comments ...string) []byte {
	block := func(typ byte, last bool, body []byte) []byte {
		if last {
			typ |= 0x80
		}
		n := len(body)
		return append([]byte{typ, byte(n >> 16), byte(n >> 8), byte(n)}, body...)
	}
	out := []byte("fLaC")
	out = append(out, block(0, false, make([]byte, 34))...)
	out = append(out, block(1, false, make([]byte, padding))...)
	out = append(out, block(4, true, vorbisComments(comments...))...)
	return append(out, bytes.Repeat([]byte{0xff, 0xf8}, 4096)...)
}

// mp4BoxOf builds an MP4 box of type typ around the parts of its body.
func mp4BoxOf(typ string, body ...[]byte) []byte {
	payload := joinBytes(body...)
	return append(mp4Header(typ, uint32(8+len(payload))), payload...)
}

// mp4Freeform builds an iTunes freeform tag, the form that taggers use for
// ReplayGain in MP4.
func mp4Freeform(name, value string) []byte {
	zero := make([]byte, 4) // version and flags, or the locale
	return mp4BoxOf("----",
		mp4BoxOf("mean", zero, []byte("com.apple.iTunes")),
		mp4BoxOf("name", zero, []byte(name)),
		mp4BoxOf("data", []byte{0, 0, 0, 1}, zero, []byte(value)),
	)
}

// mp4File builds an MP4 stream whose moov box holds a 100 KiB track box
// before the tags. With audioFirst the mdat box comes before the moov box.
func mp4File(audioFirst bool, tags ...[]byte) []byte {
	ftyp := mp4Box("ftyp", 20)
	meta := mp4BoxOf("meta", make([]byte, 4), mp4Box("hdlr", 25), mp4BoxOf("ilst", tags...))
	moov := mp4BoxOf("moov", mp4Box("mvhd", 100), mp4Box("trak", 100<<10), mp4BoxOf("udta", meta))
	mdat := mp4Box("mdat", 100<<10)
	if audioFirst {
		return joinBytes(ftyp, mdat, moov)
	}
	return joinBytes(ftyp, moov, mdat)
}

// mp4MoovWithEarlyTags builds the head of an MP4 stream whose moov box has
// the size moovSize and holds its tags before a large track box. The stream
// ends before the track box does.
func mp4MoovWithEarlyTags(moovSize uint32) []byte {
	udta := mp4BoxOf("udta", mp4BoxOf("meta", make([]byte, 4), mp4Box("hdlr", 25), mp4BoxOf("ilst", mp4Freeform("replaygain_track_gain", "-3.00 dB"))))
	mvhd := mp4Box("mvhd", 100)
	trak := mp4Header("trak", moovSize-uint32(8+len(mvhd)+len(udta)))
	return joinBytes(mp4Box("ftyp", 20), mp4Header("moov", moovSize), mvhd, udta, trak, make([]byte, 4096))
}

// The tags at the head of a downloading stream give its ReplayGain, even when
// they end beyond the fixed head size.
func TestStreamReplayGain(t *testing.T) {
	gain := "REPLAYGAIN_TRACK_GAIN=-6.00 dB"
	art := "METADATA_BLOCK_PICTURE=" + strings.Repeat("A", 140<<10)
	audio := make([]byte, 100<<10)
	tests := []struct {
		name string
		body []byte
		want replaygain.Values
	}{
		{
			// Cover art usually comes first, pushing the gain past the fixed head.
			name: "ID3v2 TXXX frames after large cover art",
			body: id3Tag(0, id3Frame("APIC", make([]byte, 200<<10)), id3TXXX("REPLAYGAIN_TRACK_GAIN", "-6.99 dB"), id3TXXX("REPLAYGAIN_TRACK_PEAK", "0.999969")),
			want: replaygain.Values{TrackGain: -6.99, TrackPeak: 0.999969, HasTrack: true},
		},
		{
			name: "FLAC Vorbis comments after a large block",
			body: flacFile(300<<10, "REPLAYGAIN_ALBUM_GAIN=-4.20 dB", "REPLAYGAIN_ALBUM_PEAK=0.95"),
			want: replaygain.Values{AlbumGain: -4.2, AlbumPeak: 0.95, HasAlbum: true},
		},
		{
			name: "Ogg Vorbis comments with large cover art",
			body: oggFile([]byte("\x01vorbis"), append([]byte("\x03vorbis"), vorbisComments(gain, art)...), audio),
			want: replaygain.Values{TrackGain: -6, HasTrack: true},
		},
		{
			name: "Ogg Opus comments with large cover art",
			body: oggFile([]byte("OpusHead"), append([]byte("OpusTags"), vorbisComments(art, gain)...), audio),
			want: replaygain.Values{TrackGain: -6, HasTrack: true},
		},
		{
			name: "Ogg comments in a stream shorter than the fixed head",
			body: oggFile([]byte("OpusHead"), append([]byte("OpusTags"), vorbisComments(gain)...)),
			want: replaygain.Values{TrackGain: -6, HasTrack: true},
		},
		{
			// The sample tables of a track of some minutes pass the fixed head.
			name: "MP4 freeform tags after a large track box",
			body: mp4File(false, mp4Freeform("replaygain_track_gain", "-7.50 dB"), mp4Freeform("replaygain_track_peak", "0.9")),
			want: replaygain.Values{TrackGain: -7.5, TrackPeak: 0.9, HasTrack: true},
		},
		{
			name: "MP4 without ReplayGain",
			body: mp4File(false, mp4Freeform("MusicBrainz Album Id", "x")),
		},
		{
			// The moov box of a very long track passes the limit. Its tags
			// before the track box are still read from the head.
			name: "MP4 tags before the track box of a moov box above the limit",
			body: mp4MoovWithEarlyTags(streamTagLimit + 1),
			want: replaygain.Values{TrackGain: -3, HasTrack: true},
		},
		{
			// The moov box itself fits the limit, but it ends after it.
			name: "MP4 tags before the track box of a moov box that ends after the limit",
			body: mp4MoovWithEarlyTags(streamTagLimit),
			want: replaygain.Values{TrackGain: -3, HasTrack: true},
		},
		{
			// applyReplayGain reads these tags from the complete download.
			name: "MP4 with its audio first",
			body: mp4File(true, mp4Freeform("replaygain_track_gain", "-7.50 dB")),
		},
		{
			name: "ID3v2 without ReplayGain",
			body: id3Tag(0, id3TXXX("fBPM", "140")),
		},
		{
			name: "no tags at all",
			body: bytes.Repeat([]byte{0xff, 0xfb}, 40000),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(tt.body)
			}))
			defer srv.Close()
			nb, _, err := newNavBuffer(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer nb.Close()

			if got := streamReplayGain(nb, nil); got != tt.want {
				t.Fatalf("streamReplayGain = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// A newer request ends the wait for the tags of a stalled download.
func TestStreamReplayGainEndsWhenSuperseded(t *testing.T) {
	// The header promises a 1 MiB tag, and only the header arrives.
	head := []byte{'I', 'D', '3', 3, 0, 0, 0, 0x40, 0, 0}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(head)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	nb, _, err := newNavBuffer(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = nb.Close() })
	nb.stallTimeout = time.Minute

	done := make(chan replaygain.Values, 1)
	go func() { done <- streamReplayGain(nb, func() bool { return true }) }()
	select {
	case got := <-done:
		if got != (replaygain.Values{}) {
			t.Errorf("streamReplayGain = %+v, want no values", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait for the tags went on after the request was superseded")
	}
}
