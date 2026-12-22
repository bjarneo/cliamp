package plugin

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/internal/browser"
	"github.com/bjarneo/cliamp/internal/pluginipc"
	"github.com/bjarneo/cliamp/playlist"
)

var errUnavailable = errors.New("host operation unavailable")

func (p *guest) require(permission string) error {
	if !slices.Contains(p.Permissions, permission) {
		return fmt.Errorf("%s permission required", permission)
	}
	return nil
}

func (p *guest) hasIPCPermission() bool {
	for _, permission := range p.Permissions {
		if strings.HasPrefix(permission, pluginipc.Prefix) {
			return true
		}
	}
	return false
}

// host runs a host call of the guest. New data restarts the limit of the
// request that runs. An empty read, a wait or a failed call does not.
func (p *guest) host(ctx context.Context, method string, params json.RawMessage) (any, error) {
	out, err := p.serve(ctx, method, params)
	if err == nil && p.progress != nil && hasData(method, out) {
		p.progress()
	}
	return out, err
}

func hasData(method string, out any) bool {
	switch method {
	case "telegram.read":
		data, _ := out.([]byte)
		return len(data) > 0
	case "ipc.read":
		result, _ := out.(map[string]any)
		data, _ := result["data"].([]byte)
		return len(data) > 0
	}
	group, _, _ := strings.Cut(method, ".")
	return group == "http" || group == "catalog" || group == "library"
}

