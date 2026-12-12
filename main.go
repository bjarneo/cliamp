package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/appmeta"
	"github.com/bjarneo/cliamp/internal/embyapi"
	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/internal/resume"
	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/mediactl"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/resolve"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
	"github.com/bjarneo/cliamp/ui/model"
)

// version is set at build time via -ldflags "-X main.version=vX.Y.Z".
var version string

// buildVersion returns version when -ldflags set it. go install and go
// build set none, so it falls back to the module version that go records,
// and then to "dev". The result is never empty, so --version always works.
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

const (
	defaultUIFPS  = 20
	lowPowerUIFPS = 5
)

// checkTerminalOutput rejects a TUI that would render escape sequences to a
// non-terminal stdout. Headless mode intentionally has no terminal output.
func checkTerminalOutput(headless bool, stdout *os.File) error {
	if !headless && !term.IsTerminal(stdout.Fd()) {
		return errors.New("cliamp: stdout is not a terminal")
	}
	return nil
}

func run(overrides config.Overrides, positional []string, headless bool) error {
	if err := checkTerminalOutput(headless, os.Stdout); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	overrides.Apply(&cfg)

	// Point every yt-dlp invocation at the configured binary before providers
	// or the player resolve anything.
	ytdlbin.Configure(cfg.YtdlpPath)

	closeLog, appliedLevel, logErr := initLogging(cfg.LogLevel)
	defer closeLog()
	if logErr != nil {
		fmt.Fprintf(os.Stderr, "logging: %v (continuing without file log)\n", logErr)
		applog.Status("logging: %v", logErr)
	} else {
		applog.Info("cliamp starting (version=%s level=%s)", appmeta.Version(), appliedLevel)
	}
	if headless {
		if err := checkNotRunning(); err != nil {
			return err
		}
	}

	pluginBroker := ipc.NewBroker()
	defer pluginBroker.Close()
	pluginMgr, pluginErr := plugin.New(cfg.Plugins, pluginBroker, model.ReservedKeys())
	if pluginErr != nil {
		fmt.Fprintf(os.Stderr, "Wasm plugins: %v\n", pluginErr)
	}
	defer pluginMgr.Close()
	providers := buildProviders(cfg, !headless && isCharDevice(os.Stdin))
	providers.addPlugins(pluginMgr)
	defer providers.Close()

	positional, err = searchArgs(positional)
	if err != nil {
		return err
	}
	// The first launch with nothing to play or open plays welcome_track, as
	// if it were the argument and auto_play were on.
	configDir, _ := appdir.Dir()
	welcome := false
	if !headless && len(positional) == 0 && cfg.Playlist == "" && overrides.Provider == nil &&
		cfg.WelcomeTrack != "" && configDir != "" {
		if tried, due := welcomeDue(configDir); due {
			// Counted before it plays, so a track that never starts gives up.
			if err := markWelcomeTried(configDir, tried+1); err != nil {
				applog.Warn("welcome_track: %v", err)
			} else {
				welcome = true
				positional = []string{welcomeArg(cfg.WelcomeTrack, configDir)}
			}
		}
	}
	if cfg.YouTubeMusic.ExpandPlaylist != nil {
		resolve.ExpandYTPlaylist = *cfg.YouTubeMusic.ExpandPlaylist
	}
	resolved, err := resolve.Args(positional)
	if welcome && (err != nil || len(resolved.Tracks) != 1 || resolved.Tracks[0].Path != positional[0]) {
		// A welcome track that cannot be read must not stop cliamp opening. A
		// directory or playlist resolves to tracks of other names, and a feed
		// resolves only after launch.
		if err == nil {
			err = errors.New("not one audio file or direct audio URL")
		}
		applog.Warn("welcome_track %q: %v", cfg.WelcomeTrack, err)
		welcome, positional = false, nil
		resolved, err = resolve.Result{}, nil
	}
	if err != nil {
		return err
	}
	welcomePath := ""
	if welcome {
		welcomePath = resolved.Tracks[0].Path
	}

	defaultProvider := cfg.Provider
	if defaultProvider == "" {
		defaultProvider = "cliamp"
	}
	defaultRadio := len(positional) == 0 && defaultProvider == "radio"
	// The cliamp radio view waits for the listener to pick a channel. Headless
	// mode has no view, and auto-play expects sound without a keypress, so
	// both start with the live channel streams instead.
	liveChannels := defaultRadio ||
		(len(positional) == 0 && defaultProvider == "cliamp" && (headless || cfg.AutoPlay))
	resumeState := resume.Load()

	pl := playlist.New()
	if cfg.Playlist != "" && providers.local != nil {
		tracks, err := providers.local.Tracks(cfg.Playlist)
		if err != nil {
			return fmt.Errorf("playlist %q: %w", cfg.Playlist, err)
		}
		pl.Add(tracks...)
	} else if liveChannels {
		// The channel list lives in the M3U the radio provider already serves,
		// so resolve that instead of restating it here: the startup playlist
		// then matches what browsing "cliamp radio" shows -- same channels,
		// same order, same titles -- and a new channel needs no code change.
		// It goes through the normal pending path, so the fetch happens in the
		// background rather than delaying launch.
		resolved.Pending = append(resolved.Pending, radio.BuiltinURL)
	}
	pl.Add(resolved.Tracks...)

	resumeServer := providers.resumeServer(defaultProvider)
	restoredContext := false
	restoredIndex := 0
	restoredResumePath := ""
	if !headless && resumeServer != nil && cfg.Playlist == "" && len(positional) == 0 && len(resolved.Pending) == 0 && pl.Len() == 0 {
		if tracks, index, activePath, ok := restoreServerContext(resumeState, resumeServer); ok {
			pl.Add(tracks...)
			restoredContext = true
			restoredIndex = index
			restoredResumePath = activePath
		}
	}

	p, closePlayer, err := newPlayer(cfg)
	if err != nil {
		return err
	}
	defer closePlayer()
	providers.registerPlayerHooks(p)
	pluginMgr.RegisterResolvers(p)
	cfg.ApplyPlayer(p)
	cfg.ApplyPlaylist(pl)

	var themes []theme.Theme
	if !headless {
		themes = theme.LoadAll()
	}
	m := model.New(p, pl, providers.entries, defaultProvider, providers.localPlaylists(), providers.favorites, providers.history, themes, pluginMgr, config.SaveFunc{})
	panes := ui.NewPaneSet()
	m.SetPaneSet(panes)
	if pluginMgr != nil {
		pluginMgr.SetLayoutProvider(panes)
	}
	m.SetRadioFavorites(providers.radioFavorites)
	if resumeServer != nil {
		m.SetResumeSaver(serverResumeSaver(resumeServer, welcomePath))
	}
	if restoredContext {
		m.SetInitialTrack(restoredIndex)
	}
	m.SetIPCBroker(pluginBroker)
	if pluginMgr != nil {
		pluginMgr.SetStateProvider(pluginStateProvider(p, m.PluginStateLoader()))
		if names := pluginMgr.Visualizers(); len(names) > 0 {
			m.RegisterPluginVisualizers(names, pluginMgr)
		}
	}
	m.SetPendingURLs(resolved.Pending)
	if cfg.Playlist != "" && len(resolved.Tracks) == 0 && len(resolved.Pending) == 0 {
		m.SetLoadedPlaylist(cfg.Playlist)
	}
	if !headless && len(resolved.Tracks) == 0 && len(resolved.Pending) == 0 && pl.Len() == 0 {
		m.StartInProvider()
	}
	if (cfg.AutoPlay || welcome) && !restoredContext {
		m.SetAutoPlay(true)
	}
	if welcome {
		// The greeting plays on the normal start view, not the queue, and it
		// plays once: the model stops at its end instead of following repeat.
		m.StartInProvider()
		m.SetWelcomeTrack(welcomePath)
		m.SetOnTrackStart(watchWelcome(configDir, resolved.Tracks))
	}
	configureModel(&m, cfg, headless)

	if resumeState.Path != "" && resumeState.PositionSec > 0 {
		// Jellyfin and Emby resume the restored context above. Mixcloud is also commonly
		// opened from its provider browser rather than a positional URL; preserve
		// cliamp's existing positional-file behavior for other providers.
		switch {
		case restoredResumePath != "":
			m.SetResume(restoredResumePath, resumeState.PositionSec)
		case playlist.IsMixcloudURL(resumeState.Path) || (!defaultRadio && !welcome && len(positional) > 0):
			m.SetResume(resumeState.Path, resumeState.PositionSec)
		}
	}

	prog := tea.NewProgram(m, programOptions(headless, cfg.LowPower)...)

	stopIPC, err := startIPC(prog.Send, pluginBroker, pluginMgr, headless)
	if err != nil {
		return err
	}
	defer stopIPC()

	stopSignals := quitOnSignals(prog.Send)
	defer stopSignals()
	defer providers.observeAuthURLs(prog.Send)()

	svc, svcErr := wireMediaCtl(prog)
	if svcErr != nil {
		applog.Warn("media control (MPRIS/NowPlaying) unavailable: %v", svcErr)
	} else if svc != nil {
		defer svc.Close()
	}

	if pluginMgr != nil {
		pluginSend, stopPluginSend := newOrderedSender(prog.Send)
		defer stopPluginSend()
		pluginMgr.SetControlProvider(pluginControlProvider(pluginSend))
		pluginMgr.SetUIProvider(pluginUIProvider(pluginSend, headless))
	}

	if headless {
		fmt.Fprintf(os.Stderr, "cliamp: running headless (socket: %s)\n", ipc.DefaultSocketPath())
		applog.Info("running headless")
	}

	finalModel, err := mediactl.Run(prog, svc)
	stopIPC()
	if err != nil {
		return err
	}
	saveOnExit(finalModel, headless, resumeServer, welcomePath)
	if fm, ok := finalModel.(model.Model); ok {
		fm.WaitReports(reportsExitWait)
	}
	return nil
}

