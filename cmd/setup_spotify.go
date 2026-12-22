package cmd

// setup_spotify.go handles the interactive Spotify Soloist steps inside
// `cliamp setup spotify`: prompting to install or update the official Soloist
// binary, downloading it with a spinner, and running Spotify Connect pairing.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/spotify"
)

// Test seams for Soloist setup actions.
var (
	soloistResolveBinary = spotify.ResolveSoloistBinary
	soloistCheckVersion  = spotify.CheckSoloistVersion
	soloistDownload      = spotify.DownloadSoloist
	soloistDownloadURL   = spotify.SoloistDownloadURL
	soloistManagedPath   = spotify.SoloistManagedBinaryPath
	soloistDataDir       = spotify.SoloistDataDir
	soloistHasSession    = spotify.HasSoloistSession
	soloistPair          = spotify.PairSoloist
	soloistSupported     = spotify.SoloistSupportedPlatform
)

type soloistPromptKind int

const (
	soloistPromptNone soloistPromptKind = iota
	soloistPromptInstall
	soloistPromptUpdate
	soloistPromptPair
)

type soloistState struct {
	prompt     soloistPromptKind
	installURL string
	destPath   string
	device     string
	status     string
	opts       spotify.SoloistOptions

	gen    uint64
	cancel context.CancelFunc
	busy   bool
}

type soloistCheckDoneMsg struct {
	gen           uint64
	justInstalled bool
	err           error
}

type soloistInstallDoneMsg struct {
	gen  uint64
	path string
	err  error
}

type soloistPairDoneMsg struct {
	gen uint64
	err error
}

func (m *setupModel) resetSoloist() {
	m.stopSoloistWork()
	m.soloist = soloistState{}
}

func (m *setupModel) stopSoloistWork() {
	m.soloist.gen++
	if m.soloist.cancel != nil {
		m.soloist.cancel()
		m.soloist.cancel = nil
	}
	m.soloist.busy = false
}

func (m *setupModel) soloistRunning() bool {
	return m.soloist.busy || m.soloist.cancel != nil
}

func (m *setupModel) soloistOptionsFromForm() spotify.SoloistOptions {
	resolved := envResolved(m.values)
	device := strings.TrimSpace(resolved["soloist_device"])
	if device == "" {
		device = spotify.SoloistDefaultDeviceName
	}
	return spotify.SoloistOptions{
		APIKey:     strings.TrimSpace(resolved["soloist_api_key"]),
		BinaryPath: strings.TrimSpace(resolved["soloist_path"]),
		DeviceName: device,
		Quality:    spotify.NormalizeSoloistQuality(resolved["soloist_quality"]),
	}
}

// submitSoloist saves the [spotify] Soloist configuration and, when Soloist is
// missing, expired, or unpaired, prompts the user to install or pair it.
func (m *setupModel) submitSoloist() (tea.Model, tea.Cmd, bool) {
	if m.values[keySpotifyMode] != "soloist" {
		return m, nil, false
	}

	spec := m.provs[m.pidx]
	body := spec.body(m.values)
	if err := config.SaveSection(spec.section, body, spec.owned); err != nil {
		m.saveFailed = err
		m.stage = stageResult
		m.awaitingSave = false
		return m, nil, true
	}
	m.reloadSnapshot()
	m.resultErr = nil
	m.resultWarning = false
	m.resultDisabled = false
	m.resultDefaultSet = false
	m.awaitingSave = false
	m.warnText = ""
	m.resultText = "Saved [spotify] section."

	opts := m.soloistOptionsFromForm()
	m.soloist = soloistState{
		opts:   opts,
		device: opts.DeviceName,
	}

	// Check whether the Soloist binary is installed and current.
	binPath, err := soloistResolveBinary(opts.BinaryPath)
	if err != nil {
		if errors.Is(err, spotify.ErrSoloistNotInstalled) && opts.BinaryPath == "" && soloistSupported() {
			return m.openSoloistInstallPrompt(soloistPromptInstall), nil, true
		}
		m.resultWarning = true
		m.warnText = "Saved [spotify] section, but Soloist is not ready"
		m.resultNote = err.Error()
		m.stage = stageResult
		return m, nil, true
	}

	model, cmd := m.startSoloistCheck(binPath, false)
	return model, cmd, true
}

