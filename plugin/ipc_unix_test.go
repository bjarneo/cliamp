//go:build !windows

package plugin

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// listenIPC listens on a Unix socket under $TMPDIR. The returned path is the
// form that a plugin writes in a call.
func listenIPC(t *testing.T, name string) (ipcListener, string) {
	t.Helper()
	ln, err := net.Listen("unix", filepath.Join(os.Getenv("TMPDIR"), name))
	if err != nil {
		t.Fatal(err)
	}
	return unixListener{ln}, "$TMPDIR/" + name
}

type unixListener struct{ net.Listener }

func (l unixListener) Accept() (ipcPeer, error) { return l.Listener.Accept() }
