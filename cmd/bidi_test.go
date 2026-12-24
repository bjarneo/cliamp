package cmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/external/radio"
	"github.com/bjarneo/cliamp/history"
	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/theme"
)

// arName is سلام, which holds a lam-alef, and arNameV is how it must reach a
// terminal without right-to-left support.
const (
	arName  = "\u0633\u0644\u0627\u0645"
	arNameV = "\uFEE1\uFEFC\uFEB3"
)

func setTerminal(t *testing.T, terminal, on bool) {
	t.Helper()
	oldTerminal, oldBidi, oldWidth := isTerminal, terminalBidi, terminalWidth
	isTerminal = func(io.Writer) bool { return terminal }
	terminalBidi = func() bool { return on }
	terminalWidth = func(io.Writer) int { return 0 }
	t.Cleanup(func() { isTerminal, terminalBidi, terminalWidth = oldTerminal, oldBidi, oldWidth })
}

func TestDisplay(t *testing.T) {
	text := "  12. " + bidi.Field(arName) + "  (3 hours ago)"
	tests := []struct {
		name         string
		terminal, on bool
		want         string
	}{
		{"terminal", true, true, "  12. " + arNameV + "   (3 hours ago)"},
		{"terminal that orders text", true, false, "  12. " + arName + "  (3 hours ago)"},
		{"pipe", false, true, "  12. " + arName + "  (3 hours ago)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setTerminal(t, tt.terminal, tt.on)
			if got := Display(nil, text); got != tt.want {
				t.Errorf("Display = %+q, want %+q", got, tt.want)
			}
		})
	}
	if isTerminal(&bytes.Buffer{}) {
		t.Error("a buffer is no terminal")
	}
}

// A long title breaks before it changes order, so its start stays on the first
// row.
func TestDisplayBreaksLongLines(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat(arName+" ", 6))
	text := bidi.Sprintf("  1. %s\n", long) + strings.Repeat("x", 40) + "\n"
	setTerminal(t, true, true)
	terminalWidth = func(io.Writer) int { return 20 }
	got := strings.Split(Display(nil, text), "\n")
	want := []string{"  1. " + arNameV + " " + arNameV + " " + arNameV, arNameV + " " + arNameV + " " + arNameV, strings.Repeat("x", 40), ""}
	for i := range got {
		got[i] = strings.TrimRight(got[i], " ")
		if w := ansi.StringWidth(got[i]); w > 20 && i != 2 {
			t.Errorf("line %d has %d cells", i, w)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("lines = %+q, want %+q", got, want)
	}

	setTerminal(t, false, true)
	terminalWidth = func(io.Writer) int { return 20 }
	if got, want := Display(nil, text), bidi.Strip(text); got != want {
		t.Errorf("pipe gets %+q, want %+q", got, want)
	}
}

// The messages of the playlist commands show names in the order of the
// terminal, and in stored order in a pipe.
func TestPlaylistMessagesOrderNames(t *testing.T) {
	const name, nameV = "\u0639\u0645\u0631  \u0628", "\uFE8F  \uFEAE\uFEE4\uFECB"
	for _, terminal := range []bool{true, false} {
		t.Run(fmt.Sprintf("terminal %t", terminal), func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(dir, "config"))
			setTerminal(t, terminal, true)
			first, second := name, name+" 2"
			if terminal {
				first, second = nameV, "2 "+nameV
			}
			for _, step := range []struct {
				run  func() error
				want string
			}{
				{func() error { return PlaylistCreate(name, nil, "", nil) }, fmt.Sprintf("Created empty playlist \"%s\".\n", first)},
				{func() error { return PlaylistRename(name, name+" 2") }, fmt.Sprintf("Renamed playlist \"%s\" to \"%s\".\n", first, second)},
				{func() error { return PlaylistDelete(name + " 2") }, fmt.Sprintf("Deleted playlist \"%s\".\n", second)},
			} {
				if out, err := captureStdout(t, step.run); err != nil || out != step.want {
					t.Errorf("message = %+q, %v, want %+q", out, err, step.want)
				}
			}
		})
	}
}

func TestReportsOrderNamesForATerminal(t *testing.T) {
	now := time.Now()
	entries := []history.Entry{{Track: playlist.Track{Title: arName}, PlayedAt: now.Add(-3 * time.Hour)}}
	stats := statsReport(radio.Summary{Channels: []radio.ChannelSummary{{Name: arName}}})

	for _, terminal := range []bool{true, false} {
		setTerminal(t, terminal, true)
		want := arName
		if terminal {
			want = arNameV
		}
		row := Display(nil, stats)
		if !strings.Contains(row, "\n"+want+" ") || strings.ContainsFunc(row, bidi.IsMark) {
			t.Errorf("terminal %t: stats = %+q", terminal, row)
		}
		line := Display(nil, "  1. "+bidi.Field(entries[0].Track.DisplayName())+"\n")
		if !strings.HasPrefix(line, "  1. "+want) {
			t.Errorf("terminal %t: line = %+q", terminal, line)
		}
	}
}

