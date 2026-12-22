package plugin

import (
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bjarneo/cliamp/internal/wasm"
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

// The TUI scans a whole text in each frame, so a long text of a plugin must not
// reach it.
func TestDisplayCutsLongTexts(t *testing.T) {
	var got []string
	m := &Manager{}
	m.ui.Store(&UIProvider{
		ShowMessage: func(text string, _ time.Duration) { got = append(got, text) },
		ShowSelect: func(title string, options []string, _ int, _ func(int), _ func()) {
			got = append(append(got, title), options...)
		},
		ShowScreen: func(s Screen) {
			got = append(got, s.Title, s.Text, s.Columns[0], s.Rows[0][0], s.Fields[0].Label, s.Actions[0])
		},
	})
	p := &guest{Manifest: wasm.Manifest{ID: "p", Permissions: []string{"ui"}}, manager: m}

	for _, tt := range []struct {
		op     string
		texts  int
		params func(text string) any
	}{
		{"message", 1, func(s string) any { return args{"text": s} }},
		{"select", 3, func(s string) any { return args{"title": s, "options": []string{s, s}} }},
		{"screen", 6, func(s string) any {
			return Screen{Title: s, Text: s, Columns: []string{s}, Rows: [][]string{{s}}, Fields: []Input{{Label: s, Value: "v"}}, Actions: []string{s}}
		}},
	} {
		for _, text := range []string{"Saved. Lagret på nytt. 保存しました", strings.Repeat("a", 1<<20), strings.Repeat("保", 1<<18)} {
			got = nil
			params, err := json.Marshal(tt.params(text))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.display(t.Context(), "ui", tt.op, params); err != nil {
				t.Fatalf("ui.%s: %v", tt.op, err)
			}
			if len(got) != tt.texts {
				t.Fatalf("ui.%s passed %d texts, want %d", tt.op, len(got), tt.texts)
			}
			for i, s := range got {
				limit := 4 << 10
				if tt.op == "screen" && i == 1 {
					limit = 64 << 10 // the text of more than one line
				}
				if !strings.HasPrefix(text, s) || !utf8.ValidString(s) || len(s) > limit || len(s) < min(len(text), limit-2) {
					t.Errorf("ui.%s: text %d has %d of %d bytes", tt.op, i, len(s), len(text))
				}
			}
		}
	}

	params, err := json.Marshal(Screen{Fields: []Input{{Value: strings.Repeat("a", 1<<20)}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.display(t.Context(), "ui", "form", params); err == nil {
		t.Error("ui.form accepted a value of 1 MiB")
	}
}
