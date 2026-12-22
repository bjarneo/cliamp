//go:build linux

package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestPlaybackControls drives one headless player through the playback
// commands and checks the state and the audio output after each one.
func TestPlaybackControls(t *testing.T) {
	e := newEnv(t)
	lib := fx.library
	p := e.startDaemon("--auto-play", fx.libraryDir)

	t.Log("auto-play starts the first track of the directory")
	s := e.waitState("auto-play", func(s state) bool { return s.Player.State == "playing" && s.title() == lib[0].title })
	if s.Queue.Length != len(lib) || s.Queue.Index != 0 || !s.Player.Seekable || !near(s.Player.Duration, lib[0].secs, 0.1) {
		t.Fatalf("state after auto-play = %s, want 4 tracks, index 0, seekable, 60 s", s)
	}
	e.sink.waitTone(t, 0, lib[0].freq, 10*time.Second)

	t.Log("a second daemon exits and leaves the first one running")
	r := e.fails("--daemon", fx.libraryDir)
	if !strings.Contains(r.stderr+r.stdout, "already running") {
		t.Errorf("second daemon output does not name the running instance\n%s", r)
	}
	if e.state().Player.State != "playing" {
		t.Fatal("the second daemon changed the running player")
	}

	t.Log("pause stops the audio and holds the position")
	e.ok("pause")
	paused := e.waitState("pause", func(s state) bool { return s.Player.State == "paused" })
	e.sink.waitQuiet(t, 5*time.Second)
	time.Sleep(700 * time.Millisecond)
	if again := e.state(); again.Player.State != "paused" || !near(again.Player.Position, paused.Player.Position, 0.05) {
		t.Fatalf("position moved while paused: %s, then %s", paused, again)
	}

	t.Log("play resumes at the paused position")
	mark := e.sink.mark()
	e.ok("play")
	resumed := e.waitState("resume", func(s state) bool { return s.Player.State == "playing" })
	if resumed.Player.Position < paused.Player.Position-0.05 || resumed.Player.Position > paused.Player.Position+3 {
		t.Fatalf("resume position = %.2f, want about %.2f", resumed.Player.Position, paused.Player.Position)
	}
	e.sink.waitTone(t, mark, lib[0].freq, 5*time.Second)

	t.Log("toggle pauses and plays")
	e.ok("toggle")
	e.waitState("toggle to paused", func(s state) bool { return s.Player.State == "paused" })
	e.ok("toggle")
	e.waitState("toggle to playing", func(s state) bool { return s.Player.State == "playing" })

	t.Log("next plays the second track")
	mark = e.sink.mark()
	e.ok("next")
	e.waitState("next", func(s state) bool {
		return s.Player.State == "playing" && s.Queue.Index == 1 && s.title() == lib[1].title
	})
	e.sink.waitTone(t, mark, lib[1].freq, 5*time.Second)

	t.Log("prev in the first 3 seconds plays the previous track")
	mark = e.sink.mark()
	e.do("player.seek", map[string]any{"position": 0})
	e.ok("prev")
	e.waitState("prev", func(s state) bool { return s.Queue.Index == 0 && s.title() == lib[0].title })
	e.sink.waitTone(t, mark, lib[0].freq, 5*time.Second)

	t.Log("prev after 3 seconds restarts the track")
	e.do("player.seek", map[string]any{"position": 6})
	e.waitState("seek to 6 s", func(s state) bool { return s.Player.Position >= 6 })
	e.ok("prev")
	e.waitState("restart", func(s state) bool { return s.Queue.Index == 0 && s.Player.Position < 2.5 })

	t.Log("seek moves relative to the position, and player.seek with position to a time")
	// A paused player holds the position, so each result is exact.
	e.ok("pause")
	before := e.waitState("pause before the seeks", func(s state) bool { return s.Player.State == "paused" }).Player.Position
	e.ok("seek", "4")
	e.waitState("seek 4", func(s state) bool { return near(s.Player.Position, before+4, 0.1) })
	e.do("player.seek", map[string]any{"position": 2})
	e.waitState("seek to 2 s", func(s state) bool { return near(s.Player.Position, 2, 0.1) })
	e.ok("seek", "--", "-10")
	e.waitState("seek before the start", func(s state) bool { return s.Player.Position < 0.1 && s.Queue.Index == 0 })
	e.ok("play")
	e.waitState("play after the seeks", func(s state) bool { return s.Player.State == "playing" })

	t.Log("volume changes the output level")
	mark = e.sink.mark()
	full := e.sink.level(t, mark, lib[0].freq)
	e.ok("volume", "-20")
	if v := e.state().Settings.Volume; v != -20 {
		t.Fatalf("volume = %v, want -20", v)
	}
	time.Sleep(time.Second) // let the queued output drain
	quiet := e.sink.level(t, e.sink.mark(), lib[0].freq)
	if ratio := quiet / full; ratio < 0.07 || ratio > 0.14 {
		t.Fatalf("level at -20 dB / level at 0 dB = %.3f (%.4f / %.4f), want about 0.1", ratio, quiet, full)
	}
	e.do("player.volume", map[string]any{"delta": 5})
	if v := e.state().Settings.Volume; v != -15 {
		t.Fatalf("volume after delta +5 = %v, want -15", v)
	}
	// The CLI and the protocol refuse a level above +6 dB. A step up stops
	// at the limit.
	e.fails("volume", "99")
	if f := e.reject("player.volume", map[string]any{"db": 99}); f.Code != "invalid_params" {
		t.Fatalf("player.volume db 99 error = %s, want invalid_params", f.Code)
	}
	if v := e.state().Settings.Volume; v != -15 {
		t.Fatalf("a refused volume changed the volume to %v", v)
	}
	e.ok("volume", "up", "30")
	if v := e.state().Settings.Volume; v != 6 {
		t.Fatalf("volume up 30 = %v, want the +6 dB limit", v)
	}
	e.ok("volume", "0")

	t.Log("speed changes the rate of the position")
	// At speed 2 the track lasts 6 seconds, so the reads and the pause go
	// over the socket and not through a cliamp process each.
	c := e.dial()
	e.do("player.seek", map[string]any{"position": 0})
	e.ok("speed", "2")
	s1, t1 := c.state(), time.Now()
	time.Sleep(2 * time.Second)
	s2, t2 := c.state(), time.Now()
	// The stretch keeps the pitch of the tone.
	e.sink.waitTone(t, e.sink.mark(), lib[0].freq, 3*time.Second)
	// The checks up to the stop step need no playback. A paused player
	// stays on the first track, however long the checks take.
	c.do("player.pause")
	e.waitState("pause after the speed check", func(s state) bool { return s.Player.State == "paused" && s.Queue.Index == 0 })
	if s1.Settings.Speed != 2 || s2.Queue.Index != s1.Queue.Index {
		t.Fatalf("speed 2: %s then %s", s1, s2)
	}
	if rate := (s2.Player.Position - s1.Player.Position) / t2.Sub(t1).Seconds(); rate < 1.8 || rate > 2.2 {
		t.Fatalf("position rate at speed 2 = %.2f, want about 2", rate)
	}
	e.do("player.speed", map[string]any{"delta": -0.75})
	if v := e.state().Settings.Speed; !near(v, 1.25, 0.001) {
		t.Fatalf("speed after delta -0.75 = %v, want 1.25", v)
	}
	e.ok("speed", "1")

	t.Log("shuffle, repeat and mono accept only their values")
	for _, tc := range []struct {
		args  []string
		check func(state) bool
	}{
		{[]string{"shuffle", "on"}, func(s state) bool { return s.Queue.Shuffle }},
		{[]string{"shuffle", "OFF"}, func(s state) bool { return !s.Queue.Shuffle }},
		{[]string{"shuffle"}, func(s state) bool { return s.Queue.Shuffle }},
		{[]string{"shuffle", "toggle"}, func(s state) bool { return !s.Queue.Shuffle }},
		{[]string{"repeat", "all"}, func(s state) bool { return s.Queue.Repeat == "all" }},
		{[]string{"repeat", "one"}, func(s state) bool { return s.Queue.Repeat == "one" }},
		{[]string{"repeat", "cycle"}, func(s state) bool { return s.Queue.Repeat == "off" }},
		{[]string{"repeat", "off"}, func(s state) bool { return s.Queue.Repeat == "off" }},
		{[]string{"mono", "on"}, func(s state) bool { return s.Settings.Mono }},
		{[]string{"mono", "off"}, func(s state) bool { return !s.Settings.Mono }},
	} {
		e.ok(tc.args...)
		if s := e.state(); !tc.check(s) {
			t.Fatalf("cliamp %s: state %s", strings.Join(tc.args, " "), s)
		}
	}
	for _, args := range [][]string{{"shuffle", "maybe"}, {"repeat", "twice"}, {"mono", "both"}} {
		e.fails(args...)
	}
	if s := e.state(); s.Queue.Shuffle || s.Queue.Repeat != "off" || s.Settings.Mono {
		t.Fatalf("an invalid value changed a mode: %s", s)
	}

	t.Log("eq sets a preset or a band, and rejects an unknown preset")
	e.ok("eq", "Rock")
	if s := e.state(); s.Settings.EQ.Preset != "Rock" {
		t.Fatalf("eq Rock: preset %q", s.Settings.EQ.Preset)
	}
	e.ok("eq", "--band", "0", "6")
	if s := e.state(); len(s.Settings.EQ.Bands) != 10 || s.Settings.EQ.Bands[0] != 6 {
		t.Fatalf("eq --band 0 6: bands %v", s.Settings.EQ.Bands)
	}
	presetBefore := e.state().Settings.EQ.Preset
	e.fails("eq", "No Such Preset")
	if s := e.state(); s.Settings.EQ.Preset != presetBefore {
		t.Fatalf("an unknown preset changed the EQ from %q to %q", presetBefore, s.Settings.EQ.Preset)
	}
	e.ok("eq", "Flat")

	t.Log("headless mode has no theme or visualizer methods")
	caps := capabilities(t, e)
	if caps.Mode != "headless" || caps.Protocol != 3 {
		t.Errorf("capabilities = mode %q, protocol %d, want headless and 3", caps.Mode, caps.Protocol)
	}
	for _, want := range []string{"player.play", "queue.list", "provider.search", "playlist.replace", "lyrics.get"} {
		if !slices.Contains(caps.names(), want) {
			t.Errorf("capabilities lack %s", want)
		}
	}
	for _, absent := range []string{"theme.list", "theme.set", "visualizer.list", "visualizer.set", "visualizer.next"} {
		if slices.Contains(caps.names(), absent) {
			t.Errorf("headless capabilities list %s", absent)
		}
	}
	for _, args := range [][]string{{"theme", "default"}, {"vis", "next"}} {
		if r := e.fails(args...); !strings.Contains(r.stderr, "headless mode has no theme or visualizer") {
			t.Errorf("cliamp %s does not give the reason:\n%s", strings.Join(args, " "), r)
		}
	}
	if f := e.reject("theme.set", map[string]any{"name": "nord"}); f.Code != "unavailable" {
		t.Errorf("theme.set in headless mode = %s, want unavailable", f.Code)
	}
	if out := e.ok("theme", "list"); !strings.HasPrefix(strings.TrimSpace(out), "Default - Terminal colors") {
		t.Errorf("theme list does not start with the terminal colors:\n%s", out)
	}
	if out := e.ok("vis", "list"); !strings.Contains(out, "Bars") {
		t.Errorf("vis list lacks Bars:\n%s", out)
	}

	t.Log("status prints the state as text and as JSON")
	text := e.ok("status")
	fields := statusFields(text)
	for label, want := range map[string]string{
		"State": "paused", "Track": lib[0].title, "Volume": "0.0 dB", "Shuffle": "off",
		"Repeat": "off", "Speed": "1.00x", "EQ": "Flat", "Queue": "1 of 4",
	} {
		if fields[label] != want {
			t.Errorf("status %s = %q, want %q:\n%s", label, fields[label], want, text)
		}
	}
	var status struct {
		Player   map[string]any `json:"player"`
		Track    map[string]any `json:"track"`
		Queue    map[string]any `json:"queue"`
		Settings map[string]any `json:"settings"`
	}
	if err := json.Unmarshal([]byte(e.ok("status", "--json")), &status); err != nil {
		t.Fatal(err)
	}
	// A zero value stays in the JSON, so a script can read it.
	for group, keys := range map[string][]string{
		"player":   {"state", "position", "duration"},
		"track":    {"path", "title", "index"},
		"queue":    {"index", "length", "shuffle", "repeat"},
		"settings": {"volume", "speed", "mono"},
	} {
		object := map[string]map[string]any{"player": status.Player, "track": status.Track, "queue": status.Queue, "settings": status.Settings}[group]
		for _, key := range keys {
			if _, ok := object[key]; !ok {
				t.Errorf("status --json %s lacks %q: %v", group, key, object)
			}
		}
	}
	if out := e.ok("status", "--format", "{state} {index}/{length} {title}"); strings.TrimSpace(out) != "paused 1/4 "+lib[0].title {
		t.Errorf("status --format = %q", out)
	}

	t.Log("stop stops the audio, and play starts the track again")
	e.ok("stop")
	e.waitState("stop", func(s state) bool { return s.Player.State == "stopped" })
	e.sink.waitQuiet(t, 5*time.Second)
	mark = e.sink.mark()
	e.ok("play")
	e.waitState("play after stop", func(s state) bool { return s.Player.State == "playing" && s.Player.Position < 2.5 })
	e.sink.waitTone(t, mark, lib[0].freq, 5*time.Second)

	t.Log("SIGTERM exits with status 0 and saves the resume position")
	e.pauseAt(5)
	if code := p.stop(syscall.SIGTERM); code != 0 {
		t.Fatalf("exit status after SIGTERM = %d", code)
	}
	if path, secs := e.savedResume(); path != lib[0].path || secs != 5 {
		t.Fatalf("resume.json has %s at %d s, want %s at 5 s", path, secs, lib[0].path)
	}
	if _, err := os.Stat(filepath.Join(e.config, "cliamp.sock")); err == nil {
		t.Error("the socket file remains after exit")
	}
}

