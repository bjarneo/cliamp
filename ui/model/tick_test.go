package model

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/ui"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type stereoFakeEngine struct {
	*playbackFakeEngine
	samples [][2]float64
}

func (f *stereoFakeEngine) StereoSamplesInto(dst [][2]float64) int {
	return copy(dst, f.samples)
}

type samplingFakeEngine struct {
	*playbackFakeEngine
	sampleCalls         int
	waveformSampleCalls int
	stereoSampleCalls   int
}

func (f *samplingFakeEngine) SamplesInto(dst []float64) int {
	f.sampleCalls++
	return f.fillSamples(dst)
}

func (f *samplingFakeEngine) WaveformSamplesInto(dst []float64) int {
	f.waveformSampleCalls++
	return f.fillSamples(dst)
}

func (f *samplingFakeEngine) fillSamples(dst []float64) int {
	if len(dst) == 0 {
		return 0
	}
	n := min(512, len(dst))
	for i := range n {
		dst[i] = 0.8 * math.Sin(2*math.Pi*1000*float64(i)/float64(f.SampleRate()))
	}
	return n
}

func (f *samplingFakeEngine) StereoSamplesInto(dst [][2]float64) int {
	f.stereoSampleCalls++
	if len(dst) == 0 {
		return 0
	}
	dst[0] = [2]float64{1, 1}
	return 1
}

func TestMain(m *testing.M) {
	os.Unsetenv("CLIAMP_CONFIG_DIR")
	os.Unsetenv("XDG_CONFIG_HOME")
	// A start of a page without an artist looks the artist up. No test may ask
	// the real site, so there is no yt-dlp here.
	os.Setenv(ytdlbin.EnvVar, filepath.Join(os.DevNull, "yt-dlp"))
	os.Exit(m.Run())
}

// TestTickIntervalStoppedUsesIdle verifies that a fully-idle model (player
// stopped, no overlay, no pending status / reconnect) ticks at ui.TickIdle
// rather than ui.TickSlow / ui.TickFast. This is what lets the CPU sit in a
// low P-state between user actions (issue #92 and follow-ups).
func TestTickIntervalStoppedUsesIdle(t *testing.T) {
	p := &playbackFakeEngine{}
	m := Model{
		player:    p,
		vis:       ui.NewVisualizer(float64(p.SampleRate())),
		playlist:  playlist.New(),
		termTitle: terminalTitleState{},
	}

	if p.IsPlaying() {
		t.Fatal("expected player to be stopped")
	}
	if !m.isFullyIdle() {
		t.Fatal("isFullyIdle() = false on a fresh stopped model, want true")
	}
	if got := m.tickInterval(); got != ui.TickIdle {
		t.Errorf("tickInterval() = %v, want %v (ui.TickIdle)", got, ui.TickIdle)
	}
}

// TestTickIntervalPendingStatusUsesSlow verifies that a pending status
// message keeps us off the idle cadence — otherwise the message would linger
// up to TickIdle past its expiry.
func TestTickIntervalPendingStatusUsesSlow(t *testing.T) {
	p := &playbackFakeEngine{}
	m := Model{
		player:   p,
		vis:      ui.NewVisualizer(float64(p.SampleRate())),
		playlist: playlist.New(),
	}
	m.status.Show("hello", statusTTL(2*time.Second))

	if m.isFullyIdle() {
		t.Fatal("isFullyIdle() = true with pending status message, want false")
	}
	if got := m.tickInterval(); got == ui.TickIdle {
		t.Errorf("tickInterval() = %v with pending status, want a faster cadence", got)
	}
}

func TestTickIntervalPlayingUsesFastCadence(t *testing.T) {
	p := &playbackFakeEngine{playing: true}
	m := Model{
		player:   p,
		vis:      ui.NewVisualizer(float64(p.SampleRate())),
		playlist: playlist.New(),
		width:    80,
		height:   24,
	}
	m.recomputeLayout()
	m.SetVisualizer("none")

	if got := m.tickInterval(); got != ui.TickFast {
		t.Fatalf("tickInterval() = %v, want %v", got, ui.TickFast)
	}
}

