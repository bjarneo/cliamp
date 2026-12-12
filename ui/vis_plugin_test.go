package ui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakePluginHost records the calls that the Visualizer makes to a PluginVisHost.
type fakePluginHost struct {
	calls []string
	bands [DefaultSpectrumBands]float64
}

func (h *fakePluginHost) RenderVis(name string, bands [DefaultSpectrumBands]float64, rows, cols int, _ uint64) string {
	h.bands = bands
	return name
}

func (h *fakePluginHost) InitVis(name string, rows, cols int) {
	h.calls = append(h.calls, fmt.Sprintf("init %s %dx%d", name, rows, cols))
}

func (h *fakePluginHost) DestroyVis(name string) {
	h.calls = append(h.calls, "destroy "+name)
}

// newPluginTestVisualizer returns a sized Visualizer with the Plugin modes a and b.
func newPluginTestVisualizer(t *testing.T, host PluginVisHost) *Visualizer {
	t.Helper()
	v := NewVisualizer(44100)
	v.Rows, v.Cols = 8, 40
	v.RegisterPluginVisualizers([]string{"a", "b"}, host)
	return v
}

// A Plugin mode gets its init before the first frame after it is selected, and
// its destroy when the mode is left after an init. A mode that is left
// before it drew a frame gets neither.
func TestPluginModeInitAndDestroy(t *testing.T) {
	const (
		modeA = VisCount
		modeB = VisCount + 1
	)
	tests := []struct {
		name  string
		steps func(v *Visualizer)
		want  []string
	}{
		{
			name: "select, draw twice, leave",
			steps: func(v *Visualizer) {
				v.SetMode(modeA)
				v.Render()
				v.Render()
				v.SetMode(VisBars)
				v.Render()
			},
			want: []string{"init a 8x40", "destroy a"},
		},
		{
			name: "switch from one Plugin mode to another",
			steps: func(v *Visualizer) {
				v.SetMode(modeA)
				v.Render()
				v.SetMode(modeB)
				v.Render()
			},
			want: []string{"init a 8x40", "destroy a", "init b 8x40"},
		},
		{
			name: "leave before the first frame",
			steps: func(v *Visualizer) {
				v.SetMode(modeA)
				v.TickInterval(VisTickContext{})
				v.SetMode(VisBars)
				v.Render()
			},
			want: nil,
		},
		{
			name: "cycle through a mode and back",
			steps: func(v *Visualizer) {
				v.SetMode(modeA)
				v.Render()
				v.SetMode(VisBars)
				v.Render()
				v.SetMode(modeA)
				v.Render()
			},
			want: []string{"init a 8x40", "destroy a", "init a 8x40"},
		},
		{
			name: "register the same names again while a Plugin mode is active",
			steps: func(v *Visualizer) {
				v.SetMode(modeA)
				v.Render()
				v.RegisterPluginVisualizers([]string{"a", "b"}, v.pluginHost)
				v.Render()
				v.SetMode(VisBars)
				v.Render()
			},
			want: []string{"init a 8x40", "destroy a", "init a 8x40", "destroy a"},
		},
		{
			name: "register a new plugin at the index of the active mode",
			steps: func(v *Visualizer) {
				v.SetMode(modeA)
				v.Render()
				v.RegisterPluginVisualizers([]string{"z", "a"}, v.pluginHost)
				v.Render()
				v.SetMode(VisBars)
				v.Render()
			},
			want: []string{"init a 8x40", "destroy a", "init z 8x40", "destroy z"},
		},
		{
			name: "register again before the first frame",
			steps: func(v *Visualizer) {
				v.SetMode(modeA)
				v.TickInterval(VisTickContext{})
				v.RegisterPluginVisualizers([]string{"a", "b"}, v.pluginHost)
				v.Render()
			},
			want: []string{"init a 8x40"},
		},
		{
			name: "register again while a built-in mode is active",
			steps: func(v *Visualizer) {
				v.SetMode(modeA)
				v.Render()
				v.SetMode(VisBars)
				v.Render()
				v.RegisterPluginVisualizers([]string{"a", "b"}, v.pluginHost)
				v.Render()
			},
			want: []string{"init a 8x40", "destroy a"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host := &fakePluginHost{}
			v := newPluginTestVisualizer(t, host)
			tt.steps(v)
			if !reflect.DeepEqual(host.calls, tt.want) {
				t.Fatalf("calls = %q, want %q", host.calls, tt.want)
			}
		})
	}
}

