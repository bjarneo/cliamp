package model

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

// ipcRuntimeState is owned by the Update loop. Its pointer survives the
// value copies of Model and keeps the revision of the published state
// increasing, whatever changed the state: a call, a key, the media controls
// or a plugin.
type ipcRuntimeState struct {
	broker      *ipc.Broker
	revision    uint64
	initialized bool
	last        ipcRuntimeFingerprint
}

type ipcRuntimeFingerprint struct {
	seekRevision     uint64
	playlistRevision uint64
	state            string
	trackPath        string
	favorite         bool // ♥ state of the playing track
	logicalPath      string
	detached         bool
	index            int
	total            int
	playNextTotal    int
	volume           float64
	muted            bool
	playlist         string
	shuffle          bool
	repeat           string
	mono             bool
	speed            float64
	eq               [10]float64
	eqPreset         string
	device           string
	visualizer       string
	theme            string
	sleepUntil       time.Time
	streamTitle      string
	streamError      string
	// buffering, durationSecs and seekable change when a buffering track
	// starts, so the new clock gets its own event.
	buffering    bool
	durationSecs int64
	seekable     bool
}

// SetIPCBroker turns on the runtime events. Call it before the Bubble Tea
// program starts.
func (m *Model) SetIPCBroker(broker *ipc.Broker) {
	if broker == nil {
		m.ipcRuntime = nil
		return
	}
	m.ipcRuntime = &ipcRuntimeState{broker: broker}
}

// IPCCallMsg carries a call of the socket or of a plugin to the Model.
type IPCCallMsg struct {
	Call ipc.Call
}

// ipcJob is the job of a call that the Model runs.
type ipcJob struct {
	jobs *ipc.JobStore
	id   string
	ctx  context.Context
}

// active reports whether the job still waits for its result. The job context
// ends when the job ends and when its caller goes away.
func (j ipcJob) active() bool {
	return j.jobs != nil && j.ctx != nil && j.ctx.Err() == nil
}

// finish ends the job with result, or with failure when it is set. It is
// safe to call from any goroutine.
func (j ipcJob) finish(result any, failure *ipc.Error) {
	if !j.active() {
		return
	}
	if failure != nil {
		_ = j.jobs.Fail(j.id, failure)
		return
	}
	data, err := json.Marshal(result)
	if err != nil {
		_ = j.jobs.Fail(j.id, ipc.Errorf(ipc.CodeInternal, "encode the result: %v", err))
		return
	}
	_ = j.jobs.Succeed(j.id, data)
}

func (j ipcJob) fail(failure *ipc.Error) {
	j.finish(nil, failure)
}

// ipcDoneMsg brings the result of IPC work back to Update, where apply
// changes the Model and ends the job.
type ipcDoneMsg struct {
	job   ipcJob
	apply func(*Model) tea.Cmd
}

// ipcWork runs work off the Update loop and ends the job with its result.
// Use it for work that does not change the Model.
func ipcWork(j ipcJob, work func(context.Context) (any, *ipc.Error)) tea.Cmd {
	return func() tea.Msg {
		if !j.active() {
			return nil
		}
		result, failure := work(j.ctx)
		j.finish(result, failure)
		return nil
	}
}

// ipcApply runs work off the Update loop and gives its result to apply in
// Update. Use it for work whose result changes the Model.
func ipcApply[T any](j ipcJob, work func(context.Context) (T, error), apply func(*Model, T, error) tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		if !j.active() {
			return nil
		}
		result, err := work(j.ctx)
		return ipcDoneMsg{job: j, apply: func(m *Model) tea.Cmd { return apply(m, result, err) }}
	}
}

// ipcReadOnly lists the methods that only read the Model. Update answers
// them before its layout and its events run, because nothing changes.
var ipcReadOnly = map[string]bool{
	"state.get": true, "spectrum.get": true, "queue.list": true, "playnext.list": true,
	"eq.get": true, "theme.list": true, "visualizer.list": true,
}

