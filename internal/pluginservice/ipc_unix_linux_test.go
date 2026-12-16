//go:build linux

package pluginservice

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenUnixSocketInodeRejectsSymlink(t *testing.T) {
	dir := ipcTempDir(t)
	sock := filepath.Join(dir, "discord.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	link := filepath.Join(dir, "link.sock")
	if err := os.Symlink(sock, link); err != nil {
		t.Fatal(err)
	}
	if _, err := openUnixSocketInode(link); err == nil {
		t.Fatal("openUnixSocketInode followed a symlink")
	}
}
