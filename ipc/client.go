package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bjarneo/cliamp/internal/appdir"
)

const (
	dialTimeout       = 3 * time.Second
	clientEventBuffer = 256
)

// ErrClientClosed reports a call on a client whose connection has ended.
var ErrClientClosed = errors.New("the connection to cliamp is closed")

// Client is one connection to a cliamp server. It is safe for concurrent
// use. Calls from many goroutines share the connection, and their responses
// can arrive in any order.
type Client struct {
	conn    net.Conn
	writeMu sync.Mutex
	nextID  atomic.Uint64

	mu      sync.Mutex
	pending map[string]chan Response
	err     error

	events    chan Event
	done      chan struct{}
	closeOnce sync.Once
}

// Dial connects to the server at sockPath. The error wraps ErrNotRunning
// when no server listens there.
func Dial(ctx context.Context, sockPath string) (*Client, error) {
	if err := checkSocketPath(sockPath); err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	dialer := net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "unix", sockPath)
	if err != nil {
		if isSocketUnavailable(err) {
			return nil, fmt.Errorf("no socket at %s: %w", sockPath, ErrNotRunning)
		}
		return nil, fmt.Errorf("connect: %w", err)
	}
	c := &Client{
		conn:    conn,
		pending: make(map[string]chan Response),
		events:  make(chan Event, clientEventBuffer),
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

// incoming holds the fields of a response and of an event, so one decode
// serves both. An event has an event name and a response does not.
type incoming struct {
	ID       json.RawMessage `json:"id"`
	OK       bool            `json:"ok"`
	Result   json.RawMessage `json:"result"`
	Error    *Error          `json:"error"`
	Version  int             `json:"version"`
	Event    string          `json:"event"`
	Sequence uint64          `json:"seq"`
	Time     int64           `json:"time_ms"`
	Retained bool            `json:"retained"`
	Data     json.RawMessage `json:"data"`
}

func (c *Client) readLoop() {
	// Only this goroutine sends events, so only it closes the channel.
	defer close(c.events)
	scanner := newFrameScanner(c.conn)
	var err error
	for scanner.Scan() {
		var frame incoming
		if err = json.Unmarshal(scanner.Bytes(), &frame); err != nil {
			err = fmt.Errorf("decode a frame: %w", err)
			break
		}
		if frame.Version != ProtocolVersion {
			err = fmt.Errorf("the server speaks protocol version %d, this client speaks version %d", frame.Version, ProtocolVersion)
			break
		}
		if frame.Event != "" {
			event := Event{Version: frame.Version, Event: frame.Event, Sequence: frame.Sequence, Time: frame.Time, Retained: frame.Retained, Data: frame.Data}
			select {
			case c.events <- event:
			case <-c.done:
				return
			}
			continue
		}
		c.mu.Lock()
		reply, ok := c.pending[string(frame.ID)]
		delete(c.pending, string(frame.ID))
		c.mu.Unlock()
		if ok {
			reply <- Response{Version: frame.Version, ID: frame.ID, OK: frame.OK, Result: frame.Result, Error: frame.Error}
		}
	}
	if err == nil {
		err = scanner.Err()
	}
	if err == nil {
		err = ErrClientClosed
	}
	c.shutdown(err)
}

func (c *Client) shutdown(err error) {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.err = err
		c.pending = nil
		c.mu.Unlock()
		close(c.done)
		_ = c.conn.Close()
	})
}

// Close ends the connection. Calls in flight return ErrClientClosed.
func (c *Client) Close() error {
	c.shutdown(ErrClientClosed)
	return nil
}

// Done closes when the connection ends.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err returns the reason that the connection ended, or nil while it is open.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Events returns the events of the subscriptions of this client. The
// channel closes when the connection ends. Read it while a subscription is
// active. A client that stops reading holds up its responses, and then the
// server ends the subscription.
func (c *Client) Events() <-chan Event { return c.events }

// Do sends one request and waits for its response. A protocol error comes
// back in the response, not as an error. The error reports a failed
// exchange.
func (c *Client) Do(ctx context.Context, method string, params any, async bool) (Response, error) {
	var raw json.RawMessage
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return Response{}, fmt.Errorf("encode the params: %w", err)
		}
		if string(data) != "null" {
			raw = data
		}
	}
	id := strconv.FormatUint(c.nextID.Add(1), 10)
	frame, err := json.Marshal(Request{ID: json.RawMessage(id), Method: method, Params: raw, Async: async})
	if err != nil {
		return Response{}, fmt.Errorf("encode the request: %w", err)
	}
	if len(frame) >= maxIPCFrameSize {
		return Response{}, fmt.Errorf("the request exceeds 1 MiB")
	}
	reply := make(chan Response, 1)
	c.mu.Lock()
	if c.pending == nil {
		err := c.err
		c.mu.Unlock()
		return Response{}, err
	}
	c.pending[id] = reply
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		if c.pending != nil {
			delete(c.pending, id)
		}
		c.mu.Unlock()
	}

	c.writeMu.Lock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err = c.conn.Write(append(frame, '\n'))
	c.writeMu.Unlock()
	if err != nil {
		forget()
		c.shutdown(fmt.Errorf("send the request: %w", err))
		return Response{}, c.Err()
	}
	select {
	case response := <-reply:
		return response, nil
	case <-ctx.Done():
		forget()
		return Response{}, ctx.Err()
	case <-c.done:
		return Response{}, c.Err()
	}
}