// handleIPCCall runs one call. It starts the job, checks the queue revision
// of an edit that names one, and runs the method. A method that needs the
// network, the disk or the audio system runs in a command and ends its job
// from there.
func (m *Model) handleIPCCall(msg IPCCallMsg) tea.Cmd {
	call := msg.Call
	if call.Jobs == nil || call.JobID == "" {
		return nil
	}
	ctx, err := call.Jobs.Start(call.JobID)
	if err != nil || ctx.Err() != nil {
		return nil
	}
	j := ipcJob{jobs: call.Jobs, id: call.JobID, ctx: ctx}
	// The socket of headless mode does not offer these methods. A plugin
	// reaches the Model through its own registry, so the Model refuses
	// them too.
	if m.headless && slices.Contains(ipc.HeadlessUnavailable, call.Method) {
		j.fail(ipc.Errorf(ipc.CodeUnavailable, "%s is not available: %s", call.Method, ipc.HeadlessReason))
		return nil
	}
	p := call.Params
	if p.IfRevision != nil && m.playlist != nil && *p.IfRevision != m.playlist.Revision() {
		j.fail(revisionConflict(m.playlist.Revision()))
		return nil
	}
	group, _, _ := strings.Cut(call.Method, ".")
	switch group {
	case "state", "spectrum":
		return m.ipcRead(j, call.Method)
	case "player":
		return m.ipcPlayer(j, call.Method, p)
	case "queue":
		return m.ipcQueue(j, call.Method, p)
	case "playnext":
		return m.ipcPlayNext(j, call.Method, p)
	case "eq":
		return m.ipcEQ(j, call.Method, p)
	case "device", "theme", "visualizer", "sleep", "app":
		return m.ipcSettings(j, call.Method, p)
	case "track", "lyrics":
		return m.ipcTrackCall(j, call.Method, p)
	case "provider", "playlist":
		return m.ipcLibrary(j, call.Method, p)
	case "history":
		return m.ipcHistory(j, call.Method, p)
	}
	j.fail(ipc.Errorf(ipc.CodeUnavailable, "this runtime does not serve %s", call.Method))
	return nil
}

func (m *Model) ipcRead(j ipcJob, method string) tea.Cmd {
	switch method {
	case "state.get":
		j.finish(m.ipcState(), nil)
	case "spectrum.get":
		j.finish(m.ipcSpectrum(), nil)
	}
	return nil
}

// succeedWithState ends the job with the new state.
func (m *Model) succeedWithState(j ipcJob) {
	if j.active() {
		j.finish(ipc.StateResult{State: m.ipcState()}, nil)
	}
}

func (m *Model) ipcPlayer(j ipcJob, method string, p ipc.Params) tea.Cmd {
	var cmd tea.Cmd
	switch method {
	case "player.play":
		if !m.player.IsPlaying() || m.player.IsPaused() {
			cmd = m.togglePlayPause()
		}
	case "player.pause":
		if m.player.IsPlaying() && !m.player.IsPaused() {
			m.togglePlayerPause()
		}
	case "player.toggle":
		cmd = m.togglePlayPause()
	case "player.stop":
		m.stopByUser()
	case "player.next":
		cmd = m.skipNext()
	case "player.prev":
		cmd = m.skipPrev()
	case "player.seek":
		return m.ipcSeek(j, p)
	case "player.volume":
		if p.DB != nil {
			m.setVolume(*p.DB)
		} else {
			m.adjustVolume(*p.Delta)
		}
	case "player.mute":
		m.player.SetMuted(switchTo(p.Enabled, m.player.Muted()))
	case "player.speed":
		if p.Ratio != nil {
			m.setSpeed(*p.Ratio)
		} else {
			m.changeSpeed(*p.Delta)
		}
	case "player.mono":
		if on := switchTo(p.Enabled, m.player.Mono()); on != m.player.Mono() {
			m.player.ToggleMono()
		}
	default:
		j.fail(ipc.Errorf(ipc.CodeUnavailable, "this runtime does not serve %s", method))
		return nil
	}
	m.succeedWithState(j)
	return cmd
}

