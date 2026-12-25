package ipc

import (
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

type refusalGateConn struct {
	net.Conn
	started chan struct{}
	release <-chan struct{}
}

func (c *refusalGateConn) Read([]byte) (int, error) {
	close(c.started)
	<-c.release
	return 0, io.EOF
}

func (c *refusalGateConn) Write(p []byte) (int, error) { return len(p), nil }
func (c *refusalGateConn) SetDeadline(time.Time) error { return nil }

type refusalGateListener struct {
	queue   []net.Conn
	waiting chan struct{}
	closed  chan struct{}
	once    sync.Once
}

func (l *refusalGateListener) Accept() (net.Conn, error) {
	if len(l.queue) > 0 {
		conn := l.queue[0]
		l.queue = l.queue[1:]
		return conn, nil
	}
	close(l.waiting)
	<-l.closed
	return nil, net.ErrClosed
}

func (l *refusalGateListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (*refusalGateListener) Addr() net.Addr {
	return &net.UnixAddr{Name: "refusal-test", Net: "unix"}
}

func TestRefusalCleanupDoesNotBlockAcceptAndIsTracked(t *testing.T) {
	ctx, release := context.WithCancel(context.Background())
	listener := &refusalGateListener{waiting: make(chan struct{}), closed: make(chan struct{})}
	clients := make([]net.Conn, 0, maxConcurrentConns+1)
	var first *refusalGateConn
	for range maxConcurrentConns + 1 {
		server, client := net.Pipe()
		conn := &refusalGateConn{Conn: server, started: make(chan struct{}), release: ctx.Done()}
		if first == nil {
			first = conn
		}
		listener.queue = append(listener.queue, conn)
		clients = append(clients, client)
	}
	s := &Server{listener: listener, conns: make(map[net.Conn]struct{})}
	for range maxConcurrentConns {
		s.conns[&net.UnixConn{}] = struct{}{}
	}
	loopDone := make(chan struct{})
	s.wg.Add(1)
	go func() {
		s.acceptLoop()
		close(loopDone)
	}()
	defer func() {
		release()
		_ = listener.Close()
		for _, client := range clients {
			_ = client.Close()
		}
		s.wg.Wait()
	}()
	select {
	case <-first.started:
	case <-time.After(5 * time.Second):
		t.Fatal("refusal did not reach its cleanup read")
	}
	select {
	case <-listener.waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("refusal cleanup blocked the accept loop")
	}
	extra := clients[len(clients)-1]
	_ = extra.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := extra.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("extra refusal was not closed while cleanup was busy: %v", err)
	}
	_ = listener.Close()
	select {
	case <-loopDone:
	case <-time.After(5 * time.Second):
		t.Fatal("accept loop did not stop")
	}
	waited := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("shutdown did not track refusal cleanup")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("refusal cleanup did not finish after release")
	}
}
