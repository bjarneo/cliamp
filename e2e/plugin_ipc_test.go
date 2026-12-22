//go:build linux

package e2e

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// fakeDiscord is a Discord IPC endpoint. It speaks the frame format of
// Discord: a 4-byte little-endian opcode, a 4-byte little-endian length and a
// JSON body. It answers opcode 0 with a READY dispatch and opcode 1 with an
// echo.
type fakeDiscord struct {
	accepts atomic.Int32
	frames  chan discordFrame
	eof     chan struct{}
}

type discordFrame struct {
	op   uint32
	body map[string]any
}

func encodeFrame(op uint32, body string) []byte {
	b := make([]byte, 8, 8+len(body))
	binary.LittleEndian.PutUint32(b, op)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(body)))
	return append(b, body...)
}

func startFakeDiscord(t *testing.T, path string) *fakeDiscord {
	t.Helper()
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	d := &fakeDiscord{frames: make(chan discordFrame, 16), eof: make(chan struct{}, 16)}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			d.accepts.Add(1)
			go d.serve(c)
		}
	}()
	return d
}

func (d *fakeDiscord) serve(c net.Conn) {
	defer c.Close()
	for {
		head := make([]byte, 8)
		if _, err := io.ReadFull(c, head); err != nil {
			d.eof <- struct{}{}
			return
		}
		op := binary.LittleEndian.Uint32(head)
		body := make([]byte, binary.LittleEndian.Uint32(head[4:]))
		if _, err := io.ReadFull(c, body); err != nil {
			d.eof <- struct{}{}
			return
		}
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		d.frames <- discordFrame{op, m}
		switch op {
		case 0:
			c.Write(encodeFrame(1, `{"cmd":"DISPATCH","evt":"READY","data":{"v":1}}`))
		case 1:
			c.Write(encodeFrame(1, string(body)))
		}
	}
}

func (d *fakeDiscord) waitEOF(t *testing.T, why string) {
	t.Helper()
	select {
	case <-d.eof:
	case <-time.After(5 * waitScale * time.Second):
		t.Fatalf("the endpoint saw no close: %s", why)
	}
}

func (d *fakeDiscord) waitFrame(t *testing.T) discordFrame {
	t.Helper()
	select {
	case f := <-d.frames:
		return f
	case <-time.After(5 * waitScale * time.Second):
		t.Fatal("the endpoint got no frame")
		return discordFrame{}
	}
}

// pluginCall runs a host call through the e2e plugin and decodes the JSON
// result.
func pluginCall(t *testing.T, e *env, method string, params any) map[string]any {
	t.Helper()
	m, ok := pluginCallRaw(t, e, method, params).(map[string]any)
	if !ok {
		t.Fatalf("%s did not return an object", method)
	}
	return m
}

// pluginCallRaw is pluginCall for a result that is not an object, such as
// the true of ipc.write.
func pluginCallRaw(t *testing.T, e *env, method string, params any) any {
	t.Helper()
	b, _ := json.Marshal(params)
	out := e.ok("plugins", "call", "e2e", "call", method, string(b))
	var m any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &m); err != nil {
		t.Fatalf("%s result %q: %v", method, out, err)
	}
	return m
}

// readFrame reads 1 whole frame with ipc.read.
func readFrame(t *testing.T, e *env, id int) []byte {
	t.Helper()
	var got []byte
	deadline := time.Now().Add(5 * waitScale * time.Second)
	for time.Now().Before(deadline) {
		r := pluginCall(t, e, "ipc.read", map[string]any{"id": id, "max_bytes": 4096, "timeout_ms": 500})
		chunk, _ := base64.StdEncoding.DecodeString(r["data"].(string))
		got = append(got, chunk...)
		if len(got) >= 8 && len(got) >= 8+int(binary.LittleEndian.Uint32(got[4:])) {
			return got
		}
	}
	t.Fatalf("no whole frame from ipc.read, got %q", got)
	return nil
}

