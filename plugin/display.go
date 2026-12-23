package plugin

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bjarneo/cliamp/internal/kittyimg"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/ui"
	"github.com/charmbracelet/x/ansi"
)

func (p *guest) display(ctx context.Context, group, op string, params json.RawMessage) (any, error) {
	m := p.manager
	var a struct {
		Region, Pane, Position, Vis, Name, Text, Title, Token string
		Weight, Cursor                                        int
		Enabled                                               bool
		Seconds                                               float64
		Options                                               []string
	}
	if err := json.Unmarshal(params, &a); err != nil {
		return nil, err
	}
	a.Text, a.Title = clip(a.Text, maxText), clip(a.Title, maxText)
	clipAll(a.Options)
	up := m.ui.Load()
	if group == "vis" && op == "list" {
		return append(ui.VisualizerNames(), m.Visualizers()...), nil
	}
	if group == "ui" && op == "message" {
		if up == nil || up.ShowMessage == nil {
			return nil, errUnavailable
		}
		up.ShowMessage(a.Text, time.Duration(min(max(0, a.Seconds), 60)*1e9))
		return true, nil
	}
	perm := group
	if group == "vis" {
		perm = "ui"
	}
	if err := p.require(perm); err != nil {
		return nil, err
	}
	if up == nil || up.ShowSelect == nil {
		return nil, errUnavailable
	}
	switch group {
	case "vis":
		if op != "set" || up.SetVis == nil {
			return nil, errUnavailable
		}
		up.SetVis(a.Name)
	case "ui":
		if op == "screen" || op == "form" || op == "confirm" {
			if up.ShowScreen == nil {
				return nil, errUnavailable
			}
			var page Screen
			if err := json.Unmarshal(params, &page); err != nil {
				return nil, err
			}
			longValue := func(f Input) bool { return len(f.Value) > maxScreenText }
			if len(page.Fields) > 32 || len(page.Actions) > 12 || len(page.Rows) > 10000 || slices.ContainsFunc(page.Fields, longValue) {
				return nil, errors.New("screen exceeds limits")
			}
			if op == "confirm" {
				page.Actions = []string{"Cancel", "Confirm"}
			}
			if len(page.Actions) == 0 {
				page.Actions = []string{"OK"}
			}
			page.clip()
			page.Owner = p.ID
			page.Submit = func(action string, index int, values map[string]string) {
				p.emit("ui.result", args{"token": a.Token, "action": action, "index": index, "values": values})
			}
			up.ShowScreen(page)
			return true, nil
		}
		if op != "select" || len(a.Options) == 0 {
			return nil, errors.New("expected ui.select with options")
		}
		done := func(index int) { p.emit("ui.selected", map[string]any{"token": a.Token, "index": index}) }
		up.ShowSelect(a.Title, a.Options, a.Cursor, done, func() { done(-1) })
	case "layout":
		lp := m.layout
		if lp == nil {
			return nil, errUnavailable
		}
		if a.Pane == "" {
			a.Pane = p.Name
		}
		if a.Pane != p.Name && !(op == "set_weight" && a.Pane == "builtin") {
			return nil, errors.New("cannot edit another plugin pane")
		}
		switch op {
		case "list":
			return lp.Panes(), nil
		case "add":
			return true, lp.AddPaneAt(a.Region, a.Pane, a.Weight, a.Position)
		case "remove":
			lp.RemovePane(a.Region, a.Pane)
		case "set_builtin":
			lp.Builtin(a.Region, a.Enabled)
		case "set_weight":
			lp.Weight(a.Region, a.Pane, a.Weight)
		case "set_vis":
			setter, ok := lp.(interface{ SetVis(string, string, string) })
			if !ok {
				return nil, errUnavailable
			}
			setter.SetVis(a.Region, a.Pane, a.Vis)
		default:
			return nil, errUnavailable
		}
	case "image":
		// Image rows are a height. Screen rows are an array of table cells.
		var a struct {
			Source         string
			Cols, Rows, ID int
		}
		if err := json.Unmarshal(params, &a); err != nil {
			return nil, err
		}
		if a.ID != 0 && !p.images[a.ID] {
			return nil, errors.New("unknown image")
		}
		switch op {
		case "show", "blocks":
			if a.Cols < 1 || a.Cols > 1024 || a.Rows < 1 || a.Rows > 1024 {
				return nil, errors.New("invalid image dimensions")
			}
			if op == "blocks" {
				return kittyimg.Blocks(a.Source, a.Cols, a.Rows)
			}
			if len(p.images) >= 32 && a.ID == 0 {
				return nil, errors.New("image limit reached")
			}
			img, err := kittyimg.ShowContext(m.ctx, a.Source, a.Cols, a.Rows, a.ID)
			if err != nil {
				return nil, err
			}
			p.images[img.ID] = true
			return img.ID, nil
		case "block":
			img, ok := kittyimg.PlacementByID(a.ID)
			if !ok {
				return nil, errUnavailable
			}
			return img.Block(), nil
		case "clear":
			if a.ID <= 0 {
				return nil, errUnavailable
			}
			kittyimg.Clear(a.ID)
			delete(p.images, a.ID)
		default:
			return nil, errUnavailable
		}
	}
	return true, nil
}

