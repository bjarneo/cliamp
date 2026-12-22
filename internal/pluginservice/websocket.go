package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"github.com/coder/websocket"
)

const maxSockets = 4

func (s *Service) websocketCall(ctx context.Context, op string, params json.RawMessage) (any, error) {
	var p struct {
		URL     string
		Headers map[string]string
		ID      int64
		Message *string
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	switch op {
	case "connect":
		if u, err := url.Parse(p.URL); err != nil || (u.Scheme != "ws" && u.Scheme != "wss") {
			return nil, errors.New("only ws and wss URLs are allowed")
		}
		return s.connect(ctx, p.URL, p.Headers)
	case "send", "close":
		s.mu.Lock()
		conn := s.sockets[p.ID]
		s.mu.Unlock()
		if conn == nil {
			return nil, errors.New("unknown websocket id")
		}
		if op == "close" {
			return success(conn.CloseNow())
		}
		if p.Message == nil || len(*p.Message) > maxResponseBody {
			return nil, errors.New("websocket message missing or over 1 MiB")
		}
		ctx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()
		return success(conn.Write(ctx, websocket.MessageText, []byte(*p.Message)))
	}
	return nil, fmt.Errorf("unknown websocket method %q", op)
}

func (s *Service) connect(ctx context.Context, endpoint string, headers map[string]string) (any, error) {
	// Reserve a slot before the handshake so concurrent calls respect the cap.
	s.mu.Lock()
	if len(s.sockets) >= maxSockets {
		s.mu.Unlock()
		return nil, errors.New("websocket connection limit reached")
	}
	s.nextID++
	id := s.nextID
	s.sockets[id] = nil
	s.mu.Unlock()

	// The HTTP client of a provider allows more time than a handshake needs.
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{
		HTTPClient: s.client, HTTPHeader: requestHeaders(headers),
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		delete(s.sockets, id)
		return nil, err
	}
	conn.SetReadLimit(maxResponseBody)
	s.sockets[id] = conn
	s.wg.Go(func() { s.readSocket(id, conn) })
	return map[string]any{"id": id}, nil
}

func (s *Service) readSocket(id int64, conn *websocket.Conn) {
	for {
		typ, data, err := conn.Read(s.ctx)
		if err != nil {
			break
		}
		if typ == websocket.MessageText {
			s.emit(s.ctx, "websocket.message", map[string]any{"id": id, "message": string(data)})
		}
	}
	conn.CloseNow()
	s.mu.Lock()
	delete(s.sockets, id)
	s.mu.Unlock()
	s.emit(s.ctx, "websocket.close", map[string]any{"id": id})
}
