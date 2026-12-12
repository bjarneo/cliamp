package pluginservice

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"time"
)

// A Telegram guest implements MTProto. Its transport can only connect to
// Telegram production data centers. It has no DNS or general socket access.
var telegramDCs = []netip.Prefix{
	netip.MustParsePrefix("149.154.160.0/20"), netip.MustParsePrefix("91.108.56.0/22"),
	netip.MustParsePrefix("91.108.4.0/22"), netip.MustParsePrefix("91.108.8.0/22"), netip.MustParsePrefix("91.108.12.0/22"),
	netip.MustParsePrefix("91.108.16.0/22"), netip.MustParsePrefix("91.108.20.0/22"), netip.MustParsePrefix("91.108.0.0/22"),
	netip.MustParsePrefix("2001:b28:f23d::/48"), netip.MustParsePrefix("2001:67c:4e8::/48"), netip.MustParsePrefix("2001:b28:f23f::/48"),
}

func telegramAddress(address string) bool {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || addr.Port() != 443 || addr.Addr().Zone() != "" {
		return false
	}
	for _, dc := range telegramDCs {
		if dc.Contains(addr.Addr()) {
			return true
		}
	}
	return false
}

func (s *Service) telegramCall(ctx context.Context, op string, params json.RawMessage) (any, error) {
	var req struct {
		Address string
		ID      int64
		Limit   int
		Data    []byte
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, err
	}
	s.mu.Lock()
	conn := s.dc[req.ID]
	s.mu.Unlock()
	if op == "connect" {
		if !telegramAddress(req.Address) {
			return nil, errors.New("not a Telegram data center")
		}
		d := net.Dialer{Timeout: 5 * time.Second}
		c, err := d.DialContext(ctx, "tcp", req.Address)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.dc) >= 8 || s.ctx.Err() != nil {
			c.Close()
			return nil, errors.New("too many Telegram connections")
		}
		if s.dc == nil {
			s.dc = make(map[int64]net.Conn)
		}
		s.nextID++
		s.dc[s.nextID] = c
		return s.nextID, nil
	}
	if conn == nil {
		return nil, errors.New("unknown Telegram connection")
	}
	switch op {
	case "close":
		s.mu.Lock()
		delete(s.dc, req.ID)
		s.mu.Unlock()
		return true, conn.Close()
	case "write":
		if len(req.Data) > 1<<20 {
			return nil, errors.New("oversized Telegram write")
		}
		deadline := time.Now().Add(2 * time.Second)
		if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
			deadline = end
		}
		if err := conn.SetWriteDeadline(deadline); err != nil {
			return nil, err
		}
		return conn.Write(req.Data)
	case "read":
		if req.Limit < 1 || req.Limit > 65536 {
			return nil, errors.New("invalid Telegram read length")
		}
		// A short turn lets the single-threaded guest run its writers and timers.
		if err := conn.SetReadDeadline(time.Now().Add(15 * time.Millisecond)); err != nil {
			return nil, err
		}
		b := make([]byte, req.Limit)
		n, err := conn.Read(b)
		var ne net.Error
		if n > 0 || errors.As(err, &ne) && ne.Timeout() {
			return b[:n], nil
		}
		return nil, err
	}
	return nil, errors.New("unknown Telegram transport method")
}