// The TUI scans a whole text in each frame, so a text of 8 MiB blocks the keys
// for seconds. These limits in bytes are above what a terminal shows.
const (
	maxText       = 4 << 10
	maxScreenText = 64 << 10
)

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return strings.ToValidUTF8(text[:limit], "") // The cut can split a character.
}

func clipAll(texts []string) {
	for i, text := range texts {
		texts[i] = clip(text, maxText)
	}
}

// clip cuts the texts that the screen only shows. The plugin gets the values of
// the fields back, so display refuses a long value.
func (s *Screen) clip() {
	s.Title, s.Text = clip(s.Title, maxText), clip(s.Text, maxScreenText)
	clipAll(s.Columns)
	clipAll(s.Actions)
	for _, row := range s.Rows {
		clipAll(row)
	}
	for i, f := range s.Fields {
		s.Fields[i].Label = clip(f.Label, maxText)
	}
}

type frame struct {
	rows, cols int
	text       string
}

func (m *Manager) Visualizers() []string {
	var names []string
	for _, p := range m.plugins {
		if p.Visualizer {
			names = append(names, p.Name)
		}
	}
	return names
}
func (m *Manager) visualizer(name string) *guest {
	for _, p := range m.plugins {
		if p.Visualizer && p.Name == name {
			return p
		}
	}
	return nil
}
func (m *Manager) InitVis(name string, rows, cols int) {
	if p := m.visualizer(name); p != nil {
		p.emit("vis.init", map[string]int{"rows": rows, "cols": cols})
	}
}
func (m *Manager) DestroyVis(name string) {
	if p := m.visualizer(name); p != nil {
		p.emit("vis.destroy", nil)
	}
}

