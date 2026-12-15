//go:build darwin

package spotify

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/gopxl/beep/v2"
	"github.com/gopxl/beep/v2/generators"
	"github.com/gopxl/beep/v2/wav"
)

// writeTestTone writes 5 seconds of a 440 Hz stereo tone as a WAV file.
func writeTestTone(t *testing.T) string {
	t.Helper()
	format := beep.Format{SampleRate: 44100, NumChannels: 2, Precision: 2}
	tone, err := generators.SineTone(format.SampleRate, 440)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "tone.wav"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := wav.Encode(f, beep.Take(format.SampleRate.N(5*time.Second), tone), format); err != nil {
		t.Fatal(err)
	}
	return f.Name()
}

// TestSoloistTapCapturesProcessAudio taps afplay in place of Soloist. It
// needs a built cliamp with the System Audio Recording permission, so it runs
// only when CLIAMP_SOLOIST_TAP_BIN names that binary. While the tap reads,
// macOS mutes the tone.
func TestSoloistTapCapturesProcessAudio(t *testing.T) {
	bin := os.Getenv("CLIAMP_SOLOIST_TAP_BIN")
	if bin == "" {
		t.Skip("CLIAMP_SOLOIST_TAP_BIN is not set")
	}
	afplay, err := exec.LookPath("afplay")
	if err != nil {
		t.Skip("afplay not found")
	}
	tone := writeTestTone(t)

	prevExe, prevCmd := soloistTapExe, soloistTapCommand
	soloistTapExe, soloistTapCommand = bin, []string{"spotify", "soloist", "tap"}
	t.Cleanup(func() { soloistTapExe, soloistTapCommand = prevExe, prevCmd })

	play := func() *exec.Cmd {
		t.Helper()
		cmd := exec.Command(afplay, "-v", "0.05", tone)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		return cmd
	}

	capObj, err := newSoloistCapture()
	if err != nil {
		t.Fatal(err)
	}
	defer capObj.Close()
	ring := capObj.Ring()

	// capture attaches to the player and waits for a sample of the tone.
	capture := func(cmd *exec.Cmd) {
		t.Helper()
		if err := capObj.attach(cmd.Process.Pid); err != nil {
			t.Fatalf("attach: %v", err)
		}
		if rate, err := capObj.waitReady(t.Context(), soloistCaptureReadyTimeout); err != nil || rate < 8000 {
			t.Fatalf("waitReady() = %d, %v, want a sample rate", rate, err)
		}
		ring.Reset()
		ring.SetActive(true)
		defer ring.SetActive(false)
		frames := make([][2]float64, 4096)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			for _, f := range frames[:ring.ReadFrames(frames)] {
				if f[0] != 0 && f[1] != 0 {
					return
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("no audio captured (ring error: %v)", ring.Err())
	}

	first := play()
	capture(first)

	// The helper ends with the tapped process and fails the ring.
	_ = first.Process.Kill()
	_ = first.Wait()
	deadline := time.Now().Add(3 * time.Second)
	for ring.Err() == nil {
		if time.Now().After(deadline) {
			t.Fatal("ring did not fail after the tapped process ended")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// attach starts a new helper for the next process and clears the failure.
	capture(play())
	if err := ring.Err(); err != nil {
		t.Fatalf("ring error after the second attach: %v", err)
	}
}