func (p *guest) serve(run context.Context, method string, params json.RawMessage) (any, error) {
	m := p.manager
	group, op, _ := strings.Cut(method, ".")
	// The waits of a guest end when its caller leaves. The services work until
	// the end of the run, so the guest keeps its connections and stored data.
	ctx := run
	if p.caller != nil {
		ctx = p.caller
	}
	// ipc.connect, ipc.read, ipc.write and ipc.close are the local byte-stream
	// service. Other ipc.<method> calls remain remote-control protocol calls
	// that need the control permission.
	if group == "ipc" && (op == "connect" || op == "read" || op == "write" || op == "close") {
		if !p.hasIPCPermission() {
			return nil, fmt.Errorf("%s permission required", pluginipc.Prefix+`<pattern>`)
		}
		return p.service.Call(run, method, params)
	}
	switch group {
	case "audio":
		if op != "get" {
			return nil, errUnavailable
		}
		m.wantAudio.Store(true)
		return m.audio.Load(), nil
	case "theme":
		if state := m.state.Load(); op == "get" && state != nil {
			return get(state.Theme), nil
		}
		return nil, errUnavailable
	case "catalog":
		if err := p.require("catalog"); err != nil {
			return nil, err
		}
		return p.catalog(ctx, op, params)
	case "store", "fs", "exec", "credentials", "notify", "http", "websocket", "telegram":
		if group != "store" {
			if err := p.require(group); err != nil {
				return nil, err
			}
		}
		// A request that changes data finishes after the caller leaves, because
		// a server can accept a refresh token once. A new request fails.
		if group != "http" || ctx.Err() == nil && !readsOnly(op, params) {
			ctx = run
		}
		return p.service.Call(ctx, method, params)
	case "ui", "image", "layout", "vis":
		return p.display(ctx, group, op, params)
	case "player", "queue", "track":
		if v, ok := readState(m.state.Load(), method); ok {
			return v, nil
		}
		if err := p.require("control"); err != nil {
			return nil, err
		}
		return true, control(m.control.Load(), method, params, func(err error) {
			m.logger.log(p.ID, "error", "%s: %v", method, err)
		})
	case "library", "ipc":
		perm := "library"
		if group == "ipc" {
			perm = "control"
		}
		if err := p.require(perm); err != nil {
			return nil, err
		}
		if c := m.control.Load(); c != nil && c.Operation != nil {
			return c.Operation(context.WithValue(ctx, workerKey{}, p), group, op, params)
		}
		return nil, errUnavailable
	}
	var a struct {
		URL                                               string
		Key, Message, Level, Data, Topic, ID, Description string
		Payload                                           json.RawMessage
		Retain                                            bool
		Seconds                                           float64
	}
	if err := json.Unmarshal(params, &a); err != nil {
		return nil, err
	}
	switch method {
	case "browser.open", "browser.oauth":
		if err := p.require("browser"); err != nil {
			return nil, err
		}
		if ui := m.ui.Load(); ui == nil || ui.ShowSelect == nil {
			return nil, errUnavailable
		}
		if op == "oauth" {
			return authorize(ctx, params, browser.Open)
		}
		return true, browser.Open(a.URL)
	case "config":
		return p.config, nil
	case "log":
		m.logger.log(p.ID, a.Level, "%s", a.Message)
	case "time":
		return time.Now().UnixMilli(), nil
	case "crypto.md5":
		sum := md5.Sum([]byte(a.Data))
		return hex.EncodeToString(sum[:]), nil
	case "crypto.sha256":
		sum := sha256.Sum256([]byte(a.Data))
		return hex.EncodeToString(sum[:]), nil
	case "crypto.hmac_sha256":
		mac := hmac.New(sha256.New, []byte(a.Key))
		mac.Write([]byte(a.Data))
		return hex.EncodeToString(mac.Sum(nil)), nil
	case "keymap.bind", "keymap.unbind":
		if err := p.require("keymap"); err != nil {
			return nil, err
		}
		key := strings.ToLower(strings.TrimSpace(a.Key))
		if key == "" || m.reserved[key] {
			return nil, errors.New("invalid or reserved key")
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if op == "bind" {
			p.keys[key] = a.Description
		} else {
			delete(p.keys, key)
		}
	case "publish":
		if m.publisher == nil {
			return nil, errUnavailable
		}
		if a.Retain && !p.retained[a.Topic] && len(p.retained) >= 32 {
			return nil, errors.New("retained topic limit reached")
		}
		if err := m.publisher.Publish("plugin."+p.ID+"."+a.Topic, a.Payload, a.Retain); err != nil {
			return nil, err
		}
		if a.Retain {
			p.retained[a.Topic] = true
		}
	case "sleep":
		select {
		case <-time.After(time.Duration(min(10, max(0, a.Seconds)) * 1e9)):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	case "timer.after", "timer.every", "timer.cancel":
		return true, p.timer(op, a.ID, a.Seconds)
	default:
		return nil, fmt.Errorf("unknown host method %q", method)
	}
	return true, nil
}

// readsOnly reports whether an HTTP call only reads from the server.
func readsOnly(op string, params json.RawMessage) bool {
	if op == "request" {
		var req struct{ Method string }
		_ = json.Unmarshal(params, &req)
		op = req.Method
	}
	return strings.EqualFold(op, "get") || strings.EqualFold(op, "head")
}

func (p *guest) timer(op, id string, secs float64) error {
	if id == "" || len(id) > 128 {
		return errors.New("invalid timer id")
	}
	if cancel := p.timers[id]; cancel != nil {
		cancel()
		delete(p.timers, id)
	}
	if op == "cancel" {
		return nil
	}
	if len(p.timers) >= 64 || secs < 0.01 || secs > 86400 {
		return errors.New("invalid timer interval or too many timers")
	}
	ctx, cancel := context.WithCancel(p.manager.ctx)
	p.timers[id] = cancel
	go func() {
		tick := time.NewTicker(time.Duration(secs * 1e9))
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				err := p.enqueue(func() {
					if ctx.Err() != nil {
						return
					}
					if op == "after" {
						cancel()
						delete(p.timers, id)
					}
					p.event(p.manager.ctx, "timer", map[string]string{"id": id})
				})
				if err == nil && op == "after" {
					return
				}
			}
		}
	}()
	return nil
}

func get[T any](fn func() T) (v T) {
	if fn != nil {
		return fn()
	}
	return v
}

