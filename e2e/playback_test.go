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
// commands and checks the snapshot and the audio output after each one.
func TestPlaybackControls(t *testing.T) {
	e := newEnv(t)
	lib := fx.library
	p := e.startDaemon("--auto-play", fx.libraryDir)

	t.Log("auto-play starts the first track of the directory")
	s := e.waitState("auto-play", func(s snapshot) bool { return s.State == "playing" && s.title() == lib[0].title })
	if s.Total != len(lib) || s.Index != 0 || !s.Seekable || !near(s.Duration, lib[0].secs, 0.1) {
		t.Fatalf("snapshot after auto-play = %s, want 4 tracks, index 0, seekable, 12 s", s)
	}
	e.sink.waitTone(t, 0, lib[0].freq, 10*time.Second)

	t.Log("a second daemon exits and leaves the first one running")
	r := e.fails("--daemon", fx.libraryDir)
	if !strings.Contains(r.stderr+r.stdout, "already running") {
		t.Errorf("second daemon output does not name the running instance\n%s", r)
	}
	if e.state().State != "playing" {
		t.Fatal("the second daemon changed the running player")
	}

	t.Log("pause stops the audio and holds the position")
	e.ok("pause")
	paused := e.waitState("pause", func(s snapshot) bool { return s.State == "paused" })
	e.sink.waitQuiet(t, 5*time.Second)
	time.Sleep(700 * time.Millisecond)
	if again := e.state(); again.State != "paused" || !near(again.Position, paused.Position, 0.05) {
		t.Fatalf("position moved while paused: %s, then %s", paused, again)
	}

	t.Log("play resumes at the paused position")
	mark := e.sink.mark()
	e.ok("play")
	resumed := e.waitState("resume", func(s snapshot) bool { return s.State == "playing" })
	if resumed.Position < paused.Position-0.05 || resumed.Position > paused.Position+3 {
		t.Fatalf("resume position = %.2f, want about %.2f", resumed.Position, paused.Position)
	}
	e.sink.waitTone(t, mark, lib[0].freq, 5*time.Second)

	t.Log("toggle pauses and plays")
	e.ok("toggle")
	e.waitState("toggle to paused", func(s snapshot) bool { return s.State == "paused" })
	e.ok("toggle")
	e.waitState("toggle to playing", func(s snapshot) bool { return s.State == "playing" })

	t.Log("next plays the second track")
	mark = e.sink.mark()
	e.ok("next")
	e.waitState("next", func(s snapshot) bool { return s.State == "playing" && s.Index == 1 && s.title() == lib[1].title })
	e.sink.waitTone(t, mark, lib[1].freq, 5*time.Second)

	t.Log("prev in the first 3 seconds plays the previous track")
	mark = e.sink.mark()
	e.do("seek.absolute", map[string]any{"value": 0})
	e.ok("prev")
	e.waitState("prev", func(s snapshot) bool { return s.Index == 0 && s.title() == lib[0].title })
	e.sink.waitTone(t, mark, lib[0].freq, 5*time.Second)

	t.Log("prev after 3 seconds restarts the track")
	e.do("seek.absolute", map[string]any{"value": 6})
	e.waitState("seek to 6 s", func(s snapshot) bool { return s.Position >= 6 })
	e.ok("prev")
	e.waitState("restart", func(s snapshot) bool { return s.Index == 0 && s.Position < 2.5 })

	t.Log("seek moves relative to the position, seek.absolute to a time")
	// A paused player holds the position, so each result is exact.
	e.ok("pause")
	before := e.waitState("pause before the seeks", func(s snapshot) bool { return s.State == "paused" }).Position
	e.ok("seek", "4")
	e.waitState("seek 4", func(s snapshot) bool { return near(s.Position, before+4, 0.1) })
	e.do("seek.absolute", map[string]any{"value": 2})
	e.waitState("seek.absolute 2", func(s snapshot) bool { return near(s.Position, 2, 0.1) })
	e.ok("seek", "--", "-10")
	e.waitState("seek before the start", func(s snapshot) bool { return s.Position < 0.1 && s.Index == 0 })
	e.ok("play")
	e.waitState("play after the seeks", func(s snapshot) bool { return s.State == "playing" })

	t.Log("volume changes the output level")
	mark = e.sink.mark()
	full := e.sink.level(t, mark, lib[0].freq)
	e.ok("volume", "-20")
	if v := e.state().Volume; v != -20 {
		t.Fatalf("volume = %v, want -20", v)
	}
	time.Sleep(time.Second) // let the queued output drain
	quiet := e.sink.level(t, e.sink.mark(), lib[0].freq)
	if ratio := quiet / full; ratio < 0.07 || ratio > 0.14 {
		t.Fatalf("level at -20 dB / level at 0 dB = %.3f (%.4f / %.4f), want about 0.1", ratio, quiet, full)
	}
	e.do("volume.adjust", map[string]any{"value": 5})
	if v := e.state().Volume; v != -15 {
		t.Fatalf("volume after adjust +5 = %v, want -15", v)
	}
	e.ok("volume", "99")
	if v := e.state().Volume; v != 6 {
		t.Fatalf("volume 99 = %v, want the +6 dB limit", v)
	}
	e.ok("volume", "0")

	t.Log("speed changes the rate of the position")
	// At speed 2 the track lasts 6 seconds, so the reads and the pause go
	// over the socket and not through a cliamp process each.
	c := e.dial()
	e.do("seek.absolute", map[string]any{"value": 0})
	e.ok("speed", "2")
	s1, t1 := c.snapshot(), time.Now()
	time.Sleep(2 * time.Second)
	s2, t2 := c.snapshot(), time.Now()
	// The checks up to the stop step need no playback. A paused player
	// stays on the first track, however long the checks take.
	c.submit("pause")
	e.waitState("pause after the speed check", func(s snapshot) bool { return s.State == "paused" && s.Index == 0 })
	if s1.Speed != 2 || s2.Index != s1.Index {
		t.Fatalf("speed 2: %s then %s", s1, s2)
	}
	if rate := (s2.Position - s1.Position) / t2.Sub(t1).Seconds(); rate < 1.8 || rate > 2.2 {
		t.Fatalf("position rate at speed 2 = %.2f, want about 2", rate)
	}
	e.do("speed.adjust", map[string]any{"value": -0.75})
	if v := e.state().Speed; !near(v, 1.25, 0.001) {
		t.Fatalf("speed after adjust -0.75 = %v, want 1.25", v)
	}
	e.ok("speed", "1")

	t.Log("shuffle, repeat and mono accept only their values")
	for _, tc := range []struct {
		args  []string
		check func(snapshot) bool
	}{
		{[]string{"shuffle", "on"}, func(s snapshot) bool { return s.Shuffle }},
		{[]string{"shuffle", "OFF"}, func(s snapshot) bool { return !s.Shuffle }},
		{[]string{"shuffle"}, func(s snapshot) bool { return s.Shuffle }},
		{[]string{"shuffle", "toggle"}, func(s snapshot) bool { return !s.Shuffle }},
		{[]string{"repeat", "all"}, func(s snapshot) bool { return s.Repeat == "All" }},
		{[]string{"repeat", "one"}, func(s snapshot) bool { return s.Repeat == "One" }},
		{[]string{"repeat", "cycle"}, func(s snapshot) bool { return s.Repeat == "Off" }},
		{[]string{"repeat", "off"}, func(s snapshot) bool { return s.Repeat == "Off" }},
		{[]string{"mono", "on"}, func(s snapshot) bool { return s.Mono }},
		{[]string{"mono", "off"}, func(s snapshot) bool { return !s.Mono }},
	} {
		e.ok(tc.args...)
		if s := e.state(); !tc.check(s) {
			t.Fatalf("cliamp %s: snapshot %s", strings.Join(tc.args, " "), s)
		}
	}
	for _, args := range [][]string{{"shuffle", "maybe"}, {"repeat", "twice"}, {"mono", "both"}} {
		e.fails(args...)
	}
	if s := e.state(); s.Shuffle || s.Repeat != "Off" || s.Mono {
		t.Fatalf("an invalid value changed a mode: %s", s)
	}

	t.Log("eq sets a preset or a band, and rejects an unknown preset")
	e.ok("eq", "Rock")
	if s := e.state(); s.EQPreset != "Rock" {
		t.Fatalf("eq Rock: preset %q", s.EQPreset)
	}
	e.ok("eq", "--band", "0", "6")
	if s := e.state(); len(s.EQBands) != 10 || s.EQBands[0] != 6 {
		t.Fatalf("eq --band 0 6: bands %v", s.EQBands)
	}
	presetBefore := e.state().EQPreset
	e.fails("eq", "No Such Preset")
	if s := e.state(); s.EQPreset != presetBefore {
		t.Fatalf("an unknown preset changed the EQ from %q to %q", presetBefore, s.EQPreset)
	}
	e.ok("eq", "Flat")

	t.Log("headless mode has no theme or visualizer operations")
	ops := capabilities(t, e)
	for _, want := range []string{"play", "queue.list", "provider.search", "playlist.replace", "lyrics"} {
		if !slices.Contains(ops, want) {
			t.Errorf("capabilities lack %s", want)
		}
	}
	for _, absent := range []string{"theme", "vis"} {
		if slices.Contains(ops, absent) {
			t.Errorf("headless capabilities list %s", absent)
		}
	}
	e.fails("theme", "default")
	e.fails("vis", "next")
	if out := e.ok("theme", "list"); !strings.HasPrefix(strings.TrimSpace(out), "Default - Terminal colors") {
		t.Errorf("theme list does not start with the terminal colors:\n%s", out)
	}
	if out := e.ok("vis", "list"); !strings.Contains(out, "Bars") {
		t.Errorf("vis list lacks Bars:\n%s", out)
	}

	t.Log("status prints the state as text and as JSON")
	text := e.ok("status")
	for _, want := range []string{"State: paused", "Track: " + lib[0].title, "Volume: 0 dB", "Shuffle: off", "Repeat: Off", "Speed: 1.00x", "EQ: Flat"} {
		if !strings.Contains(text, want) {
			t.Errorf("status lacks %q:\n%s", want, text)
		}
	}
	var status map[string]any
	if err := json.Unmarshal([]byte(e.ok("status", "--json")), &status); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"position", "volume", "index", "state", "track", "total"} {
		if _, ok := status[key]; !ok {
			t.Errorf("status --json lacks %q: %v", key, status)
		}
	}

	t.Log("stop stops the audio, and play starts the track again")
	e.ok("stop")
	e.waitState("stop", func(s snapshot) bool { return s.State == "stopped" })
	e.sink.waitQuiet(t, 5*time.Second)
	mark = e.sink.mark()
	e.ok("play")
	e.waitState("play after stop", func(s snapshot) bool { return s.State == "playing" && s.Position < 2.5 })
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
	e.waitState("playing", func(s snapshot) bool { return s.State == "playing" })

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
			e.waitState("playing", func(s snapshot) bool { return s.State == "playing" })
			e.pauseAt(7)
			if code := p.stop(sig); code != 0 {
				t.Fatalf("exit status = %d", code)
			}
			if path, secs := e.savedResume(); path != track.path || secs != 7 {
				t.Fatalf("resume.json has %s at %d s, want %s at 7 s", path, secs, track.path)
			}

			mark := e.sink.mark()
			e.startDaemon("--auto-play", track.path)
			s := e.waitState("resume", func(s snapshot) bool { return s.State == "playing" && s.Position > 0 })
			if s.Position < 6.9 || s.Position > 10.5 {
				t.Fatalf("restart position = %.2f, want about 7", s.Position)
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
	e.waitState("pause", func(s snapshot) bool { return s.State == "paused" })
	e.do("seek.absolute", map[string]any{"value": secs})
	e.waitState(fmt.Sprintf("seek to %g s", secs), func(s snapshot) bool { return near(s.Position, secs, 0.1) })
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

// TestSettingsPersist checks that the player saves its settings to
// config.toml and loads them at the next start.
func TestSettingsPersist(t *testing.T) {
	e := newEnv(t)
	p := e.startDaemon(fx.libraryDir)
	e.ok("shuffle", "on")
	e.ok("repeat", "all")
	e.ok("eq", "Rock")
	e.ok("speed", "1.5")
	if code := p.stop(syscall.SIGTERM); code != 0 {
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
	if !s.Shuffle || s.Repeat != "All" || s.EQPreset != "Rock" || s.Speed != 1.5 {
		t.Fatalf("snapshot after restart = %s, want the saved settings", s)
	}
}

// capabilities returns the operation names of `cliamp remote capabilities`.
func capabilities(t *testing.T, e *env) []string {
	t.Helper()
	var caps struct {
		Result []struct {
			Name     string   `json:"name"`
			Required []string `json:"required"`
		} `json:"result"`
	}
	out := e.ok("remote", "capabilities")
	if err := json.Unmarshal([]byte(out), &caps); err != nil {
		t.Fatalf("capabilities: %v: %s", err, tail(out, 500))
	}
	var ops []string
	for _, op := range caps.Result {
		ops = append(ops, op.Name)
	}
	if len(ops) < 50 {
		t.Fatalf("capabilities list %d operations: %v", len(ops), ops)
	}
	return ops
}