// startSoloistCheck runs the version check of binPath, which starts Soloist.
func (m *setupModel) startSoloistCheck(binPath string, justInstalled bool) (tea.Model, tea.Cmd) {
	m.stopSoloistWork()
	ctx, cancel := context.WithCancel(context.Background())
	m.soloist.cancel = cancel
	m.soloist.busy = true
	m.soloist.status = "Checking the Soloist build…"
	gen := m.soloist.gen
	m.stage = stageValidating
	m.spinFrame = 0
	return m, tea.Batch(spinTickCmd(), func() tea.Msg {
		_, err := soloistCheckVersion(ctx, binPath)
		return soloistCheckDoneMsg{gen: gen, justInstalled: justInstalled, err: err}
	})
}

// soloistChecked goes on with the setup after the version check, which gave
// err.
func (m *setupModel) soloistChecked(err error, justInstalled bool) tea.Model {
	path := m.soloist.opts.BinaryPath
	switch {
	case err == nil:
		return m.afterSoloistBinaryReady(justInstalled)
	case !errors.Is(err, spotify.ErrSoloistExpired):
		m.warnText = "Saved [spotify] section, but the Soloist check failed"
		m.resultNote = err.Error() + "\nRun 'cliamp spotify soloist status' to check it again."
	case spotify.SoloistUpdatable(path) && soloistSupported():
		return m.openSoloistInstallPrompt(soloistPromptUpdate)
	default:
		m.warnText = "Saved [spotify] section, but the Soloist build expired"
		m.resultNote = spotify.SoloistUpdateAdvice(path) + "."
	}
	m.resultWarning = true
	m.stage = stageResult
	return m
}

func (m *setupModel) openSoloistInstallPrompt(kind soloistPromptKind) tea.Model {
	m.soloist.prompt = kind
	m.soloist.installURL, _ = soloistDownloadURL()
	m.soloist.destPath, _ = soloistManagedPath()
	m.stage = stageSoloistPrompt
	return m
}

func (m *setupModel) afterSoloistBinaryReady(justInstalled bool) tea.Model {
	dataDir, _ := soloistDataDir()
	if !soloistHasSession(dataDir) {
		m.soloist.prompt = soloistPromptPair
		m.stage = stageSoloistPrompt
		return m
	}
	m.stage = stageResult
	if justInstalled {
		m.resultText = "Saved [spotify] section (Soloist installed and paired)."
	} else {
		m.resultText = "Saved [spotify] section (Soloist ready and paired)."
	}
	return m
}

func (m *setupModel) soloistPromptKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch strings.ToLower(msg.String()) {
	case "y", "enter":
		switch m.soloist.prompt {
		case soloistPromptInstall, soloistPromptUpdate:
			return m.startSoloistInstall()
		case soloistPromptPair:
			return m.startSoloistPair()
		}
	case "n", "esc":
		m.stage = stageResult
		switch m.soloist.prompt {
		case soloistPromptInstall:
			m.resultText = "Saved [spotify] section."
			m.resultNote = "Skipped Soloist install. Run 'cliamp spotify soloist install' and 'cliamp spotify soloist pair' before playing Spotify tracks."
		case soloistPromptUpdate:
			m.resultText = "Saved [spotify] section."
			m.resultNote = "Skipped Soloist update. Run 'cliamp spotify soloist update' to replace the expired build."
		case soloistPromptPair:
			m.resultText = "Saved [spotify] section."
			m.resultNote = "Skipped Connect pairing. Run 'cliamp spotify soloist pair' before playing Spotify tracks."
		}
		m.soloist.prompt = soloistPromptNone
		return m, nil
	}
	return m, nil
}

func (m *setupModel) startSoloistInstall() (tea.Model, tea.Cmd) {
	m.stopSoloistWork()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	m.soloist.cancel = cancel
	m.soloist.busy = true
	m.soloist.status = "Downloading Spotify Soloist from Spotify…"
	gen := m.soloist.gen
	m.stage = stageValidating
	m.spinFrame = 0
	return m, tea.Batch(spinTickCmd(), func() tea.Msg {
		path, err := soloistDownload(ctx, nil)
		return soloistInstallDoneMsg{gen: gen, path: path, err: err}
	})
}

func (m *setupModel) startSoloistPair() (tea.Model, tea.Cmd) {
	m.stopSoloistWork()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	m.soloist.cancel = cancel
	m.soloist.busy = true
	m.soloist.status = fmt.Sprintf("Waiting for Spotify Connect pairing for %q…", m.soloist.device)
	gen := m.soloist.gen
	opts := m.soloist.opts
	m.stage = stageValidating
	m.spinFrame = 0
	return m, tea.Batch(spinTickCmd(), func() tea.Msg {
		err := soloistPair(ctx, opts)
		return soloistPairDoneMsg{gen: gen, err: err}
	})
}