// RenderVis queues at most one outstanding frame. Only the worker enters Wasm.
func (m *Manager) RenderVis(name string, bands [10]float64, rows, cols int, number uint64) string {
	p := m.visualizer(name)
	if p == nil || rows < 1 || cols < 1 || rows > 1024 || cols > 4096 || rows*cols > 1<<20 {
		return ""
	}
	if p.rendering.CompareAndSwap(false, true) {
		err := p.enqueue(func() {
			defer p.rendering.Store(false)
			// A frame that hangs or panics ends the instance. Start it again
			// at most once per second, because each frame can fail.
			if p.instance.Closed() {
				if time.Since(p.restarted) < time.Second {
					return
				}
				p.restarted = time.Now()
				p.needsInit = true
			}
			// A reload, an event or a command also starts an instance, and a
			// pane of the layout draws without InitVis.
			if p.needsInit {
				p.needsInit = false // also when the host stopped the hook
				_, _ = p.hook(m.ctx, "vis.init", map[string]int{"rows": rows, "cols": cols})
			}
			ctx, cancel := context.WithTimeout(m.ctx, 50*time.Millisecond)
			defer cancel()
			le := binary.LittleEndian
			data := le.AppendUint32(make([]byte, 0, 56), uint32(rows))
			data = le.AppendUint32(data, uint32(cols))
			data = le.AppendUint64(data, number)
			levels := bands[:]
			if p.Bands != 0 {
				if sample := m.audio.Load(); sample != nil && len(sample.Bands) == p.Bands {
					levels = sample.Bands
				} else {
					levels = make([]float64, p.Bands)
					for j := range levels {
						levels[j] = bands[j*len(bands)/len(levels)]
					}
				}
			}
			for _, v := range levels {
				data = le.AppendUint32(data, math.Float32bits(float32(v)))
			}
			var out []byte
			var err error
			if p.Music {
				var in wasm.MusicInput
				if sample := m.audio.Load(); sample != nil {
					in.Beat = sample.Beat
					in.Peaks = sample.Peaks
					in.Loudness = sample.Loudness
				}
				if sp := m.state.Load(); sp != nil {
					t := get(sp.CurrentTrack)
					in.Title, in.Artist, in.Album, in.Live = t.Title, t.Artist, t.Album, t.Live
					in.Playing = get(sp.PlayerState) == "playing"
					in.Position = get(sp.Position)
					in.Duration = get(sp.Duration)
					in.Volume = min(1, math.Pow(10, get(sp.Volume)/20))
					in.Index = get(sp.CurrentIndex)
					in.Count = get(sp.PlaylistCount)
				}
				out, err = p.instance.RenderMusic(ctx, data, in)
			} else {
				out, err = p.instance.Render(ctx, data)
			}
			p.releaseConnections()
			if err == nil {
				var text string
				text, err = decodeFrame(out, rows, cols)
				if err == nil {
					p.frame.Store(&frame{rows, cols, text})
				}
			}
			p.report("vis.render", err)
		})
		if err != nil {
			p.rendering.Store(false)
		}
	}
	if f := p.frame.Load(); f != nil && f.rows == rows && f.cols == cols {
		return f.text
	}
	return ""
}

// Bits 24 and 25 of a cell's code point select the terminal's default
// foreground and background. Unicode ends at U+10FFFF, so no code point sets
// them. A theme with a background sets the default colors.
const (
	cellDefaultFG = 1 << 24
	cellDefaultBG = 1 << 25
)

// cellStyle holds the colors of a cell. A set flag clears its palette byte, so
// cells that differ only in an ignored byte share one SGR.
type cellStyle struct {
	flags  uint32
	fg, bg byte
}

func decodeFrame(data []byte, rows, cols int) (string, error) {
	if len(data) > 0 && data[0] == 0xff {
		if len(data) != 1+rows*cols*6 {
			return "", errors.New("invalid cell buffer")
		}
		var b strings.Builder
		var prev cellStyle
		for j := range rows * cols {
			cell := data[1+j*6:]
			code := binary.LittleEndian.Uint32(cell)
			r := rune(code & 0xffffff)
			if unicode.IsControl(r) {
				r = ' '
			}
			if j > 0 && j%cols == 0 {
				b.WriteString("\x1b[0m\n")
			}
			style := cellStyle{code & (cellDefaultFG | cellDefaultBG), cell[4], cell[5]}
			if style.flags&cellDefaultFG != 0 {
				style.fg = 0
			}
			if style.flags&cellDefaultBG != 0 {
				style.bg = 0
			}
			if j%cols == 0 || style != prev {
				writeCellStyle(&b, style)
				prev = style
			}
			b.WriteRune(r)
		}
		return b.String() + "\x1b[0m", nil
	}
	if len(data) > rows*cols*96+4096 {
		return "", errors.New("oversized text frame")
	}
	lines := strings.SplitN(string(data), "\n", rows+1)
	if len(lines) > rows {
		lines = lines[:rows]
	}
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, cols, "")
	}
	return strings.Join(lines, "\n"), nil
}

// writeCellStyle writes the SGR of a cell: 39 or a palette foreground, then 49
// or a palette background.
func writeCellStyle(b *strings.Builder, s cellStyle) {
	if s.flags&cellDefaultFG != 0 {
		b.WriteString("\x1b[39")
	} else {
		fmt.Fprintf(b, "\x1b[38;5;%d", s.fg)
	}
	if s.flags&cellDefaultBG != 0 {
		b.WriteString(";49m")
	} else {
		fmt.Fprintf(b, ";48;5;%dm", s.bg)
	}
}