func TestTickIntervalClampsFastVisualizerCadence(t *testing.T) {
	p := &playbackFakeEngine{playing: true}
	m := Model{
		player:   p,
		vis:      ui.NewVisualizer(float64(p.SampleRate())),
		playlist: playlist.New(),
		width:    80,
		height:   24,
	}
	m.recomputeLayout()

	if got := m.vis.TickInterval(m.visualizerTickContext(time.Time{})); got >= ui.TickFast {
		t.Fatalf("visualizer tick interval = %v, want faster than %v for test setup", got, ui.TickFast)
	}
	if got := m.tickInterval(); got != ui.TickFast {
		t.Fatalf("tickInterval() = %v, want %v", got, ui.TickFast)
	}
}

func TestCadenceOwnerPlaybackHonorsDriverCadence(t *testing.T) {
	for _, mode := range []string{"ClassicPeak", "ClassicLED"} {
		t.Run(mode, func(t *testing.T) {
			p := &playbackFakeEngine{playing: true}
			m := Model{
				player: p, vis: ui.NewVisualizer(float64(p.SampleRate())),
				playlist: playlist.New(), width: 80, height: 24,
			}
			m.recomputeLayout()
			m.SetVisualizer(mode)
			want := m.vis.TickInterval(m.visualizerTickContext(time.Time{}))
			if got := m.tickInterval(); got != want || got >= ui.TickFast {
				t.Fatalf("%s playback tick = %v, want driver cadence %v faster than %v", mode, got, want, ui.TickFast)
			}
			m.SetLowPower(true)
			if got := m.tickInterval(); got != ui.TickLowPowerPlaying {
				t.Fatalf("%s low-power tick = %v, want %v", mode, got, ui.TickLowPowerPlaying)
			}
		})
	}
}

// The raw-sample modes tick at 25 ms during playback. Their frame clock stays
// at 16 ms, so the Scope wobble keeps its speed.
func TestTickIntervalRawSampleVisualizerUsesRawSampleCadence(t *testing.T) {
	for _, mode := range []string{"Wave", "Scope", "Heartbeat", "Stereo"} {
		t.Run(mode, func(t *testing.T) {
			p := &playbackFakeEngine{playing: true}
			m := Model{
				player:   p,
				vis:      ui.NewVisualizer(float64(p.SampleRate())),
				playlist: playlist.New(),
				width:    80,
				height:   24,
			}
			m.recomputeLayout()
			m.SetVisualizer(mode)

			if !m.vis.UsesRawSamples() {
				t.Fatalf("%s UsesRawSamples() = false, want true", mode)
			}
			if got := m.tickInterval(); got != 25*time.Millisecond {
				t.Fatalf("%s tickInterval() = %v, want 25ms", mode, got)
			}
			if got := m.vis.TickInterval(m.visualizerTickContext(time.Time{})); got != ui.TickAnim {
				t.Fatalf("%s frame clock = %v, want %v", mode, got, ui.TickAnim)
			}
			m.SetLowPower(true)
			if got := m.tickInterval(); got != ui.TickLowPowerPlaying {
				t.Fatalf("%s low-power tick = %v, want %v", mode, got, ui.TickLowPowerPlaying)
			}
		})
	}
}

func TestVisualizerSelectsAudibleTap(t *testing.T) {
	for _, mode := range []string{"Wave", "ClassicPeak", "ClassicLED", "Bars", "plugin"} {
		t.Run(mode, func(t *testing.T) {
			p := &samplingFakeEngine{playbackFakeEngine: &playbackFakeEngine{playing: true}}
			m := Model{
				player:   p,
				vis:      ui.NewVisualizer(float64(p.SampleRate())),
				playlist: playlist.New(),
				width:    80,
				height:   24,
			}
			m.recomputeLayout()
			m.RegisterPluginVisualizers([]string{"plugin"}, nil)
			if !m.SetVisualizer(mode) {
				t.Fatalf("no visualizer %q", mode)
			}
			m.tickVisualizer(time.Unix(1, 0))
			wantAudible := 0
			if mode == "Wave" || mode == "ClassicPeak" || mode == "plugin" {
				wantAudible = 1
			}
			if p.waveformSampleCalls != wantAudible || p.sampleCalls != 1-wantAudible {
				t.Fatalf("tap calls audible/latest = %d/%d, want %d/%d", p.waveformSampleCalls, p.sampleCalls, wantAudible, 1-wantAudible)
			}
		})
	}
}