// reportsExitWait bounds the wait at exit for the playback reports that the
// Model queued, such as the scrobble of the track that played at quit.
const reportsExitWait = 3 * time.Second

// checkNotRunning returns an error when another instance serves the socket.
// Headless mode calls it before it builds the providers, opens the audio
// device or loads the plugins. The app.quit hooks of the plugins could
// otherwise change the files of the running instance. startIPC still
// catches an instance that starts after the check.
func checkNotRunning() error {
	socket := ipc.DefaultSocketPath()
	running, err := ipc.Listening(socket)
	if err != nil {
		return err
	}
	if running {
		return fmt.Errorf("cliamp is already running (socket %s)", socket)
	}
	return nil
}

// searchArgs turns cliamp search and cliamp search-sc into one argument that
// plays the first match on YouTube or SoundCloud. It returns other arguments
// as they are.
func searchArgs(positional []string) ([]string, error) {
	if len(positional) == 0 || (positional[0] != "search" && positional[0] != "search-sc") {
		return positional, nil
	}
	query := strings.TrimSpace(strings.Join(positional[1:], " "))
	if query == "" {
		return nil, fmt.Errorf("%[1]s requires a query string. Try cliamp %[1]s \"night drive\"", positional[0])
	}
	prefix := "ytsearch1:"
	if positional[0] == "search-sc" {
		prefix = "scsearch1:"
	}
	return []string{prefix + query}, nil
}

