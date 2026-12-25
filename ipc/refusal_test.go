package ipc

import (
	"bufio"
	"encoding/json"
	"net"
	"testing"
	"time"
)

type refusalReadConn struct {
	net.Conn
	read int
}

func (c *refusalReadConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.read += n
	return n, err
}

// Closing a Windows socket with unread input can reset it before the client
// receives the refusal. Read the request while the client receives the reason.
func TestRefusalDrainsTheClientRequest(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	_ = server.SetDeadline(time.Now().Add(5 * time.Second))
	conn := &refusalReadConn{Conn: server}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		refuseConn(conn)
	}()
	request := []byte("{\"version\":3,\"id\":1,\"method\":\"capabilities\"}\n")
	wrote := make(chan error, 1)
	go func() {
		_, err := client.Write(request)
		wrote <- err
	}()
	scanner := bufio.NewScanner(client)
	if !scanner.Scan() {
		t.Fatalf("refusal: %v", scanner.Err())
	}
	var response Response
	if err := json.Unmarshal(scanner.Bytes(), &response); err != nil || response.Error == nil || response.Error.Code != CodeUnavailable {
		t.Fatalf("refusal = %s, %v", scanner.Bytes(), err)
	}
	if err := <-wrote; err != nil {
		t.Fatal(err)
	}
	_ = client.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("refusal did not finish after the client closed")
	}
	if conn.read != len(request) {
		t.Fatalf("read %d request bytes, want %d", conn.read, len(request))
	}
}