// TestMonoDownmix checks the output samples: a stereo track has different
// channels, and mono makes them equal.
func TestMonoDownmix(t *testing.T) {
	e := newEnv(t)
	e.startDaemon("--auto-play", fx.stereo.path)
	e.waitState("playing", func(s state) bool { return s.Player.State == "playing" })

	stereoDiff := func(from int) float64 {
		var diff float64
		waitFor(t, 10*time.Second, "8 audible windows", func() (bool, string) {
			ws := e.sink.since(from)
			n := 0
			diff = 0
			for _, w := range ws {
				if w.audible() {
					diff = max(diff, w.diff)
					n++
				}
			}
			return n >= 8, e.sink.summary(from)
		})
		return diff
	}
	time.Sleep(500 * time.Millisecond)
	if d := stereoDiff(e.sink.mark()); d < 0.3 {
		t.Fatalf("stereo output has |L-R| up to %.3f, want different channels", d)
	}
	e.ok("mono", "on")
	time.Sleep(time.Second)
	if d := stereoDiff(e.sink.mark()); d > 0.01 {
		t.Fatalf("mono output has |L-R| up to %.3f, want equal channels", d)
	}
	e.ok("mono", "off")
	time.Sleep(time.Second)
	if d := stereoDiff(e.sink.mark()); d < 0.3 {
		t.Fatalf("output after mono off has |L-R| up to %.3f", d)
	}
}