// newPlayer opens the audio output that cfg selects. closePlayer releases
// the player and then the audio device.
func newPlayer(cfg config.Config) (p *player.Player, closePlayer func(), err error) {
	releaseDevice := func() {}
	if cfg.AudioDevice != "" {
		releaseDevice = player.PrepareAudioDevice(cfg.AudioDevice)
	}

	sampleRate := cfg.SampleRate
	if sampleRate == 0 {
		if detected := player.DeviceSampleRate(); detected > 0 {
			sampleRate = detected
		} else {
			sampleRate = 44100
		}
	}

	p, err = player.New(player.Quality{
		SampleRate:      sampleRate,
		BufferMs:        cfg.BufferMs,
		ResampleQuality: cfg.ResampleQuality,
		BitDepth:        cfg.BitDepth,
	})
	if err != nil {
		releaseDevice()
		return nil, nil, fmt.Errorf("player: %w", err)
	}
	return p, func() {
		p.Close()
		releaseDevice()
	}, nil
}

// configureModel applies the settings of cfg to m. Headless mode has no
// screen, so the view settings do not apply there.
func configureModel(m *model.Model, cfg config.Config, headless bool) {
	m.SetCustomEQBands(cfg.EQ)
	m.SetPadding(cfg.PaddingH, cfg.PaddingV)
	m.SetVisVolumeLinked(cfg.VisVolumeLinked)
	m.SetSeekStepLarge(cfg.SeekStepLargeDuration())
	m.SetLyricsOffset(cfg.LyricsOffsetMs)
	m.SetInitialDirectory(cfg.InitialDirectory)
	m.SetDownloadsDirectory(cfg.Downloads.Directory)
	if cfg.EQPreset != "" && cfg.EQPreset != "Custom" {
		m.SetEQPreset(cfg.EQPreset, nil)
	}
	if cfg.Theme != "" {
		m.SetTheme(cfg.Theme)
	}
	if headless {
		// The default visualizer stays, because it serves spectrum.get.
		m.SetHeadless(true)
		return
	}
	m.SetVisRows(cfg.VisRows)
	if cfg.Visualizer != "" {
		m.SetVisualizer(cfg.Visualizer)
	}
	if cfg.LowPower {
		m.SetLowPower(true)
	}
	if cfg.Simplified {
		m.SetSimplified(true)
	}
	if cfg.HideHelpBar {
		m.SetHideHelpBar(true)
	}
	if cfg.HideSettingsPane {
		m.SetHideSettingsPane(true)
	}
	if cfg.KeepSearchOpen {
		m.SetKeepSearchOpen(true)
	}
	if cfg.ShowMetadata {
		m.SetShowMetadata(true)
	}
	if cfg.Expanded {
		m.SetExpanded(true)
	}
}

