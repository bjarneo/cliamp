package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// soloistEntity matches the common entity envelope in Soloist WebSocket events.
type soloistEntity struct {
	URI         string `json:"uri"`
	EntityType  string `json:"entity_type"`
	Decorations struct {
		Identity struct {
			Name string `json:"name"`
		} `json:"identity"`
		Playback struct {
			DurationMs int64 `json:"duration_ms"`
		} `json:"playback"`
	} `json:"decorations"`
}

// soloistPosition is a position anchor emitted in playback_state and position_sync.
type soloistPosition struct {
	PositionMs  int64   `json:"position_ms"`
	TimestampMs int64   `json:"timestamp_ms"`
	Speed       float64 `json:"speed"`
}

// soloistOptions holds shuffle/repeat state reported by Soloist.
type soloistOptions struct {
	Shuffle       bool    `json:"shuffle"`
	Repeat        string  `json:"repeat"`
	PlaybackSpeed float64 `json:"playback_speed"`
}

// soloistEvent is one JSON message sent from Soloist to connected WS clients.
type soloistEvent struct {
	Type       string           `json:"type"`
	LoggedIn   bool             `json:"logged_in"`
	IsActive   bool             `json:"is_active"`
	DeviceName string           `json:"device_name"`
	Status     string           `json:"status"`
	Item       *soloistEntity   `json:"item"`
	Context    *soloistEntity   `json:"context"`
	Position   *soloistPosition `json:"position"`
	Volume     *int             `json:"volume"`
	Options    *soloistOptions  `json:"options"`
	Command    string           `json:"command"`
	Message    string           `json:"message"`
}

// soloistClient manages one local WebSocket connection to Spotify Soloist.
type soloistClient struct {
	conn    *websocket.Conn
	writeMu sync.Mutex
	onEvent func(soloistEvent)

	ctx       context.Context
	cancel    context.CancelFunc
	readDone  chan struct{}
	closeOnce sync.Once

	mu      sync.Mutex
	readErr error
}

func dialSoloistWS(ctx context.Context, wsURL string, onEvent func(soloistEvent)) (*soloistClient, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("connect Soloist WebSocket %s: %w", wsURL, err)
	}
	conn.SetReadLimit(4 << 20)
	runCtx, cancel := context.WithCancel(context.Background())
	c := &soloistClient{
		conn:     conn,
		onEvent:  onEvent,
		ctx:      runCtx,
		cancel:   cancel,
		readDone: make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

func (c *soloistClient) readLoop() {
	defer close(c.readDone)
	for {
		msgType, data, err := c.conn.Read(c.ctx)
		if err != nil {
			c.mu.Lock()
			c.readErr = err
			c.mu.Unlock()
			if c.onEvent != nil && c.ctx.Err() == nil {
				c.onEvent(soloistEvent{Type: "ws_closed", Message: err.Error()})
			}
			return
		}
		if msgType != websocket.MessageText {
			continue
		}
		var ev soloistEvent
		if err := json.Unmarshal(data, &ev); err != nil {
			continue
		}
		if c.onEvent != nil {
			c.onEvent(ev)
		}
	}
}

func (c *soloistClient) send(ctx context.Context, payload map[string]any) error {
	if c == nil {
		return errors.New("spotify: Soloist WebSocket client not connected")
	}
	payload["type"] = "command"
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.ctx.Err() != nil {
		return errors.New("spotify: Soloist WebSocket closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A context that ends during a write closes the connection. This write
	// keeps the deadline of ctx, but a cancelled request does not end it.
	limit := 5 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		limit = min(limit, time.Until(deadline))
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
	defer cancel()
	return c.conn.Write(wctx, websocket.MessageText, data)
}

func (c *soloistClient) Play(ctx context.Context, uri string) error {
	payload := map[string]any{"command": "play"}
	if uri != "" {
		payload["uri"] = uri
	}
	return c.send(ctx, payload)
}

func (c *soloistClient) Pause(ctx context.Context) error {
	return c.send(ctx, map[string]any{"command": "pause"})
}

func (c *soloistClient) Seek(ctx context.Context, positionMs int64) error {
	if positionMs < 0 {
		positionMs = 0
	}
	return c.send(ctx, map[string]any{"command": "seek", "position_ms": positionMs})
}

func (c *soloistClient) SetVolume(ctx context.Context, volume int) error {
	volume = max(0, min(volume, 100))
	return c.send(ctx, map[string]any{"command": "set_volume", "volume": volume})
}

func (c *soloistClient) SetShuffle(ctx context.Context, enabled bool) error {
	return c.send(ctx, map[string]any{"command": "set_shuffle", "enabled": enabled})
}

func (c *soloistClient) SetRepeatContext(ctx context.Context, enabled bool) error {
	return c.send(ctx, map[string]any{"command": "set_repeat_context", "enabled": enabled})
}

func (c *soloistClient) SetRepeatTrack(ctx context.Context, enabled bool) error {
	return c.send(ctx, map[string]any{"command": "set_repeat_track", "enabled": enabled})
}

func (c *soloistClient) Deactivate(ctx context.Context) error {
	return c.send(ctx, map[string]any{"command": "deactivate"})
}

func (c *soloistClient) GetState(ctx context.Context) error {
	return c.send(ctx, map[string]any{"command": "get_state"})
}

func (c *soloistClient) Closed() bool {
	if c == nil {
		return true
	}
	select {
	case <-c.readDone:
		return true
	default:
		return false
	}
}

func (c *soloistClient) Close() {
	if c == nil {
		return
	}
	c.closeOnce.Do(func() {
		c.cancel()
		_ = c.conn.Close(websocket.StatusNormalClosure, "")
		<-c.readDone
	})
}
