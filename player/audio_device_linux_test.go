//go:build linux

package player

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestFindCliampSinkInputPrioritizesExactPID(t *testing.T) {
	tests := []struct {
		name     string
		output   string
		pid      string
		want     int
		wantSink int
	}{
		{
			name: "exact PID wins over earlier cliamp binary match",
			output: `Sink Input #12
	Sink: 3
	application.name = "cliamp"
	application.process.binary = "cliamp"
	application.process.id = "111"
Sink Input #45
	Sink: 7
	application.name = "cliamp"
	application.process.binary = "cliamp"
	application.process.id = "222"
Sink Input #46
	Sink: 8
	application.name = "Firefox"
`,
			pid:      "222",
			want:     45,
			wantSink: 7,
		},
		{
			name: "falls back to binary name when PID does not match",
			output: `Sink Input #7
	Sink: 3
	application.name = "other"
	application.process.binary = "firefox"
	application.process.id = "111"
Sink Input #19
	Sink: 7
	application.name = "ALSA plug-in"
	application.process.binary = "cliamp"
	application.process.id = "333"
Sink Input #20
	Sink: 8
	application.name = "Firefox"
`,
			pid:      "222",
			want:     19,
			wantSink: 7,
		},
		{
			name: "falls back to application name when binary differs",
			output: `Sink Input #23
	application.name = "Cliamp Audio"
	application.process.binary = "go"
	application.process.id = "333"
`,
			pid:      "222",
			want:     23,
			wantSink: -1,
		},
		{
			name: "no matching sink input returns -1",
			output: `Sink Input #8
	application.name = "Firefox"
	application.process.binary = "firefox"
	application.process.id = "444"
`,
			pid:      "222",
			want:     -1,
			wantSink: -1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, sink := findCliampSinkInput(tt.output, tt.pid); got != tt.want || sink != tt.wantSink {
				t.Fatalf("findCliampSinkInput() = %d, %d, want %d, %d", got, sink, tt.want, tt.wantSink)
			}
		})
	}
}

func TestSwitchAudioDeviceLinux(t *testing.T) {
	myPID := strconv.Itoa(os.Getpid())
	tests := []struct {
		name       string
		sinkInputs string
		deviceName string
		refusal    string // what pactl prints when it refuses the move
		wantArgs   string
		wantErr    string
		notFound   bool
	}{
		{
			name: "move-sink-input passes double dash before leading-dash device",
			sinkInputs: "Sink Input #3\n\tapplication.process.binary = \"cliamp\"\n\tapplication.process.id = \"999999\"\n" +
				"Sink Input #9\n\tapplication.process.id = \"" + myPID + "\"\n",
			deviceName: "-weird-sink",
			wantArgs:   "-- move-sink-input 9 -weird-sink",
		},
		{
			name:       "a device without a stream changes nothing",
			sinkInputs: "Sink Input #1\n\tapplication.name = \"other\"\n\tapplication.process.id = \"999999\"\n",
			deviceName: "speakers",
			wantErr:    "no stream",
		},
		{
			name:       "an unknown device without a stream",
			sinkInputs: "Sink Input #1\n\tapplication.name = \"other\"\n",
			deviceName: "nope",
			wantErr:    `device "nope" not found`,
			notFound:   true,
		},
		{
			name:       "an unknown device",
			sinkInputs: "Sink Input #9\n\tapplication.process.id = \"" + myPID + "\"\n",
			deviceName: "nope",
			refusal:    "Failure: No such entity",
			wantArgs:   "-- move-sink-input 9 nope",
			wantErr:    `device "nope" not found`,
			notFound:   true,
		},
		{
			name:       "the sound server refuses a listed device",
			sinkInputs: "Sink Input #9\n\tapplication.process.id = \"" + myPID + "\"\n",
			deviceName: "speakers",
			refusal:    "Failure: Invalid argument",
			wantArgs:   "-- move-sink-input 9 speakers",
			wantErr:    "move-sink-input: Failure: Invalid argument",
		},
		{
			name:       "the system default clears the stored device",
			sinkInputs: "Sink Input #9\n\tapplication.process.id = \"" + myPID + "\"\n",
			deviceName: "Default",
			wantArgs:   "-- move-sink-input 9 @DEFAULT_SINK@",
		},
		{
			name:       "the system default needs no change without a stream",
			sinkInputs: "Sink Input #1\n\tapplication.name = \"other\"\n",
			deviceName: "default",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "pactl.log")
			inputsPath := filepath.Join(dir, "sink-inputs")
			if err := os.WriteFile(inputsPath, []byte(tt.sinkInputs), 0o600); err != nil {
				t.Fatal(err)
			}
			writeExecutable(t, filepath.Join(dir, "pactl"), `#!/bin/sh
case "$1 $2" in
"list sink-inputs") cat "$TEST_SINK_INPUTS"; exit ;;
"list sinks") printf 'Sink #1\n\tName: speakers\n\tDescription: Speakers\n'; exit ;;
"get-default-sink "*) echo speakers; exit ;;
esac
printf '%s\n' "$*" > "$TEST_PACTL_LOG"
[ -z "$TEST_REFUSAL" ] || { echo "$TEST_REFUSAL"; exit 1; }
`)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("TEST_SINK_INPUTS", inputsPath)
			t.Setenv("TEST_PACTL_LOG", logPath)
			t.Setenv("TEST_REFUSAL", tt.refusal)

			err := SwitchAudioDevice(tt.deviceName)
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("SwitchAudioDevice() error = %v, want %q", err, tt.wantErr)
			}
			if got := errors.Is(err, ErrDeviceNotFound); got != tt.notFound {
				t.Fatalf("errors.Is(%v, ErrDeviceNotFound) = %v, want %v", err, got, tt.notFound)
			}
			raw, err := os.ReadFile(logPath)
			if err != nil && (tt.wantArgs != "" || !os.IsNotExist(err)) {
				t.Fatalf("read pactl log: %v", err)
			}
			if got := strings.TrimSpace(string(raw)); got != tt.wantArgs {
				t.Fatalf("pactl args = %q, want %q", got, tt.wantArgs)
			}
		})
	}
}

