//go:build windows

package player

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const audioDeviceCmdTimeout = 5 * time.Second

// Windows has no command for its audio outputs, so the scripts use the
// PowerShell module AudioDeviceCmdlets. They end with one of these exit codes
// when the module or the device is missing.
const (
	exitNoDeviceModule = 3
	exitNoDevice       = 4

	needDeviceModule = `if (-not (Get-Command Get-AudioDevice -ErrorAction SilentlyContinue)) { exit 3 }; `

	// The script writes UTF-8 bytes, because PowerShell writes text in the code
	// page of the console.
	listAudioDevicesScript = needDeviceModule +
		`$l = Get-AudioDevice -List | Where-Object { $_.Type -eq 'Playback' } | ` +
		`ForEach-Object { [string]$_.Default + '|' + $_.ID + '|' + $_.Name }; ` +
		`$b = [Text.Encoding]::UTF8.GetBytes(($l -join [char]10)); ` +
		`[Console]::OpenStandardOutput().Write($b, 0, $b.Length)`

	switchAudioDeviceScript = needDeviceModule +
		`$d = Get-AudioDevice -List | Where-Object { $_.Type -eq 'Playback' -and ` +
		`($_.ID -eq $env:CLIAMP_DEVICE -or $_.Name -eq $env:CLIAMP_DEVICE) } | Select-Object -First 1; ` +
		`if (-not $d) { exit 4 }; ` +
		`Set-AudioDevice -ID $d.ID -ErrorAction Stop | Out-Null`
)

var errNoDeviceModule = errors.New("PowerShell needs the module AudioDeviceCmdlets: run Install-Module AudioDeviceCmdlets -Scope CurrentUser")

// runDeviceScript runs a script for the device with the given name or ID and
// returns its output. The device can be empty.
func runDeviceScript(script, device string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), audioDeviceCmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-Command", script)
	cmd.Env = append(os.Environ(), "CLIAMP_DEVICE="+device)
	out, err := cmd.Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		switch exit.ExitCode() {
		case exitNoDeviceModule:
			return "", errNoDeviceModule
		case exitNoDevice:
			return "", fmt.Errorf("device %q %w", device, ErrDeviceNotFound)
		}
		return "", fmt.Errorf("powershell: %w: %s", err, strings.TrimSpace(string(exit.Stderr)))
	}
	if err != nil {
		return "", fmt.Errorf("powershell: %w", err)
	}
	return string(out), nil
}

// ListAudioDevices lists the audio outputs. cliamp always plays on the system
// default output here, so the selected device is not needed.
func ListAudioDevices(string) ([]AudioDevice, error) {
	out, err := runDeviceScript(listAudioDevicesScript, "")
	if err != nil {
		return nil, err
	}
	var devices []AudioDevice
	for line := range strings.Lines(out) {
		isDefault, device, _ := strings.Cut(strings.TrimSpace(line), "|")
		id, name, ok := strings.Cut(device, "|")
		if !ok {
			continue
		}
		devices = append(devices, AudioDevice{
			Index:       len(devices),
			Name:        id,
			Description: name,
			Active:      isDefault == "True",
		})
	}
	return devices, nil
}

// PrepareAudioDevice is a no-op on Windows. It returns a no-op cleanup.
func PrepareAudioDevice(device string) func() {
	return func() {}
}

// SwitchAudioDevice changes the Windows system default output device. oto moves
// the running stream there. deviceName is the ID or the name of a device.
func SwitchAudioDevice(deviceName string) error {
	_, err := runDeviceScript(switchAudioDeviceScript, deviceName)
	if errors.Is(err, errNoDeviceModule) {
		// nircmd takes the name of a device in the Windows sound settings.
		ctx, cancel := context.WithTimeout(context.Background(), audioDeviceCmdTimeout)
		defer cancel()
		if exec.CommandContext(ctx, "nircmd", "setdefaultsounddevice", deviceName).Run() == nil {
			return nil
		}
	}
	return err
}
