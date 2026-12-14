package ipc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/applog"
)

const (
	// idleTimeout closes a connection that sends nothing, waits for no call
	// and has no subscription.
	idleTimeout         = 60 * time.Second
	writeTimeout        = 5 * time.Second
	maxConsecutiveEmpty = 16
	// maxCallsPerConn bounds the calls in flight on one connection. The
	// server stops reading the connection until a call ends.
	maxCallsPerConn    = 32
	outQueueSize       = 64
	defaultWaitTimeout = 30 * time.Second
	// peerCheckInterval sets how often a connection that the peer closed
	// for writing checks whether the peer closed it completely.
	peerCheckInterval = 100 * time.Millisecond
)

// connection serves one client. The reader runs the calls in the order they
// arrive. Each call that waits for the runtime answers from its own
// goroutine, so a slow call does not hold up the next ones. One writer sends
// the responses and the events.
type connection struct {
	s      *Server
	nc     net.Conn
	ctx    context.Context
	cancel context.CancelFunc
	out    chan []byte
	slots  chan struct{}
	wg     sync.WaitGroup

	mu       sync.Mutex
	inflight int
	sub      *Subscription

	// order keeps the response of events.subscribe ahead of the retained
	// events that the subscription replays.
	order sync.Mutex
}

// handleConn serves one connection until the peer closes it, the idle
// timeout passes or the server closes.
func (s *Server) handleConn(nc net.Conn) {
	defer s.wg.Done()
	defer s.removeConn(nc)
	if err := verifyPeerCred(nc); err != nil {
		applog.Warn("ipc: reject peer: %v", err)
		_ = nc.Close()
		return
	}
	s.serveConn(nc)
}

// serveConn runs the protocol on a verified connection.
func (s *Server) serveConn(nc net.Conn) {
	ctx, cancel := context.WithCancel(s.context)
	c := &connection{
		s:      s,
		nc:     nc,
		ctx:    ctx,
		cancel: cancel,
		out:    make(chan []byte, outQueueSize),
		slots:  make(chan struct{}, maxCallsPerConn),
	}
	writerDone := make(chan struct{})
	go c.writeLoop(writerDone)
	c.readLoop()

	// The peer may only have closed its side for writing. Let the calls in
	// flight answer, then flush the responses before the socket closes. A
	// peer that closed both sides reads nothing, so its calls end at once.
	c.closeSubscription()
	stop := c.watchPeer()
	c.wg.Wait()
	stop()
	close(c.out)
	<-writerDone
	cancel()
	_ = nc.Close()
}

func (c *connection) readLoop() {
	scanner := newFrameScanner(c.nc)
	empty := 0
	for {
		c.refreshDeadline()
		if !scanner.Scan() {
			if errors.Is(scanner.Err(), bufio.ErrTooLong) {
				c.reply(Response{Error: Errorf(CodeInvalidRequest, "the frame exceeds 1 MiB")})
			}
			return
		}
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			empty++
			if empty >= maxConsecutiveEmpty {
				return
			}
			continue
		}
		empty = 0
		// A full pipeline can block the reader before it sees EOF.
		var stop func()
		if len(c.slots) == cap(c.slots) {
			stop = c.watchPeer()
		}
		select {
		case c.slots <- struct{}{}:
		case <-c.s.done:
		case <-c.ctx.Done():
		}
		if stop != nil {
			stop()
		}
		// The scanner can still have complete frames after stopReads.
		if c.s.closing() || c.ctx.Err() != nil {
			return
		}
		if !c.handle(line) {
			c.release()
		}
	}
}

func (c *connection) writeLoop(done chan<- struct{}) {
	defer close(done)
	for frame := range c.out {
		if c.ctx.Err() != nil {
			continue
		}
		_ = c.nc.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := c.nc.Write(frame); err != nil {
			if !errors.Is(err, net.ErrClosed) {
				applog.Warn("ipc: write: %v", err)
			}
			// The peer is gone or does not read. End the calls in flight.
			c.cancel()
			_ = c.nc.Close()
		}
	}
}

// watchPeer cancels the calls in flight when the peer closes both sides of
// the connection. It returns a function that ends the watch.
func (c *connection) watchPeer() func() {
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(peerCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-c.ctx.Done():
				return
			case <-ticker.C:
				if peerClosed(c.nc) {
					c.cancel()
					return
				}
			}
		}
	}()
	return func() {
		close(done)
		<-stopped
	}
}