func TestSetupInputCaret(t *testing.T) {
	const alef, beh, dal = "\u0627", "\u0628", "\u062F"
	s := setupStylesFromTheme(globeTheme(""))
	tests := []struct {
		name   string
		value  string
		cursor int
		maxW   int
		masked bool
		off    bool
		want   string
	}{
		{"start", alef + beh + dal, 0, 20, false, false, "\uFEAA\uFE91\uFE8D▎"},
		{"middle", alef + beh + dal, 2, 20, false, false, "\uFEA9▎\uFE8F\uFE8D"},
		{"end", alef + beh + dal, 3, 20, false, false, "▎\uFEAA\uFE91\uFE8D"},
		{"path", "/m/" + alef + beh + dal, 6, 20, false, false, "/m/\uFEAA\uFE91\uFE8D▎"},
		{"scrolled", strings.Repeat(dal, 20), 20, 8, false, false, ""},
		{"masked", alef + beh, 2, 20, true, false, "••▎"},
		{"value with the mark", alef + beh + "▎" + dal, 4, 20, false, false, "▎\uFEA9▎\uFE8F\uFE8D"},
		{"off", alef + beh + dal, 3, 20, false, true, alef + beh + dal + "▎"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := fieldEditor{field: "k", cursor: len(string([]rune(tt.value)[:tt.cursor])), bidi: !tt.off}
			raw := e.renderInput("k", tt.value, tt.masked, true, tt.maxW, s)
			got := ansi.Strip(bidi.Display(raw, e.bidi))
			if tt.want == "" {
				if !strings.HasPrefix(got, "▎") || !strings.HasSuffix(got, "›") || ansi.StringWidth(got) > tt.maxW {
					t.Errorf("input = %+q", got)
				}
				return
			}
			if got != tt.want {
				t.Errorf("input = %+q, want %+q", got, tt.want)
			}
		})
	}
}

func TestSetupAndGlobeFrames(t *testing.T) {
	setupTestDir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", setupTestDir)
	if err := os.WriteFile(filepath.Join(setupTestDir, "config.toml"), []byte("bidi = \"on\"\ninitial_directory = \"/m/"+arName+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newSetupModel()
	if !m.bidi || !m.editor.bidi {
		t.Fatal("setup ignores the bidi key")
	}

	g := newTestGlobeModel(t)
	g.bidi = true
	g.width, g.height = 100, 30
	s := sampleSummary()
	for i := range s.Channels {
		s.Channels[i].Name = arName
	}
	g.apply(s)
	frame := ansi.Strip(g.View().Content)
	if !strings.Contains(frame, arNameV) || strings.ContainsFunc(frame, bidi.IsMark) || bidi.HasRTL(strings.ReplaceAll(frame, arNameV, "")) {
		t.Errorf("globe frame:\n%s", frame)
	}
}

// A name with two spaces is one text in each place that shows it.
func TestSetupAndGlobeNamesAreOneText(t *testing.T) {
	const name, nameV = "\u05D0\u05D1  \u05D2\u05D3", "\u05D3\u05D2  \u05D1\u05D0"
	t.Setenv("CLIAMP_CONFIG_DIR", t.TempDir())
	m := newSetupModel()
	m.activeTheme = theme.Theme{Name: name, Accent: "#ff8800"}
	m.cfg.Visualizer = name
	m.appearance = appearanceState{themes: []theme.Theme{m.activeTheme}, visModes: []string{name}}

	live, allTime := newTestGlobeModel(t), newTestGlobeModel(t)
	s := sampleSummary()
	s.Channels = []radio.ChannelSummary{{Name: name, Listeners: 5}}
	live.summary = s
	s.Channels = []radio.ChannelSummary{{Name: name, Sessions: 5}}
	allTime.summary = s

	for _, tt := range []struct {
		name, text string
		want       int
	}{
		{"menu badge", m.renderMenuEntryRow(menuEntry{kind: menuGeneral, id: "appearance", title: "Appearance"}, false, 60), 1},
		{"menu detail", m.renderGeneralDetail("appearance", 60, 20), 2},
		{"theme preview", m.renderThemePreviewPane(60, 20), 2},
		{"busiest channel now", strings.Join(live.renderSide(globeSideWidth, 40), "\n"), 2},
		{"busiest channel of all time", strings.Join(allTime.renderSide(globeSideWidth, 40), "\n"), 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := ansi.Strip(bidi.Frame(tt.text)); strings.Count(got, nameV) != tt.want {
				t.Errorf("want %d of %+q in:\n%s", tt.want, nameV, got)
			}
		})
	}
}
