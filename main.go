package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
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
	"github.com/bjarneo/cliamp/external/spotify"
	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/appmeta"
	"github.com/bjarneo/cliamp/internal/embyapi"
	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/internal/playback"
	"github.com/bjarneo/cliamp/internal/resume"
	"github.com/bjarneo/cliamp/internal/termtext"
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

// commitVersion matches the time and the commit in the module version that go
// gives a commit without a tag, such as v1.63.3-0.20261220192331-a10f10f5f082.
var commitVersion = regexp.MustCompile(`[-.]([0-9]{14}-[0-9a-f]{12})(\+dirty)?$`)

// buildVersion returns version when -ldflags set it. go install and go
// build set none, so it falls back to the module version that go records.
// The result is never empty, so --version always works.
func buildVersion() string {
	if version != "" {
		return version
	}
	info, _ := debug.ReadBuildInfo()
	return sourceVersion(info)
}

// sourceVersion returns the version of a build without -ldflags. The module
// path has no major version suffix, so go counts a commit from the last v1
// tag. The version of such a build is dev, the time and the commit.
func sourceVersion(info *debug.BuildInfo) string {
	if info == nil || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}
	if commit := commitVersion.FindStringSubmatch(info.Main.Version); commit != nil {
		return "dev-" + commit[1] + strings.Replace(commit[2], "+", "-", 1)
	}
	return info.Main.Version
}

const (
	defaultUIFPS  = 20
	lowPowerUIFPS = 5
)

// checkTerminal rejects a full-screen program that would render escape
// sequences to a non-terminal stdout, or that has no terminal for its keys.
// Bubbletea reads the keys from the terminal of the process when stdin is not a
// terminal. Headless mode intentionally has no terminal.
func checkTerminal(headless bool, stdout *os.File) error {
	if headless {
		return nil
	}
	if !term.IsTerminal(stdout.Fd()) {
		return errors.New("cliamp: stdout is not a terminal")
	}
	if stdinIsTerminal() {
		return nil
	}
	in, out, err := tea.OpenTTY()
	if err != nil {
		return errors.New("cliamp: stdin is not a terminal")
	}
	in.Close()
	out.Close()
	return nil
}

// noticeWhenSlow prints a line to stderr when what takes longer than 1 second
// to load. The terminal shows nothing else before the TUI starts. The caller
// runs stop after the load.
func noticeWhenSlow(what string) (stop func()) {
	printed := make(chan struct{})
	timer := time.AfterFunc(time.Second, func() {
		defer close(printed)
		fmt.Fprintf(os.Stderr, "cliamp: loading %s\n", termtext.Clean(what))
	})
	return func() {
		if !timer.Stop() {
			<-printed // so that no line reaches the screen of the TUI
		}
	}
}

// reportSkipped says why an argument or a folder in it gave no track. The TUI
// shows the first reason, and headless mode prints it. The log names them all.
func reportSkipped(skipped []string, headless bool) {
	if len(skipped) == 0 {
		return
	}
	notice := termtext.Clean(skipped[0])
	if more := len(skipped) - 1; more > 0 {
		notice += fmt.Sprintf(". cliamp.log names %d more", more)
	}
	if headless {
		fmt.Fprintf(os.Stderr, "cliamp: %s\n", notice)
		return
	}
	applog.Status("%s", notice)
}

// logIgnored writes each line of config.toml that cliamp does not use to the
// log. It returns the notice for the user. Headless mode has no status line, so
// it prints the notice.
func logIgnored(cfg config.Config, headless bool) (notice string) {
	for _, line := range cfg.Ignored {
		applog.Warn("%s", line)
	}
	notice = cfg.IgnoredNotice()
	if headless && notice != "" {
		fmt.Fprintf(os.Stderr, "cliamp: %s\n", notice)
	}
	return notice
}

