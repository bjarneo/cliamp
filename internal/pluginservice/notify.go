package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

// notifyTimeout bounds one run of notify-send. The time limit of the calling
// callback can end it sooner.
const notifyTimeout = 2 * time.Second

// minimalNotifyEnv builds a minimal environment for notify-send that preserves
// session bus and display variables without leaking the full process environment.
func minimalNotifyEnv() []string {
	env := minimalExecEnv()
	for _, key := range []string{
		"DBUS_SESSION_BUS_ADDRESS",
		"DISPLAY",
		"WAYLAND_DISPLAY",
		"XDG_RUNTIME_DIR",
	} {
		if v := os.Getenv(key); v != "" {
			env = append(env, key+"="+v)
		}
	}
	return env
}

func notify(ctx context.Context, params json.RawMessage) (any, error) {
	var p struct{ Title, Body string }
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	if p.Title == "" {
		return nil, errors.New("missing notification title")
	}
	args := []string{"--", p.Title}
	if p.Body != "" {
		args = append(args, p.Body)
	}
	ctx, cancel := context.WithTimeout(ctx, notifyTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "notify-send", args...)
	cmd.Env = minimalNotifyEnv()
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("notify needs the program notify-send, and this system does not have it")
		}
		return nil, fmt.Errorf("notify-send: %w", err)
	}
	return true, nil
}