func connectDiscord(t *testing.T, e *env, path string, pid int) int {
	t.Helper()
	r := pluginCall(t, e, "ipc.connect", map[string]any{"path": path})
	if got := int(r["pid"].(float64)); got != pid {
		t.Fatalf("ipc.connect pid = %d, want the daemon PID %d", got, pid)
	}
	return int(r["id"].(float64))
}

// TestPluginLocalIPC checks that a plugin with an ipc: grant and a matching
// allowed_ipc entry talks to a local socket, and that the host closes the
// connection at reload and at quit.
func TestPluginLocalIPC(t *testing.T) {
	e := newEnv(t)
	runtime := filepath.Join(e.root, "run")
	sock := filepath.Join(runtime, "discord-ipc-0")
	srv := startFakeDiscord(t, sock)
	e.ok("plugins", "install", buildPlugin(t, e, "e2e/testdata/e2eplug"), "--yes")

	t.Log("an allowed_ipc item with a comma refuses the call")
	e.writeConfig("[plugins]\nallowed_ipc = [\"$XDG_RUNTIME_DIR/discord-ipc-0,$XDG_RUNTIME_DIR/x\"]\n")
	p := e.startDaemon()
	r := e.fails("plugins", "call", "e2e", "call", "ipc.connect", fmt.Sprintf(`{"path":%q}`, sock))
	if !strings.Contains(r.stderr, "ipc allowlist required") {
		t.Fatalf("ipc.connect with a comma item, want ipc allowlist required:\n%s", r)
	}
	if n := srv.accepts.Load(); n != 0 {
		t.Fatalf("the endpoint accepted %d connections after a refusal", n)
	}
	if code := p.stop(syscall.SIGTERM); code != 0 {
		t.Fatalf("exit status = %d", code)
	}

	t.Log("a plugin runs a full exchange")
	e.writeConfig("[plugins]\nallowed_ipc = [\"$XDG_RUNTIME_DIR/discord-ipc-*\"]\n")
	p = e.startDaemon()
	pid := p.cmd.Process.Pid
	id := connectDiscord(t, e, sock, pid)
	hello := base64.StdEncoding.EncodeToString(encodeFrame(0, `{"v":1,"client_id":"e2e"}`))
	pluginCallRaw(t, e, "ipc.write", map[string]any{"id": id, "data": hello})
	if f := srv.waitFrame(t); f.op != 0 || f.body["client_id"] != "e2e" || f.body["v"] != float64(1) {
		t.Fatalf("handshake frame = %+v", f)
	}
	ready := readFrame(t, e, id)
	if !strings.Contains(string(ready[8:]), `"evt":"READY"`) {
		t.Fatalf("answer to the handshake = %q", ready)
	}
	activity := fmt.Sprintf(`{"cmd":"SET_ACTIVITY","args":{"pid":%d,"activity":{"details":"e2e title"}},"nonce":"1"}`, pid)
	pluginCallRaw(t, e, "ipc.write", map[string]any{"id": id, "data": base64.StdEncoding.EncodeToString(encodeFrame(1, activity))})
	f := srv.waitFrame(t)
	args, _ := f.body["args"].(map[string]any)
	if f.op != 1 || f.body["cmd"] != "SET_ACTIVITY" || args["pid"] != float64(pid) {
		t.Fatalf("activity frame = %+v", f)
	}
	echo := readFrame(t, e, id)
	if !strings.Contains(string(echo[8:]), "e2e title") {
		t.Fatalf("answer to the activity = %q", echo)
	}
	pluginCallRaw(t, e, "ipc.close", map[string]any{"id": id})
	srv.waitEOF(t, "ipc.close")

	t.Log("plugins reload closes the connection")
	connectDiscord(t, e, sock, pid)
	e.ok("plugins", "reload")
	srv.waitEOF(t, "plugins reload")

	t.Log("SIGTERM closes the connection")
	connectDiscord(t, e, sock, pid)
	if code := p.stop(syscall.SIGTERM); code != 0 {
		t.Fatalf("exit status = %d", code)
	}
	srv.waitEOF(t, "SIGTERM")
	if _, err := os.Stat(sock); err != nil {
		t.Fatal(err)
	}
}
