//go:build linux

package mediactl

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"

	"github.com/bjarneo/cliamp/internal/playback"
)

// discardTransport is a D-Bus transport that drops every write. It lets
// the tests run the godbus property code without a session bus.
type discardTransport struct{}

func (discardTransport) Read([]byte) (int, error)    { return 0, io.EOF }
func (discardTransport) Write(p []byte) (int, error) { return len(p), nil }
func (discardTransport) Close() error                { return nil }

func newTestService(t *testing.T, send func(tea.Msg)) *Service {
	t.Helper()
	conn, err := dbus.NewConn(discardTransport{})
	if err != nil {
		t.Fatalf("dbus.NewConn() error = %v", err)
	}
	svc, err := newService(conn, send)
	if err != nil {
		t.Fatalf("newService() error = %v", err)
	}
	t.Cleanup(svc.Close)
	return svc
}

// returnsWithin fails the test when fn does not return within 2 seconds.
func returnsWithin(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		fn()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not return while send was blocked", what)
	}
}

// TestServiceCallbacksDoNotWaitForSend holds send blocked, as prog.Send
// blocks until the event loop reads the message. Each D-Bus call and the
// event loop Update must still return, and the messages must keep their order.
func TestServiceCallbacksDoNotWaitForSend(t *testing.T) {
	const playerName = "org.mpris.MediaPlayer2.Player"
	type call struct {
		name    string
		do      func(*Service) *dbus.Error
		wantErr *dbus.Error
	}
	setVolume := func(v float64) call {
		return call{name: "Set Volume", do: func(s *Service) *dbus.Error {
			return s.props.Set(playerName, "Volume", dbus.MakeVariant(v))
		}}
	}
	setNaNVolume := setVolume(math.NaN())
	setNaNVolume.wantErr = prop.ErrInvalidArg
	next := call{name: "Next", do: func(s *Service) *dbus.Error { return playerIface{s}.Next() }}
	playPause := call{name: "PlayPause", do: func(s *Service) *dbus.Error { return playerIface{s}.PlayPause() }}
	seek := call{name: "Seek", do: func(s *Service) *dbus.Error { return playerIface{s}.DoSeek(5_000_000) }}

	tests := []struct {
		name  string
		calls []call
		want  []tea.Msg
	}{
		{
			name:  "one volume change",
			calls: []call{setVolume(0.5)},
			want:  []tea.Msg{playback.SetVolumeMsg{VolumeDB: linearToDb(0.5, initialVolumeFloor)}},
		},
		{
			name:  "rapid volume changes keep order",
			calls: []call{setVolume(0.2), setVolume(0.9), setVolume(0.5), setVolume(0.7)},
			want: []tea.Msg{
				playback.SetVolumeMsg{VolumeDB: linearToDb(0.2, initialVolumeFloor)},
				playback.SetVolumeMsg{VolumeDB: linearToDb(0.9, initialVolumeFloor)},
				playback.SetVolumeMsg{VolumeDB: linearToDb(0.5, initialVolumeFloor)},
				playback.SetVolumeMsg{VolumeDB: linearToDb(0.7, initialVolumeFloor)},
			},
		},
		{
			name:  "out of range volume clamps",
			calls: []call{setVolume(1.5), setVolume(-0.5)},
			want: []tea.Msg{
				playback.SetVolumeMsg{VolumeDB: linearToDb(1, initialVolumeFloor)},
				playback.SetVolumeMsg{VolumeDB: linearToDb(0, initialVolumeFloor)},
			},
		},
		{
			name:  "NaN volume sends nothing",
			calls: []call{setVolume(0.3), setNaNVolume, setVolume(0.6)},
			want: []tea.Msg{
				playback.SetVolumeMsg{VolumeDB: linearToDb(0.3, initialVolumeFloor)},
				playback.SetVolumeMsg{VolumeDB: linearToDb(0.6, initialVolumeFloor)},
			},
		},
		{
			name:  "methods and volume keep order",
			calls: []call{next, setVolume(0.3), playPause, seek, setVolume(0.6)},
			want: []tea.Msg{
				playback.NextMsg{},
				playback.SetVolumeMsg{VolumeDB: linearToDb(0.3, initialVolumeFloor)},
				playback.PlayPauseMsg{},
				playback.SeekMsg{Offset: 5 * time.Second},
				playback.SetVolumeMsg{VolumeDB: linearToDb(0.6, initialVolumeFloor)},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			release := make(chan struct{})
			got := make(chan tea.Msg, len(tt.want))
			svc := newTestService(t, func(msg tea.Msg) {
				<-release
				got <- msg
			})

			for _, c := range tt.calls {
				returnsWithin(t, c.name, func() {
					if err := c.do(svc); err != c.wantErr {
						t.Errorf("%s error = %v, want %v", c.name, err, c.wantErr)
					}
				})
			}
			// The event loop calls Update, which takes the godbus
			// Properties lock that the Volume Set held.
			returnsWithin(t, "Update", func() {
				svc.Update(playback.State{Status: playback.StatusPlaying, VolumeDB: -12, VolumeMinDB: -50})
			})

			close(release)
			for i, want := range tt.want {
				select {
				case msg := <-got:
					if msg != want {
						t.Fatalf("message %d = %#v, want %#v", i, msg, want)
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("message %d not sent, want %#v", i, want)
				}
			}
			select {
			case msg := <-got:
				t.Fatalf("unexpected extra message %#v", msg)
			case <-time.After(50 * time.Millisecond):
			}
		})
	}
}

// TestServiceFirstUpdatePublishesState checks that the first Update
// publishes Volume and CanSeek, also when the new value is the Go zero value.
func TestServiceFirstUpdatePublishesState(t *testing.T) {
	const playerName = "org.mpris.MediaPlayer2.Player"
	tests := []struct {
		name        string
		state       playback.State
		wantVolume  float64
		wantCanSeek bool
	}{
		{name: "muted and not seekable", state: playback.State{VolumeDB: -50, VolumeMinDB: -50}, wantVolume: 0, wantCanSeek: false},
		{name: "full volume and seekable", state: playback.State{VolumeDB: 6, VolumeMinDB: -50, Seekable: true}, wantVolume: 1, wantCanSeek: true},
		{name: "0 dB and seekable", state: playback.State{VolumeDB: 0, VolumeMinDB: -50, Seekable: true}, wantVolume: linearAt(0), wantCanSeek: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestService(t, func(tea.Msg) {})
			svc.Update(tt.state)
			if got := svc.props.GetMust(playerName, "Volume"); got != tt.wantVolume {
				t.Errorf("Volume = %v, want %v", got, tt.wantVolume)
			}
			if got := svc.props.GetMust(playerName, "CanSeek"); got != tt.wantCanSeek {
				t.Errorf("CanSeek = %v, want %v", got, tt.wantCanSeek)
			}
		})
	}
}