// TestSignalsSaveResume checks that each stop signal ends headless cliamp
// with status 0 and saves the position, and that a restart resumes there.
func TestSignalsSaveResume(t *testing.T) {
	track := fx.library[1]
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			e := newEnv(t)
			p := e.startDaemon("--auto-play", track.path)
			e.waitState("playing", func(s state) bool { return s.Player.State == "playing" })
			e.pauseAt(7)
			if code := p.stop(sig); code != 0 {
				t.Fatalf("exit status = %d", code)
			}
			if path, secs := e.savedResume(); path != track.path || secs != 7 {
				t.Fatalf("resume.json has %s at %d s, want %s at 7 s", path, secs, track.path)
			}

			mark := e.sink.mark()
			e.startDaemon("--auto-play", track.path)
			s := e.waitState("resume", func(s state) bool { return s.Player.State == "playing" && s.Player.Position > 0 })
			if s.Player.Position < 6.9 || s.Player.Position > 10.5 {
				t.Fatalf("restart position = %.2f, want about 7", s.Player.Position)
			}
			e.sink.waitTone(t, mark, track.freq, 5*time.Second)
		})
	}
}

// pauseAt seeks to secs and pauses there, so that the position stays fixed
// however slow the next steps are.
func (e *env) pauseAt(secs float64) {
	e.t.Helper()
	e.ok("pause")
	e.waitState("pause", func(s state) bool { return s.Player.State == "paused" })
	e.do("player.seek", map[string]any{"position": secs})
	e.waitState(fmt.Sprintf("seek to %g s", secs), func(s state) bool { return near(s.Player.Position, secs, 0.1) })
}

