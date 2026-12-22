//go:build linux

package player

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

const audioDeviceCmdTimeout = 5 * time.Second

func pactlCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "pactl", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	return cmd
}

// listSinkInputs returns the streams of all programs from pactl.
func listSinkInputs() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), audioDeviceCmdTimeout)
	defer cancel()
	out, err := pactlCommand(ctx, "list", "sink-inputs").Output()
	return string(out), err
}

// ListAudioDevices returns the system default output and the output sinks via
// pactl. Works on PulseAudio and PipeWire. selected is the device that the
// user chose.
//
// The active device is the one that plays. It can differ from selected, because
// a device can be disconnected and a mixer can move the stream.
func ListAudioDevices(selected string) ([]AudioDevice, error) {
	ctxDefault, cancelDefault := context.WithTimeout(context.Background(), audioDeviceCmdTimeout)
	defer cancelDefault()
	defaultSink := ""
	if out, err := pactlCommand(ctxDefault, "get-default-sink").Output(); err == nil {
		defaultSink = strings.TrimSpace(string(out))
	}

	ctxList, cancelList := context.WithTimeout(context.Background(), audioDeviceCmdTimeout)
	defer cancelList()
	out, err := pactlCommand(ctxList, "list", "sinks").Output()
	if err != nil {
		return nil, fmt.Errorf("pactl: %w (is PulseAudio/PipeWire running?)", err)
	}

	var devices []AudioDevice
	var cur *AudioDevice

	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Sink #") {
			idx, _ := strconv.Atoi(strings.TrimPrefix(line, "Sink #"))
			devices = append(devices, AudioDevice{Index: idx})
			cur = &devices[len(devices)-1]
		} else if cur != nil {
			if key, val, ok := strings.Cut(line, ": "); ok {
				switch key {
				case "Name":
					cur.Name = val
				case "Description":
					cur.Description = val
				}
			}
		}
	}
	if len(devices) == 0 {
		return nil, nil
	}

	systemDefault := AudioDevice{Index: -1, Name: DefaultAudioDevice, Description: "System default"}
	def := slices.IndexFunc(devices, func(d AudioDevice) bool { return d.Name == defaultSink })
	if def >= 0 {
		systemDefault.Description += " (" + devices[def].Description + ")"
	}
	active := def // a new stream plays there
	if inputs, err := listSinkInputs(); err == nil {
		_, sink := findCliampSinkInput(inputs, strconv.Itoa(os.Getpid()))
		if i := slices.IndexFunc(devices, func(d AudioDevice) bool { return d.Index == sink }); i >= 0 {
			active = i
		}
	}
	if active == def && IsDefaultAudioDevice(selected) {
		systemDefault.Active = true
	} else if active >= 0 {
		devices[active].Active = true
	}

	devices = slices.DeleteFunc(devices, func(d AudioDevice) bool {
		return strings.HasPrefix(d.Name, CaptureSinkPrefix)
	})
	return append([]AudioDevice{systemDefault}, devices...), nil
}

// PrepareAudioDevice sets PIPEWIRE_NODE so the PipeWire ALSA plugin
// routes this process's audio to the named device.
// Must be called before player.New(). Returns a cleanup that restores the env.
func PrepareAudioDevice(device string) func() {
	prev, hadPrev := os.LookupEnv("PIPEWIRE_NODE")
	os.Setenv("PIPEWIRE_NODE", device)
	return func() {
		if hadPrev {
			os.Setenv("PIPEWIRE_NODE", prev)
		} else {
			os.Unsetenv("PIPEWIRE_NODE")
		}
	}
}

// SwitchAudioDevice moves cliamp's audio stream to a different sink. It leaves
// the system default sink alone, so it fails when the sound server has no
// stream of cliamp. With DefaultAudioDevice, the stream follows the system
// default sink again.
func SwitchAudioDevice(deviceName string) error {
	if strings.HasPrefix(deviceName, CaptureSinkPrefix) {
		return fmt.Errorf("%s is a cliamp capture sink: playing into it makes an audio loop", deviceName)
	}
	toDefault := IsDefaultAudioDevice(deviceName)
	if toDefault {
		// A move to the default sink also clears the device that the sound
		// server stored for the stream.
		deviceName = "@DEFAULT_SINK@"
	}
	inputs, err := listSinkInputs()
	if err != nil {
		return fmt.Errorf("pactl: %w", err)
	}

	sinkInputIdx, _ := findCliampSinkInput(inputs, strconv.Itoa(os.Getpid()))
	if sinkInputIdx < 0 {
		if toDefault {
			return nil
		}
		return switchError(deviceName, errors.New("cliamp has no stream in PipeWire or PulseAudio"))
	}
	ctxMove, cancelMove := context.WithTimeout(context.Background(), audioDeviceCmdTimeout)
	defer cancelMove()
	cmd := pactlCommand(ctxMove, "--", "move-sink-input",
		strconv.Itoa(sinkInputIdx), deviceName)
	if out, err := cmd.CombinedOutput(); err != nil {
		err = fmt.Errorf("move-sink-input: %s (%w)", strings.TrimSpace(string(out)), err)
		if toDefault {
			return err
		}
		return switchError(deviceName, err)
	}
	return nil
}

// switchError returns err, the reason that a switch to deviceName failed, or
// ErrDeviceNotFound when the sound server lists no such device. pactl has one
// error for both cases.
func switchError(deviceName string, err error) error {
	devices, listErr := ListAudioDevices("")
	if listErr != nil || len(devices) == 0 || slices.ContainsFunc(devices, func(d AudioDevice) bool { return d.Name == deviceName }) {
		return err
	}
	return fmt.Errorf("device %q %w", deviceName, ErrDeviceNotFound)
}

// findCliampSinkInput scans pactl sink-input output and prioritizes an exact
// PID match over a binary or application name fallback match. It returns the
// index of the stream and the index of its sink, or -1 and -1.
func findCliampSinkInput(output, pidStr string) (input, sink int) {
	fallbackIdx, fallbackSink := -1, -1
	currentIdx, currentSink := 0, -1
	hasEntry := false
	props := map[string]string{}

	checkEntry := func() bool {
		if !hasEntry {
			return false
		}
		if props["application.process.id"] == pidStr {
			return true
		}
		if fallbackIdx < 0 && matchCliampFallback(props) {
			fallbackIdx, fallbackSink = currentIdx, currentSink
		}
		return false
	}

	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Sink Input #") {
			if checkEntry() {
				return currentIdx, currentSink
			}
			currentIdx, _ = strconv.Atoi(strings.TrimPrefix(line, "Sink Input #"))
			currentSink = -1
			props = map[string]string{}
			hasEntry = true
			continue
		}
		if val, ok := strings.CutPrefix(line, "Sink: "); ok {
			if idx, err := strconv.Atoi(val); err == nil {
				currentSink = idx
			}
			continue
		}
		if key, val, ok := strings.Cut(line, "="); ok {
			props[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(val), `"`)
		}
	}
	if checkEntry() {
		return currentIdx, currentSink
	}
	return fallbackIdx, fallbackSink
}

func matchCliampFallback(props map[string]string) bool {
	if strings.EqualFold(props["application.process.binary"], "cliamp") {
		return true
	}
	return strings.Contains(strings.ToLower(props["application.name"]), "cliamp")
}
