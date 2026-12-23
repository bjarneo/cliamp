package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/fuzzy"
	"github.com/bjarneo/cliamp/internal/ytdlbin"
	"github.com/bjarneo/cliamp/internal/ytdlp"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/tracksave"
	"github.com/bjarneo/cliamp/ui"
)

// toolStatus summarizes availability of optional runtime dependencies.
type toolStatus struct {
	ffmpegFound bool
	ffmpegPath  string
	ffmpegHint  string

	ytdlpFound  bool
	ytdlpPath   string
	ytdlpSource string // "", "ytdlp_path", or "CLIAMP_YTDLP"
	ytdlpHint   string
}

func (t toolStatus) readyCount() int {
	n := 0
	if t.ffmpegFound {
		n++
	}
	if t.ytdlpFound {
		n++
	}
	return n
}

// detectTools probes PATH (and CLIAMP_YTDLP / ytdlp_path) for ffmpeg and yt-dlp.
func detectTools(cfg config.Config) toolStatus {
	st := toolStatus{
		ffmpegHint: ffmpegInstallHint(),
		ytdlpHint:  ytdlp.InstallHint(),
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		st.ffmpegFound = true
		st.ffmpegPath = p
	}

	ytBin := ytdlbin.DefaultName
	if env := strings.TrimSpace(os.Getenv(ytdlbin.EnvVar)); env != "" {
		ytBin = expandUserPath(env)
		st.ytdlpSource = ytdlbin.EnvVar
	} else if cfgPath := strings.TrimSpace(cfg.YtdlpPath); cfgPath != "" {
		ytBin = expandUserPath(cfgPath)
		st.ytdlpSource = "ytdlp_path"
	}
	if p, err := exec.LookPath(ytBin); err == nil {
		st.ytdlpFound = true
		st.ytdlpPath = p
	} else if st.ytdlpSource != "" {
		st.ytdlpPath = ytBin
		st.ytdlpHint = fmt.Sprintf("check %s (%s)", st.ytdlpSource, ytBin)
	}
	return st
}

func ffmpegInstallHint() string {
	switch runtime.GOOS {
	case "darwin":
		return "brew install ffmpeg"
	case "linux":
		if _, err := exec.LookPath("apt-get"); err == nil {
			return "sudo apt install ffmpeg"
		}
		if _, err := exec.LookPath("pacman"); err == nil {
			return "sudo pacman -S ffmpeg"
		}
		if _, err := exec.LookPath("dnf"); err == nil {
			return "sudo dnf install ffmpeg"
		}
		return "install ffmpeg with your package manager"
	case "windows":
		return "winget install Gyan.FFmpeg"
	default:
		return "install ffmpeg and add it to PATH"
	}
}

func expandUserPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p[0] != '~' {
		return p
	}
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	return filepath.Join(home, p[2:])
}

func pathIsDir(p string) bool {
	expanded := expandUserPath(p)
	if expanded == "" {
		return false
	}
	info, err := os.Stat(expanded)
	return err == nil && info.IsDir()
}

// ----- Appearance (Theme & Visualizer) -----------------------------------

type appearanceState struct {
	preview       *ui.Visualizer
	now           time.Time
	beforeFilter  int
	focus         int // 0 = theme list, 1 = visualizer list
	themes        []theme.Theme
	themeCursor   int
	themeScroll   int
	visModes      []string
	visCursor     int
	visScroll     int
	filtering     bool
	filter        string
	filteredTheme []int
	filteredVis   []int
	originalTheme theme.Theme
	err           error
}

func (m *setupModel) openAppearance() {
	allThemes := append([]theme.Theme{theme.Default()}, theme.LoadAll()...)
	visModes := ui.VisModeNames()
	for _, s := range m.provs {
		if p := s.plugin; p != nil && p.Visualizer && p.Ready(m.cfg) {
			if _, builtin := ui.StringToVisModeExact(p.Name); !builtin {
				visModes = append(visModes, p.Name)
			}
		}
	}

	themeIdx := 0
	if !theme.IsDefaultName(m.cfg.Theme) {
		for i, t := range allThemes {
			if strings.EqualFold(t.Name, m.cfg.Theme) {
				themeIdx = i
				break
			}
		}
	}
	visIdx := 0
	if m.cfg.Visualizer != "" {
		for i, name := range visModes {
			if strings.EqualFold(name, m.cfg.Visualizer) {
				visIdx = i
				break
			}
		}
	}

	m.appearance = appearanceState{
		preview:       ui.NewVisualizer(44100),
		now:           time.Now(),
		focus:         0,
		themes:        allThemes,
		themeCursor:   themeIdx,
		visModes:      visModes,
		visCursor:     visIdx,
		originalTheme: m.activeTheme,
	}
	m.appearance.rebuildFilters()
	m.stage = stageAppearance
	m.applyTheme(m.appearance.selectedTheme())
}

