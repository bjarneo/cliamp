package cmd

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/spotify"
)

func spotifySetupIndex(t *testing.T, m *setupModel) int {
	t.Helper()
	for i, p := range m.provs {
		if p.section == "spotify" {
			return i
		}
	}
	t.Fatal("spotify spec missing")
	return -1
}

func stubSoloistSetupSeams(t *testing.T) {
	t.Helper()
	origResolve := soloistResolveBinary
	origCheck := soloistCheckVersion
	origDownload := soloistDownload
	origURL := soloistDownloadURL
	origManaged := soloistManagedPath
	origData := soloistDataDir
	origHas := soloistHasSession
	origPair := soloistPair
	origSupp := soloistSupported
	t.Cleanup(func() {
		soloistResolveBinary = origResolve
		soloistCheckVersion = origCheck
		soloistDownload = origDownload
		soloistDownloadURL = origURL
		soloistManagedPath = origManaged
		soloistDataDir = origData
		soloistHasSession = origHas
		soloistPair = origPair
		soloistSupported = origSupp
	})
}

// startSoloistForm submits the Soloist form with these values. The command that
// it returns runs the check of an installed build.
func startSoloistForm(t *testing.T, values map[string]string) (*setupModel, tea.Cmd) {
	t.Helper()
	m := newSetupModel()
	m.startProvider(spotifySetupIndex(t, m))
	m.pickerCursor = 2 // soloist
	m.handleKey(keyPress(tea.KeyEnter, ""))
	m.values["soloist_api_key"] = "my-key"
	maps.Copy(m.values, values)
	_, cmd := m.submitForm()
	return m, cmd
}

// runSoloistWork runs cmd and the commands that follow it, and gives the results
// to m. It drops the spinner tick, which waits.
func runSoloistWork(m *setupModel, cmd tea.Cmd) {
	for cmd != nil {
		_, cmd = m.Update(cmd().(tea.BatchMsg)[1]())
	}
}

// submitSoloistForm is startSoloistForm with the check done.
func submitSoloistForm(t *testing.T, values map[string]string) *setupModel {
	t.Helper()
	m, cmd := startSoloistForm(t, values)
	if cmd != nil && (m.stage != stageValidating || !m.soloistRunning()) {
		t.Fatalf("stage during the check = %v, running = %v, want a running check", m.stage, m.soloistRunning())
	}
	runSoloistWork(m, cmd)
	return m
}

