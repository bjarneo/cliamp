package ipc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// StreamBands writes one JSON line for each tick of interval, with the
// visualizer bands of spectrum.get. It uses one connection and returns nil
// when ctx ends or the server closes the connection.
func StreamBands(ctx context.Context, sockPath string, interval time.Duration, out io.Writer) error {
	if ctx.Err() != nil {
		return nil
	}
	if interval <= 0 {
		interval = 33 * time.Millisecond
	}
	client, err := Dial(ctx, sockPath)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer client.Close()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var line bytes.Buffer
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-client.Done():
			if ctx.Err() != nil || errors.Is(client.Err(), ErrClientClosed) {
				return nil
			}
			return client.Err()
		case <-ticker.C:
		}
		callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		response, err := client.Do(callCtx, "spectrum.get", nil, false)
		cancel()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, ErrClientClosed) {
				return nil
			}
			return err
		}
		if !response.OK {
			return decodeResponse(response, nil)
		}
		line.Reset()
		if err := json.Compact(&line, response.Result); err != nil || line.Len() == 0 || line.Bytes()[0] != '{' {
			return fmt.Errorf("invalid spectrum payload: %s", response.Result)
		}
		line.WriteByte('\n')
		if _, err := out.Write(line.Bytes()); err != nil {
			return err
		}
	}
}