// Call calls method and decodes its result into result, when result is not
// nil. A protocol error comes back as an *Error.
func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	response, err := c.Do(ctx, method, params, false)
	if err != nil {
		return err
	}
	return decodeResponse(response, result)
}

// Start calls method as an async call and returns its job.
func (c *Client) Start(ctx context.Context, method string, params any) (Job, error) {
	response, err := c.Do(ctx, method, params, true)
	if err != nil {
		return Job{}, err
	}
	var result JobResult
	if err := decodeResponse(response, &result); err != nil {
		return Job{}, err
	}
	return result.Job, nil
}

// Wait waits until a job ends or ctx ends.
func (c *Client) Wait(ctx context.Context, id string) (Job, error) {
	for {
		var result JobResult
		if err := c.Call(ctx, "job.wait", Params{ID: id}, &result); err != nil {
			return Job{}, err
		}
		if result.Job.State.Done() {
			return result.Job, nil
		}
		if err := ctx.Err(); err != nil {
			return result.Job, err
		}
	}
}

// Cancel cancels a job.
func (c *Client) Cancel(ctx context.Context, id string) (Job, error) {
	var result JobResult
	err := c.Call(ctx, "job.cancel", Params{ID: id}, &result)
	return result.Job, err
}

// Run calls method as an async call and waits for its job. When ctx ends
// first, Run cancels the job, so an interrupt stops the work. The result of
// the job is decoded into result when result is not nil.
func (c *Client) Run(ctx context.Context, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The start does not stop when ctx ends. A start that stops early can
	// leave a job that the client has no ID for.
	startCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	started, err := c.Start(startCtx, method, params)
	cancel()
	if err != nil {
		return err
	}
	job, err := c.Wait(ctx, started.ID)
	if err != nil {
		if ctx.Err() != nil {
			cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
			_, _ = c.Cancel(cancelCtx, started.ID)
			cancel()
		}
		return err
	}
	return decodeResponse(jobResponse(nil, job), result)
}

// Subscribe adds topics to the event stream of the client and returns all
// its topics. Read the events from Events.
func (c *Client) Subscribe(ctx context.Context, topics ...string) ([]string, error) {
	var result TopicList
	err := c.Call(ctx, "events.subscribe", Params{Topics: topics}, &result)
	return result.Topics, err
}

// Unsubscribe removes topics from the event stream. Without topics it
// removes all of them.
func (c *Client) Unsubscribe(ctx context.Context, topics ...string) ([]string, error) {
	var result TopicList
	err := c.Call(ctx, "events.unsubscribe", Params{Topics: topics}, &result)
	return result.Topics, err
}

func decodeResponse(response Response, result any) error {
	if !response.OK {
		if response.Error == nil {
			return Errorf(CodeInternal, "the server sent a failure with no error")
		}
		return response.Error
	}
	if result == nil || len(response.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(response.Result, result); err != nil {
		return fmt.Errorf("decode the result: %w", err)
	}
	return nil
}

// DefaultSocketPath returns the default IPC socket path.
func DefaultSocketPath() string {
	return defaultSocketPath(appdir.Dir, os.Getuid())
}

func defaultSocketPath(dirFn func() (string, error), uid int) string {
	dir, err := dirFn()
	if err != nil {
		return filepath.Join(fallbackSocketDir(uid), "cliamp.sock")
	}
	return filepath.Join(dir, "cliamp.sock")
}

// fallbackSocketDir returns a per-user directory under os.TempDir.
func fallbackSocketDir(uid int) string {
	if uid >= 0 {
		return filepath.Join(os.TempDir(), fmt.Sprintf("cliamp-%d", uid))
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		if name := sanitizeDirComponent(u.Username); name != "" {
			return filepath.Join(os.TempDir(), "cliamp-"+name)
		}
	}
	return filepath.Join(os.TempDir(), "cliamp-user")
}

func sanitizeDirComponent(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
	}
	name := strings.Trim(b.String(), ".")
	if name == "" {
		return ""
	}
	return name
}