// switchTo returns the new state of a switch: enabled when the call gives
// it, or the opposite of current.
func switchTo(enabled *bool, current bool) bool {
	if enabled != nil {
		return *enabled
	}
	return !current
}

// ipcSeek seeks the track that plays. A seek that restarts the decoder ends
// its job when the restart is done, see finishIPCSeek.
func (m *Model) ipcSeek(j ipcJob, p ipc.Params) tea.Cmd {
	if m.buffering || !m.player.Seekable() {
		j.fail(ipc.Errorf(ipc.CodeConflict, "the track that plays cannot seek"))
		return nil
	}
	var cmd tea.Cmd
	var err error
	switch {
	case p.Position != nil:
		cmd, err = m.trySeekAbsolute(secondsDuration(*p.Position))
	case p.Percent != nil:
		_, duration := m.playbackClock()
		if duration <= 0 {
			j.fail(ipc.Errorf(ipc.CodeConflict, "the track that plays has no known duration"))
			return nil
		}
		cmd, err = m.trySeekAbsolute(time.Duration(float64(duration) * *p.Percent / 100))
	default:
		cmd, err = m.trySeekRelative(secondsDuration(*p.Delta), 0)
	}
	if err != nil {
		j.fail(ipc.Errorf(ipc.CodeFailed, "seek: %v", err))
		return cmd
	}
	m.seek.ipcJobs = append(m.seek.ipcJobs, j)
	if !m.seek.inFlight {
		m.finishIPCSeek(nil)
	}
	return cmd
}

// finishIPCSeek ends the jobs of the IPC seeks that wait for the seek in
// flight. A seek that arrives while another runs merges into one target, so
// the jobs end together when that target lands.
func (m *Model) finishIPCSeek(err error) {
	jobs := m.seek.ipcJobs
	m.seek.ipcJobs = nil
	for _, j := range jobs {
		if err != nil {
			j.fail(ipc.Errorf(ipc.CodeFailed, "seek: %v", err))
			continue
		}
		m.succeedWithState(j)
	}
}

// abandonIPCSeek fails the jobs of the IPC seeks that a track change or a
// stop dropped.
func (m *Model) abandonIPCSeek() {
	jobs := m.seek.ipcJobs
	m.seek.ipcJobs = nil
	for _, j := range jobs {
		j.fail(ipc.Errorf(ipc.CodeConflict, "the seek did not finish: the track changed or playback stopped"))
	}
}

func (m *Model) ipcEQ(j ipcJob, method string, p ipc.Params) tea.Cmd {
	switch method {
	case "eq.get":
		bands := m.player.EQBands()
		freqs := player.EQFrequencies()
		presets := make([]string, 0, len(eqPresets)+1)
		for _, preset := range eqPresets {
			presets = append(presets, preset.Name)
		}
		presets = append(presets, "Custom")
		j.finish(ipc.EQInfo{Preset: m.EQPresetName(), Bands: bands[:], Frequencies: freqs[:], Presets: presets}, nil)
		return nil
	case "eq.set":
		if p.Bands != nil {
			var bands [eqBandCount]float64
			copy(bands[:], p.Bands)
			m.SetEQPreset("Custom", &bands)
		} else {
			name := p.Preset
			if preset, ok := EQPresetByName(name); ok {
				name = preset.Name
			} else if strings.EqualFold(name, "Custom") {
				name = "Custom"
			} else {
				// Only plugins may name a curve. A call names a built-in
				// preset or Custom.
				j.fail(ipc.Errorf(ipc.CodeNotFound, "no EQ preset named %q", p.Preset))
				return nil
			}
			m.SetEQPreset(name, nil)
		}
		m.scheduleEQSave()
	case "eq.band":
		m.setCustomEQBand(*p.Band, *p.Gain)
	}
	m.succeedWithState(j)
	return nil
}