func TestTickIntervalLowPowerPlayingUsesLowPowerCadence(t *testing.T) {
	p := &playbackFakeEngine{playing: true}
	m := Model{
		player:   p,
		vis:      ui.NewVisualizer(float64(p.SampleRate())),
		playlist: playlist.New(),
	}
	m.SetLowPower(true)

	if got := m.tickInterval(); got != ui.TickLowPowerPlaying {
		t.Fatalf("tickInterval() = %v, want %v", got, ui.TickLowPowerPlaying)
	}
}

func chargedPausedModel(t *testing.T) (Model, *samplingFakeEngine) {
	t.Helper()
	p := &samplingFakeEngine{playbackFakeEngine: &playbackFakeEngine{playing: true}}
	m := Model{
		player:   p,
		vis:      ui.NewVisualizer(float64(p.SampleRate())),
		playlist: playlist.New(),
		width:    80,
		height:   24,
	}
	m.recomputeLayout()
	m.vis.Mode = ui.VisBars

	// Charge the bars through the normal tick path so v.bands is populated,
	// then pause to leave non-empty spectrum content behind.
	base := time.Unix(1, 0)
	for i := range 3 {
		m.tickVisualizer(base.Add(time.Duration(i+1) * ui.TickFast))
	}
	p.paused = true
	return m, p
}

// TestTickIntervalPausedSettlingVisualizerUsesFast verifies that pausing with
// non-empty spectrum content keeps a fast (non-idle) cadence so the bars ease
// down smoothly instead of freezing or stepping at a few fps, then returns to
// idle once they settle.
func TestTickIntervalPausedSettlingVisualizerUsesFast(t *testing.T) {
	m, _ := chargedPausedModel(t)

	if !m.visualizerSettlingPaused() {
		t.Fatal("visualizerSettlingPaused() = false with charged paused bars, want true")
	}
	if m.isFullyIdle() {
		t.Fatal("isFullyIdle() = true while paused bars settle, want false")
	}
	if got := m.tickInterval(); got != ui.TickFast {
		t.Fatalf("tickInterval() = %v, want %v while paused bars settle", got, ui.TickFast)
	}
}

func TestTickIntervalPausedSettledVisualizerUsesIdle(t *testing.T) {
	m, _ := chargedPausedModel(t)

	base := time.Unix(1, 0)
	for i := range 120 {
		m.tickVisualizer(base.Add(time.Duration(i+1) * ui.TickSlow))
		if !m.visualizerSettlingPaused() {
			break
		}
	}
	if m.visualizerSettlingPaused() {
		t.Fatal("visualizer still settling after decay ticks")
	}
	if !m.isFullyIdle() {
		t.Fatal("isFullyIdle() = false after paused bars settled, want true")
	}
	if got := m.tickInterval(); got != ui.TickIdle {
		t.Fatalf("tickInterval() = %v, want %v after paused bars settle", got, ui.TickIdle)
	}
}