// TestNewStartsNoSessionBus checks that cliamp does not run dbus-launch when
// there is no session bus.
func TestNewStartsNoSessionBus(t *testing.T) {
	for _, name := range []string{"bus", "dbus-session"} {
		if _, err := os.Stat(fmt.Sprintf("/run/user/%d/%s", os.Getuid(), name)); err == nil {
			t.Skip("this user has a session bus")
		}
	}
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	if err := os.WriteFile(filepath.Join(dir, "dbus-launch"), []byte("#!/bin/sh\n: > '"+started+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	if svc, err := New(func(tea.Msg) {}); err == nil {
		svc.Close()
		t.Error("New() succeeded without a session bus")
	}
	if _, err := os.Stat(started); err == nil {
		t.Error("New() ran dbus-launch")
	}
}

// TestServiceRate checks that Rate follows the playback speed, and that a
// client can set each rate from MinimumRate to MaximumRate.
func TestServiceRate(t *testing.T) {
	const playerName = "org.mpris.MediaPlayer2.Player"
	got := make(chan tea.Msg, 1)
	svc := newTestService(t, func(msg tea.Msg) { got <- msg })
	rate := func(name string, want float64) {
		t.Helper()
		if v := svc.props.GetMust(playerName, name); v != want {
			t.Errorf("%s = %v, want %v", name, v, want)
		}
	}
	rate("Rate", 1)
	rate("MinimumRate", 0.25)
	rate("MaximumRate", 2)
	svc.Update(playback.State{Speed: 1.5})
	rate("Rate", 1.5)

	for _, v := range []float64{0.25, 1, 1.1, 2} {
		if err := svc.props.Set(playerName, "Rate", dbus.MakeVariant(v)); err != nil {
			t.Fatalf("Set Rate %v: %v", v, err)
		}
		select {
		case msg := <-got:
			if want := (playback.SetSpeedMsg{Ratio: v}); msg != want {
				t.Errorf("message = %#v, want %#v", msg, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("Set Rate %v sent no message", v)
		}
	}
	svc.Update(playback.State{Speed: 2})
	for _, v := range []float64{0, 0.2, 2.1, -1, math.NaN(), math.Inf(1)} {
		if err := svc.props.Set(playerName, "Rate", dbus.MakeVariant(v)); err != prop.ErrInvalidArg {
			t.Errorf("Set Rate %v error = %v, want %v", v, err, prop.ErrInvalidArg)
		}
		rate("Rate", 2)
	}
	svc.dispatch(playback.NextMsg{})
	if msg := <-got; msg != (playback.NextMsg{}) {
		t.Errorf("a refused rate sent %#v", msg)
	}

	// The track keeps its rate, so the next Update corrects the client.
	if err := svc.props.Set(playerName, "Rate", dbus.MakeVariant(1.5)); err != nil {
		t.Fatal(err)
	}
	<-got
	svc.Update(playback.State{Speed: 2})
	rate("Rate", 2)
}

// TestServiceSetPositionRange checks that SetPosition ignores a position
// outside the track and a track that is no longer current.
func TestServiceSetPositionRange(t *testing.T) {
	const length = 30 * time.Second
	tests := []struct {
		name     string
		length   time.Duration
		old      bool // use the ID of the track before
		position time.Duration
		want     bool // cliamp seeks
	}{
		{name: "start", length: length, position: 0, want: true},
		{name: "inside", length: length, position: 12 * time.Second, want: true},
		{name: "end", length: length, position: length, want: true},
		{name: "before the start", length: length, position: -5 * time.Second},
		{name: "past the end", length: length, position: length + time.Second},
		{name: "unknown length", position: 45 * time.Second, want: true},
		{name: "before the start without a length", position: -time.Second},
		{name: "old track", length: length, old: true, position: 12 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := make(chan tea.Msg, 2)
			svc := newTestService(t, func(msg tea.Msg) { got <- msg })
			old := svc.trackID
			svc.Update(playback.State{Track: playback.Track{Title: "Song", Duration: tt.length}})
			id := svc.trackID
			if tt.old {
				id = old
			}
			if err := (playerIface{svc}).SetPosition(id, tt.position.Microseconds()); err != nil {
				t.Fatal(err)
			}
			// Next arrives after a seek that cliamp accepted.
			svc.dispatch(playback.NextMsg{})
			want := tea.Msg(playback.NextMsg{})
			if tt.want {
				want = playback.SetPositionMsg{Position: tt.position}
			}
			select {
			case msg := <-got:
				if msg != want {
					t.Errorf("message = %#v, want %#v", msg, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("no message")
			}
		})
	}
}

// TestServiceVolumeUsesStateFloor checks that the Volume property and a
// Volume Set use the engine floor from the last Update. Before the first
// Update, a Volume Set uses the player default floor.
func TestServiceVolumeUsesStateFloor(t *testing.T) {
	const playerName = "org.mpris.MediaPlayer2.Player"
	tests := []struct {
		name       string
		noUpdate   bool
		floor      float64
		volumeDB   float64
		wantVolume float64 // Volume property after Update
		wantSetDB  float64 // dB that a Volume Set of 0 sends
	}{
		{name: "no Update yet uses the player default", noUpdate: true, wantSetDB: -50},
		{name: "floor 0", floor: 0, volumeDB: 0, wantVolume: 0, wantSetDB: 0},
		{name: "floor -30", floor: -30, volumeDB: -30, wantVolume: 0, wantSetDB: -30},
		{name: "floor -50", floor: -50, volumeDB: -40, wantVolume: linearAt(-40), wantSetDB: -50},
		{name: "floor -90", floor: -90, volumeDB: -80, wantVolume: linearAt(-80), wantSetDB: -90},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := make(chan tea.Msg, 1)
			svc := newTestService(t, func(msg tea.Msg) { got <- msg })

			if !tt.noUpdate {
				svc.Update(playback.State{VolumeDB: tt.volumeDB, VolumeMinDB: tt.floor})
				if v := svc.props.GetMust(playerName, "Volume").(float64); math.Abs(v-tt.wantVolume) > 1e-12 {
					t.Fatalf("Volume = %v, want %v", v, tt.wantVolume)
				}
			}

			if err := svc.props.Set(playerName, "Volume", dbus.MakeVariant(0.0)); err != nil {
				t.Fatalf("Set Volume error = %v", err)
			}
			select {
			case msg := <-got:
				if want := (playback.SetVolumeMsg{VolumeDB: tt.wantSetDB}); msg != want {
					t.Fatalf("message = %#v, want %#v", msg, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("Set Volume sent no message")
			}
		})
	}
}

// TestServiceRepublishesClampedVolume checks that a Volume Set that clamps
// to the published volume publishes that volume again. godbus stores the
// value that the client sent, so without a new publish it keeps reporting
// that value. The model sends no Update when its state does not change, so
// the service publishes after send. An Update also publishes.
func TestServiceRepublishesClampedVolume(t *testing.T) {
	const playerName = "org.mpris.MediaPlayer2.Player"
	tests := []struct {
		name     string
		state    playback.State
		set      float64
		want     float64
		lostConn bool // the bus connection closes without Close
	}{
		{name: "below the floor", state: playback.State{VolumeDB: -50, VolumeMinDB: -50}, set: 0.001, want: 0},
		{name: "below 0 at the floor", state: playback.State{VolumeDB: -50, VolumeMinDB: -50}, set: -0.5, want: 0},
		{name: "above 1 at full volume", state: playback.State{VolumeDB: 6, VolumeMinDB: -50}, set: 1.5, want: 1},
		{name: "lost connection", state: playback.State{VolumeDB: -50, VolumeMinDB: -50}, set: 0.001, want: 0, lostConn: true},
	}
	for _, tt := range tests {
		t.Run(tt.name+" without Update", func(t *testing.T) {
			got := make(chan tea.Msg, 1)
			svc := newTestService(t, func(msg tea.Msg) { got <- msg })
			svc.Update(tt.state)

			if tt.lostConn {
				svc.conn.Close()
				// The emit fails, so Set returns an error after the
				// callback queues the message.
				_ = svc.props.Set(playerName, "Volume", dbus.MakeVariant(tt.set))
			} else if err := svc.props.Set(playerName, "Volume", dbus.MakeVariant(tt.set)); err != nil {
				t.Fatalf("Set Volume error = %v", err)
			}
			select {
			case <-got:
			case <-time.After(2 * time.Second):
				t.Fatal("Set Volume sent no message")
			}
			if tt.lostConn {
				// forwardMessages sends the next message only after
				// republishVolume returns without a panic.
				svc.dispatch(playback.NextMsg{})
				select {
				case <-got:
				case <-time.After(2 * time.Second):
					t.Fatal("forwardMessages stopped after the failed publish")
				}
			}
			deadline := time.Now().Add(2 * time.Second)
			for svc.props.GetMust(playerName, "Volume") != tt.want {
				if time.Now().After(deadline) {
					t.Fatalf("Volume = %v, want %v", svc.props.GetMust(playerName, "Volume"), tt.want)
				}
				time.Sleep(time.Millisecond)
			}
		})
		if tt.lostConn {
			continue
		}
		t.Run(tt.name+" with Update", func(t *testing.T) {
			// send blocks, so only Update can publish.
			release := make(chan struct{})
			svc := newTestService(t, func(tea.Msg) { <-release })
			t.Cleanup(func() { close(release) })
			svc.Update(tt.state)

			if err := svc.props.Set(playerName, "Volume", dbus.MakeVariant(tt.set)); err != nil {
				t.Fatalf("Set Volume error = %v", err)
			}
			if got := svc.props.GetMust(playerName, "Volume"); got != tt.set {
				t.Fatalf("Volume before Update = %v, want the client value %v", got, tt.set)
			}
			svc.Update(tt.state)
			if got := svc.props.GetMust(playerName, "Volume"); got != tt.want {
				t.Errorf("Volume = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestServiceUpdateAfterConnectionLoss checks that Update does not panic
// after the bus connection drops. godbus then fails each property emit, and
// SetMust panics. The model calls Update on the event loop, so a panic there
// ends cliamp in the middle of playback.
func TestServiceUpdateAfterConnectionLoss(t *testing.T) {
	base := playback.State{Status: playback.StatusPaused, VolumeDB: -12, VolumeMinDB: -50, Seekable: true}
	tests := []struct {
		name   string
		change func(*playback.State)
	}{
		{name: "status", change: func(s *playback.State) { s.Status = playback.StatusPlaying }},
		{name: "track", change: func(s *playback.State) { s.Track.Title = "Next" }},
		{name: "volume", change: func(s *playback.State) { s.VolumeDB = -6 }},
		{name: "can seek", change: func(s *playback.State) { s.Seekable = false }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestService(t, func(tea.Msg) {})
			svc.Update(base)
			svc.conn.Close()

			state := base
			tt.change(&state)
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("Update panicked after the connection dropped: %v", r)
				}
			}()
			svc.Update(state)
		})
	}
}

// TestServicePublishAfterConnectionLoss checks the guard for a connection
// that drops while Update or republishVolume publishes.
func TestServicePublishAfterConnectionLoss(t *testing.T) {
	svc := newTestService(t, func(tea.Msg) {})
	svc.conn.Close()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("publish panicked after the connection dropped: %v", r)
		}
	}()
	svc.publish("PlaybackStatus", string(playback.StatusPlaying))
}

// TestServiceTrackIDFollowsTrackIdentity checks that a change of only the
// duration or the art URL keeps mpris:trackid. A buffered track gets its
// probed length mid-track, and a client SetPosition with the id it read
// earlier must still apply. Metadata still publishes the new values.
func TestServiceTrackIDFollowsTrackIdentity(t *testing.T) {
	first := playback.Track{Title: "Song", Artist: "Artist", URL: "https://example.com/song", Duration: 3 * time.Minute}
	tests := []struct {
		name      string
		change    func(*playback.Track)
		wantNewID bool
	}{
		{name: "duration", change: func(tr *playback.Track) { tr.Duration = 3*time.Minute + 2*time.Second }},
		{name: "art url", change: func(tr *playback.Track) { tr.ArtURL = "file:///tmp/cover.jpg" }},
		{name: "user rating", change: func(tr *playback.Track) { tr.UserRating = 5 }},
		{name: "title", change: func(tr *playback.Track) { tr.Title = "Other" }, wantNewID: true},
		{name: "url", change: func(tr *playback.Track) { tr.URL = "https://example.com/other" }, wantNewID: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTestService(t, func(tea.Msg) {})
			svc.Update(playback.State{Track: first})
			firstID := svc.currentMetadata()["mpris:trackid"].Value()

			next := first
			tt.change(&next)
			svc.Update(playback.State{Track: next})
			metadata := svc.currentMetadata()
			if id := metadata["mpris:trackid"].Value(); (id != firstID) != tt.wantNewID {
				t.Fatalf("mpris:trackid = %v after the %s change, first id %v, want new id %v", id, tt.name, firstID, tt.wantNewID)
			}
			if got, want := metadata["mpris:length"].Value(), next.Duration.Microseconds(); got != want {
				t.Fatalf("mpris:length = %v, want %v", got, want)
			}
			if got := metadata["mpris:artUrl"]; next.ArtURL != "" && got.Value() != next.ArtURL {
				t.Fatalf("mpris:artUrl = %v, want %v", got, next.ArtURL)
			}
		})
	}
}

func TestSameTrackUserRatingPreservesIdentity(t *testing.T) {
	first := playback.Track{Title: "Song", Artist: "Artist", URL: "https://example.com/song", Duration: 3 * time.Minute}
	svc := newTestService(t, func(tea.Msg) {})
	svc.Update(playback.State{Track: first})
	firstID := svc.currentMetadata()["mpris:trackid"].Value()

	next := first
	next.UserRating = 4
	svc.Update(playback.State{Track: next})
	metadata := svc.currentMetadata()
	if id := metadata["mpris:trackid"].Value(); id != firstID {
		t.Fatalf("mpris:trackid changed on rating-only update: got %v, want %v", id, firstID)
	}
	if got := metadata["xesam:userRating"].Value().(float64); got != 0.8 {
		t.Fatalf("xesam:userRating = %v, want 0.8", got)
	}
	if !sameTrack(first, next) {
		t.Fatal("sameTrack returned false for rating-only change")
	}
}

// TestServiceMetadataDropsOldTags checks that the metadata of a new track
// holds only its own keys. godbus merged a new map into the old one, so an
// untagged track kept the artist and the album of the track before it.
func TestServiceMetadataDropsOldTags(t *testing.T) {
	svc := newTestService(t, func(tea.Msg) {})
	handler := propsHandler{svc.props, svc}
	svc.Update(playback.State{Track: playback.Track{Title: "Tagged", Artist: "Artist", Album: "Album", Genre: "Rock", TrackNumber: 3, ArtURL: "file:///tmp/a.jpg"}})
	svc.Update(playback.State{Track: playback.Track{Title: "Plain"}})

	all, err := handler.GetAll(playerInterface)
	if err != nil {
		t.Fatalf("GetAll() error = %v", err)
	}
	one, err := handler.Get(playerInterface, "Metadata")
	if err != nil {
		t.Fatalf("Get(Metadata) error = %v", err)
	}
	for name, v := range map[string]dbus.Variant{"current": dbus.MakeVariant(svc.currentMetadata()), "GetAll": all["Metadata"], "Get": one} {
		m, ok := v.Value().(map[string]dbus.Variant)
		if !ok {
			t.Fatalf("%s Metadata = %#v, want a map", name, v.Value())
		}
		if got := m["xesam:title"].Value(); got != "Plain" {
			t.Errorf("%s xesam:title = %v, want Plain", name, got)
		}
		for _, key := range []string{"xesam:artist", "xesam:album", "xesam:genre", "xesam:trackNumber", "mpris:artUrl"} {
			if _, ok := m[key]; ok {
				t.Errorf("%s Metadata keeps %s of the old track: %v", name, key, m)
			}
		}
	}
	if err := handler.Set(playerInterface, "Metadata", dbus.MakeVariant(map[string]dbus.Variant{})); err == nil || err.Name != dbusErrPropertyReadOnly || len(err.Body) != 1 {
		t.Errorf("Set(Metadata) error = %#v, want %s with a message", err, dbusErrPropertyReadOnly)
	}
}

// TestServiceMetadataReadDuringUpdate encodes GetAll and Get replies, as
// godbus does after it releases its lock, while Update changes the track.
// With -race it fails when an Update writes a map that a reply still reads.
func TestServiceMetadataReadDuringUpdate(t *testing.T) {
	svc := newTestService(t, func(tea.Msg) {})
	handler := propsHandler{svc.props, svc}
	stop := make(chan struct{})
	done := make(chan error)
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			all, _ := handler.GetAll(playerInterface)
			one, _ := handler.Get(playerInterface, "Metadata")
			reply := &dbus.Message{
				Type:    dbus.TypeMethodReply,
				Headers: map[dbus.HeaderField]dbus.Variant{dbus.FieldReplySerial: dbus.MakeVariant(uint32(1))},
				Body:    []any{all, one},
			}
			reply.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(reply.Body...))
			if err := reply.EncodeTo(io.Discard, binary.LittleEndian); err != nil {
				done <- err
				return
			}
		}
	}()
	tracks := []playback.Track{
		{Title: "A", Artist: "Artist", Album: "Album", Duration: time.Minute},
		{Title: "B", Genre: "Jazz", ArtURL: "file:///tmp/b.jpg"},
	}
	for i := range 500 {
		svc.Update(playback.State{Track: tracks[i%2], Position: time.Duration(i) * time.Millisecond})
	}
	close(stop)
	if err := <-done; err != nil {
		t.Fatalf("encode reply: %v", err)
	}
}

func TestInstanceNameFollowsTheSpecification(t *testing.T) {
	got := instanceName(4242)
	want := "org.mpris.MediaPlayer2.cliamp.instance4242"
	if got != want {
		t.Fatalf("instanceName(4242) = %q, want %q", got, want)
	}
	if !strings.HasPrefix(got, busName+".") {
		t.Fatalf("%q is not below the well known name %q", got, busName)
	}
}

func TestInstanceNameIsUniquePerProcess(t *testing.T) {
	// Two cliamps on one bus have to ask for two different names, or the
	// second one is left without media controls again.
	if instanceName(os.Getpid()) == instanceName(os.Getpid()+1) {
		t.Fatal("two processes would ask for the same name")
	}
}

// fakeBus answers RequestName from a table and records what was asked for.
type fakeBus struct {
	replies map[string]dbus.RequestNameReply
	err     error
	asked   []string
}

func (f *fakeBus) RequestName(name string, _ dbus.RequestNameFlags) (dbus.RequestNameReply, error) {
	f.asked = append(f.asked, name)
	if f.err != nil {
		return 0, f.err
	}
	reply, ok := f.replies[name]
	if !ok {
		return dbus.RequestNameReplyExists, nil
	}
	return reply, nil
}

func TestRequestNameTakesTheWellKnownNameWhenItIsFree(t *testing.T) {
	bus := &fakeBus{replies: map[string]dbus.RequestNameReply{
		busName: dbus.RequestNameReplyPrimaryOwner,
	}}
	got, err := requestName(bus)
	if err != nil {
		t.Fatalf("requestName: %v", err)
	}
	if got != busName {
		t.Fatalf("got %q, want %q", got, busName)
	}
	if len(bus.asked) != 1 {
		t.Fatalf("asked for %v, want only the well known name", bus.asked)
	}
}

func TestRequestNameFallsBackWhenAnotherCliampHoldsIt(t *testing.T) {
	mine := instanceName(os.Getpid())
	bus := &fakeBus{replies: map[string]dbus.RequestNameReply{
		busName: dbus.RequestNameReplyExists,
		mine:    dbus.RequestNameReplyPrimaryOwner,
	}}
	got, err := requestName(bus)
	if err != nil {
		t.Fatalf("requestName: %v", err)
	}
	if got != mine {
		t.Fatalf("got %q, want the instance name %q", got, mine)
	}
	want := []string{busName, mine}
	if len(bus.asked) != 2 || bus.asked[0] != want[0] || bus.asked[1] != want[1] {
		t.Fatalf("asked for %v, want %v in that order", bus.asked, want)
	}
}

func TestRequestNameGivesUpWhenNeitherNameIsFree(t *testing.T) {
	bus := &fakeBus{replies: map[string]dbus.RequestNameReply{}}
	if _, err := requestName(bus); err == nil {
		t.Fatal("both names taken should be an error")
	}
}

func TestRequestNameReportsABusError(t *testing.T) {
	boom := errors.New("no bus")
	bus := &fakeBus{err: boom}
	_, err := requestName(bus)
	if !errors.Is(err, boom) {
		t.Fatalf("got %v, want it to wrap %v", err, boom)
	}
	if len(bus.asked) != 1 {
		t.Fatalf("asked for %v, want it to stop at the first error", bus.asked)
	}
}

// The concrete connection has to keep satisfying the interface the fallback
// takes, or New would stop compiling for a reason a test should catch first.
var _ nameClaimer = (*dbus.Conn)(nil)

type countingCloseTransport struct {
	discardTransport
	closes atomic.Int32
}

func (c *countingCloseTransport) Close() error {
	c.closes.Add(1)
	return nil
}

func TestServiceCloseIsIdempotentAndClearsConn(t *testing.T) {
	transport := &countingCloseTransport{}
	conn, err := dbus.NewConn(transport)
	if err != nil {
		t.Fatalf("dbus.NewConn() error = %v", err)
	}
	svc, err := newService(conn, func(tea.Msg) {})
	if err != nil {
		t.Fatalf("newService() error = %v", err)
	}

	svc.Close()
	svc.Close()

	if got := transport.closes.Load(); got != 1 {
		t.Fatalf("transport Close count = %d, want 1", got)
	}
	svc.mu.Lock()
	connAfter := svc.conn
	svc.mu.Unlock()
	if connAfter != nil {
		t.Fatal("svc.conn was not cleared by Close")
	}

	// Calls after Close must not panic.
	svc.Update(playback.State{Status: playback.StatusPlaying, Track: playback.Track{Title: "After"}})
	svc.Seeked(time.Second)
}

func TestServiceForwardMessagesStopsMidDrainOnClose(t *testing.T) {
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var sent atomic.Int32

	svc := &Service{
		send: func(tea.Msg) {
			if sent.Add(1) == 1 {
				close(firstStarted)
				<-releaseFirst
			}
		},
		wake: make(chan struct{}, 1),
		done: make(chan struct{}),
	}

	// Enqueue multiple messages before forwardMessages starts so one batch holds all of them.
	for range 5 {
		svc.dispatch(playback.NextMsg{})
	}
	exited := make(chan struct{})
	go func() {
		svc.forwardMessages()
		close(exited)
	}()

	<-firstStarted
	svc.Close()
	close(releaseFirst)

	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("forwardMessages did not exit after Close")
	}
	if got := sent.Load(); got != 1 {
		t.Fatalf("sent count after Close = %d, want 1", got)
	}
}

// serveAuth plays the bus side of the D-Bus handshake on r and w, so a
// connection can run peer to peer without a bus daemon.
func serveAuth(r *bufio.Reader, w io.Writer) error {
	if _, err := r.ReadByte(); err != nil { // the leading NUL byte
		return err
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return err
		}
		switch {
		case strings.TrimSpace(line) == "AUTH":
			if _, err := io.WriteString(w, "REJECTED EXTERNAL\r\n"); err != nil {
				return err
			}
		case strings.HasPrefix(line, "AUTH EXTERNAL"):
			if _, err := io.WriteString(w, "OK 00112233445566778899aabbccddeeff\r\n"); err != nil {
				return err
			}
		case strings.HasPrefix(line, "BEGIN"):
			return nil
		default:
			return errors.New("unexpected auth line " + line)
		}
	}
}

