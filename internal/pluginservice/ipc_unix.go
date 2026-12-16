//go:build !windows

package pluginservice

import (
	"context"
	"errors"
	"net"

	"github.com/bjarneo/cliamp/internal/pluginipc"
)

func dialIPC(ctx context.Context, endpoint pluginipc.Endpoint) (ipcConn, error) {
	if endpoint.IsPipe() {
		return nil, errors.New("named pipes are only available on Windows")
	}
	dialer := net.Dialer{}
	return dialer.DialContext(ctx, "unix", endpoint.Path)
}