func (m *Model) ipcSettings(j ipcJob, method string, p ipc.Params) tea.Cmd {
	switch method {
	case "device.list":
		return ipcWork(j, func(context.Context) (any, *ipc.Error) {
			devices, err := player.ListAudioDevices()
			if err != nil {
				return nil, ipc.Errorf(ipc.CodeFailed, "list the audio devices: %v", err)
			}
			items := make([]ipc.Choice, len(devices))
			for i, device := range devices {
				items[i] = ipc.Choice{Name: device.Name, Active: device.Active}
			}
			return ipc.ChoiceList{Items: items}, nil
		})
	case "device.set":
		name := p.Name
		return ipcApply(j, func(context.Context) (struct{}, error) {
			return struct{}{}, player.SwitchAudioDevice(name)
		}, func(m *Model, _ struct{}, err error) tea.Cmd {
			if err != nil {
				_ = m.deviceSwitched(name, err)
				j.fail(ipc.Errorf(ipc.CodeFailed, "switch the audio device: %v", err))
				return nil
			}
			if err := m.deviceSwitched(name, nil); err != nil {
				j.fail(ipc.Errorf(ipc.CodeFailed, "save the audio device: %v", err))
				return nil
			}
			m.succeedWithState(j)
			return nil
		})
	case "theme.list":
		active := m.ThemeName()
		items := []ipc.Choice{{Name: theme.DefaultName, Active: theme.IsDefaultName(active)}}
		for _, entry := range m.themes {
			items = append(items, ipc.Choice{Name: entry.Name, Active: entry.Name == active})
		}
		j.finish(ipc.ChoiceList{Items: items}, nil)
		return nil
	case "theme.set":
		return m.ipcSetTheme(j, p.Name)
	case "visualizer.list":
		var items []ipc.Choice
		if m.vis == nil {
			for _, name := range ui.VisModeNames() {
				items = append(items, ipc.Choice{Name: name})
			}
		} else {
			// A plugin mode can have the name of a built-in mode, so the
			// index marks the active row.
			for i, name := range m.vis.AllModeNames() {
				items = append(items, ipc.Choice{Name: name, Active: i == int(m.vis.Mode)})
			}
		}
		j.finish(ipc.ChoiceList{Items: items}, nil)
		return nil
	case "visualizer.set", "visualizer.next":
		if m.vis == nil {
			j.fail(ipc.Errorf(ipc.CodeUnavailable, "this runtime has no visualizer"))
			return nil
		}
		if method == "visualizer.next" {
			if err := m.cycleVisualizer(); err != nil {
				j.fail(ipc.Errorf(ipc.CodeFailed, "save the visualizer: %v", err))
				return nil
			}
		} else {
			if !m.SetVisualizer(p.Name) {
				j.fail(ipc.Errorf(ipc.CodeNotFound, "no visualizer named %q", p.Name))
				return nil
			}
			if err := m.saveVisualizerChoice(); err != nil {
				j.fail(ipc.Errorf(ipc.CodeFailed, "save the visualizer: %v", err))
				return nil
			}
		}
	case "sleep.set":
		m.setSleep(*p.Minutes, time.Now())
	case "app.quit":
		j.finish(struct{}{}, nil)
		// The short delay lets the server send the response before the
		// program ends and closes the socket.
		return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return playback.QuitMsg{} })
	default:
		j.fail(ipc.Errorf(ipc.CodeUnavailable, "this runtime does not serve %s", method))
		return nil
	}
	m.succeedWithState(j)
	return nil
}