// refreshDeadline applies the idle timeout only while the connection waits
// for nothing.
func (c *connection) refreshDeadline() {
	// A call can finish during shutdown. Keep the expired read deadline.
	c.s.connMu.RLock()
	defer c.s.connMu.RUnlock()
	if c.s.closing() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.inflight > 0 || c.sub != nil {
		_ = c.nc.SetReadDeadline(time.Time{})
		return
	}
	_ = c.nc.SetReadDeadline(time.Now().Add(idleTimeout))
}

func (c *connection) track(delta int) {
	c.mu.Lock()
	c.inflight += delta
	c.mu.Unlock()
	c.refreshDeadline()
}

func (c *connection) release() {
	<-c.slots
}

// send queues one frame for the writer. It drops the frame when the
// connection ends first.
func (c *connection) send(frame []byte) {
	select {
	case c.out <- frame:
	case <-c.ctx.Done():
	}
}

func (c *connection) reply(response Response) {
	// Call MarshalJSON directly. json.Marshal compacts the output a second
	// time.
	data, err := response.MarshalJSON()
	switch {
	case err != nil:
		data, _ = Response{ID: response.ID, Error: Errorf(CodeInternal, "encode the response: %v", err)}.MarshalJSON()
	case len(data) >= maxIPCFrameSize:
		data, _ = Response{ID: response.ID, Error: Errorf(CodeInternal, "the result exceeds 1 MiB: request a smaller page")}.MarshalJSON()
	}
	if len(data) == 0 || len(data) >= maxIPCFrameSize {
		data, _ = Response{Error: Errorf(CodeInternal, "the response exceeds 1 MiB")}.MarshalJSON()
	}
	c.send(append(data, '\n'))
}

func (c *connection) replyResult(id json.RawMessage, result any) {
	data, err := json.Marshal(result)
	if err != nil {
		c.reply(Response{ID: id, Error: Errorf(CodeInternal, "encode the result: %v", err)})
		return
	}
	c.reply(Response{ID: id, OK: true, Result: data})
}

// handle answers one request line. It reports whether a goroutine took
// the call slot of the line. That goroutine releases the slot when it ends,
// and readLoop releases every other slot.
func (c *connection) handle(line []byte) bool {
	req, err := decodeRequest(line)
	if err != nil {
		c.reply(Response{ID: req.ID, Error: err})
		return false
	}
	method, params, err := c.s.registry.Decode(req.Method, req.Params)
	if err != nil {
		c.reply(Response{ID: req.ID, Error: err})
		return false
	}
	if method.Server {
		if req.Async {
			c.reply(Response{ID: req.ID, Error: Errorf(CodeInvalidRequest, "%s cannot run as a job", method.Name)})
			return false
		}
		return c.serve(req.ID, method.Name, params)
	}
	return c.call(req, method.Name, params)
}

// call hands a call to the runtime as a job. A sync call waits for the job
// and ends it when the connection ends first. An async call answers with
// the job at once and keeps running after the connection ends. call reports
// whether its goroutine took the call slot.
func (c *connection) call(req Request, method string, params Params) bool {
	job, wait, failure := c.dispatch(method, params, req.Async)
	if failure != nil {
		c.reply(Response{ID: req.ID, Error: failure})
		return false
	}
	if req.Async {
		c.replyResult(req.ID, JobResult{Job: job})
		return false
	}
	id := req.ID
	c.track(1)
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer c.release()
		defer c.track(-1)
		final := wait(c.ctx)
		if !final.State.Done() {
			_ = c.s.jobs.Cancel(job.ID)
			return
		}
		c.reply(jobResponse(id, final))
	}()
	return true
}

func errQuitting() *Error {
	return Errorf(CodeCanceled, "cliamp is quitting")
}

// Register the job and its waiter together. Close must not cancel a sync
// job between Create and Watch, since the store then drops the job.
func (c *connection) dispatch(method string, params Params, async bool) (Job, func(context.Context) Job, *Error) {
	s := c.s
	s.connMu.RLock()
	defer s.connMu.RUnlock()
	if s.closing() {
		return Job{}, nil, errQuitting()
	}
	if s.dispatcher == nil {
		return Job{}, nil, Errorf(CodeUnavailable, "the runtime is not ready")
	}
	parent := c.ctx
	if async {
		parent = s.context
	}
	job, err := s.jobs.Create(parent, method, async)
	if err != nil {
		return Job{}, nil, Errorf(CodeUnavailable, "too many calls in flight: wait for a job to end")
	}
	wait, err := s.jobs.Watch(job.ID)
	if err != nil {
		return Job{}, nil, Errorf(CodeInternal, "watch the job: %v", err)
	}
	if failure := s.dispatcher.Dispatch(Call{Method: method, Params: params, Jobs: s.jobs, JobID: job.ID}); failure != nil {
		s.jobs.discard(job.ID)
		return Job{}, nil, failure
	}
	return job, wait, nil
}