// The mark shows where the music plays. The stream of cliamp can be on another
// device than the selected one, because a speaker disconnected or because a
// mixer moved it.
func TestListAudioDevicesMarksThePlayingDevice(t *testing.T) {
	for _, tt := range []struct {
		name     string
		selected string
		sink     string // the sink of the stream, or empty without a stream
		def      string
		want     string // the active device
		wantDesc string // of the system default
	}{
		{name: "follows the system default", sink: "1", def: "laptop", want: "default", wantDesc: "System default (Laptop speakers)"},
		{name: "no stream", def: "bluetooth", want: "default", wantDesc: "System default (Bluetooth box)"},
		{name: "selected device", selected: "laptop", sink: "1", def: "bluetooth", want: "laptop", wantDesc: "System default (Bluetooth box)"},
		{name: "selected device is the default", selected: "laptop", sink: "1", def: "laptop", want: "laptop", wantDesc: "System default (Laptop speakers)"},
		{name: "selected device is disconnected", selected: "headphones", sink: "2", def: "bluetooth", want: "bluetooth", wantDesc: "System default (Bluetooth box)"},
		{name: "a mixer moved the stream", sink: "1", def: "bluetooth", want: "laptop", wantDesc: "System default (Bluetooth box)"},
		{name: "stream on no sink", sink: "4294967295", def: "bluetooth", want: "default", wantDesc: "System default (Bluetooth box)"},
		{name: "unknown default", want: "default", wantDesc: "System default"},
		{name: "unknown default and a selected device", selected: "laptop", want: "", wantDesc: "System default"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeExecutable(t, filepath.Join(dir, "pactl"), `#!/bin/sh
case "$1 $2" in
"get-default-sink "*) echo "$TEST_DEFAULT" ;;
"list sinks") printf 'Sink #1\n\tName: laptop\n\tDescription: Laptop speakers\nSink #2\n\tName: bluetooth\n\tDescription: Bluetooth box\n' ;;
"list sink-inputs") [ -z "$TEST_SINK" ] || printf 'Sink Input #9\n\tSink: %s\n\tapplication.process.id = "%s"\n' "$TEST_SINK" "$TEST_PID" ;;
esac
`)
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("TEST_DEFAULT", tt.def)
			t.Setenv("TEST_SINK", tt.sink)
			t.Setenv("TEST_PID", strconv.Itoa(os.Getpid()))

			devices, err := ListAudioDevices(tt.selected)
			if err != nil {
				t.Fatal(err)
			}
			var names, active []string
			for _, d := range devices {
				names = append(names, d.Name)
				if d.Active {
					active = append(active, d.Name)
				}
			}
			if got := strings.Join(names, ","); got != "default,laptop,bluetooth" || devices[0].Description != tt.wantDesc {
				t.Errorf("devices = %q with %q first, want the system default, %q, first", got, devices[0].Description, tt.wantDesc)
			}
			if got := strings.Join(active, ","); got != tt.want {
				t.Errorf("active = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestListAudioDevicesSetsCLocaleForPactl(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, "pactl"), `#!/bin/sh
if [ "$LC_ALL" != "C" ]; then
	echo "locale not C: $LC_ALL" >&2
	exit 1
fi
if [ "$1" = "get-default-sink" ]; then
	echo "alsa_output.default"
	exit 0
fi
cat <<'EOF'
Sink #1
	Name: alsa_output.default
	Description: Built-in Audio
EOF
`)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("LC_ALL", "de_DE.UTF-8")

	devices, err := ListAudioDevices("alsa_output.default")
	if err != nil {
		t.Fatalf("ListAudioDevices() error = %v", err)
	}
	if len(devices) != 2 || devices[1].Name != "alsa_output.default" || !devices[1].Active {
		t.Fatalf("ListAudioDevices() = %+v, want 1 active device after the system default", devices)
	}
}

func TestListAudioDevicesHidesCaptureSinks(t *testing.T) {
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, "pactl"), `#!/bin/sh
if [ "$1" = "get-default-sink" ]; then
	echo "speakers"
	exit 0
fi
cat <<'OUT'
Sink #1
	Name: speakers
	Description: Speakers
Sink #2
	Name: cliamp_soloist_4242_1
	Description: cliamp-soloist-capture
Sink #3
	Name: music_soloist_77_1
	Description: music-soloist-capture
OUT
`)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	devices, err := ListAudioDevices("")
	if err != nil {
		t.Fatalf("ListAudioDevices() error = %v", err)
	}
	var names []string
	for _, d := range devices {
		names = append(names, d.Name)
	}
	if got, want := strings.Join(names, ","), "default,speakers,music_soloist_77_1"; got != want {
		t.Fatalf("ListAudioDevices() names = %q, want %q", got, want)
	}
}

func TestSwitchAudioDeviceRefusesCaptureSink(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "pactl.log")
	writeExecutable(t, filepath.Join(dir, "pactl"), `#!/bin/sh
printf '%s\n' "$*" >> "$TEST_PACTL_LOG"
`)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TEST_PACTL_LOG", logPath)

	if err := SwitchAudioDevice(CaptureSinkPrefix + "4242_1"); err == nil {
		t.Fatal("SwitchAudioDevice() error = nil, want an error for a capture sink")
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		raw, _ := os.ReadFile(logPath)
		t.Fatalf("SwitchAudioDevice() ran pactl for a capture sink: %q", raw)
	}
}