func TestPropertyErrorPassThrough(t *testing.T) {
	if got := propertyError(nil, playerInterface, "Volume"); got != nil {
		t.Fatalf("propertyError(nil) = %#v, want nil", got)
	}
	other := dbus.NewError("org.freedesktop.DBus.Error.Failed", []any{"boom"})
	if got := propertyError(other, playerInterface, "Volume"); got != other {
		t.Fatalf("propertyError(other) = %#v, want %#v", got, other)
	}
}

// TestServicePropertiesErrorsOverBus sends Properties calls through the
// connection's message dispatch, as playerctld does. Unknown interfaces,
// unknown properties, read-only writes and invalid arguments must all fail
// with a standard D-Bus error and a message body, because playerctld crashes
// on an error reply with an empty body. Valid calls must still answer normally.
func TestServicePropertiesErrorsOverBus(t *testing.T) {
	serverSide, peer := net.Pipe()
	t.Cleanup(func() { peer.Close() })

	conn, err := dbus.NewConn(serverSide)
	if err != nil {
		t.Fatalf("dbus.NewConn() error = %v", err)
	}
	authErr := make(chan error, 1)
	go func() { // answers the handshake that conn.Auth starts
		authErr <- serveAuth(bufio.NewReader(peer), peer)
	}()
	if err := conn.Auth(nil); err != nil {
		t.Fatalf("conn.Auth() error = %v", err)
	}
	if err := <-authErr; err != nil {
		t.Fatalf("auth server: %v", err)
	}
	svc, err := newService(conn, func(tea.Msg) {})
	if err != nil {
		t.Fatalf("newService() error = %v", err)
	}
	t.Cleanup(svc.Close)

	replies := bufio.NewReader(peer)
	call := func(member string, body ...any) *dbus.Message {
		t.Helper()
		m := &dbus.Message{
			Type: dbus.TypeMethodCall,
			Headers: map[dbus.HeaderField]dbus.Variant{
				dbus.FieldPath:      dbus.MakeVariant(dbus.ObjectPath("/org/mpris/MediaPlayer2")),
				dbus.FieldInterface: dbus.MakeVariant("org.freedesktop.DBus.Properties"),
				dbus.FieldMember:    dbus.MakeVariant(member),
				dbus.FieldSignature: dbus.MakeVariant(dbus.SignatureOf(body...)),
			},
			Body: body,
		}
		if err := m.EncodeTo(peer, binary.LittleEndian); err != nil {
			t.Fatalf("encode %s: %v", member, err)
		}
		peer.SetReadDeadline(time.Now().Add(2 * time.Second))
		reply, err := dbus.DecodeMessage(replies)
		if err != nil {
			t.Fatalf("decode %s reply: %v", member, err)
		}
		return reply
	}

	const rootIface = "org.mpris.MediaPlayer2"
	tests := []struct {
		name     string
		member   string
		body     []any
		wantName string
		wantMsg  string
	}{
		{
			name:     "GetAll unknown TrackList interface",
			member:   "GetAll",
			body:     []any{"org.mpris.MediaPlayer2.TrackList"},
			wantName: dbusErrUnknownInterface,
			wantMsg:  "no such interface: org.mpris.MediaPlayer2.TrackList",
		},
		{
			name:     "Get unknown TrackList interface",
			member:   "Get",
			body:     []any{"org.mpris.MediaPlayer2.TrackList", "Tracks"},
			wantName: dbusErrUnknownInterface,
			wantMsg:  "no such interface: org.mpris.MediaPlayer2.TrackList",
		},
		{
			name:     "Set unknown TrackList interface",
			member:   "Set",
			body:     []any{"org.mpris.MediaPlayer2.TrackList", "Tracks", dbus.MakeVariant([]string{})},
			wantName: dbusErrUnknownInterface,
			wantMsg:  "no such interface: org.mpris.MediaPlayer2.TrackList",
		},
		{
			name:     "GetAll unknown Playlists interface",
			member:   "GetAll",
			body:     []any{"org.mpris.MediaPlayer2.Playlists"},
			wantName: dbusErrUnknownInterface,
			wantMsg:  "no such interface: org.mpris.MediaPlayer2.Playlists",
		},
		{
			name:     "Get unknown Playlists interface",
			member:   "Get",
			body:     []any{"org.mpris.MediaPlayer2.Playlists", "PlaylistCount"},
			wantName: dbusErrUnknownInterface,
			wantMsg:  "no such interface: org.mpris.MediaPlayer2.Playlists",
		},
		{
			name:     "Get unknown Fullscreen property",
			member:   "Get",
			body:     []any{rootIface, "Fullscreen"},
			wantName: dbusErrUnknownProperty,
			wantMsg:  "no such property: org.mpris.MediaPlayer2.Fullscreen",
		},
		{
			name:     "Get unknown DesktopEntry property",
			member:   "Get",
			body:     []any{rootIface, "DesktopEntry"},
			wantName: dbusErrUnknownProperty,
			wantMsg:  "no such property: org.mpris.MediaPlayer2.DesktopEntry",
		},
		{
			name:     "Get unknown Shuffle property",
			member:   "Get",
			body:     []any{playerInterface, "Shuffle"},
			wantName: dbusErrUnknownProperty,
			wantMsg:  "no such property: org.mpris.MediaPlayer2.Player.Shuffle",
		},
		{
			name:     "Get unknown LoopStatus property",
			member:   "Get",
			body:     []any{playerInterface, "LoopStatus"},
			wantName: dbusErrUnknownProperty,
			wantMsg:  "no such property: org.mpris.MediaPlayer2.Player.LoopStatus",
		},
		{
			name:     "Set unknown Shuffle property",
			member:   "Set",
			body:     []any{playerInterface, "Shuffle", dbus.MakeVariant(true)},
			wantName: dbusErrUnknownProperty,
			wantMsg:  "no such property: org.mpris.MediaPlayer2.Player.Shuffle",
		},
		{
			name:     "Set read-only Identity property",
			member:   "Set",
			body:     []any{rootIface, "Identity", dbus.MakeVariant("Other")},
			wantName: dbusErrPropertyReadOnly,
			wantMsg:  "property is read-only: org.mpris.MediaPlayer2.Identity",
		},
		{
			name:     "Set read-only PlaybackStatus property",
			member:   "Set",
			body:     []any{playerInterface, "PlaybackStatus", dbus.MakeVariant("Playing")},
			wantName: dbusErrPropertyReadOnly,
			wantMsg:  "property is read-only: org.mpris.MediaPlayer2.Player.PlaybackStatus",
		},
		{
			name:     "Set read-only Metadata property",
			member:   "Set",
			body:     []any{playerInterface, "Metadata", dbus.MakeVariant(map[string]dbus.Variant{})},
			wantName: dbusErrPropertyReadOnly,
			wantMsg:  "property is read-only: org.mpris.MediaPlayer2.Player.Metadata",
		},
		{
			name:     "Set Volume with wrong type",
			member:   "Set",
			body:     []any{playerInterface, "Volume", dbus.MakeVariant("loud")},
			wantName: dbusErrInvalidArgs,
			wantMsg:  "invalid value for property: org.mpris.MediaPlayer2.Player.Volume",
		},
		{
			name:     "Set Volume with NaN",
			member:   "Set",
			body:     []any{playerInterface, "Volume", dbus.MakeVariant(math.NaN())},
			wantName: dbusErrInvalidArgs,
			wantMsg:  "invalid value for property: org.mpris.MediaPlayer2.Player.Volume",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			reply := call(tc.member, tc.body...)
			if reply.Type != dbus.TypeError {
				t.Fatalf("%s reply type = %v, want error", tc.member, reply.Type)
			}
			if got, _ := reply.Headers[dbus.FieldErrorName].Value().(string); got != tc.wantName {
				t.Errorf("%s error name = %q, want %q", tc.member, got, tc.wantName)
			}
			if len(reply.Body) != 1 || reply.Body[0] != tc.wantMsg {
				t.Errorf("%s error body = %v, want [%q]", tc.member, reply.Body, tc.wantMsg)
			}
		})
	}

	reply := call("GetAll", rootIface)
	if reply.Type != dbus.TypeMethodReply {
		t.Fatalf("GetAll(known) reply type = %v, want method return", reply.Type)
	}
	reply = call("Get", rootIface, "Identity")
	if reply.Type != dbus.TypeMethodReply || len(reply.Body) != 1 {
		t.Fatalf("Get(Identity) reply = %+v, want one value", reply)
	}
	if v, _ := reply.Body[0].(dbus.Variant); v.Value() != "Cliamp" {
		t.Errorf("Get(Identity) = %v, want Cliamp", reply.Body[0])
	}
}
