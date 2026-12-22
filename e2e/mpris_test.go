//go:build linux

package e2e

import (
	"bufio"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	mprisName   = "org.mpris.MediaPlayer2.cliamp"
	mprisPath   = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	mprisPlayer = "org.mpris.MediaPlayer2.Player"
)

// startBus starts a private session bus and returns its address.
func startBus(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("dbus-daemon is not installed")
	}
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--nopidfile", "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read the bus address: %v", err)
	}
	return strings.TrimSpace(line)
}

// TestMPRIS controls the player over a private session bus and checks the
// properties, the signals and the errors of the MPRIS service.
func TestMPRIS(t *testing.T) {
	addr := startBus(t)
	e := newEnv(t, "DBUS_SESSION_BUS_ADDRESS="+addr)
	lib := fx.library
	relative, err := filepath.Rel(e.root, lib[1].path)
	if err != nil {
		t.Fatal(err)
	}
	p := e.startDaemon(lib[0].path, relative)

	conn, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	hasOwner := func() bool {
		var owned bool
		conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, mprisName).Store(&owned)
		return owned
	}
	waitFor(t, 10*time.Second, "the MPRIS bus name", func() (bool, string) { return hasOwner(), "" })
	obj := conn.Object(mprisName, mprisPath)
	prop := func(name string) any {
		t.Helper()
		v, err := obj.GetProperty(name)
		if err != nil {
			t.Fatalf("get %s: %v", name, err)
		}
		return v.Value()
	}
	call := func(method string, args ...any) {
		t.Helper()
		if err := obj.Call(mprisPlayer+"."+method, 0, args...).Err; err != nil {
			t.Fatalf("%s: %v", method, err)
		}
	}
	waitProp := func(name string, want any) {
		t.Helper()
		waitFor(t, 10*time.Second, name+" = "+toJSON(want), func() (bool, string) {
			got := prop(name)
			return got == want, toJSON(got)
		})
	}
	metadata := func(key string) string {
		meta, _ := prop(mprisPlayer + ".Metadata").(map[string]dbus.Variant)
		s, _ := meta[key].Value().(string)
		return s
	}
	title := func() string { return metadata("xesam:title") }

	if got := prop("org.mpris.MediaPlayer2.Identity"); got != "Cliamp" {
		t.Errorf("Identity = %v", got)
	}
	waitProp(mprisPlayer+".PlaybackStatus", "Stopped")

	t.Log("MPRIS calls control the player")
	call("Play")
	e.waitState("play over MPRIS", func(s state) bool { return s.Player.State == "playing" })
	waitProp(mprisPlayer+".PlaybackStatus", "Playing")
	if got := title(); got != lib[0].title {
		t.Errorf("xesam:title = %q, want %q", got, lib[0].title)
	}
	call("Next")
	e.waitState("next over MPRIS", func(s state) bool { return s.Queue.Index == 1 })
	waitFor(t, 5*time.Second, "the next title", func() (bool, string) { return title() == lib[1].title, title() })
	// The argument was a relative path. A client in another directory can
	// open the URI.
	if got, want := metadata("xesam:url"), (&url.URL{Scheme: "file", Path: lib[1].path}).String(); got != want {
		t.Errorf("xesam:url = %q, want %q", got, want)
	}
	call("Pause")
	e.waitState("pause over MPRIS", func(s state) bool { return s.Player.State == "paused" })
	call("PlayPause")
	e.waitState("PlayPause over MPRIS", func(s state) bool { return s.Player.State == "playing" })
	before := e.state().Player.Position
	call("Seek", int64(4*time.Second/time.Microsecond))
	e.waitState("seek over MPRIS", func(s state) bool { return s.Player.Position >= before+3.5 })

	t.Log("Volume maps to the dB volume")
	if err := obj.SetProperty(mprisPlayer+".Volume", dbus.MakeVariant(0.25)); err != nil {
		t.Fatal(err)
	}
	s := e.waitState("the MPRIS volume", func(s state) bool { return s.Settings.Volume < -3 })
	if v, _ := prop(mprisPlayer + ".Volume").(float64); !near(v, 0.25, 0.01) {
		t.Errorf("Volume = %v after a set to 0.25 (dB %v)", v, s.Settings.Volume)
	}
	e.ok("volume", "0")

	t.Log("an IPC change sends PropertiesChanged")
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(mprisPath), dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")); err != nil {
		t.Fatal(err)
	}
	signals := make(chan *dbus.Signal, 32)
	conn.Signal(signals)
	e.ok("pause")
	deadline := time.After(5 * waitScale * time.Second)
	for got := false; !got; {
		select {
		case sig := <-signals:
			if len(sig.Body) >= 2 {
				changed, _ := sig.Body[1].(map[string]dbus.Variant)
				got = changed["PlaybackStatus"].Value() == "Paused"
			}
		case <-deadline:
			t.Fatal("no PropertiesChanged with PlaybackStatus Paused")
		}
	}

	t.Log("property errors return standard D-Bus errors with a message")
	for _, tc := range []struct {
		method   string
		args     []any
		wantName string
	}{
		{"GetAll", []any{"org.mpris.MediaPlayer2.TrackList"}, "org.freedesktop.DBus.Error.UnknownInterface"},
		{"GetAll", []any{"org.mpris.MediaPlayer2.Playlists"}, "org.freedesktop.DBus.Error.UnknownInterface"},
		{"Get", []any{"org.mpris.MediaPlayer2", "Fullscreen"}, "org.freedesktop.DBus.Error.UnknownProperty"},
		{"Get", []any{mprisPlayer, "Shuffle"}, "org.freedesktop.DBus.Error.UnknownProperty"},
		{"Get", []any{mprisPlayer, "LoopStatus"}, "org.freedesktop.DBus.Error.UnknownProperty"},
		{"Set", []any{"org.mpris.MediaPlayer2", "Identity", dbus.MakeVariant("Other")}, "org.freedesktop.DBus.Error.PropertyReadOnly"},
		{"Set", []any{mprisPlayer, "Metadata", dbus.MakeVariant(map[string]dbus.Variant{})}, "org.freedesktop.DBus.Error.PropertyReadOnly"},
		{"Set", []any{mprisPlayer, "Volume", dbus.MakeVariant("loud")}, "org.freedesktop.DBus.Error.InvalidArgs"},
	} {
		err := obj.Call("org.freedesktop.DBus.Properties."+tc.method, 0, tc.args...).Err
		dbusErr, ok := err.(dbus.Error)
		if !ok || dbusErr.Name != tc.wantName || len(dbusErr.Body) == 0 {
			t.Errorf("%s %v: %#v, want %s with a message", tc.method, tc.args, err, tc.wantName)
		}
	}

	call("Stop")
	e.waitState("stop over MPRIS", func(s state) bool { return s.Player.State == "stopped" })
	if code := p.stop(syscall.SIGTERM); code != 0 {
		t.Fatalf("exit status = %d", code)
	}
	waitFor(t, 5*time.Second, "the release of the bus name", func() (bool, string) { return !hasOwner(), "" })
}