func TestSpotifySoloistSetupInstallAndPairFlow(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	t.Setenv("SOLOIST_API_KEY", "secret-key")
	stubSoloistSetupSeams(t)

	installed := false
	paired := false
	soloistSupported = func() bool { return true }
	soloistDownloadURL = func() (string, error) {
		return "https://soloist-builds.spotifycdn.com/soloist_release_x86_64.tar.gz", nil
	}
	soloistManagedPath = func() (string, error) { return "/home/user/.local/share/cliamp/soloist/soloist", nil }
	soloistDataDir = func() (string, error) { return t.TempDir(), nil }
	soloistResolveBinary = func(string) (string, error) {
		if !installed {
			return "", spotify.ErrSoloistNotInstalled
		}
		return "/fake/soloist", nil
	}
	soloistCheckVersion = func(context.Context, string) (spotify.SoloistBuildInfo, error) {
		return spotify.SoloistBuildInfo{Raw: "Soloist 1.4.0"}, nil
	}
	soloistDownload = func(context.Context, func(int64, int64)) (string, error) {
		installed = true
		return "/fake/soloist", nil
	}
	soloistHasSession = func(string) bool { return paired }
	soloistPair = func(_ context.Context, opts spotify.SoloistOptions) error {
		if opts.APIKey != "secret-key" || opts.DeviceName != "Living Room" {
			return errors.New("unexpected pair options")
		}
		paired = true
		return nil
	}

	m := newSetupModel()
	m.startProvider(spotifySetupIndex(t, m))
	// Option 2 is "soloist".
	m.pickerCursor = 2
	m.handleKey(keyPress(tea.KeyEnter, ""))
	if m.stage != stageForm {
		t.Fatalf("stage = %v, want stageForm", m.stage)
	}

	m.values["soloist_api_key"] = "$SOLOIST_API_KEY"
	m.values["soloist_device"] = "Living Room"
	m.values["soloist_quality"] = "lossless"
	m.submitForm()

	// Missing binary triggers the install prompt.
	if m.stage != stageSoloistPrompt || m.soloist.prompt != soloistPromptInstall {
		t.Fatalf("stage=%v prompt=%v, want stageSoloistPrompt/install", m.stage, m.soloist.prompt)
	}
	if view := m.viewSoloistPrompt(); !strings.Contains(view, "Install Spotify Soloist?") {
		t.Fatalf("install prompt view missing title:\n%s", view)
	}

	// Accept install -> downloads binary -> prompts to pair.
	_, cmd := m.handleKey(keyPress('y', "y"))
	if m.stage != stageValidating || !m.soloistRunning() || cmd == nil {
		t.Fatalf("after y: stage=%v running=%v cmd=%v", m.stage, m.soloistRunning(), cmd != nil)
	}
	runSoloistWork(m, cmd)
	if !installed {
		t.Fatal("download did not run")
	}
	if m.stage != stageSoloistPrompt || m.soloist.prompt != soloistPromptPair {
		t.Fatalf("after install: stage=%v prompt=%v, want pair prompt", m.stage, m.soloist.prompt)
	}

	// Accept pair -> pairs -> result screen.
	_, cmd = m.handleKey(keyPress('y', "y"))
	if m.stage != stageValidating || !m.soloistRunning() || cmd == nil {
		t.Fatalf("after pair y: stage=%v running=%v cmd=%v", m.stage, m.soloistRunning(), cmd != nil)
	}
	for _, c := range cmd().(tea.BatchMsg) {
		if msg, ok := c().(soloistPairDoneMsg); ok {
			m.Update(msg)
		}
	}
	if !paired {
		t.Fatal("pair did not run")
	}
	if m.stage != stageResult || !strings.Contains(m.resultText, "paired") {
		t.Fatalf("final stage=%v result=%q", m.stage, m.resultText)
	}

	// Verify saved config round-trips properly.
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if !cfg.Spotify.UsesSoloist() || cfg.Spotify.SoloistAPIKey != "secret-key" || cfg.Spotify.SoloistDevice != "Living Room" || cfg.Spotify.SoloistQuality != "lossless" {
		t.Fatalf("saved Spotify config = %+v", cfg.Spotify)
	}
}

func TestSpotifySoloistSetupSkipInstallAndExpiredPrompt(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	stubSoloistSetupSeams(t)

	soloistSupported = func() bool { return true }
	soloistDownloadURL = func() (string, error) { return "https://example/soloist.tar.gz", nil }
	soloistManagedPath = func() (string, error) { return "/tmp/soloist", nil }
	soloistDataDir = func() (string, error) { return t.TempDir(), nil }
	soloistHasSession = func(string) bool { return false }

	t.Run("skip install goes to result with CLI hint", func(t *testing.T) {
		soloistResolveBinary = func(string) (string, error) { return "", spotify.ErrSoloistNotInstalled }
		m := newSetupModel()
		m.startProvider(spotifySetupIndex(t, m))
		m.pickerCursor = 2
		m.handleKey(keyPress(tea.KeyEnter, ""))
		m.values["soloist_api_key"] = "my-key"
		m.submitForm()
		if m.stage != stageSoloistPrompt || m.soloist.prompt != soloistPromptInstall {
			t.Fatalf("stage=%v prompt=%v", m.stage, m.soloist.prompt)
		}
		m.handleKey(keyPress('n', "n"))
		if m.stage != stageResult || !strings.Contains(m.resultNote, "cliamp spotify soloist install") {
			t.Fatalf("after skip: stage=%v note=%q", m.stage, m.resultNote)
		}
	})

	t.Run("expired build prompts update", func(t *testing.T) {
		soloistResolveBinary = func(string) (string, error) { return "/fake/soloist", nil }
		soloistCheckVersion = func(context.Context, string) (spotify.SoloistBuildInfo, error) {
			return spotify.SoloistBuildInfo{Expired: true}, spotify.ErrSoloistExpired
		}
		m := submitSoloistForm(t, nil)
		if m.stage != stageSoloistPrompt || m.soloist.prompt != soloistPromptUpdate {
			t.Fatalf("stage=%v prompt=%v, want update prompt", m.stage, m.soloist.prompt)
		}
	})

	t.Run("expired build in soloist_path names that setting", func(t *testing.T) {
		m := submitSoloistForm(t, map[string]string{"soloist_path": "/opt/soloist"})
		if m.stage != stageResult || !m.resultWarning || !strings.Contains(m.resultNote, "path in soloist_path") {
			t.Fatalf("stage=%v warning=%v note=%q, want a note about soloist_path", m.stage, m.resultWarning, m.resultNote)
		}
	})

	t.Run("rejects invalid quality", func(t *testing.T) {
		m := newSetupModel()
		m.startProvider(spotifySetupIndex(t, m))
		m.pickerCursor = 2
		m.handleKey(keyPress(tea.KeyEnter, ""))
		m.values["soloist_api_key"] = "my-key"
		m.values["soloist_quality"] = "ultra"
		m.submitForm()
		if m.stage != stageForm || m.formErr == nil {
			t.Fatalf("invalid quality was not rejected: stage=%v err=%v", m.stage, m.formErr)
		}
	})
}