// savedResume returns the track and the position in resume.json.
func (e *env) savedResume() (path string, secs int) {
	e.t.Helper()
	var saved struct {
		Path        string `json:"path"`
		PositionSec int    `json:"position_sec"`
	}
	if err := json.Unmarshal([]byte(e.readFile("resume.json")), &saved); err != nil {
		e.t.Fatal(err)
	}
	return saved.Path, saved.PositionSec
}

// TestNohup starts the daemon with nohup. A closed terminal sends SIGHUP, and
// the daemon must keep playing.
func TestNohup(t *testing.T) {
	e := newEnv(t)
	p := e.startCommand("nohup", cliampBin, "--daemon", "--auto-play", fx.libraryDir)
	e.waitSocket(p)
	playing := func(s state) bool { return s.Player.State == "playing" }
	e.waitState("auto-play", playing)
	if err := p.cmd.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if p.exited() {
		t.Fatalf("SIGHUP ended the daemon\n%s", p.out)
	}
	e.waitState("playback after SIGHUP", playing)
	if code := p.stop(syscall.SIGTERM); code != 0 {
		t.Fatalf("exit status after SIGTERM = %d", code)
	}
}

// TestSettingsPersist checks that the player saves its settings to
// config.toml and loads them at the next start.
func TestSettingsPersist(t *testing.T) {
	e := newEnv(t)
	p := e.startDaemon(fx.libraryDir)
	e.ok("shuffle", "on")
	e.ok("repeat", "all")
	e.ok("eq", "Rock")
	e.ok("speed", "1.5")
	e.ok("quit")
	if code := p.wait(15 * time.Second); code != 0 {
		t.Fatalf("exit status = %d", code)
	}
	config := e.readFile("config.toml")
	for _, want := range []string{"shuffle = true", `repeat = "All"`, `eq_preset = "Rock"`, "speed = 1.50"} {
		if !strings.Contains(config, want) {
			t.Errorf("config.toml lacks %q:\n%s", want, config)
		}
	}

	e.startDaemon(fx.libraryDir)
	s := e.state()
	if !s.Queue.Shuffle || s.Queue.Repeat != "all" || s.Settings.EQ.Preset != "Rock" || s.Settings.Speed != 1.5 {
		t.Fatalf("state after restart = %s, want the saved settings", s)
	}
}