func run(overrides config.Overrides, positional []string, headless bool) (err error) {
	cfg, loadErr := config.Load()
	overrides.Apply(&cfg)

	// Point every yt-dlp invocation at the configured binary before providers
	// or the player resolve anything.
	ytdlbin.Configure(cfg.YtdlpPath)

	closeLog, appliedLevel, logErr := initLogging(cfg.LogLevel)
	defer closeLog()
	applog.Info("cliamp starting (version=%s level=%s)", appmeta.Version(), appliedLevel)
	// A start from cron or a hotkey shows no error, so the log names it too.
	defer func() {
		if err != nil {
			applog.Error("cliamp ended with an error: %v", err)
		}
	}()
	if err := checkTerminal(headless, os.Stdout); err != nil {
		return err
	}
	if loadErr != nil {
		return fmt.Errorf("config: %w", loadErr)
	}
	if logErr != nil {
		fmt.Fprintf(os.Stderr, "logging: %v (continuing without file log)\n", logErr)
		applog.Status("logging: %v", logErr)
	}
	configNotice := logIgnored(cfg, headless)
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
	if v := overrides.Visualizer; v != nil {
		if err := checkVisualizer(*v, pluginMgr.Visualizers()); err != nil {
			return err
		}
	}
	providers := buildProviders(cfg)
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
	if cfg.ExpandPlaylist != nil {
		resolve.ExpandYTPlaylist = *cfg.ExpandPlaylist
	}
	loading := fmt.Sprintf("%d arguments", len(positional))
	if len(positional) == 1 {
		loading = playlist.WithoutLogin(positional[0])
	}
	stopNotice := noticeWhenSlow(loading)
	resolved, err := resolve.Args(positional)
	stopNotice()
	if welcome && (err != nil || !welcomeResolved(resolved.Tracks, positional[0])) {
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
	reportSkipped(resolved.Skipped, headless)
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
		stopNotice := noticeWhenSlow("playlist " + cfg.Playlist)
		tracks, err := providers.local.Tracks(cfg.Playlist)
		stopNotice()
		if err != nil {
			return fmt.Errorf("--playlist: %w", err)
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
	p.SetReplayGain(cfg.ReplayGain, cfg.ReplayGainPreamp)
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
	m.SetExitSaver(func(m model.Model) { saveOnExit(m, resumeServer, welcomePath) })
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
	// The reason why an argument gave no track answers the command that the
	// user typed, so it keeps the status line.
	if configNotice != "" && !headless && len(resolved.Skipped) == 0 {
		m.WarnAtStart(configNotice)
	}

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

	// The socket and the plugin bridge share one registry, so a plugin
	// reaches the same methods as a socket client.
	methods := ipcMethods(headless, pluginMgr != nil)
	stopIPC, err := startIPC(prog.Send, pluginBroker, pluginMgr, methods, headless)
	if err != nil {
		return err
	}
	defer stopIPC()

	stopSignals := quitOnSignals(prog.Send, headless)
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
		pluginMgr.SetControlProvider(pluginControlProvider(pluginSend, methods, m.PluginStateLoader()))
		pluginMgr.SetUIProvider(pluginUIProvider(pluginSend, headless))
	}

	if headless {
		fmt.Fprintf(os.Stderr, "cliamp: running headless (socket: %s)\n", ipc.DefaultSocketPath())
		applog.Info("running headless")
	}

	finalModel, err := runProgram(prog, svc)
	stopIPC()
	if fm, ok := finalModel.(model.Model); ok {
		fm.StopSaves(savesExitWait)
		fm.WaitReports(reportsExitWait)
	}
	return err
}

// runProgram runs prog until it ends. A closed terminal can end the program
// with a read error before SIGHUP asks the Model to quit. The Model then
// quits here, so it still saves the resume position. After a panic the state
// of the Model is not known, so it gets no message.
func runProgram(prog *tea.Program, svc *mediactl.Service) (tea.Model, error) {
	final, err := mediactl.Run(prog, svc)
	if err != nil && !errors.Is(err, tea.ErrProgramPanic) {
		final, _ = final.Update(playback.QuitMsg{})
	}
	return final, err
}

// reportsExitWait bounds the wait at exit for the playback reports that the
// Model queued, such as the scrobble of the track that played at quit.
const reportsExitWait = 3 * time.Second

// savesExitWait bounds the wait at exit for the saves that StopSaves cancels.
// A child process of yt-dlp can keep a canceled download open for 3 seconds.
const savesExitWait = 5 * time.Second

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
// loads the first match on YouTube or SoundCloud. It returns other arguments
// as they are.
func searchArgs(positional []string) ([]string, error) {
	if len(positional) == 0 || (positional[0] != "search" && positional[0] != "search-sc") {
		return positional, nil
	}
	query := strings.TrimSpace(strings.Join(positional[1:], " "))
	if query == "" {
		return nil, usageErrorf("%[1]s requires a query string. Try cliamp %[1]s \"night drive\"", positional[0])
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
	m.RestoreEQ(cfg.EQPreset, cfg.EQ)
	m.SetPadding(cfg.PaddingH, cfg.PaddingV)
	m.SetVisVolumeLinked(cfg.VisVolumeLinked)
	m.SetSeekStepLarge(cfg.SeekStepLargeDuration())
	m.SetLyricsOffset(cfg.LyricsOffsetMs)
	m.SetInitialDirectory(cfg.InitialDirectory)
	m.SetDownloadsDirectory(cfg.Downloads.Directory)
	m.SetAudioDevice(cfg.AudioDevice)
	// Headless mode loads no themes, so it cannot check the name.
	if cfg.Theme != "" && !m.SetTheme(cfg.Theme) && !headless {
		applog.UserWarn("no theme named %q. Run cliamp theme list for the themes", cfg.Theme)
	}
	if headless {
		// The default visualizer stays, because it serves spectrum.get.
		m.SetHeadless(true)
		return
	}
	m.SetVisRows(cfg.VisRows)
	if cfg.Visualizer != "" && !m.SetVisualizer(cfg.Visualizer) {
		applog.UserWarn("no visualizer named %q. Run cliamp vis list for the visualizers", cfg.Visualizer)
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
	m.SetAlbumHeaders(cfg.AlbumHeaders)
}

// startIPC serves the methods of the socket and sends their calls to the
// program through send. Headless mode is controlled only through the
// socket, so there a failure is an error. The TUI reports the failure and
// runs without the socket.
func startIPC(send func(tea.Msg), broker *ipc.Broker, plugins *plugin.Manager, methods *ipc.Registry, headless bool) (stop func(), err error) {
	// Program.Send may wait for the update loop, so the calls go through an
	// ordered queue and the socket never waits for the Model.
	queue, stopQueue := newOrderedTrySender(send)
	mode := "tui"
	if headless {
		mode = "headless"
	}
	srv, err := ipc.NewServer(
		ipc.DefaultSocketPath(),
		ipc.WithBroker(broker),
		ipc.WithDispatcher(newIPCDispatcher(queue, plugins)),
		ipc.WithRegistry(methods),
		ipc.WithServerInfo(ipc.ServerInfo{Version: appmeta.Version(), Mode: mode}),
	)
	if err != nil {
		stopQueue()
		// The errors of the ipc package already start with "ipc: ".
		if headless {
			return nil, err
		}
		// The TUI hides stderr until it quits, so the footer and the log name
		// the reason too.
		fmt.Fprintln(os.Stderr, err)
		applog.UserWarn("remote control (IPC) unavailable: %v", err)
		return func() {}, nil
	}
	go publishJobEvents(srv.Done(), srv.JobStore(), broker)
	return sync.OnceFunc(func() {
		_ = srv.Close()
		stopQueue()
	}), nil
}

// saveOnExit keeps the resume position of a Model that quits. When a Jellyfin
// or Emby server is the default provider, it also keeps the list that the
// track played from. The theme needs no save here, because the Model saves
// each theme that the user picks.
func saveOnExit(m model.Model, resumeServer *embyapi.Provider, welcomePath string) {
	path, secs := m.ResumeState()
	saveExitResume(path, secs, m.ResumeContext, resumeServer, welcomePath)
}

// saveExitResume saves the track and the position of the exit. When
// resumeServer is set and owns the track at path, it also saves the list that
// resumeContext returns. A track with no position saves nothing.
func saveExitResume(path string, secs int, resumeContext func() ([]playlist.Track, int), resumeServer *embyapi.Provider, welcomePath string) {
	// Quitting during the welcome track keeps the session saved before it.
	if path == "" || secs <= 0 || path == welcomePath {
		return
	}
	fromServer := false
	if resumeServer != nil {
		_, fromServer = resumeServer.RestoreTrack(playlist.Track{Path: path})
	}
	if fromServer {
		tracks, index := resumeContext()
		resume.SaveState(resume.State{
			Path: path, PositionSec: secs,
			Context: tracks, ContextIndex: index,
		})
		return
	}
	resume.Save(path, secs)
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

// hangupLimit is the time that cliamp has to quit after its terminal closes.
// The user cannot end it from there when a step hangs, such as the close of a
// sound device that takes no samples. Tests replace it.
var hangupLimit = 15 * time.Second

// quitOnSignals asks the Model to quit on SIGINT, SIGTERM and SIGHUP until
// stop is called, so it saves the resume position as the q key does. The
// signal handler of Bubbletea ends the program with no Update, and on SIGINT
// it also returns an error.
func quitOnSignals(send func(tea.Msg), headless bool) (stop func()) {
	quit := sync.OnceFunc(func() { send(playback.QuitMsg{}) })
	stops, hangups := make(chan os.Signal, 1), make(chan os.Signal, 1)
	signal.Notify(stops, syscall.SIGINT, syscall.SIGTERM)
	// nohup starts headless mode with SIGHUP ignored, and signal.Notify would
	// turn it on again. The TUI cannot work without its terminal, so it always
	// quits on SIGHUP.
	if !headless || !signal.Ignored(syscall.SIGHUP) {
		signal.Notify(hangups, syscall.SIGHUP)
	}
	go func() {
		if _, ok := <-stops; ok {
			// The default action is back, so a second signal ends a program
			// that does not quit.
			signal.Stop(stops)
			quit()
		}
	}()
	go func() {
		// A closed terminal sends SIGHUP more than once. The channel stays
		// on, so a further one does not end the program before it has quit.
		if _, ok := <-hangups; ok {
			time.AfterFunc(hangupLimit, func() {
				applog.Warn("cliamp did not quit within %s after SIGHUP", hangupLimit)
				os.Exit(1)
			})
			quit()
		}
	}()
	return func() {
		for _, c := range []chan os.Signal{stops, hangups} {
			signal.Stop(c)
			close(c)
		}
	}
}

// ipcMethods returns the methods that this runtime serves. Headless mode has
// no theme, visualizer, screen or keys. The plugin methods need the plugin
// manager.
func ipcMethods(headless, plugins bool) *ipc.Registry {
	methods := ipc.DefaultRegistry()
	if headless {
		for _, name := range ipc.HeadlessUnavailable {
			methods.Disable(ipc.HeadlessReasonOf(name), name)
		}
	}
	if !plugins {
		methods.Disable("the plugins did not start", ipc.PluginMethods...)
	}
	return methods
}

// newIPCDispatcher sends each call to the Model, or runs a plugin method
// against plugins. trySend must return at once and keep the order of the
// calls, as the queue of newOrderedTrySender does. Then the calls run in the
// order that they came in.
func newIPCDispatcher(trySend func(tea.Msg) bool, plugins *plugin.Manager) ipc.Dispatcher {
	return ipc.DispatcherFunc(func(call ipc.Call) *ipc.Error {
		if strings.HasPrefix(call.Method, "plugin.") {
			go runPluginCall(call, plugins)
			return nil
		}
		if !trySend(model.IPCCallMsg{Call: call}) {
			return ipc.Errorf(ipc.CodeUnavailable, "cliamp is busy: try again")
		}
		return nil
	})
}

// runPluginCall runs plugin.list, plugin.call or plugin.reload and ends its
// job.
func runPluginCall(call ipc.Call, plugins *plugin.Manager) {
	if ctx := call.Start(); ctx != nil {
		call.Finish(pluginCallResult(ctx, call, plugins))
	}
}

// pluginCallResult returns the result of a plugin method, or its failure.
func pluginCallResult(ctx context.Context, call ipc.Call, plugins *plugin.Manager) (any, *ipc.Error) {
	if plugins == nil {
		return nil, ipc.Errorf(ipc.CodeUnavailable, "this runtime has no plugins")
	}
	var err error
	switch call.Method {
	case "plugin.list":
		commands := []ipc.PluginCommand{}
		for _, command := range plugins.CommandList() {
			commands = append(commands, ipc.PluginCommand{Plugin: command.Plugin, Command: command.Name})
		}
		return ipc.Page[ipc.PluginCommand]{Items: commands, Total: new(len(commands))}, nil
	case "plugin.reload":
		if err = plugins.Reload(ctx, call.Params.Plugin); err == nil {
			return struct{}{}, nil
		}
	case "plugin.call":
		var output string
		if output, err = plugins.EmitCommand(ctx, call.Params.Plugin, call.Params.Command, call.Params.Args); err == nil {
			return ipc.PluginOutput{Output: output}, nil
		}
	default:
		return nil, ipc.Errorf(ipc.CodeUnavailable, "this runtime does not serve %s", call.Method)
	}
	code := ipc.CodeFailed
	if errors.Is(err, plugin.ErrNotFound) {
		code = ipc.CodeNotFound
	}
	return nil, ipc.Errorf(code, "%v", err)
}

// publishJobEvents publishes the end of each async job on the job topic.
func publishJobEvents(done <-chan struct{}, jobs *ipc.JobStore, broker *ipc.Broker) {
	for {
		select {
		case <-done:
			return
		case event := <-jobs.Events():
			data, err := event.Payload()
			if err == nil {
				err = broker.Publish(ipc.TopicJob, data, false)
			}
			if err != nil {
				applog.Warn("ipc: publish job event: %v", err)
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
	path := filepath.Join(dir, "cliamp.log")
	closeFn, err := applog.Init(path, level)
	if err != nil {
		return noop, "", err
	}
	if err := rotateLog(path); err != nil {
		applog.Warn("move the old lines of cliamp.log: %v", err)
	}
	return closeFn, level.String(), nil
}

// maxLogSize is the size of cliamp.log above which the next start moves its
// lines to cliamp.log.1.
const maxLogSize = 5 << 20

// rotateLog moves the last maxLogSize bytes of a larger log at path to path.1,
// in place of the older lines there. The log keeps its file, because another
// cliamp process can have it open and appends to it. The lock keeps 2 starts
// apart.
func rotateLog(path string) error {
	if info, err := os.Stat(path); err != nil || info.Size() <= maxLogSize {
		return err
	}
	unlock, err := fileutil.LockFile(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= maxLogSize { // another start moved the lines
		return err
	}
	old := make([]byte, maxLogSize)
	if _, err := f.ReadAt(old, info.Size()-maxLogSize); err != nil {
		return err
	}
	// The first line can lack its start.
	if _, lines, ok := bytes.Cut(old, []byte("\n")); ok {
		old = lines
	}
	if err := fileutil.WriteFileAtomic(path+".1", old, 0o600); err != nil {
		return err
	}
	return f.Truncate(0)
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
	applog.CaptureLibraryLog()
	appmeta.SetVersion(buildVersion())
	spotify.SetSoloistTapCommand("spotify", "soloist", "tap")
	app := buildApp()
	if err := app.Run(context.Background(), os.Args); err != nil {
		printError(err)
		os.Exit(exitCode(err))
	}
}

// printError prints err unless the command printed it already. The text can
// hold a path or a message of a server.
func printError(err error) {
	if !errors.As(err, new(*reportedError)) {
		fmt.Fprintln(os.Stderr, termtext.CleanLines(err.Error()))
	}
}
