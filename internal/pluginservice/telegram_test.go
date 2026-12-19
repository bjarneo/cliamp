package pluginservice

import (
	"encoding/json"
	"io"
	"net"
	"testing"
)

func TestTelegramTransport(t *testing.T) {
	for _, tc := range []struct {
		addr string
		ok   bool
	}{{"149.154.175.52:443", true}, {"[2001:b28:f23d:f001::a]:443", true}, {"127.0.0.1:443", false}, {"example.org:443", false}, {"149.154.175.52:80", false}} {
		if telegramAddress(tc.addr) != tc.ok {
			t.Errorf("unexpected address verdict for %s", tc.addr)
		}
	}
	s := New("test", nil, nil, nil)
	defer s.Close()
	local, peer := net.Pipe()
	defer peer.Close()
	s.dc = map[int64]net.Conn{1: local}
	go func() { _, _ = peer.Write([]byte{1, 2, 3}) }()
	value, err := s.Call(t.Context(), "telegram.read", json.RawMessage(`{"id":1,"limit":3}`))
	if err != nil || string(value.([]byte)) != "\x01\x02\x03" {
		t.Fatalf("read: %v, %v", value, err)
	}
	s.Close()
	if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("connection open after shutdown: %v", err)
	}
}
