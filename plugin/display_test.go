package plugin

import (
	"encoding/binary"
	"testing"
)

// cells builds a cell buffer from a code point with its flags, a foreground
// byte and a background byte for each cell.
func cells(c ...[3]uint32) []byte {
	b := []byte{0xff}
	for _, cell := range c {
		b = binary.LittleEndian.AppendUint32(b, cell[0])
		b = append(b, byte(cell[1]), byte(cell[2]))
	}
	return b
}

func TestDecodeFrame(t *testing.T) {
	tests := []struct {
		name       string
		rows, cols int
		data       []byte
		want       string
		wantErr    bool
	}{
		{
			name: "palette colors share one SGR", rows: 1, cols: 2,
			data: cells([3]uint32{'a', 1, 2}, [3]uint32{'b', 1, 2}),
			want: "\x1b[38;5;1;48;5;2mab\x1b[0m",
		},
		{
			name: "a color change writes a new SGR", rows: 1, cols: 2,
			data: cells([3]uint32{'a', 1, 2}, [3]uint32{'b', 1, 3}),
			want: "\x1b[38;5;1;48;5;2ma\x1b[38;5;1;48;5;3mb\x1b[0m",
		},
		{
			name: "each row resets and sets its colors", rows: 2, cols: 1,
			data: cells([3]uint32{'a', 1, 2}, [3]uint32{'b', 1, 2}),
			want: "\x1b[38;5;1;48;5;2ma\x1b[0m\n\x1b[38;5;1;48;5;2mb\x1b[0m",
		},
		{
			name: "default foreground", rows: 1, cols: 1,
			data: cells([3]uint32{'a' | cellDefaultFG, 7, 2}),
			want: "\x1b[39;48;5;2ma\x1b[0m",
		},
		{
			name: "default background", rows: 1, cols: 1,
			data: cells([3]uint32{'a' | cellDefaultBG, 1, 9}),
			want: "\x1b[38;5;1;49ma\x1b[0m",
		},
		{
			name: "default foreground and background", rows: 1, cols: 1,
			data: cells([3]uint32{'█' | cellDefaultFG | cellDefaultBG, 7, 9}),
			want: "\x1b[39;49m█\x1b[0m",
		},
		{
			name: "an ignored color byte does not split a run", rows: 1, cols: 2,
			data: cells([3]uint32{'a' | cellDefaultBG, 1, 3}, [3]uint32{'b' | cellDefaultBG, 1, 4}),
			want: "\x1b[38;5;1;49mab\x1b[0m",
		},
		{
			name: "a flag change writes a new SGR", rows: 1, cols: 2,
			data: cells([3]uint32{'a', 1, 0}, [3]uint32{'b' | cellDefaultBG, 1, 0}),
			want: "\x1b[38;5;1;48;5;0ma\x1b[38;5;1;49mb\x1b[0m",
		},
		{
			name: "reserved bits are ignored", rows: 1, cols: 1,
			data: cells([3]uint32{'a' | 1<<26 | 1<<31, 1, 2}),
			want: "\x1b[38;5;1;48;5;2ma\x1b[0m",
		},
		{
			name: "a control character becomes a space", rows: 1, cols: 1,
			data: cells([3]uint32{'\n', 1, 2}),
			want: "\x1b[38;5;1;48;5;2m \x1b[0m",
		},
		{
			name: "a code point past Unicode becomes the replacement character", rows: 1, cols: 1,
			data: cells([3]uint32{0x110000, 1, 2}),
			want: "\x1b[38;5;1;48;5;2m�\x1b[0m",
		},
		{
			name: "a wrong cell count fails", rows: 2, cols: 2,
			data:    cells([3]uint32{'a', 1, 2}),
			wantErr: true,
		},
		{
			name: "a text frame keeps its SGR", rows: 2, cols: 3,
			data: []byte("\x1b[39;49mabcd\nef\ngh"),
			want: "\x1b[39;49mabc\nef",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeFrame(tt.data, tt.rows, tt.cols)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("decodeFrame() = %q, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("decodeFrame() = %q, want %q", got, tt.want)
			}
		})
	}
}