func (a *appearanceState) rebuildFilters() {
	q := fuzzy.Fold(strings.TrimSpace(a.filter))
	if a.focus == 0 {
		a.filteredTheme = a.filteredTheme[:0]
		for i, t := range a.themes {
			if q == "" || strings.Contains(fuzzy.Fold(t.Name), q) {
				a.filteredTheme = append(a.filteredTheme, i)
			}
		}
		if a.themeCursor >= len(a.filteredTheme) {
			a.themeCursor = max(0, len(a.filteredTheme)-1)
		}
		a.themeScroll = 0
		return
	}
	a.filteredVis = a.filteredVis[:0]
	for i, name := range a.visModes {
		if q == "" || strings.Contains(fuzzy.Fold(name), q) {
			a.filteredVis = append(a.filteredVis, i)
		}
	}
	if a.visCursor >= len(a.filteredVis) {
		a.visCursor = max(0, len(a.filteredVis)-1)
	}
	a.visScroll = 0
}

func (a *appearanceState) visibleThemes() []int {
	if a.focus == 0 && a.filter != "" {
		return a.filteredTheme
	}
	out := make([]int, len(a.themes))
	for i := range a.themes {
		out[i] = i
	}
	return out
}

func (a *appearanceState) visibleVis() []int {
	if a.focus == 1 && a.filter != "" {
		return a.filteredVis
	}
	out := make([]int, len(a.visModes))
	for i := range a.visModes {
		out[i] = i
	}
	return out
}

func (a *appearanceState) selectedTheme() theme.Theme {
	vis := a.visibleThemes()
	if len(vis) == 0 {
		return a.originalTheme
	}
	idx := clampIndex(a.themeCursor, len(vis))
	return a.themes[vis[idx]]
}

func (a *appearanceState) selectedVis() string {
	vis := a.visibleVis()
	if len(vis) == 0 {
		return "Bars"
	}
	idx := clampIndex(a.visCursor, len(vis))
	return a.visModes[vis[idx]]
}

func (m *setupModel) refreshAppearanceFilter() {
	if m.appearance.focus == 0 {
		m.appearance.themeCursor = 0
	} else {
		m.appearance.visCursor = 0
	}
	m.appearance.rebuildFilters()
	if m.appearance.focus == 0 {
		m.applyTheme(m.appearance.selectedTheme())
	}
}

// The cursor in a filtered list is relative to the matches. Convert it to the
// full list index before a pane switch, or restore the original on cancel.
func (m *setupModel) finishAppearanceFilter(cancel bool) {
	a := &m.appearance
	indices, cursor := a.visibleThemes(), &a.themeCursor
	if a.focus == 1 {
		indices, cursor = a.visibleVis(), &a.visCursor
	}
	if cancel || len(indices) == 0 {
		*cursor = a.beforeFilter
	} else {
		*cursor = indices[*cursor]
	}
	a.filtering, a.filter = false, ""
	a.rebuildFilters()
	m.applyTheme(a.selectedTheme())
}

func (m *setupModel) appearanceKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	a := &m.appearance
	a.err = nil

	if a.filtering {
		switch msg.String() {
		case "esc":
			m.finishAppearanceFilter(true)
			return m, nil
		case "enter", "tab", "shift+tab", "ctrl+s":
			if len(a.visibleThemes()) > 0 && len(a.visibleVis()) > 0 {
				m.finishAppearanceFilter(false)
				switch msg.String() {
				case "tab", "shift+tab":
					a.focus = 1 - a.focus
				case "ctrl+s":
					return m.saveAppearance()
				}
			}
			return m, nil
		case "up", "ctrl+p":
			m.appearanceMove(-1)
			return m, nil
		case "down", "ctrl+n":
			m.appearanceMove(1)
			return m, nil
		}
		if _, changed := m.editor.applyKey(setupFilter, &a.filter, nil, msg); changed {
			m.refreshAppearanceFilter()
		}
		return m, nil
	}

	switch msg.String() {
	case "esc", "q":
		m.applyTheme(a.originalTheme)
		m.stage = stageMenu
		return m, nil
	case "tab", "shift+tab":
		a.focus = 1 - a.focus
	case "left", "h":
		a.focus = 0
	case "right", "l":
		a.focus = 1
		return m, nil
	case "/":
		a.beforeFilter = a.themeCursor
		if a.focus == 1 {
			a.beforeFilter = a.visCursor
		}
		a.filtering = true
		m.editor.reset()
		a.rebuildFilters()
		return m, nil
	case "up", "k", "ctrl+p":
		m.appearanceMove(-1)
	case "down", "j", "ctrl+n":
		m.appearanceMove(1)
	case "pgup", "ctrl+u":
		m.appearanceMove(-8)
	case "pgdown", "ctrl+d":
		m.appearanceMove(8)
	case "home", "g":
		m.appearanceMove(-1000)
	case "end", "G":
		m.appearanceMove(1000)
	case "enter", "ctrl+s":
		return m.saveAppearance()
	}
	return m, nil
}