// jobResponse turns a job that has ended into the response of its call.
func jobResponse(id json.RawMessage, job Job) Response {
	switch job.State {
	case JobSucceeded:
		result := job.Result
		if len(result) == 0 {
			result = json.RawMessage(`{}`)
		}
		return Response{ID: id, OK: true, Result: result}
	case JobFailed, JobCanceled:
		if job.Error != nil {
			return Response{ID: id, Error: job.Error}
		}
	}
	return Response{ID: id, Error: errCallCanceled()}
}

// noJob is the error for a job ID that the store does not hold.
func noJob(id string) *Error {
	return Errorf(CodeNotFound, "no job with ID %s", id)
}

// serve answers a method of the server itself. It reports whether its
// goroutine took the call slot.
func (c *connection) serve(id json.RawMessage, method string, params Params) bool {
	s := c.s
	switch method {
	case "capabilities":
		c.replyResult(id, Capabilities{
			Protocol: ProtocolVersion,
			App:      "cliamp",
			Version:  s.info.Version,
			Mode:     s.info.Mode,
			Methods:  s.registry.Methods(),
			Topics:   RuntimeTopics,
		})
	case "job.get":
		job, ok := s.jobs.Get(params.ID)
		if !ok {
			c.reply(Response{ID: id, Error: noJob(params.ID)})
			break
		}
		c.replyResult(id, JobResult{Job: job})
	case "job.cancel":
		wait, err := s.jobs.Watch(params.ID)
		if err != nil {
			c.reply(Response{ID: id, Error: noJob(params.ID)})
			break
		}
		if err := s.jobs.Cancel(params.ID); err != nil {
			c.reply(Response{ID: id, Error: Errorf(CodeConflict, "job %s has ended", params.ID)})
			break
		}
		c.replyResult(id, JobResult{Job: wait(c.ctx)})
	case "job.list":
		c.replyResult(id, JobList{Jobs: s.jobs.summaries()})
	case "job.wait":
		wait, err := s.jobs.Watch(params.ID)
		if err != nil {
			c.reply(Response{ID: id, Error: noJob(params.ID)})
			break
		}
		timeout := defaultWaitTimeout
		if params.Timeout != nil {
			timeout = time.Duration(*params.Timeout * float64(time.Second))
		}
		c.track(1)
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			defer c.release()
			defer c.track(-1)
			ctx, cancel := context.WithTimeout(c.ctx, timeout)
			defer cancel()
			job := wait(ctx)
			if c.ctx.Err() == nil {
				c.replyResult(id, JobResult{Job: job})
			}
		}()
		return true
	case "events.subscribe":
		c.subscribe(id, params.Topics)
	case "events.unsubscribe":
		c.unsubscribe(id, params.Topics)
	default:
		c.reply(Response{ID: id, Error: Errorf(CodeInternal, "the server has no handler for %s", method)})
	}
	return false
}

func (c *connection) subscribe(id json.RawMessage, topics []string) {
	err := checkTopics(topics)
	if err == nil {
		err = checkKnownTopics(topics)
	}
	if err != nil {
		c.reply(Response{ID: id, Error: Errorf(CodeInvalidParams, "%v", err)})
		return
	}
	c.order.Lock()
	defer c.order.Unlock()
	c.mu.Lock()
	sub := c.sub
	c.mu.Unlock()
	if sub == nil {
		if c.s.broker == nil {
			c.reply(Response{ID: id, Error: Errorf(CodeUnavailable, "the server has no event broker")})
			return
		}
		var err error
		sub, err = c.s.broker.Subscribe(nil)
		if err != nil {
			c.reply(Response{ID: id, Error: Errorf(CodeUnavailable, "%v", err)})
			return
		}
		c.mu.Lock()
		c.sub = sub
		c.mu.Unlock()
		c.wg.Add(1)
		go c.forward(sub)
	}
	current, err := sub.Add(topics)
	if err != nil {
		code := CodeInvalidParams
		if errors.Is(err, ErrSubscriptionClosed) {
			code = CodeConflict
		}
		c.reply(Response{ID: id, Error: Errorf(code, "%v", err)})
		return
	}
	// The order lock holds the forwarder back until this response is queued.
	c.replyResult(id, TopicList{Topics: current})
	c.refreshDeadline()
}