// A Plugin mode with no host draws a blank frame and does not panic.
func TestPluginModeWithoutHost(t *testing.T) {
	v := newPluginTestVisualizer(t, nil)
	v.SetMode(VisCount)
	if got := strings.TrimSpace(v.Render()); got != "" {
		t.Fatalf("Render() = %q, want a blank frame", got)
	}
	v.SetMode(VisBars)
	v.Render()
}

// A Plugin mode gets the smoothed bands that the built-in spectrum modes draw,
// not the raw analysis.
func TestPluginModeGetsSmoothedBands(t *testing.T) {
	host := &fakePluginHost{}
	v := newPluginTestVisualizer(t, host)
	v.SetMode(VisCount)
	for i := range v.bands {
		v.bands[i] = 1
	}
	v.smoothedBands = make([]float64, len(v.bands))
	for i := range v.smoothedBands {
		v.smoothedBands[i] = 0.5
	}
	v.Render()
	for i, got := range host.bands {
		if got != 0.5 {
			t.Fatalf("band %d = %v, want the smoothed 0.5", i, got)
		}
	}
}

// A Plugin visualizer cannot take the name of a built-in mode or of an earlier
// Plugin mode, so a name always selects the same mode. It stays in the cycle
// and in the picker. Each Visualizer knows only its own Plugin names, and the
// built-in names never change.
func TestRegisterPluginVisualizersKeepsNames(t *testing.T) {
	v := NewVisualizer(44100)
	v.RegisterPluginVisualizers([]string{"old"}, nil)
	v.RegisterPluginVisualizers([]string{"Bars", "Custom", "custom"}, nil)
	other := NewVisualizer(44100)
	other.RegisterPluginVisualizers([]string{"Other", "Custom"}, nil)
	tests := []struct {
		name   string
		want   VisMode
		wantOK bool
	}{
		{"bars", VisBars, true},
		{"Custom", VisCount + 1, true},
		{"CUSTOM", VisCount + 1, true},
		{"old", 0, false},
		{"other", 0, false},
	}
	for _, tt := range tests {
		got, ok := v.ModeByName(tt.name)
		if got != tt.want || ok != tt.wantOK {
			t.Errorf("ModeByName(%q) = %v, %v; want %v, %v", tt.name, got, ok, tt.want, tt.wantOK)
		}
	}
	if got, ok := other.ModeByName("custom"); got != VisCount+1 || !ok {
		t.Errorf("other ModeByName(custom) = %v, %v; want %v, true", got, ok, VisCount+1)
	}
	if _, ok := StringToVisModeExact("custom"); ok || len(visNameMap) != int(VisCount) {
		t.Errorf("the built-in names changed: %d names, custom found = %v", len(visNameMap), ok)
	}
	if names := v.AllModeNames(); names[VisCount] != "Bars" {
		t.Errorf("AllModeNames()[VisCount] = %q, want the Plugin Bars in the cycle", names[VisCount])
	}
}

// A Plugin mode gets the bands of the sound that plays now, on every tick, as
// the built-in modes on the audible tap do.
func TestPluginVisualizerReadsAudibleTap(t *testing.T) {
	v := newPluginTestVisualizer(t, &fakePluginHost{})
	v.Mode = VisCount
	var taps []VisTap
	v.Tick(VisTickContext{
		Now:     time.Unix(1, 0),
		Playing: true,
		Analyze: func(spec VisAnalysisSpec) []float64 {
			taps = append(taps, NormalizeAnalysisSpec(spec).Tap)
			return nil
		},
	})
	if len(taps) == 0 {
		t.Fatal("Tick did not call Analyze")
	}
	for _, tap := range taps {
		if tap != VisTapAudible {
			t.Errorf("Analyze tap = %v, want %v", tap, VisTapAudible)
		}
	}
}