func readState(s *StateProvider, method string) (any, bool) {
	if s == nil {
		s = &StateProvider{}
	}
	switch method {
	case "track.get":
		return get(s.CurrentTrack), true
	case "queue.list":
		return get(s.QueueList), true
	case "queue.get":
		return map[string]any{"count": get(s.PlaylistCount), "index": get(s.CurrentIndex), "has_next": get(s.HasNext)}, true
	case "player.get":
		return map[string]any{"status": get(s.PlayerState), "position": get(s.Position), "duration": get(s.Duration), "volume": get(s.Volume), "speed": get(s.Speed), "mono": get(s.Mono), "shuffle": get(s.Shuffle), "repeat": get(s.RepeatMode), "eq_bands": get(s.EQBands), "stream_title": get(s.StreamTitle)}, true
	}
	return nil, false
}

// control runs a control method. failed gets the error of a method that ends
// after control returns.
func control(c *ControlProvider, method string, params json.RawMessage, failed func(error)) error {
	if c == nil {
		return errUnavailable
	}
	var a struct {
		DB, Ratio, Seconds float64
		Band               int
		Name, Title, Path  string
		Bands              []float64
		Track              *Track
		Index, To          *int
	}
	if err := json.Unmarshal(params, &a); err != nil {
		return err
	}
	switch method {
	case "player.next":
		c.Next()
	case "player.prev":
		c.Prev()
	case "player.play_pause":
		c.TogglePause()
	case "player.stop":
		c.Stop()
	case "player.toggle_mono":
		c.ToggleMono()
	case "player.set_volume":
		c.SetVolume(min(6, a.DB))
	case "player.set_speed":
		c.SetSpeed(min(2, max(.25, a.Ratio)))
	case "player.seek":
		const limit = float64(math.MaxInt64 / int64(time.Second)) // what a time.Duration holds
		c.Seek(min(limit, max(-limit, a.Seconds)))
	case "player.set_stream_title":
		c.SetStreamTitle(a.Title)
	case "player.set_stream_format":
		var f StreamFormat
		if err := json.Unmarshal(params, &f); err != nil {
			return err
		}
		if len(f.Codec) > 16 || f.SampleRate < 0 || f.SampleRate > 1_536_000 || f.BitDepth < 0 || f.BitDepth > 64 || f.Bitrate < 0 || f.Bitrate > 100_000 {
			return errors.New("invalid stream format")
		}
		c.SetStreamFormat(f)
	case "player.set_eq_band":
		if a.Band < 1 || a.Band > 10 {
			return errors.New("band must be 1 to 10")
		}
		c.SetEQBand(a.Band-1, max(-12, min(12, a.DB)))
	case "player.set_eq_preset":
		var bands *[10]float64
		if a.Bands != nil {
			if len(a.Bands) != 10 {
				return errors.New("expected 10 EQ bands")
			}
			bands = (*[10]float64)(a.Bands)
			for i, v := range bands {
				bands[i] = max(-12, min(v, 12))
			}
		}
		c.SetEQPreset(a.Name, bands)
	case "queue.add":
		if t := a.Track; t != nil {
			if strings.TrimSpace(t.Path) == "" || t.Duration < 0 {
				return errors.New("invalid track")
			}
			t.Stream = t.Stream || playlist.IsURL(t.Path)
			c.QueueAddTrack(*t)
		} else if strings.TrimSpace(a.Path) != "" {
			c.QueueAdd(a.Path, failed)
		} else {
			return errors.New("missing path or track")
		}
	case "queue.jump", "queue.remove", "queue.move":
		if a.Index == nil || *a.Index < 0 {
			return errors.New("missing or negative index")
		}
		switch method {
		case "queue.remove":
			c.QueueRemove(*a.Index)
		case "queue.jump":
			c.QueueJump(*a.Index)
		case "queue.move":
			if a.To == nil || *a.To < 0 {
				return errors.New("missing destination")
			}
			c.QueueMove(*a.Index, *a.To)
		}
	default:
		return errUnavailable
	}
	return nil
}
