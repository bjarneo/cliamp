//go:build darwin

package spotify

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/applog"
)

const (
	// The ring holds 500 ms at this rate. The tap reports the real rate.
	soloistCaptureSampleRate = 48000
	soloistCaptureRingFrames = soloistCaptureSampleRate / 2

	soloistTapCheckTimeout   = 5 * time.Second
	soloistTapRequestTimeout = 2 * time.Minute
	soloistTapStopTimeout    = 2 * time.Second
)

// soloistTapHelper is one run of the hidden `cliamp spotify soloist tap`
// command. See spawnSoloistTap.
type soloistTapHelper struct {
	proc   *os.Process
	stdin  *os.File // the helper stops when this closes
	stdout *os.File
	stderr *os.File
	exited chan struct{}
}

func startSoloistTapHelper(arg string) (*soloistTapHelper, error) {
	if len(soloistTapCommand) == 0 {
		return nil, errors.New("the tap helper command is not set")
	}
	// One pipe each for stdin, stdout and stderr of the helper.
	var r, w [3]*os.File
	closeAll := func() {
		for _, f := range append(r[:], w[:]...) {
			if f != nil {
				_ = f.Close()
			}
		}
	}
	for i := range r {
		var err error
		if r[i], w[i], err = os.Pipe(); err != nil {
			closeAll()
			return nil, err
		}
	}
	proc, err := spawnSoloistTap([]string{arg}, r[0], w[1], w[2])
	if err != nil {
		closeAll()
		return nil, err
	}
	_ = r[0].Close()
	_ = w[1].Close()
	_ = w[2].Close()
	h := &soloistTapHelper{proc: proc, stdin: w[0], stdout: r[1], stderr: r[2], exited: make(chan struct{})}
	go func() {
		_, _ = proc.Wait()
		close(h.exited)
	}()
	return h, nil
}

func (h *soloistTapHelper) stop() {
	_ = h.stdin.Close()
	select {
	case <-h.exited:
	case <-time.After(soloistTapStopTimeout):
		_ = h.proc.Kill()
		<-h.exited
	}
	_ = h.stdout.Close()
	_ = h.stderr.Close()
}

// soloistTapAccess returns the System Audio Recording permission of cliamp.
// With request, macOS asks the user first when the user has not decided.
func soloistTapAccess(request bool) int {
	arg, timeout := soloistTapArgCheck, soloistTapCheckTimeout
	if request {
		arg, timeout = soloistTapArgRequest, soloistTapRequestTimeout
	}
	h, err := startSoloistTapHelper(arg)
	if err != nil {
		return soloistTapUnsupported
	}
	defer h.stop()
	state := make(chan int, 1)
	go func() {
		out, _ := io.ReadAll(io.LimitReader(h.stdout, 64))
		n, err := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil {
			n = soloistTapUnsupported
		}
		state <- n
	}()
	select {
	case n := <-state:
		return n
	case <-time.After(timeout):
		return soloistTapUnknown
	}
}

// soloistCaptureProbe returns the audio mode of the PCM capture, or an empty
// mode and a hint for the user when cliamp cannot capture. With request,
// macOS asks for the System Audio Recording permission when the user has not
// decided, and this call waits for the answer.
func soloistCaptureProbe(request bool) (mode, hint string) {
	switch soloistTapAccess(request) {
	case soloistTapAuthorized:
		return "coreaudio-tap", ""
	case soloistTapDenied:
		return "", `allow cliamp in System Settings > Privacy & Security > Screen & System Audio Recording, or run "tccutil reset AudioCapture" so that macOS asks again`
	case soloistTapUnknown:
		return "", "cliamp asks for the System Audio Recording permission at the next start"
	default:
		return "", "audio capture needs macOS 14.2 or later"
	}
}

// soloistTap is one tap helper that feeds a pcmRing.
type soloistTap struct {
	helper *soloistTapHelper
	ready  chan struct{} // closed after the helper reported the sample rate
	ended  chan struct{} // closed after the helper output ended
	rate   int           // valid after ready closes
	msg    string        // the last error line of the helper; valid after ended closes
}

func startSoloistTap(pid int, ring *pcmRing) (*soloistTap, error) {
	h, err := startSoloistTapHelper(strconv.Itoa(pid))
	if err != nil {
		return nil, err
	}
	t := &soloistTap{helper: h, ready: make(chan struct{}), ended: make(chan struct{})}
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		sc := bufio.NewScanner(h.stderr)
		for sc.Scan() {
			line := sc.Text()
			if rest, ok := strings.CutPrefix(line, soloistTapReadyPrefix); ok {
				if rate, err := strconv.Atoi(rest); err == nil && rate > 0 && t.rate == 0 {
					t.rate = rate
					applog.Info("spotify: Soloist Core Audio tap active (%d Hz)", rate)
					close(t.ready)
				}
			} else if line = strings.TrimSpace(line); line != "" {
				t.msg = line
			}
		}
	}()
	go func() {
		defer close(t.ended)
		_ = ring.readFloat32LE(h.stdout)
		<-stderrDone
		ring.Fail(t.err())
	}()
	return t, nil
}

// err returns why the helper ended. The stderr reader must be done.
func (t *soloistTap) err() error {
	if t.msg == "" {
		return errors.New("spotify: Soloist audio capture ended")
	}
	return fmt.Errorf("spotify: Soloist audio capture: %s", t.msg)
}

func (t *soloistTap) stop() {
	t.helper.stop()
	<-t.ended
}

// soloistCapture feeds the audio of the Soloist process into a bounded
// pcmRing through a Core Audio process tap. The tap runs in a helper process,
// which mutes the direct output of Soloist while it reads the tap.
type soloistCapture struct {
	ring *pcmRing

	mu     sync.Mutex
	closed bool
	pid    int
	tap    *soloistTap
}

func newSoloistCapture() (*soloistCapture, error) {
	return &soloistCapture{ring: newPCMRing(soloistCaptureRingFrames)}, nil
}

// attach starts the tap of Soloist process pid, unless it runs already.
func (c *soloistCapture) attach(pid int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("spotify: Soloist audio capture is closed")
	}
	if c.tap != nil {
		select {
		case <-c.tap.ended:
		default:
			if c.pid == pid {
				return nil
			}
		}
		c.tap.stop()
		c.tap = nil
	}
	c.ring.clearFailure()
	tap, err := startSoloistTap(pid, c.ring)
	if err != nil {
		return fmt.Errorf("spotify: Soloist audio capture: %w", err)
	}
	c.tap, c.pid = tap, pid
	return nil
}

// waitReady waits up to wait for the tap and returns its sample rate, which
// follows the output device. A ready tap delivers the audio of Soloist and
// mutes its direct output. Soloist gets its Core Audio client when it opens
// the output, which can be as late as the first track, so a tap that is not
// ready gives rate 0 and no error.
func (c *soloistCapture) waitReady(ctx context.Context, wait time.Duration) (rate int, err error) {
	c.mu.Lock()
	tap := c.tap
	c.mu.Unlock()
	if tap == nil {
		return 0, errors.New("spotify: Soloist audio capture is not started")
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-tap.ready:
		return tap.rate, nil
	case <-tap.ended:
		return 0, tap.err()
	case <-timer.C:
		return 0, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

// ended returns false, because attach starts a new tap after one ended.
func (c *soloistCapture) ended() bool { return false }

func (c *soloistCapture) SinkName() string { return "" }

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
	c.mu.Lock()
	c.closed = true
	tap := c.tap
	c.tap = nil
	c.mu.Unlock()
	c.ring.Close()
	if tap != nil {
		tap.stop()
	}
}