// startIPC serves the socket and sends its requests to the program through
// send. Headless mode is controlled only through the socket, so there a
// failure is an error. The TUI reports the failure and runs without the
// socket.
func startIPC(send func(tea.Msg), broker *ipc.Broker, plugins *plugin.Manager, headless bool) (stop func(), err error) {
	// Program.Send may wait for the update loop, so the requests go through
	// an ordered queue and the socket can acknowledge a job at once.
	queue, stopQueue := newOrderedTrySender(send)
	jobs := ipc.NewJobStore()
	srv, err := ipc.NewServerWithOptions(
		ipc.DefaultSocketPath(),
		ipc.WithBroker(broker),
		ipc.WithJobStore(jobs),
		ipc.WithV2Dispatcher(newV2DispatcherWithSend(queue, jobs, plugins)),
		ipc.WithOperationRegistry(v2Operations(headless, plugins != nil)),
	)
	if err != nil {
		stopQueue()
		// The errors of the ipc package already start with "ipc: ".
		if headless {
			return nil, err
		}
		fmt.Fprintln(os.Stderr, err)
		return func() {}, nil
	}
	go publishV2JobEvents(srv.Done(), srv.JobStore(), broker)
	return sync.OnceFunc(func() {
		_ = srv.Close()
		stopQueue()
	}), nil
}

// saveOnExit keeps the theme and the resume position of the final Model.
// When a Jellyfin or Emby server is the default provider, it also keeps the
// list that the track played from.
func saveOnExit(final tea.Model, headless bool, resumeServer *embyapi.Provider, welcomePath string) {
	fm, ok := final.(model.Model)
	if !ok {
		return
	}
	// Headless mode has no theme keys, so it keeps the saved theme.
	if !headless {
		themeName := fm.ThemeName()
		if theme.IsDefaultName(themeName) {
			themeName = ""
		}
		_ = config.SaveString("theme", themeName)
	}

	path, secs, playlistName := fm.ResumeState()
	saveExitResume(path, secs, playlistName, fm.ResumeContext, resumeServer, welcomePath)
}

// saveExitResume saves the track and the position of the exit. When
// resumeServer is set and path is a Jellyfin or Emby stream, it also saves
// the list that resumeContext returns. A track with no position saves
// nothing.
func saveExitResume(path string, secs int, playlistName string, resumeContext func() ([]playlist.Track, int), resumeServer *embyapi.Provider, welcomePath string) {
	// Quitting during the welcome track keeps the session saved before it.
	if path == "" || secs <= 0 || path == welcomePath {
		return
	}
	if resumeServer != nil && embyapi.IsStreamURL(path) {
		tracks, index := resumeContext()
		resume.SaveState(resume.State{
			Path: path, PositionSec: secs, Playlist: playlistName,
			Context: tracks, ContextIndex: index,
		})
		return
	}
	resume.Save(path, secs, playlistName)
}

// programOptions returns the Bubbletea options of the TUI, or of headless
// mode. run handles the signals itself in both modes, see quitOnSignals.
func programOptions(headless, lowPower bool) []tea.ProgramOption {
	switch {
	case headless:
		return headlessProgramOptions()
	case lowPower:
		return []tea.ProgramOption{tea.WithFPS(lowPowerUIFPS), tea.WithoutSignalHandler()}
	}
	return []tea.ProgramOption{tea.WithFPS(defaultUIFPS), tea.WithoutSignalHandler()}
}

