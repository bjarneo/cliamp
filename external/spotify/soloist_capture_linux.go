//go:build linux

package spotify

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/player"
)

const (
	soloistCaptureSampleRate = 44100
	soloistCaptureChannels   = 2
	soloistCaptureRingFrames = soloistCaptureSampleRate / 2 // 500 ms bounded cushion
	soloistCaptureCmdTimeout = 3 * time.Second
)

var soloistSinkSeq atomic.Uint64

// soloistCaptureProbe returns the audio mode of the PCM capture. The mode is
// empty when a tool is missing or the audio server does not respond, and the
// hint then names the cause. Only macOS uses request.
func soloistCaptureProbe(request bool) (mode, hint string) {
	if _, err := exec.LookPath("pactl"); err != nil {
		return "", "audio capture needs pactl on PATH"
	}
	if _, err := exec.LookPath("parec"); err != nil {
		if _, err := exec.LookPath("pw-record"); err != nil {
			return "", "audio capture needs parec or pw-record on PATH"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pactl", "info")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", strings.TrimSpace(fmt.Sprintf("audio capture needs a running PipeWire server. pactl info: %v. %s", err, firstMeaningfulLine(string(out))))
	}
	return "pipewire-capture", ""
}

// soloistCapture owns a private PipeWire/PulseAudio virtual null sink and a
// raw float32le PCM capture subprocess feeding a bounded pcmRing.
type soloistCapture struct {
	sinkName  string
	moduleID  string
	ring      *pcmRing
	cmd       *exec.Cmd
	stdout    io.ReadCloser
	readDone  chan struct{}
	closeOnce sync.Once
}

func newSoloistCapture() (*soloistCapture, error) {
	unloadLostCaptures()
	sinkName := fmt.Sprintf("%s%d_%d", player.CaptureSinkPrefix, os.Getpid(), soloistSinkSeq.Add(1))

	ctx, cancel := context.WithTimeout(context.Background(), soloistCaptureCmdTimeout)
	defer cancel()
	loadCmd := exec.CommandContext(ctx,
		"pactl", "load-module", "module-null-sink",
		"sink_name="+sinkName,
		"rate="+strconv.Itoa(soloistCaptureSampleRate),
		"channels="+strconv.Itoa(soloistCaptureChannels),
		"channel_map=front-left,front-right",
		"sink_properties=device.description=cliamp-soloist-capture",
	)
	loadCmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := loadCmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("create PipeWire capture sink: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	moduleID := strings.TrimSpace(string(out))
	if moduleID == "" {
		return nil, fmt.Errorf("create PipeWire capture sink: empty module id")
	}

	capCmd, toolName, err := buildCaptureCommand(sinkName)
	if err != nil {
		unloadCaptureModule(moduleID)
		return nil, err
	}
	stdout, err := capCmd.StdoutPipe()
	if err != nil {
		unloadCaptureModule(moduleID)
		return nil, fmt.Errorf("pipe %s stdout: %w", toolName, err)
	}
	capCmd.Stderr = io.Discard
	if err := capCmd.Start(); err != nil {
		unloadCaptureModule(moduleID)
		return nil, fmt.Errorf("start %s: %w", toolName, err)
	}

	c := &soloistCapture{
		sinkName: sinkName,
		moduleID: moduleID,
		ring:     newPCMRing(soloistCaptureRingFrames),
		cmd:      capCmd,
		stdout:   stdout,
		readDone: make(chan struct{}),
	}
	applog.Info("spotify: Soloist PipeWire capture active (sink=%s tool=%s)", sinkName, toolName)
	go c.readLoop(toolName)
	return c, nil
}

func buildCaptureCommand(sinkName string) (*exec.Cmd, string, error) {
	if path, err := exec.LookPath("parec"); err == nil {
		cmd := exec.Command(path,
			"--raw",
			"--format=float32le",
			"--rate="+strconv.Itoa(soloistCaptureSampleRate),
			"--channels="+strconv.Itoa(soloistCaptureChannels),
			"--device="+sinkName+".monitor",
			"--latency-msec=40",
			"--client-name=cliamp",
			"--stream-name=soloist-capture",
		)
		return cmd, "parec", nil
	}
	if path, err := exec.LookPath("pw-record"); err == nil {
		cmd := exec.Command(path,
			"--container=raw",
			"--format=f32",
			"--rate="+strconv.Itoa(soloistCaptureSampleRate),
			"--channels="+strconv.Itoa(soloistCaptureChannels),
			"--latency=40ms",
			"--target="+sinkName,
			"-P", "stream.capture.sink=true",
			"-",
		)
		// PIPEWIRE_NODE from audio_device would replace --target.
		cmd.Env = soloistEnv(os.Environ(), sinkName)
		return cmd, "pw-record", nil
	}
	return nil, "", fmt.Errorf("neither parec nor pw-record found on PATH")
}

func (c *soloistCapture) readLoop(toolName string) {
	defer close(c.readDone)
	err := fmt.Errorf("spotify: %s capture ended", toolName)
	if rerr := c.ring.readFloat32LE(c.stdout); rerr != io.EOF {
		err = fmt.Errorf("spotify: %s capture read: %w", toolName, rerr)
	}
	if c.ring.Fail(err) {
		applog.Warn("%v", err)
	}
}

// ended reports whether the capture process is gone, for example after a
// restart of the audio server, which also removes the sink.
func (c *soloistCapture) ended() bool { return c.ring.Err() != nil }

// attach and waitReady serve the macOS tap, which follows the Soloist
// process. The PipeWire sink exists before Soloist starts, so the capture is
// ready at once, at its fixed sample rate.
func (c *soloistCapture) attach(int) error { return nil }

func (c *soloistCapture) waitReady(context.Context, time.Duration) (rate int, err error) {
	return soloistCaptureSampleRate, nil
}

func (c *soloistCapture) SinkName() string {
	if c == nil {
		return ""
	}
	return c.sinkName
}

func (c *soloistCapture) Ring() *pcmRing {
	if c == nil {
		return nil
	}
	return c.ring
}

func (c *soloistCapture) Close() {
	if c == nil {
		return
	}
	c.closeOnce.Do(func() {
		c.ring.Close()
		if c.cmd != nil && c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-c.readDone
		if c.cmd != nil {
			_ = c.cmd.Wait()
		}
		// After a restart of the audio server, the id can belong to a module
		// of another program.
		if captureModules()[c.sinkName] == c.moduleID {
			unloadCaptureModule(c.moduleID)
		}
	})
}

// captureModules returns the module id of each capture sink of cliamp by the
// name of the sink.
func captureModules() map[string]string {
	ctx, cancel := context.WithTimeout(context.Background(), soloistCaptureCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pactl", "list", "short", "modules")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, _ := cmd.Output()
	modules := make(map[string]string)
	for line := range strings.Lines(string(out)) {
		id, args, _ := strings.Cut(line, "\tmodule-null-sink\tsink_name=")
		if name, _, _ := strings.Cut(args, " "); strings.HasPrefix(name, player.CaptureSinkPrefix) {
			modules[name] = id
		}
	}
	return modules
}

// unloadLostCaptures removes the capture sinks of each cliamp that ended
// without a clean quit. The name of a sink holds the process id of its cliamp.
func unloadLostCaptures() {
	for name, id := range captureModules() {
		owner, _, _ := strings.Cut(strings.TrimPrefix(name, player.CaptureSinkPrefix), "_")
		pid, err := strconv.Atoi(owner)
		if err == nil && pid > 0 && syscall.Kill(pid, 0) == syscall.ESRCH {
			unloadCaptureModule(id)
		}
	}
}

func unloadCaptureModule(moduleID string) {
	if moduleID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), soloistCaptureCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pactl", "unload-module", moduleID)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	_ = cmd.Run()
}