func (m *setupModel) appearanceMove(delta int) {
	a := &m.appearance
	if a.focus == 0 {
		vis := a.visibleThemes()
		if len(vis) == 0 {
			return
		}
		a.themeCursor = clampIndex(a.themeCursor+delta, len(vis))
		m.applyTheme(a.selectedTheme())
		return
	}
	vis := a.visibleVis()
	if len(vis) == 0 {
		return
	}
	a.visCursor = clampIndex(a.visCursor+delta, len(vis))
}

func (m *setupModel) saveAppearance() (tea.Model, tea.Cmd) {
	t := m.appearance.selectedTheme()
	themeVal := t.Name
	if t.IsDefault() {
		themeVal = ""
	}
	if err := config.SaveString("theme", themeVal); err != nil {
		m.appearance.err = err
		return m, nil
	}
	visVal := m.appearance.selectedVis()
	if err := config.SaveString("visualizer", visVal); err != nil {
		m.appearance.err = err
		return m, nil
	}
	m.applyTheme(t)
	m.savedTheme = t
	m.reloadSnapshot()
	m.menuNotice = "Appearance saved"
	m.stage = stageMenu
	return m, nil
}

// ----- Startup & Folders -------------------------------------------------

type startupOption struct {
	key   string
	label string
}

type startupState struct {
	options      []startupOption
	provIdx      int
	cursor       int // 0=provider, 1=initial_directory, 2=downloads_dir, 3=podcast_country
	initialDir   string
	downloadsDir string
	podcastCtry  string
	opened       [4]string // values at the start of the edit
	err          error
}

// values returns what saveStartup writes.
func (s startupState) values() [4]string {
	return [...]string{s.options[s.provIdx].key, s.initialDir, s.downloadsDir, s.podcastCtry}
}

var startupFieldSpecs = []fieldSpec{
	{key: "_startup_provider", label: "Default startup provider", help: "left/right or space cycles built-in and configured providers"},
	{key: "initial_directory", label: "Music folder (file browser)", help: "starting directory for the 'o' file browser, e.g. ~/Music"},
	{key: "downloads_directory", label: "Downloads folder", help: "destination for Ctrl+S track saves; blank uses ~/Music/cliamp"},
	{key: "podcast_country", label: "Podcast charts country", help: "two-letter ISO code for Apple top 100 charts, e.g. us, no, gb, de"},
}

func (m *setupModel) openStartup() {
	// A plugin can be installed or removed while setup is open.
	if specs, err := setupProviders(); err == nil {
		m.provs = specs
		m.menuEntries = buildMenuEntries(specs)
		m.pluginErr = nil
		m.reloadSnapshot()
	} else {
		m.pluginErr = err
		return
	}
	opts := m.startupProviderOptions()
	curKey := m.cfg.Provider
	if curKey == "" {
		curKey = "cliamp"
	}
	idx := 0
	for i, o := range opts {
		if strings.EqualFold(o.key, curKey) {
			idx = i
			break
		}
	}

	rawTop := rawSection("")
	rawDL := rawSection("downloads")
	rawPod := rawSection("podcast")

	m.startup = startupState{
		options:      opts,
		provIdx:      idx,
		cursor:       0,
		initialDir:   firstSet(rawTop["initial_directory"], m.cfg.InitialDirectory),
		downloadsDir: firstSet(rawDL["directory"], m.cfg.Downloads.Directory),
		podcastCtry:  firstSet(rawPod["country"], m.cfg.Podcast.Country),
	}
	m.startup.opened = m.startup.values()
	m.editor.reset()
	m.stage = stageStartup
}

func (m *setupModel) startupProviderOptions() []startupOption {
	opts := []startupOption{
		{key: "cliamp", label: "cliamp radio (built-in)"},
		{key: "radio", label: "Radio (built-in)"},
		{key: "podcast", label: "Podcasts (built-in)"},
	}
	for _, p := range m.provs {
		if p.canStart(m.cfg) {
			opts = append(opts, startupOption{key: p.key, label: p.name})
			if p.plugin != nil {
				for _, v := range p.plugin.Provider.Views {
					opts = append(opts, startupOption{key: v.ID, label: v.Name})
				}
			}
		}
	}
	return opts
}