// connectMPRIS connects to the bus at addr and waits for the MPRIS name.
func connectMPRIS(t *testing.T, addr string) (*dbus.Conn, dbus.BusObject) {
	t.Helper()
	conn, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	waitFor(t, 10*time.Second, "the MPRIS bus name", func() (bool, string) {
		var owned bool
		conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, mprisName).Store(&owned)
		return owned, ""
	})
	return conn, conn.Object(mprisName, mprisPath)
}

// TestMPRISMetadata switches between a tagged and an untagged track while a
// client polls GetAll, as playerctld does. The metadata of the untagged track
// must not keep the artist or the album of the tagged one.
func TestMPRISMetadata(t *testing.T) {
	requireFFmpeg(t)
	addr := startBus(t)
	e := newEnv(t, "DBUS_SESSION_BUS_ADDRESS="+addr)
	tagged, plain := fx.encoded["mp3"], fx.library[0]
	e.startDaemon("--auto-play", tagged.path, plain.path)
	conn, obj := connectMPRIS(t, addr)
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(mprisPath), dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged")); err != nil {
		t.Fatal(err)
	}
	signals := make(chan *dbus.Signal, 256)
	conn.Signal(signals)
	// signalled waits for a PropertiesChanged signal with the Metadata of
	// title and returns that Metadata.
	signalled := func(title string) map[string]dbus.Variant {
		t.Helper()
		deadline := time.After(5 * waitScale * time.Second)
		for {
			select {
			case sig := <-signals:
				if len(sig.Body) < 2 {
					continue
				}
				changed, _ := sig.Body[1].(map[string]dbus.Variant)
				if m, ok := changed["Metadata"].Value().(map[string]dbus.Variant); ok && m["xesam:title"].Value() == title {
					return m
				}
			case <-deadline:
				t.Fatalf("no PropertiesChanged with the Metadata of %s", title)
			}
		}
	}

	stop, done := make(chan struct{}), make(chan struct{})
	polls := 0
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
			}
			obj.Call("org.freedesktop.DBus.Properties.GetAll", 0, mprisPlayer)
			obj.Call("org.freedesktop.DBus.Properties.Get", 0, mprisPlayer, "Metadata")
			polls++
		}
	}()
	defer func() { close(stop); <-done }()

	metadata := func() map[string]dbus.Variant {
		v, err := obj.GetProperty(mprisPlayer + ".Metadata")
		if err != nil {
			t.Fatal(err)
		}
		m, _ := v.Value().(map[string]dbus.Variant)
		return m
	}
	for i := range 6 {
		want := tagged
		if i%2 == 1 {
			want = plain
			e.ok("next")
		} else if i > 0 {
			e.ok("prev")
		}
		e.waitState(want.title, func(s state) bool { return s.title() == want.title })
		// The first track started before the subscription.
		if i > 0 {
			if sig := signalled(want.title); want == plain {
				if _, ok := sig["xesam:artist"]; ok {
					t.Fatalf("the signal of the untagged track keeps the old artist: %v", sig)
				}
			}
		}
		var m map[string]dbus.Variant
		waitFor(t, 5*time.Second, "the metadata of "+want.title, func() (bool, string) {
			m = metadata()
			return m["xesam:title"].Value() == want.title, toJSON(m)
		})
		_, hasArtist := m["xesam:artist"]
		_, hasAlbum := m["xesam:album"]
		if want == plain && (hasArtist || hasAlbum) {
			t.Fatalf("metadata of the untagged track keeps the old tags: %v", m)
		}
		if want == tagged && (!hasArtist || m["xesam:album"].Value() != "E2E Album") {
			t.Fatalf("metadata of the tagged track: %v", m)
		}
	}
	if polls < 20 {
		t.Errorf("the client polled %d times", polls)
	}
}