// TestSavedDevice checks that cliamp names the output device that it opened.
// It said "default" for a saved device, so nobody saw why the music did not
// play on the default output.
func TestSavedDevice(t *testing.T) {
	for _, tt := range []struct{ config, flag, want string }{
		{want: "default"},
		{config: "laptop", want: "laptop"},
		{config: "laptop", flag: "headphones", want: "headphones"},
		{config: "laptop", flag: "default", want: "default"},
	} {
		t.Run(tt.want+" of "+tt.config+tt.flag, func(t *testing.T) {
			e := newEnv(t)
			var args []string
			if tt.config != "" {
				e.writeConfig(fmt.Sprintf("audio_device = %q\n", tt.config))
			}
			if tt.flag != "" {
				args = []string{"--audio-device", tt.flag}
			}
			e.startDaemon(args...)
			if got, want := e.ok("device"), "Audio device: "+tt.want+"\n"; got != want {
				t.Errorf("cliamp device printed %q, want %q", got, want)
			}
		})
	}
}

// capabilitiesResult is the result of `cliamp remote capabilities`.
type capabilitiesResult struct {
	Protocol int    `json:"protocol"`
	App      string `json:"app"`
	Version  string `json:"version"`
	Mode     string `json:"mode"`
	Methods  []struct {
		Name string `json:"name"`
	} `json:"methods"`
	Topics []string `json:"topics"`
}