// The check starts Soloist. A build that does not start must not count as
// ready, and a slow start must not block the wizard.
func TestSpotifySoloistSetupChecksBinary(t *testing.T) {
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(t.TempDir(), "config"))
	stubSoloistSetupSeams(t)
	soloistSupported = func() bool { return true }
	soloistDataDir = func() (string, error) { return t.TempDir(), nil }
	soloistDownload = func(context.Context, func(int64, int64)) (string, error) { return "/fake/soloist", nil }
	soloistHasSession = func(string) bool { return true }

	const ready = "Saved [spotify] section (Soloist ready and paired)."
	const installed = "Saved [spotify] section (Soloist installed and paired)."
	for _, tt := range []struct {
		name    string
		install bool
		err     error
		want    string
	}{
		{name: "ready", want: ready},
		{name: "broken", err: errors.New("exec format error")},
		{name: "installed", install: true, want: installed},
		{name: "installed and broken", install: true, err: errors.New("exec format error")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			soloistResolveBinary = func(string) (string, error) {
				if tt.install {
					return "", spotify.ErrSoloistNotInstalled
				}
				return "/fake/soloist", nil
			}
			soloistCheckVersion = func(context.Context, string) (spotify.SoloistBuildInfo, error) {
				return spotify.SoloistBuildInfo{}, tt.err
			}
			m := submitSoloistForm(t, nil)
			if tt.install {
				_, cmd := m.handleKey(keyPress('y', "y"))
				runSoloistWork(m, cmd)
			}
			if m.stage != stageResult || m.resultWarning != (tt.err != nil) {
				t.Fatalf("stage = %v, warning = %v, want a result with warning = %v", m.stage, m.resultWarning, tt.err != nil)
			}
			if tt.err == nil && m.resultText != tt.want {
				t.Errorf("result = %q, want %q", m.resultText, tt.want)
			}
			if tt.err != nil && !strings.Contains(m.resultNote, tt.err.Error()) {
				t.Errorf("note = %q, want the error %q", m.resultNote, tt.err)
			}
		})
	}

	for name, install := range map[string]bool{"cancelled": false, "cancelled after the install": true} {
		t.Run(name, func(t *testing.T) {
			soloistResolveBinary = func(string) (string, error) {
				if install {
					return "", spotify.ErrSoloistNotInstalled
				}
				return "/fake/soloist", nil
			}
			var checkErr error
			soloistCheckVersion = func(ctx context.Context, _ string) (spotify.SoloistBuildInfo, error) {
				checkErr = ctx.Err()
				return spotify.SoloistBuildInfo{}, checkErr
			}
			m, cmd := startSoloistForm(t, nil)
			if install {
				_, cmd = m.handleKey(keyPress('y', "y"))
				_, cmd = m.Update(cmd().(tea.BatchMsg)[1]()) // the download
			}
			m.handleKey(keyPress(tea.KeyEscape, ""))
			runSoloistWork(m, cmd)
			if checkErr == nil {
				t.Error("Esc did not cancel the check")
			}
			if m.stage != stageResult || m.resultWarning || !strings.Contains(m.resultNote, "cliamp spotify soloist status") {
				t.Errorf("stage = %v, warning = %v, note = %q, want the note about the cancelled check", m.stage, m.resultWarning, m.resultNote)
			}
		})
	}
}