func (m *setupModel) soloistRunningKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.Code == tea.KeyEscape {
		prompt := m.soloist.prompt
		m.stopSoloistWork()
		m.stage = stageResult
		m.resultText = "Saved [spotify] section."
		switch prompt {
		case soloistPromptPair:
			m.resultNote = "Pairing cancelled. Run 'cliamp spotify soloist pair' later to finish pairing."
		case soloistPromptNone:
			m.resultNote = "Check cancelled. Run 'cliamp spotify soloist status' to see if Soloist is ready."
		default:
			m.resultNote = "Download cancelled. Run 'cliamp spotify soloist install' later to install Soloist."
		}
		m.soloist.prompt = soloistPromptNone
	}
	return m, nil
}

func (m *setupModel) soloistUpdate(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case soloistCheckDoneMsg:
		if msg.gen != m.soloist.gen {
			return m, nil
		}
		m.stopSoloistWork()
		return m.soloistChecked(msg.err, msg.justInstalled), nil

	case soloistInstallDoneMsg:
		if msg.gen != m.soloist.gen {
			return m, nil
		}
		m.stopSoloistWork()
		if msg.err != nil {
			m.resultWarning = true
			m.warnText = "Saved [spotify] section, but Soloist install failed"
			m.resultNote = msg.err.Error() + "\nRun 'cliamp spotify soloist install' to retry."
			m.stage = stageResult
			return m, nil
		}
		m.soloist.prompt = soloistPromptNone
		return m.startSoloistCheck(msg.path, true)

	case soloistPairDoneMsg:
		if msg.gen != m.soloist.gen {
			return m, nil
		}
		m.stopSoloistWork()
		m.stage = stageResult
		if msg.err != nil {
			m.resultWarning = true
			m.warnText = "Saved [spotify] section, but Connect pairing did not finish"
			m.resultNote = msg.err.Error() + "\nRun 'cliamp spotify soloist pair' to retry."
			return m, nil
		}
		m.resultText = "Saved [spotify] section (Soloist ready and paired)."
		m.resultNote = ""
		return m, nil
	}
	return m, nil
}

// ----- Views ---------------------------------------------------------------

func (m *setupModel) viewSoloistPrompt() string {
	s := m.styles
	innerW := max(24, m.cardWidth()-6)
	var lines []string

	switch m.soloist.prompt {
	case soloistPromptInstall, soloistPromptUpdate:
		title := "Install Spotify Soloist?"
		if m.soloist.prompt == soloistPromptUpdate {
			title = "Update Spotify Soloist?"
		}
		lines = append(lines, s.accentBold.Render(title))
		lines = append(lines, wrapPlain(s.text, "The official build lasts 90 days. If you install it, you accept the Spotify Terms of Use.", innerW)...)
		lines = append(lines, wrapPlain(s.text, spotify.SoloistTermsURL, innerW)...)
		if m.soloist.installURL != "" && len(lines)+3 <= m.cardRows() {
			lines = append(lines, "", s.dim.Render("SOURCE"), "  "+s.dim.Render(truncateWidth(m.soloist.installURL, max(12, innerW-2))))
		}
		if m.soloist.destPath != "" && len(lines)+2 <= m.cardRows() {
			lines = append(lines, s.dim.Render("DESTINATION"), "  "+s.dim.Render(truncateWidth(shortenHome(m.soloist.destPath), max(12, innerW-2))))
		}

	case soloistPromptPair:
		lines = append(lines, s.accentBold.Render("Pair Spotify Soloist?"), "")
		lines = append(lines, wrapPlain(s.text, fmt.Sprintf("Pair device %q through Spotify Connect now?", m.soloist.device), innerW)...)
		lines = append(lines, "")
		lines = append(lines, wrapPlain(s.text, "Open Spotify on this network. Select the device in Spotify Connect.", innerW)...)
	}

	return m.card(strings.Join(clipLines(lines, innerW, m.cardRows()), "\n"))
}

func (m *setupModel) viewSoloistRunning() string {
	s := m.styles
	innerW := max(24, m.cardWidth()-6)
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	status := m.soloist.status
	if status == "" {
		status = "Setting up Spotify Soloist…"
	}
	lines := []string{
		s.accentBold.Render(frames[m.spinFrame%len(frames)]) + " " + s.text.Render(status),
		"",
	}
	if m.soloist.prompt == soloistPromptPair {
		lines = append(lines, wrapPlain(s.text, fmt.Sprintf("Open Spotify on your phone or computer on this network and select %q in the device picker.", m.soloist.device), innerW)...)
		lines = append(lines, "")
	}
	lines = append(lines, wrapPlain(s.dim, "Press Esc to cancel.", innerW)...)
	return m.card(strings.Join(lines, "\n"))
}
