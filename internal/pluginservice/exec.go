package pluginservice

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The allowed_binaries setting extends this list.
var defaultAllowedBinaries = []string{"yt-dlp", "ffmpeg"}

// Both output streams share this budget. Drain excess output without events.
const execMaxOutputBytes = 4 << 20 // 4 MiB

const execMaxPerPlugin = 4

const execMaxTimeout = 30 * time.Minute

// A child outside the process group can keep the pipes open after cancellation.
const execPipeGrace = 500 * time.Millisecond

// homeEnv returns the user's home directory for subprocess HOME, preferring
// $HOME, then os.UserHomeDir(), falling back to os.TempDir() when unset.
// yt-dlp and ffmpeg both read HOME (~/.cache, ~/.config).
func homeEnv() string {
	if home, ok := os.LookupEnv("HOME"); ok && home != "" {
		return home
	}
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return os.TempDir()
}

// resolveAllowedBinaries merges defaultAllowedBinaries with any user-supplied
// entries under [plugins] allowed_binaries = "name1,name2". An empty or
// missing value falls back to the default set.
func resolveAllowedBinaries(pluginCfg map[string]map[string]string) []string {
	out := slices.Clone(defaultAllowedBinaries)
	for name := range strings.SplitSeq(pluginCfg[""]["allowed_binaries"], ",") {
		name = strings.TrimSpace(name)
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func (s *Service) execCall(ctx context.Context, op string, params json.RawMessage) (any, error) {
	var p struct {
		ID      int64
		Binary  string
		Args    []*string
		Cwd     string
		Timeout float64
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	switch op {
	case "alive", "cancel":
		s.mu.Lock()
		cancel := s.processes[p.ID]
		s.mu.Unlock()
		if op == "cancel" && cancel != nil {
			cancel()
		}
		return cancel != nil, nil
	case "run":
	default:
		return nil, fmt.Errorf("unknown exec method %q", op)
	}
	if !slices.Contains(s.allowed, p.Binary) {
		return nil, fmt.Errorf("binary not in allowlist: %s", p.Binary)
	}
	argv := make([]string, len(p.Args))
	for i, arg := range p.Args {
		if arg == nil {
			return nil, errors.New("args must all be strings")
		}
		argv[i] = *arg
	}
	if flag := blockedExecFlag(p.Binary, argv); flag != "" {
		return nil, fmt.Errorf("flag not allowed for %s: %s", p.Binary, flag)
	}
	if p.Cwd != "" {
		cwd, ok := s.rules.resolveAllowed(p.Cwd)
		if !ok {
			return nil, errors.New("cwd not in write allowlist")
		}
		p.Cwd = cwd
	}
	if reason := s.rules.validateFFmpegArgs(p.Binary, argv, p.Cwd); reason != "" {
		return nil, errors.New(reason)
	}
	path, err := exec.LookPath(p.Binary)
	if err != nil {
		return nil, fmt.Errorf("binary not found on PATH: %s", p.Binary)
	}
	timeout := execMaxTimeout
	if p.Timeout > 0 && p.Timeout < timeout.Seconds() {
		timeout = time.Duration(p.Timeout * float64(time.Second))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.processes) >= execMaxPerPlugin {
		return nil, errors.New("per-plugin exec concurrency cap reached")
	}
	return s.startProcess(path, argv, p.Cwd, timeout)
}

// The caller holds s.mu until the handle and its supervisor are registered.
func (s *Service) startProcess(path string, argv []string, cwd string, timeout time.Duration) (any, error) {
	ctx, cancel := context.WithTimeout(s.ctx, timeout)
	cmd := exec.CommandContext(ctx, path, argv...)
	cmd.Dir = cwd
	cmd.Env = minimalExecEnv()
	killProcessGroup(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		stdout.Close()
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	s.nextID++
	id := s.nextID
	s.processes[id] = cancel
	s.wg.Go(func() {
		s.drainOutput(ctx, id, stdout, stderr)
		err := cmd.Wait()
		code := 0
		if ctx.Err() != nil {
			code = -1
		} else if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			code = exit.ExitCode()
		} else if err != nil {
			code = -2
		}
		cancel()
		s.mu.Lock()
		delete(s.processes, id)
		s.mu.Unlock()
		s.emit(s.ctx, "exec.exit", map[string]any{"id": id, "code": code})
	})
	return map[string]any{"id": id}, nil
}

func (s *Service) drainOutput(ctx context.Context, id int64, stdout, stderr io.ReadCloser) {
	var used atomic.Int64
	read := func(r io.Reader, name string) {
		// An overlong line stops the scanner. Drain the rest to prevent a
		// subprocess from waiting on a full pipe until its timeout.
		defer io.Copy(io.Discard, r)
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 64<<10), 1<<20)
		for scanner.Scan() {
			if ctx.Err() != nil || used.Add(int64(len(scanner.Bytes())+1)) > execMaxOutputBytes {
				return
			}
			s.emit(ctx, name, map[string]any{"id": id, "line": scanner.Text()})
		}
	}
	var readers sync.WaitGroup
	readers.Go(func() { read(stdout, "exec.stdout") })
	readers.Go(func() { read(stderr, "exec.stderr") })
	done := make(chan struct{})
	go func() {
		readers.Wait()
		close(done)
	}()
	select {
	case <-done:
		return
	case <-ctx.Done():
	}
	select {
	case <-done:
	case <-time.After(execPipeGrace):
		stdout.Close()
		stderr.Close()
		<-done
	}
}