// ipcSetTheme selects a theme by name and saves it. A theme file added after
// the start is found too.
func (m *Model) ipcSetTheme(j ipcJob, name string) tea.Cmd {
	if !m.SetTheme(name) {
		reloaded := theme.LoadAll()
		found := theme.IsDefaultName(name)
		for _, entry := range reloaded {
			found = found || strings.EqualFold(entry.Name, name)
		}
		if !found {
			j.fail(ipc.Errorf(ipc.CodeNotFound, "no theme named %q", name))
			return nil
		}
		m.themes = reloaded
		if !m.SetTheme(name) {
			j.fail(ipc.Errorf(ipc.CodeNotFound, "no theme named %q", name))
			return nil
		}
	}
	saved := m.ThemeName()
	if theme.IsDefaultName(saved) {
		saved = ""
	}
	if err := m.saveConfigString("theme", saved); err != nil {
		j.fail(ipc.Errorf(ipc.CodeFailed, "save the theme: %v", err))
		return nil
	}
	m.succeedWithState(j)
	return nil
}

// saveVisualizerChoice saves the current visualizer, as the picker and the
// v key do.
func (m *Model) saveVisualizerChoice() error {
	return m.saveConfigString("visualizer", m.vis.ModeName())
}

// runtimePlaylist names the list in the queue for the runtime state: the
// loaded local list, or else the provider list of the last IPC load.
func (m *Model) runtimePlaylist() string {
	if m.loadedPlaylist != "" {
		return m.loadedPlaylist
	}
	return m.playlistSource
}

// ipcState publishes the state when it changed and returns it.
func (m *Model) ipcState() ipc.State {
	if state, ok := m.publishIPCState(); ok {
		return state
	}
	return m.ipcStateSnapshot()
}

func (m *Model) ipcStateSnapshot() ipc.State {
	state := ipc.State{
		Player: ipc.PlayerState{State: "stopped"},
		Queue:  ipc.QueueState{Index: -1, Repeat: repeatName(playlist.RepeatOff), Source: m.runtimePlaylist()},
	}
	if m.ipcRuntime != nil {
		state.Revision = m.ipcRuntime.revision
	}
	if m.playlist != nil {
		meta := m.playlist.Meta()
		state.Queue.Revision = meta.Revision
		state.Queue.Index = meta.Index
		state.Queue.Length = meta.Len
		state.Queue.PlayNext = meta.QueueLen
		state.Queue.Shuffle = meta.Shuffled
		state.Queue.Repeat = repeatName(meta.Repeat)
		if track, index := m.playlist.Current(); index >= 0 {
			info := ipcTrack(track, index, m.playlist.QueuePosition(index), m.playlistTrackFavorited(track))
			state.Queue.Current = &info
		}
	}
	state.Settings = m.ipcSettingsState()
	if m.player == nil {
		return state
	}
	switch {
	case m.player.IsPlaying() && !m.player.IsPaused():
		state.Player.State = "playing"
	case m.player.IsPaused():
		state.Player.State = "paused"
	}
	if track, _ := m.currentPlaybackTrack(); track.Path != "" {
		index, playNext := state.Queue.Index, 0
		if m.playlist != nil && index >= 0 {
			playNext = m.playlist.QueuePosition(index)
		}
		info := ipcTrack(track, index, playNext, m.playlistTrackFavorited(track))
		artist, title := m.resolveTrackDisplay(track)
		if title != "" {
			if track.Stream && title != track.Title {
				info.Station = track.Title
			}
			info.Artist, info.Title = artist, title
		}
		if track.Stream {
			info.StreamTitle = m.effectiveStreamTitle()
		}
		state.Track = &info
	}
	position, duration := m.playbackClock()
	state.Player.Position = position.Seconds()
	state.Player.Duration = duration.Seconds()
	state.Player.Seekable = !m.buffering && m.player.Seekable()
	state.Player.Buffering = m.buffering
	state.Player.Detached = m.playbackDetached
	if err := m.player.StreamErr(); err != nil {
		state.Player.StreamError = err.Error()
	}
	return state
}

