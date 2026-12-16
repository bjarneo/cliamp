//go:build !windows && !linux

package pluginservice

import (
	"context"
	"net"
)

func dialBoundUnix(ctx context.Context, path string) (ipcConn, error) {
	dialer := net.Dialer{}
	return dialer.DialContext(ctx, "unix", path)
}
