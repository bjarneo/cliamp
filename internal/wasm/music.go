package wasm

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Music visualizer ABI 1 has no imports or embedded manifest. Use the file
// stem for identification so even metadata inspection runs no guest code.
func musicManifest(c wazero.CompiledModule, id string) (Manifest, error) {
	var m Manifest
	if !ID.MatchString(id) || len(c.ImportedFunctions()) != 0 || len(c.ImportedMemories()) != 0 || c.ExportedMemories()["memory"] == nil {
		return m, errors.New("expected an import-free Music visualizer with a valid ID")
	}
	for name, sig := range map[string]struct{ in, out []byte }{
		"music_vis_abi":    {nil, []byte{api.ValueTypeI32}},
		"music_vis_info":   {nil, []byte{api.ValueTypeI64}},
		"music_vis_input":  {nil, []byte{api.ValueTypeI32}},
		"music_vis_resize": {[]byte{api.ValueTypeI32, api.ValueTypeI32}, []byte{api.ValueTypeI32}},
		"music_vis_frame":  {},
	} {
		fn := c.ExportedFunctions()[name]
		if fn == nil || !slices.Equal(sig.in, fn.ParamTypes()) || !slices.Equal(sig.out, fn.ResultTypes()) {
			return m, fmt.Errorf("invalid Music export %s", name)
		}
	}
	return Manifest{ABI: 1, ID: id, Name: id, Description: "Music visualizer", Visualizer: true, Music: true, Bands: 64}, nil
}

type musicState struct {
	start, last              time.Time
	input, cells, rows, cols uint32
	pulse                    float64
}
type MusicInput struct {
	Playing, Beat, Live                  bool
	Loudness, Volume, Position, Duration float64
	Title, Artist, Album                 string
	Index, Count                         int
	Peaks                                []float64
}

func (i *Instance) startMusic(ctx context.Context) error {
	version, err := i.module.ExportedFunction("music_vis_abi").Call(ctx)
	if err != nil {
		return err
	}
	if version[0] != 1 {
		return fmt.Errorf("unsupported Music ABI %d", version[0])
	}
	ptr, err := i.module.ExportedFunction("music_vis_input").Call(ctx)
	if err != nil {
		return err
	}
	i.music = musicState{start: time.Now(), input: uint32(ptr[0])}
	return nil
}

// RenderMusic draws the field. cliamp retains its terminal layout and controls.
func (i *Instance) RenderMusic(ctx context.Context, frame []byte, state MusicInput) ([]byte, error) {
	if i.Closed() || len(frame) != 16+64*4 {
		return nil, errors.New("invalid Music frame")
	}
	le := binary.LittleEndian
	rows, cols := le.Uint32(frame), le.Uint32(frame[4:])
	if rows == 0 || cols == 0 || uint64(rows)*uint64(cols) > 1<<20 {
		return nil, errors.New("invalid field size")
	}
	s := &i.music
	if s.rows != rows || s.cols != cols {
		p, err := i.module.ExportedFunction("music_vis_resize").Call(ctx, uint64(cols), uint64(rows))
		if err != nil {
			return nil, err
		}
		if p[0] == 0 {
			return nil, errors.New("cannot resize the Music visualizer")
		}
		s.rows, s.cols, s.cells = rows, cols, uint32(p[0])
	}
	var buf [1448]byte
	put := func(at int, v uint32) { le.PutUint32(buf[at:], v) }
	f32 := func(at int, v float64) { put(at, math.Float32bits(float32(v))) }
	f64 := func(at int, v float64) { le.PutUint64(buf[at:], math.Float64bits(v)) }
	text := func(at int, v string) {
		if len(v) > 252 {
			v = v[:252]
			for len(v) > 0 && !utf8.ValidString(v) {
				v = v[:len(v)-1]
			}
		}
		put(at, uint32(len(v)))
		copy(buf[at+4:], v)
	}
	var flags uint32
	if state.Playing {
		flags |= 1
	}
	if state.Live {
		flags |= 8
	}
	if state.Count > 0 {
		flags |= 32
	}
	now := time.Now()
	dt := min(.1, now.Sub(s.last).Seconds())
	s.last = now
	s.pulse *= math.Exp(-7 * dt)
	if state.Beat {
		s.pulse = 1
		flags |= 2
	}
	put(0, 1448)
	put(4, flags)
	f64(8, now.Sub(s.start).Seconds())
	f32(16, dt)
	f32(20, s.pulse)
	f32(24, state.Loudness)
	f32(28, state.Volume)
	f64(32, state.Position)
	f64(40, state.Duration)
	put(48, cols)
	put(52, rows)
	put(56, 64)
	put(60, uint32(max(0, state.Index+1)))
	put(64, uint32(state.Count))
	copy(buf[168:], frame[16:])
	copy(buf[424:], frame[16:])
	for j := range min(64, len(state.Peaks)) {
		f32(424+j*4, state.Peaks[j])
	}
	text(680, state.Title)
	text(936, state.Artist)
	text(1192, state.Album)
	if !i.module.Memory().Write(s.input, buf[:]) {
		return nil, errors.New("invalid Music input range")
	}
	if _, err := i.module.ExportedFunction("music_vis_frame").Call(ctx); err != nil {
		return nil, err
	}
	inks, ok := i.module.Memory().Read(s.cells, rows*cols)
	if !ok {
		return nil, errors.New("invalid Music cell range")
	}
	palette := [...]byte{0, 237, 244, 38, 45, 159, 15, 8, 9, 208, 11, 10, 14, 12, 13, 0, 1, 130, 3, 2, 6, 4, 5}
	data := make([]byte, 1+len(inks)*6)
	data[0] = 255
	for j, ink := range inks {
		if int(ink) >= len(palette) {
			ink = 0
		}
		cell := data[1+j*6:]
		le.PutUint32(cell, '█')
		cell[4] = palette[ink]
	}
	return data, nil
}