// headlessProgramOptions build a program with no terminal: no renderer, no
// input and no output. The frame ticker runs at its lowest rate.
func headlessProgramOptions() []tea.ProgramOption {
	return []tea.ProgramOption{
		tea.WithoutRenderer(),
		tea.WithInput(nil),
		tea.WithOutput(io.Discard),
		tea.WithFPS(1),
		tea.WithoutSignalHandler(),
	}
}

// quitOnSignals sends SIGINT, SIGTERM and SIGHUP to quitOnSignal until stop
// is called.
func quitOnSignals(send func(tea.Msg)) (stop func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go quitOnSignal(signals, send)
	return func() {
		signal.Stop(signals)
		close(signals)
	}
}

// quitOnSignal asks the Model to quit on the first SIGINT, SIGTERM or
// SIGHUP, so it saves the resume position as the q key does. A closed
// terminal sends SIGHUP. The signal handler of Bubbletea ends the program
// with no Update, and on SIGINT it also returns an error. After the first
// signal the default action is back, so a second signal ends a program that
// does not quit.
func quitOnSignal(signals chan os.Signal, send func(tea.Msg)) {
	if _, ok := <-signals; ok {
		signal.Stop(signals)
		send(playback.QuitMsg{})
	}
}

// v2Operations returns the V2 operations that this runtime serves. Headless
// mode has no theme or visualizer to change. The plugin operations need the
// plugin manager.
func v2Operations(headless, plugins bool) *ipc.OperationRegistry {
	operations := ipc.DefaultOperationRegistry()
	if headless {
		operations.Unregister("theme", "vis")
	}
	if !plugins {
		operations.Unregister("plugin.call", "plugin.commands", "plugin.reload")
	}
	return operations
}

// v2ReplyTimeout bounds the wait for the Model to answer state.get and
// spectrum.get.
var v2ReplyTimeout = 3 * time.Second

// newV2Dispatcher answers the V2 requests of the TUI and of headless mode.
// send delivers a request to the Model. It must return at once and keep the
// order of the requests, as the queue of newOrderedSender does, so a job is
// acknowledged before the Model reads it and jobs run in the order they came
// in. The plugin jobs run against plugins.
func newV2Dispatcher(send func(tea.Msg), jobs *ipc.JobStore, plugins *plugin.Manager) ipc.V2Dispatcher {
	return newV2DispatcherWithSend(func(msg tea.Msg) bool {
		send(msg)
		return true
	}, jobs, plugins)
}

func newV2DispatcherWithSend(trySend func(tea.Msg) bool, jobs *ipc.JobStore, plugins *plugin.Manager) ipc.V2Dispatcher {
	return ipc.V2DispatcherFunc(func(ctx context.Context, request ipc.V2Request) (ipc.V2Result, *ipc.V2Error) {
		switch request.Method {
		case "state.get", "spectrum.get":
			reply := make(chan model.V2RequestResult, 1)
			if !trySend(model.V2RequestMsg{Request: request, Reply: reply}) {
				return ipc.V2Result{}, &ipc.V2Error{Code: ipc.V2ErrorCodeUnavailable, Message: ipc.V2MessageUnavailable}
			}
			select {
			case result := <-reply:
				return result.Result, result.Error
			case <-ctx.Done():
				return ipc.V2Result{}, &ipc.V2Error{Code: ipc.V2ErrorCodeCanceled, Message: ipc.V2MessageCanceled}
			case <-time.After(v2ReplyTimeout):
				return ipc.V2Result{}, &ipc.V2Error{Code: ipc.V2ErrorCodeUnavailable, Message: ipc.V2MessageUnavailable}
			}
		}

		job, err := jobs.CreateWithContext(ctx, request.Operation)
		if err != nil {
			return ipc.V2Result{}, &ipc.V2Error{Code: ipc.V2ErrorCodeConflict, Message: ipc.V2MessageConflict}
		}
		if request.Operation == "plugin.call" || request.Operation == "plugin.commands" || request.Operation == "plugin.reload" {
			go runV2PluginJob(jobs, job.ID, request, plugins)
			return ipc.V2Result{Job: &job}, nil
		}
		if !trySend(model.V2RequestMsg{Request: request, Jobs: jobs, JobID: job.ID}) {
			_ = jobs.Cancel(job.ID)
			return ipc.V2Result{}, &ipc.V2Error{Code: ipc.V2ErrorCodeUnavailable, Message: ipc.V2MessageUnavailable}
		}
		return ipc.V2Result{Job: &job}, nil
	})
}