func (m *Model) ipcSettingsState() ipc.SettingsState {
	settings := ipc.SettingsState{Device: m.audioDevice, Theme: &ipc.Theme{Name: theme.DefaultName}}
	if m.themeIdx >= 0 && m.themeIdx < len(m.themes) {
		entry := m.themes[m.themeIdx]
		settings.Theme = &ipc.Theme{Name: entry.Name, BG: entry.BG, Accent: entry.Accent, FG: entry.FG, BrightFG: entry.BrightFG, Green: entry.Green, Yellow: entry.Yellow, Red: entry.Red}
	}
	if m.vis != nil {
		settings.Visualizer = m.vis.ModeName()
	}
	if !m.listening.sleepUntil.IsZero() {
		settings.SleepUntil = m.listening.sleepUntil.UTC().Format(time.RFC3339)
	}
	settings.EQ.Preset = m.EQPresetName()
	if m.player == nil {
		settings.EQ.Bands = make([]float64, eqBandCount)
		return settings
	}
	settings.Volume = m.player.Volume()
	settings.Muted = m.player.Muted()
	settings.Speed = m.player.Speed()
	settings.Mono = m.player.Mono()
	bands := m.player.EQBands()
	settings.EQ.Bands = append([]float64(nil), bands[:]...)
	return settings
}

func (m *Model) ipcSpectrum() ipc.Spectrum {
	spectrum := ipc.Spectrum{Bands: []float64{}}
	if m.headless {
		// The low-power tick is too slow for a spectrum client, so each
		// call analyzes the audio that plays now.
		m.tickVisualizer(time.Now())
	}
	if m.vis != nil {
		spectrum.Visualizer = m.vis.ModeName()
		spectrum.Bands = append(spectrum.Bands, m.vis.SmoothedBands()...)
	}
	return spectrum
}

func (m *Model) publishIPCRuntimeState() {
	_, _ = m.publishIPCState()
}

// publishIPCState publishes the state when it changed since the last
// publication. The state topic fires on each change, and the player, queue
// and settings topics fire on a change to their part.
func (m *Model) publishIPCState() (ipc.State, bool) {
	if m.ipcRuntime == nil || m.ipcRuntime.broker == nil || m.player == nil || m.playlist == nil {
		return ipc.State{}, false
	}
	fingerprint := m.runtimeFingerprint()
	wasInit := m.ipcRuntime.initialized
	prev := m.ipcRuntime.last
	if wasInit && fingerprint == prev {
		return ipc.State{}, false
	}
	m.ipcRuntime.initialized = true
	m.ipcRuntime.last = fingerprint
	m.ipcRuntime.revision++
	state := m.ipcStateSnapshot()
	payload, err := json.Marshal(state)
	if err != nil {
		return state, true
	}
	broker := m.ipcRuntime.broker
	_ = broker.Publish(ipc.TopicState, payload, true)
	if !wasInit || playbackFingerprintChanged(prev, fingerprint) {
		_ = broker.Publish(ipc.TopicPlayer, payload, true)
	}
	if !wasInit || queueFingerprintChanged(prev, fingerprint) {
		_ = broker.Publish(ipc.TopicQueue, payload, true)
	}
	if !wasInit || settingsFingerprintChanged(prev, fingerprint) {
		_ = broker.Publish(ipc.TopicSettings, payload, true)
	}
	return state, true
}

func playbackFingerprintChanged(a, b ipcRuntimeFingerprint) bool {
	return a.seekRevision != b.seekRevision ||
		a.state != b.state ||
		a.detached != b.detached ||
		a.trackPath != b.trackPath ||
		a.favorite != b.favorite ||
		a.streamTitle != b.streamTitle ||
		a.streamError != b.streamError ||
		a.buffering != b.buffering ||
		a.durationSecs != b.durationSecs ||
		a.seekable != b.seekable
}

func queueFingerprintChanged(a, b ipcRuntimeFingerprint) bool {
	return a.playlist != b.playlist ||
		a.playlistRevision != b.playlistRevision ||
		a.index != b.index ||
		a.total != b.total ||
		a.playNextTotal != b.playNextTotal ||
		a.shuffle != b.shuffle ||
		a.repeat != b.repeat ||
		a.logicalPath != b.logicalPath
}