// names returns the names of the methods.
func (c capabilitiesResult) names() []string {
	names := make([]string, len(c.Methods))
	for i, m := range c.Methods {
		names[i] = m.Name
	}
	return names
}

// capabilities returns the result of `cliamp remote capabilities`.
func capabilities(t *testing.T, e *env) capabilitiesResult {
	t.Helper()
	var caps capabilitiesResult
	out := e.ok("remote", "capabilities")
	if err := json.Unmarshal([]byte(out), &caps); err != nil {
		t.Fatalf("capabilities: %v: %s", err, tail(out, 500))
	}
	if len(caps.Methods) < 50 || caps.App != "cliamp" || caps.Version != wantVersion {
		t.Fatalf("capabilities = app %q, version %q, %d methods", caps.App, caps.Version, len(caps.Methods))
	}
	return caps
}

// statusFields returns the value of each "Label: value" line of the text of
// `cliamp status`.
func statusFields(text string) map[string]string {
	fields := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		if label, value, ok := strings.Cut(line, ":"); ok {
			fields[strings.TrimSpace(label)] = strings.TrimSpace(value)
		}
	}
	return fields
}

// TestNoAudioDevice starts a daemon while no audio device opens. A daemon from
// cron or autostart shows no output, so cliamp.log names the reason too.
func TestNoAudioDevice(t *testing.T) {
	e := newEnv(t)
	// Without the system configuration, ALSA knows no device of the machine.
	empty := filepath.Join(e.root, "asound.conf")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.setVar("ALSA_CONFIG_PATH=" + empty)
	r := e.fails("--daemon")
	const reason = "ALSA error at snd_pcm_open"
	if r.code != 1 || !strings.Contains(r.stderr, reason) {
		t.Errorf("want exit status 1 and %q:\n%s", reason, r)
	}
	log := strings.TrimSpace(e.readFile("cliamp.log"))
	if last := log[strings.LastIndexByte(log, '\n')+1:]; !strings.Contains(last, "level=ERROR") || !strings.Contains(last, reason) {
		t.Errorf("the last line of cliamp.log = %q, want an error with %q", last, reason)
	}
}