func (m *setupModel) startupFieldValuePtr(cursor int) *string {
	switch cursor {
	case 1:
		return &m.startup.initialDir
	case 2:
		return &m.startup.downloadsDir
	case 3:
		return &m.startup.podcastCtry
	default:
		return nil
	}
}

func (m *setupModel) startupKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := &m.startup
	s.err = nil

	switch msg.Code {
	case tea.KeyEscape:
		if s.values() != s.opened {
			m.askToSave()
			return m, nil
		}
		m.stage = stageMenu
		return m, nil
	case tea.KeyUp:
		if s.cursor > 0 {
			s.cursor--
		}
		return m, nil
	case tea.KeyDown, tea.KeyTab:
		if msg.Mod&tea.ModShift != 0 {
			if s.cursor > 0 {
				s.cursor--
			}
			return m, nil
		}
		if s.cursor < len(startupFieldSpecs)-1 {
			s.cursor++
		}
		return m, nil
	case tea.KeyEnter:
		if s.cursor < len(startupFieldSpecs)-1 {
			s.cursor++
			return m, nil
		}
		return m.saveStartup()
	}

	if k := msg.String(); k == "ctrl+s" || k == "ctrl+d" {
		return m.saveStartup()
	}

	if s.cursor == 0 {
		switch msg.String() {
		case "left", "h":
			s.provIdx = (s.provIdx - 1 + len(s.options)) % len(s.options)
		case "right", "l", " ", "space":
			s.provIdx = (s.provIdx + 1) % len(s.options)
		}
		return m, nil
	}

	if ptr := m.startupFieldValuePtr(s.cursor); ptr != nil {
		m.editor.applyKey(startupFieldSpecs[s.cursor], ptr, nil, msg)
	}
	return m, nil
}

func (m *setupModel) startupPaste(content string) {
	if ptr := m.startupFieldValuePtr(m.startup.cursor); ptr != nil {
		m.editor.insertPaste(startupFieldSpecs[m.startup.cursor], ptr, nil, content)
	}
}

func (m *setupModel) saveStartup() (tea.Model, tea.Cmd) {
	s := &m.startup
	country := strings.ToLower(strings.TrimSpace(s.podcastCtry))
	if country != "" && (len(country) != 2 || country[0] < 'a' || country[0] > 'z' || country[1] < 'a' || country[1] > 'z') {
		s.cursor = 3
		s.err = fmt.Errorf("podcast country must be a two-letter ISO code such as us, no, gb, or de")
		return m, nil
	}

	dlDir := strings.TrimSpace(s.downloadsDir)
	resolved := dlDir
	if name, ok := config.EnvRef(dlDir); ok {
		resolved = os.Getenv(name)
	}
	if _, err := tracksave.Directory(resolved); err != nil {
		s.cursor = 2
		s.err = err
		return m, nil
	}

	selectedProv := s.options[s.provIdx].key
	if err := config.SaveString("provider", selectedProv); err != nil {
		s.err = err
		return m, nil
	}
	initDir := strings.TrimSpace(s.initialDir)
	if err := config.SaveString("initial_directory", initDir); err != nil {
		s.err = err
		return m, nil
	}
	if err := config.SaveSection("downloads", []config.KeyValue{quotedKV("directory", dlDir)}, []string{"directory"}); err != nil {
		s.err = err
		return m, nil
	}
	if country != "" || m.cfg.Podcast.Country != "" {
		var kv []config.KeyValue
		if country != "" {
			kv = []config.KeyValue{quotedKV("country", country)}
		}
		if err := config.SaveSection("podcast", kv, []string{"country"}); err != nil {
			s.err = err
			return m, nil
		}
	}

	m.reloadSnapshot()
	m.menuNotice = "Startup and folders saved"
	m.stage = stageMenu
	return m, nil
}

// ----- System & Tools ----------------------------------------------------

type toolsState struct {
	ytdlpPath string
	opened    string // ytdlpPath at the start of the edit
	err       error
	note      string
}

var ytdlpPathField = fieldSpec{
	key:   "ytdlp_path",
	label: "Custom yt-dlp binary path (optional)",
	help:  "leave blank to use yt-dlp from PATH; e.g. ~/.local/bin/yt-dlp",
}