func settingsFingerprintChanged(a, b ipcRuntimeFingerprint) bool {
	return a.volume != b.volume ||
		a.muted != b.muted ||
		a.mono != b.mono ||
		a.speed != b.speed ||
		a.eq != b.eq ||
		a.eqPreset != b.eqPreset ||
		a.device != b.device ||
		a.visualizer != b.visualizer ||
		a.theme != b.theme ||
		!a.sleepUntil.Equal(b.sleepUntil)
}

func (m *Model) runtimeFingerprint() ipcRuntimeFingerprint {
	meta := m.playlist.Meta()
	fingerprint := ipcRuntimeFingerprint{
		seekRevision:     m.seek.revision,
		playlist:         m.runtimePlaylist(),
		device:           m.audioDevice,
		playlistRevision: meta.Revision,
		index:            meta.Index,
		total:            meta.Len,
		playNextTotal:    meta.QueueLen,
		shuffle:          meta.Shuffled,
		repeat:           repeatName(meta.Repeat),
		logicalPath:      meta.CurrentPath,
		sleepUntil:       m.listening.sleepUntil,
	}
	fingerprint.volume = m.player.Volume()
	fingerprint.muted = m.player.Muted()
	fingerprint.mono = m.player.Mono()
	fingerprint.speed = m.player.Speed()
	fingerprint.eq = m.player.EQBands()
	fingerprint.eqPreset = m.EQPresetName()
	fingerprint.detached = m.playbackDetached
	fingerprint.streamTitle = m.effectiveStreamTitle()
	fingerprint.buffering = m.buffering
	_, duration := m.cachedClock()
	fingerprint.durationSecs = int64(duration / time.Second)
	fingerprint.seekable = m.playerSeekable()
	switch {
	case m.player.IsPlaying() && !m.player.IsPaused():
		fingerprint.state = "playing"
	case m.player.IsPaused():
		fingerprint.state = "paused"
	default:
		fingerprint.state = "stopped"
	}
	if track, _ := m.currentPlaybackTrack(); track.Path != "" {
		fingerprint.trackPath = track.Path
		fingerprint.favorite = m.playlistTrackFavorited(track)
	}
	if m.vis != nil {
		fingerprint.visualizer = m.vis.ModeName()
	}
	fingerprint.theme = m.ThemeName()
	if err := m.playerStreamErr(); err != nil {
		fingerprint.streamError = err.Error()
	}
	return fingerprint
}

// repeatName names a repeat mode as queue.repeat takes it: off, all or one.
func repeatName(mode playlist.RepeatMode) string {
	return strings.ToLower(mode.String())
}

func secondsDuration(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second))
}

// revisionConflict refuses an edit that names a queue revision that is not
// the current one. The data holds the current revision.
func revisionConflict(revision uint64) *ipc.Error {
	failure := ipc.Errorf(ipc.CodeConflict, "the queue changed: its revision is %d", revision)
	failure.Data, _ = json.Marshal(map[string]uint64{"revision": revision})
	return failure
}

// indexError refuses an index that is out of range. The data holds the
// index and the length, so a client can name the position in its own terms.
func indexError(index, length int, what string) *ipc.Error {
	failure := ipc.Errorf(ipc.CodeInvalidParams, "index %d is out of range: %s has %d entries", index, what, length)
	failure.Data, _ = json.Marshal(map[string]int{"index": index, "length": length})
	return failure
}

// queueEditError returns the protocol error for a refused queue edit. A bad
// index is invalid_params. A move under shuffle, a track from a directory
// source and a list that still loads are a conflict. A failed save is
// failed.
func queueEditError(err error) *ipc.Error {
	switch {
	case errors.Is(err, errQueueIndex):
		return ipc.Errorf(ipc.CodeInvalidParams, "%v", err)
	case errors.Is(err, errQueueShuffled), errors.Is(err, errQueueDirTrack), errors.Is(err, errQueuePaging):
		return ipc.Errorf(ipc.CodeConflict, "%v", err)
	}
	return ipc.Errorf(ipc.CodeFailed, "%v", err)
}