func (c *connection) unsubscribe(id json.RawMessage, topics []string) {
	c.order.Lock()
	defer c.order.Unlock()
	c.mu.Lock()
	sub := c.sub
	c.mu.Unlock()
	current := []string{}
	if sub != nil {
		if remaining, err := sub.Remove(topics); err == nil && len(remaining) > 0 {
			current = remaining
		} else {
			c.closeSubscription()
		}
	}
	c.replyResult(id, TopicList{Topics: current})
}

func (c *connection) closeSubscription() {
	c.mu.Lock()
	sub := c.sub
	c.sub = nil
	c.mu.Unlock()
	if sub != nil {
		sub.Close()
	}
}

// forward sends the events of sub to the writer until the subscription
// ends.
func (c *connection) forward(sub *Subscription) {
	defer c.wg.Done()
	for event := range sub.Events() {
		frame := event.encoded
		if frame == nil {
			frame = encodeEventLine(event)
		}
		c.order.Lock()
		if event.Event == TopicOverflow {
			// A client can resubscribe as soon as it reads this frame.
			c.detach(sub)
		}
		c.send(frame)
		c.order.Unlock()
	}
	c.detach(sub)
	c.refreshDeadline()
}

func (c *connection) detach(sub *Subscription) {
	c.mu.Lock()
	if c.sub == sub {
		c.sub = nil
	}
	c.mu.Unlock()
}

type requestEnvelope struct {
	Version json.RawMessage `json:"version"`
	ID      json.RawMessage `json:"id"`
	Method  json.RawMessage `json:"method"`
	Params  json.RawMessage `json:"params"`
	Async   json.RawMessage `json:"async"`
}

// decodeRequest decodes and checks one frame. It refuses fields that the
// envelope does not have, so a misspelled field is an error.
func decodeRequest(line []byte) (Request, *Error) {
	var env requestEnvelope
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.DisallowUnknownFields()
	decodeErr := decoder.Decode(&env)

	var req Request
	if len(env.ID) > 0 && validID(env.ID) {
		// Leave space for the error envelope. JSON output can escape
		// characters such as '<' into six bytes each.
		if len(env.ID) > (maxIPCFrameSize-256)/6 {
			encoded, err := json.Marshal(env.ID)
			if err != nil || len(encoded) > maxIPCFrameSize-256 {
				return req, Errorf(CodeInvalidRequest, "the encoded id leaves no room for a response")
			}
		}
		req.ID = env.ID
	}
	if decodeErr == nil && len(bytes.TrimSpace(line[decoder.InputOffset():])) != 0 {
		return req, Errorf(CodeInvalidRequest, "unexpected data after the request object")
	}
	if decodeErr != nil {
		// A frame of another protocol version gets the version error, even
		// when its other fields are not fields of version 3.
		var fields map[string]json.RawMessage
		if json.Unmarshal(line, &fields) != nil {
			return req, Errorf(CodeInvalidRequest, "the frame is not a JSON object")
		}
		if version := fields["version"]; !isVersion3(version) {
			return req, versionError(version)
		}
		return req, Errorf(CodeInvalidRequest, "%v", decodeErr)
	}
	if !isVersion3(env.Version) {
		return req, versionError(env.Version)
	}
	if len(env.ID) > 0 && req.ID == nil {
		return req, Errorf(CodeInvalidRequest, "id must be a string, a number or null")
	}
	if len(env.Method) == 0 || json.Unmarshal(env.Method, &req.Method) != nil || req.Method == "" {
		return req, Errorf(CodeInvalidRequest, "the request needs a method string")
	}
	if len(env.Async) > 0 && json.Unmarshal(env.Async, &req.Async) != nil {
		return req, Errorf(CodeInvalidRequest, "async must be true or false")
	}
	req.Version = ProtocolVersion
	req.Params = env.Params
	return req, nil
}

func isVersion3(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("3"))
}

func versionError(raw json.RawMessage) *Error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return Errorf(CodeInvalidVersion, "the request has no version: cliamp speaks protocol version 3")
	}
	return Errorf(CodeInvalidVersion, "cliamp speaks protocol version 3, the request has version %s", bytes.TrimSpace(raw))
}

func validID(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return false
	}
	switch raw[0] {
	case '"':
		var s string
		return json.Unmarshal(raw, &s) == nil
	case 'n':
		return bytes.Equal(raw, []byte("null"))
	default:
		var n json.Number
		return json.Unmarshal(raw, &n) == nil
	}
}