func (m *setupModel) openTools() {
	path := firstSet(rawSection("")["ytdlp_path"], m.cfg.YtdlpPath)
	m.tools = detectTools(m.cfg)
	m.toolsView = toolsState{ytdlpPath: path, opened: path}
	m.editor.reset()
	m.stage = stageTools
}

func (m *setupModel) toolsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	t := &m.toolsView
	t.err = nil
	t.note = ""

	switch msg.Code {
	case tea.KeyEscape:
		if t.ytdlpPath != t.opened {
			m.askToSave()
			return m, nil
		}
		m.tools = detectTools(m.cfg)
		m.stage = stageMenu
		return m, nil
	case tea.KeyEnter:
		return m.saveTools()
	}

	switch msg.String() {
	case "ctrl+s", "ctrl+d":
		return m.saveTools()
	case "ctrl+r":
		cfg := m.cfg
		cfg.YtdlpPath = strings.TrimSpace(t.ytdlpPath)
		if name, ok := config.EnvRef(cfg.YtdlpPath); ok {
			cfg.YtdlpPath = strings.TrimSpace(os.Getenv(name))
			if cfg.YtdlpPath == "" {
				t.err = fmt.Errorf("set %s or enter a path", name)
				return m, nil
			}
		}
		m.tools = detectTools(cfg)
		if !m.tools.ytdlpFound {
			t.err = fmt.Errorf("check the yt-dlp path")
		} else if m.tools.ytdlpSource == ytdlbin.EnvVar {
			t.note = "CLIAMP_YTDLP overrides this path."
		} else {
			t.note = "Found yt-dlp. Enter saves the path."
		}
		return m, nil
	}

	m.editor.applyKey(ytdlpPathField, &t.ytdlpPath, nil, msg)
	return m, nil
}

func (m *setupModel) toolsPaste(content string) {
	if m.editor.insertPaste(ytdlpPathField, &m.toolsView.ytdlpPath, nil, content) {
		m.toolsView.err, m.toolsView.note = nil, ""
	}
}

func (m *setupModel) saveTools() (tea.Model, tea.Cmd) {
	rawPath := strings.TrimSpace(m.toolsView.ytdlpPath)
	if rawPath != "" {
		resolved := rawPath
		if name, ok := config.EnvRef(rawPath); ok {
			resolved = strings.TrimSpace(os.Getenv(name))
			if resolved == "" {
				m.toolsView.err = fmt.Errorf("ytdlp_path names an unset or empty environment variable")
				return m, nil
			}
		}
		expanded := expandUserPath(resolved)
		if _, err := exec.LookPath(expanded); err != nil {
			m.toolsView.err = fmt.Errorf("cannot execute %s: %w", expanded, err)
			return m, nil
		}
	}

	if err := config.SaveString("ytdlp_path", rawPath); err != nil {
		m.toolsView.err = err
		return m, nil
	}
	m.reloadSnapshot()
	ytdlbin.Configure(m.cfg.YtdlpPath)
	m.tools = detectTools(m.cfg)
	if rawPath == "" {
		m.menuNotice = "Saved tools: yt-dlp uses PATH"
	} else {
		m.menuNotice = "Saved tools: ytdlp_path = " + rawPath
	}
	m.stage = stageMenu
	return m, nil
}

func clampIndex(idx, n int) int {
	if n <= 0 {
		return 0
	}
	if idx < 0 {
		return 0
	}
	if idx >= n {
		return n - 1
	}
	return idx
}

// visualizerBlurb returns a short 1-line description for popular visualizers.
func visualizerBlurb(name string) string {
	switch name {
	case "Bars":
		return "Smooth fractional spectrum bars (default)"
	case "BarsDot":
		return "Spectrum bars with Braille dot stipple"
	case "ClassicPeak":
		return "Thin columns with falling peak caps"
	case "ClassicLED":
		return "Winamp 2.9 LED matrix with peak hold"
	case "Wave":
		return "Braille waveform oscilloscope"
	case "Mirror":
		return "Tapered Braille bars mirrored around center"
	case "Stereo":
		return "Separate left and right LED peak meters"
	case "Flame":
		return "Rising Braille flame tendrils"
	case "Ethereal":
		return "Braille clouds and treble-reactive stars"
	case "YinYang":
		return "Two koi orbiting a beat-reactive lotus"
	case "Matrix":
		return "Falling matrix rain"
	case "Retro":
		return "Synthwave perspective grid and wave"
	case "Scope":
		return "Lissajous XY oscilloscope"
	case "None":
		return "Disable the visualizer to save CPU"
	default:
		if slices.Contains(ui.VisModeNames(), name) {
			return "Built-in visualizer mode"
		}
		return ""
	}
}