func TestVisualizerVisibility(t *testing.T) {
	tests := []struct {
		name          string
		width, height int
		set           func(*Model)
		zeroRows      bool
		want          bool
	}{
		{name: "main", width: 80, height: 24, set: func(*Model) {}, want: true},
		{name: "content first", width: 80, height: 24, set: func(m *Model) { m.keymap.visible = true }, want: false},
		{name: "picker preview", width: 80, height: 24, set: func(m *Model) { m.visPicker.visible = true }, want: true},
		{name: "full visualizer", width: 40, height: 10, set: func(m *Model) { m.fullVis = true }, want: true},
		{name: "minimal", width: 40, height: 10, set: func(*Model) {}, want: false},
		{name: "too small", width: 39, height: 9, set: func(*Model) {}, want: false},
		{name: "disabled", width: 80, height: 24, set: func(m *Model) { m.vis.Mode = ui.VisNone }, want: false},
		{name: "zero row canvas", width: 80, height: 24, set: func(*Model) {}, zeroRows: true, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Model{vis: ui.NewVisualizer(44100), width: tt.width, height: tt.height}
			tt.set(&m)
			m.recomputeLayout()
			if tt.zeroRows {
				m.vis.Rows = 0
			}
			if got := m.visualizerVisible(); got != tt.want {
				t.Fatalf("visualizerVisible() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestTickVisualizerSkipsContentFirstLayouts(t *testing.T) {
	tests := []struct {
		name            string
		mode            ui.VisMode
		wantSamples     int
		wantStereoCalls int
	}{
		{name: "FFT", mode: ui.VisBars, wantSamples: 1},
		{name: "stereo", mode: ui.VisStereo, wantStereoCalls: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &samplingFakeEngine{playbackFakeEngine: &playbackFakeEngine{playing: true}}
			m := Model{
				player: p,
				vis:    ui.NewVisualizer(float64(p.SampleRate())),
				keymap: keymapOverlay{visible: true},
				width:  80,
				height: 24,
			}
			m.vis.Mode = tt.mode
			m.recomputeLayout()

			m.tickVisualizer(time.Now())
			if p.sampleCalls != 0 || p.stereoSampleCalls != 0 {
				t.Fatalf("hidden visualizer sampled audio: mono=%d stereo=%d", p.sampleCalls, p.stereoSampleCalls)
			}
			if got := m.vis.Frame(); got != 0 {
				t.Fatalf("hidden visualizer frame = %d, want 0", got)
			}

			m.keymap.visible = false
			m.recomputeLayout()
			m.tickVisualizer(time.Now())
			if p.sampleCalls != tt.wantSamples || p.stereoSampleCalls != tt.wantStereoCalls {
				t.Fatalf("visible visualizer samples: mono=%d stereo=%d, want mono=%d stereo=%d", p.sampleCalls, p.stereoSampleCalls, tt.wantSamples, tt.wantStereoCalls)
			}
			if got := m.vis.Frame(); got != 1 {
				t.Fatalf("visible visualizer frame = %d, want 1", got)
			}
		})
	}
}

func TestInitialTickUsesFastCadence(t *testing.T) {
	prev := teaTick
	t.Cleanup(func() {
		teaTick = prev
	})

	called := false
	teaTick = func(d time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		called = true
		if d != ui.TickFast {
			t.Fatalf("tick duration = %v, want %v", d, ui.TickFast)
		}
		return func() tea.Msg {
			return fn(time.Unix(0, 0))
		}
	}

	msg := tickCmd()()

	if _, ok := msg.(tickMsg); !ok {
		t.Fatalf("tickCmd() message = %T, want tickMsg", msg)
	}
	if !called {
		t.Fatal("tickCmd() did not schedule teaTick")
	}
}

func TestVisualizerTickContextProcessesStereoOutput(t *testing.T) {
	player := &stereoFakeEngine{
		playbackFakeEngine: &playbackFakeEngine{playing: true, volume: -6.020599913279624, mono: true},
		samples:            [][2]float64{{0.8, 0.4}},
	}
	m := Model{
		player:          player,
		vis:             ui.NewVisualizer(44100),
		visVolumeLinked: true,
	}
	m.vis.Mode = ui.VisStereo

	dst := make([][2]float64, 1)
	n := m.visualizerTickContext(time.Now()).StereoSamplesInto(dst)
	if n != 1 {
		t.Fatalf("StereoSamplesInto() = %d, want 1", n)
	}
	want := 0.3
	for channel, got := range dst[0] {
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("sample channel %d = %v, want %v", channel, got, want)
		}
	}
}

func TestRefreshVisualizerIfPendingConsumesOneShotRequest(t *testing.T) {
	m := Model{
		vis:    ui.NewVisualizer(44100),
		width:  80,
		height: 24,
	}
	m.recomputeLayout()

	m.vis.RequestRefresh()
	m.refreshVisualizerIfPending()

	if m.vis.RefreshPending() {
		t.Fatal("refreshPending = true after refreshVisualizerIfPending(), want false")
	}
	if m.vis.Frame() != 1 {
		t.Fatalf("frame after refreshVisualizerIfPending() = %d, want 1", m.vis.Frame())
	}

	m.refreshVisualizerIfPending()
	if m.vis.Frame() != 1 {
		t.Fatalf("frame after second refreshVisualizerIfPending() = %d, want 1", m.vis.Frame())
	}
}

func TestLyricsScreenKeepsVisualizerLive(t *testing.T) {
	m := Model{
		vis:    ui.NewVisualizer(44100),
		width:  80,
		height: 40,
		lyrics: lyricsState{
			visible: true,
		},
	}
	m.recomputeLayout()

	if got := m.activeScreen(); got != screenLyrics {
		t.Fatalf("activeScreen() = %v, want %v", got, screenLyrics)
	}
	// Overlays render inline over the live main view, so the visualizer is
	// never treated as hidden.
	if m.visualizerTickContext(time.Now()).OverlayActive {
		t.Fatal("visualizerTickContext(...).OverlayActive = true, want false for inline lyrics")
	}

	m.vis.RequestRefresh()
	m.refreshVisualizerIfPending()

	if m.vis.RefreshPending() {
		t.Fatal("refreshPending = true after refresh, want false: visualizer stays live under lyrics")
	}
	if m.vis.Frame() != 1 {
		t.Fatalf("frame after refresh = %d, want 1 while lyrics open", m.vis.Frame())
	}
}

func TestUpdateRequestsVisualizerRefreshWhenOverlayCloses(t *testing.T) {
	m := Model{
		vis: ui.NewVisualizer(44100),
		keymap: keymapOverlay{
			visible: true,
		},
	}

	nextModel, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd != nil {
		t.Fatalf("Update() cmd = %v, want nil", cmd)
	}

	next, ok := nextModel.(Model)
	if !ok {
		t.Fatalf("Update() model = %T, want Model", nextModel)
	}
	if next.keymap.visible {
		t.Fatal("keymap overlay remained visible after escape")
	}
	if !next.vis.RefreshPending() {
		t.Fatal("refreshPending = false after overlay close, want true")
	}
}

func TestUpdateRequestsVisualizerRefreshWhenLyricsClose(t *testing.T) {
	m := Model{
		vis: ui.NewVisualizer(44100),
		lyrics: lyricsState{
			visible: true,
		},
	}

	nextModel, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd != nil {
		t.Fatalf("Update() cmd = %v, want nil", cmd)
	}

	next, ok := nextModel.(Model)
	if !ok {
		t.Fatalf("Update() model = %T, want Model", nextModel)
	}
	if next.lyrics.visible {
		t.Fatal("lyrics overlay remained visible after escape")
	}
	if !next.vis.RefreshPending() {
		t.Fatal("refreshPending = false after lyrics close, want true")
	}
}

func TestAdvanceTickUnitsClearsElapsedWhenCounterCompletes(t *testing.T) {
	ttl := 1
	elapsed := time.Duration(0)

	if got := advanceTickUnits(&ttl, &elapsed, 3*time.Second, ui.TickFast); got != 1 {
		t.Fatalf("advanceTickUnits() steps = %d, want 1", got)
	}
	if ttl != 0 {
		t.Fatalf("ttl after completion = %d, want 0", ttl)
	}
	if elapsed != 0 {
		t.Fatalf("elapsed after completion = %v, want 0", elapsed)
	}
}

// TestTickReconnect checks when the scheduled reconnect restarts the track
// and ends the tick early. Each restart keeps its attempt count until success.
func TestTickReconnect(t *testing.T) {
	now := time.Now()
	station := playlist.Track{Title: "Station", Path: "https://example.com/one", Stream: true, Realtime: true}
	tests := []struct {
		name          string
		at            time.Time
		tracks        []playlist.Track
		ytdlLiveDrain bool
		wantRestarted bool
		wantStopped   bool
		wantAttempts  int
	}{
		{name: "nothing scheduled", tracks: []playlist.Track{station}},
		{name: "scheduled later", at: now.Add(time.Second), tracks: []playlist.Track{station}},
		{name: "due with a track", at: now.Add(-time.Millisecond), tracks: []playlist.Track{station}, wantRestarted: true, wantStopped: true, wantAttempts: 2},
		{name: "due with a yt-dlp live drain", at: now.Add(-time.Millisecond), tracks: []playlist.Track{station}, ytdlLiveDrain: true, wantRestarted: true, wantStopped: true, wantAttempts: 2},
		{name: "due with no track", at: now.Add(-time.Millisecond), wantStopped: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine := &playbackFakeEngine{playing: true}
			p := playlist.New()
			p.Replace(tt.tracks)
			m := Model{player: engine, playlist: p}
			m.reconnect.at = tt.at
			m.reconnect.attempts = 2
			m.reconnect.ytdlLiveDrain = tt.ytdlLiveDrain

			playCmd, restarted := m.tickReconnect(now)
			if restarted != tt.wantRestarted || (playCmd != nil) != tt.wantRestarted {
				t.Fatalf("tickReconnect = (cmd %t, %t), want restarted %t", playCmd != nil, restarted, tt.wantRestarted)
			}
			if stopped := engine.stopCalls > 0; stopped != tt.wantStopped {
				t.Errorf("player stopped = %t, want %t", stopped, tt.wantStopped)
			}
			if tt.wantStopped && !m.reconnect.at.IsZero() {
				t.Errorf("reconnect.at = %v after the due time, want cleared", m.reconnect.at)
			}
			if tt.wantRestarted && m.reconnect.attempts != tt.wantAttempts {
				t.Errorf("reconnect.attempts = %d after the restart, want %d", m.reconnect.attempts, tt.wantAttempts)
			}
		})
	}
}

// toneEngine plays a loud tone. After a stop, it keeps the last samples as the
// audio tap of the player does, and counts the reads.
type toneEngine struct {
	*playbackFakeEngine
	reads int
}

func (e *toneEngine) SamplesInto(dst []float64) int {
	e.reads++
	for i := range dst {
		dst[i] = 0.6*math.Sin(2*math.Pi*60*float64(i)/44100) + 0.3*math.Sin(2*math.Pi*3000*float64(i)/44100)
	}
	return len(dst)
}

func (e *toneEngine) WaveformSamplesInto(dst []float64) int { return e.SamplesInto(dst) }

func (e *toneEngine) StereoSamplesInto(dst [][2]float64) int {
	mono := make([]float64, len(dst))
	n := e.SamplesInto(mono)
	for i, sample := range mono {
		dst[i] = [2]float64{sample, sample}
	}
	return n
}

// After a pause or a stop, each visualizer eases to rest and then stays still,
// so the tick can become slow. It must not draw the sound that the audio tap
// still holds.
func TestVisualizersRestWithoutSound(t *testing.T) {
	for mode := ui.VisMode(0); mode < ui.VisCount; mode++ {
		if mode == ui.VisNone {
			continue
		}
		for _, state := range []string{"paused", "stopped"} {
			m := newLayoutTestModel(100, 40)
			m.ensureCaches()
			m.vis.Mode = mode
			player := &toneEngine{playbackFakeEngine: &playbackFakeEngine{playing: true}}
			m.player = player
			now := time.Unix(1000, 0)
			for range 60 {
				m.tickVisualizer(now)
				now = now.Add(ui.TickFast)
			}

			player.playing, player.paused, player.reads = state == "paused", state == "paused", 0
			ticks := 0
			for ; ticks < 200 && m.tickInterval() == ui.TickFast; ticks++ {
				m.tickVisualizer(now)
				now = now.Add(ui.TickFast)
			}
			name := m.vis.ModeName()
			if !m.isFullyIdle() {
				t.Errorf("%s still moves %v after it is %s", name, time.Duration(ticks)*ui.TickFast, state)
				continue
			}
			rest := m.vis.Render()
			for range 5 {
				m.tickVisualizer(now)
				now = now.Add(ui.TickIdle)
			}
			if player.reads != 0 {
				t.Errorf("%s read the old samples %d times while %s", name, player.reads, state)
			}
			if after := m.vis.Render(); after != rest {
				t.Errorf("%s still changes while %s:\n%s\n%s", name, state, ansi.Strip(rest), ansi.Strip(after))
			}
		}
	}
}

// A mode change without sound must draw the picture of the new mode at once.
// The next tick can come 1.5 seconds later, and a pause holds the frame.
func TestModeChangeWithoutSound(t *testing.T) {
	for _, state := range []string{"paused", "stopped"} {
		for _, mode := range []ui.VisMode{ui.VisBars, ui.VisFlame, ui.VisDreamWarp, ui.VisEmberScope} {
			m := newLayoutTestModel(100, 40)
			m.ensureCaches()
			m.player = &playbackFakeEngine{playing: state == "paused", paused: state == "paused"}
			m.vis.Mode = ui.VisWave
			m.View()
			m.vis.SetMode(mode)
			m.View()
			first := m.renderSpectrum()
			if strings.Trim(ansi.Strip(first), " \n\u2800") == "" {
				t.Errorf("%s while %s: the picture is empty", m.vis.ModeName(), state)
			}
			if state == "paused" && first != dimStyle.Render(ansi.Strip(first)) {
				t.Errorf("%s while paused: the first frame is not dim: %q", m.vis.ModeName(), first)
			}
		}
	}
}

// A scene starts again at a new size. Without sound it must draw its first
// picture at once, because the next tick can come 1.5 seconds later.
func TestNewSizeWithoutSound(t *testing.T) {
	for _, mode := range []ui.VisMode{ui.VisBars, ui.VisFlame, ui.VisDreamWarp, ui.VisEmberScope} {
		for name, resize := range map[string]func(*Model){
			"window":      func(m *Model) { sendMsg(m, tea.WindowSizeMsg{Width: 120, Height: 50}) },
			"full screen": func(m *Model) { press(t, m, "V") },
		} {
			m := newLayoutTestModel(100, 40)
			m.ensureCaches()
			m.vis.Mode = mode
			m.View()
			resize(&m)
			m.View()
			if strings.Trim(ansi.Strip(m.renderSpectrum()), " \n\u2800") == "" {
				t.Errorf("%s after a new %s size: the picture is empty", m.vis.ModeName(), name)
			}
		}
	}
}

// The rate must fall when a download stalls and end when it is complete. Each
// step is 1 second.
func TestNetworkSpeed(t *testing.T) {
	type sample struct {
		downloaded, total int64
		want              string
	}
	const mb = 1 << 20
	for _, tt := range []struct {
		name    string
		samples []sample
	}{
		{"complete download", []sample{{mb, 2 * mb, "↓ 1.0 / 2.0 MB (50%)  1.0 MB/s"}, {2 * mb, 2 * mb, "↓ 2.0 / 2.0 MB (100%)"}, {2 * mb, 2 * mb, "↓ 2.0 / 2.0 MB (100%)"}}},
		{"stalled download", []sample{
			{mb, 2 * mb, "↓ 1.0 / 2.0 MB (50%)  1.0 MB/s"}, {mb, 2 * mb, "↓ 1.0 / 2.0 MB (50%)  614 KB/s"}, {mb, 2 * mb, "↓ 1.0 / 2.0 MB (50%)  369 KB/s"},
		}},
		{"live stream", []sample{{16 << 10, 0, "↓ 0.0 MB  16 KB/s"}, {32 << 10, 0, "↓ 0.0 MB  16 KB/s"}}},
		{"next track", []sample{{mb, 2 * mb, "↓ 1.0 / 2.0 MB (50%)  1.0 MB/s"}, {512 << 10, mb, "↓ 0.5 / 1.0 MB (50%)  512 KB/s"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			player := &perfStreamBytesEngine{}
			m := Model{player: player}
			for i, s := range tt.samples {
				player.downloaded, player.total = s.downloaded, s.total
				m.tickNetwork(time.Second)
				if got := m.networkStatsText(); got != s.want {
					t.Fatalf("after %d s: %q, want %q", i+1, got, s.want)
				}
			}
			for range 20 {
				m.tickNetwork(time.Second)
			}
			if m.network.speed != 0 {
				t.Fatalf("the rate is %.0f bytes per second after 20 s without new bytes, want 0", m.network.speed)
			}
		})
	}
}