func runV2PluginJob(jobs *ipc.JobStore, jobID string, request ipc.V2Request, plugins *plugin.Manager) {
	ctx, err := jobs.Start(jobID)
	if err != nil || ctx.Err() != nil {
		return
	}
	if plugins == nil {
		_ = jobs.Fail(jobID, ipc.V2Error{Code: ipc.V2ErrorCodeUnavailable, Message: ipc.V2MessageUnavailable})
		return
	}
	if request.Operation == "plugin.commands" {
		data, err := json.Marshal(ipc.Response{OK: true, Items: plugins.CommandList()})
		if err != nil {
			_ = jobs.Fail(jobID, ipc.V2Error{Code: ipc.V2ErrorCodeInternal, Message: ipc.V2MessageInternal})
			return
		}
		_ = jobs.Succeed(jobID, data)
		return
	}

	var params ipc.Request
	if request.Operation == "plugin.reload" {
		if len(request.Params) > 0 && json.Unmarshal(request.Params, &params) != nil {
			_ = jobs.Fail(jobID, ipc.V2Error{Code: ipc.V2ErrorCodeInvalidParams, Message: ipc.V2MessageInvalidParams})
			return
		}
		if err := plugins.Reload(ctx, params.Name); err != nil {
			_ = jobs.Fail(jobID, ipc.V2Error{Code: ipc.V2ErrorCodeInternal, Message: ipc.V2MessageInternal, Detail: err.Error()})
			return
		}
		_ = jobs.Succeed(jobID, json.RawMessage(`{"ok":true}`))
		return
	}
	if err := json.Unmarshal(request.Params, &params); err != nil || params.Name == "" || params.Sub == "" {
		_ = jobs.Fail(jobID, ipc.V2Error{Code: ipc.V2ErrorCodeInvalidParams, Message: ipc.V2MessageInvalidParams})
		return
	}
	output, err := plugins.EmitCommand(ctx, params.Name, params.Sub, params.Args)
	if err != nil {
		_ = jobs.Fail(jobID, ipc.V2Error{Code: ipc.V2ErrorCodeInternal, Message: ipc.V2MessageInternal, Detail: err.Error()})
		return
	}
	data, err := json.Marshal(ipc.Response{OK: true, Output: output})
	if err != nil {
		_ = jobs.Fail(jobID, ipc.V2Error{Code: ipc.V2ErrorCodeInternal, Message: ipc.V2MessageInternal})
		return
	}
	_ = jobs.Succeed(jobID, data)
}

func publishV2JobEvents(done <-chan struct{}, jobs *ipc.JobStore, broker *ipc.Broker) {
	for {
		select {
		case <-done:
			return
		case event := <-jobs.Events():
			data, err := json.Marshal(event)
			if err == nil {
				_ = broker.Publish("runtime.job", data, false)
			}
		}
	}
}

// initLogging always returns a non-nil close func so the caller can defer
// it unconditionally, plus the applied level as a string for diagnostics.
// Errors come back as the third return value; the close func is a no-op
// and the level string is empty in that case.
func initLogging(levelStr string) (func() error, string, error) {
	noop := func() error { return nil }
	level, err := applog.ParseLevel(levelStr)
	if err != nil {
		return noop, "", err
	}
	dir, err := appdir.Dir()
	if err != nil {
		return noop, "", fmt.Errorf("resolve config dir: %w", err)
	}
	closeFn, err := applog.Init(filepath.Join(dir, "cliamp.log"), level)
	if err != nil {
		return noop, "", err
	}
	return closeFn, level.String(), nil
}

func wireMediaCtl(prog *tea.Program) (*mediactl.Service, error) {
	svc, err := mediactl.New(prog.Send)
	if err != nil || svc == nil {
		return svc, err
	}
	go prog.Send(model.AttachNotifier(svc))
	return svc, nil
}

func main() {
	appmeta.SetVersion(buildVersion())
	app := buildApp()
	if err := app.Run(context.Background(), os.Args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
