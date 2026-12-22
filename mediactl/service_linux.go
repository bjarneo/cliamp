//go:build linux

package mediactl

import (
	"fmt"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/internal/playback"
)

func Run(prog *tea.Program, svc *Service) (tea.Model, error) {
	return prog.Run()
}

type Service struct {
	conn  *dbus.Conn
	props *prop.Properties
	send  func(tea.Msg)
	mu    sync.Mutex

	queueMu   sync.Mutex
	queue     []tea.Msg     // messages that wait for forwardMessages
	wake      chan struct{} // tells forwardMessages that queue has messages
	done      chan struct{} // closed by Close to stop forwardMessages
	closeOnce sync.Once

	// volFloor holds the math.Float64bits of the last State.VolumeMinDB,
	// or of initialVolumeFloor before the first Update.
	// The Volume callback reads it without mu, because godbus runs the
	// callback under the Properties lock and Update holds mu while it
	// takes that lock.
	volFloor atomic.Uint64

	// volSet is set by the Volume callback. godbus then holds the value
	// that the client sent, which can differ from the engine volume, for
	// example below the floor. Update and republishVolume publish Volume
	// again when it is set. The callback sets it without mu, for the same
	// reason that it reads volFloor without mu.
	volSet atomic.Bool

	// rateSet is volSet for Rate. A track that plays only at 1.0x keeps
	// that speed when a client sets another one.
	rateSet atomic.Bool

	// metadata holds the map[string]dbus.Variant of Metadata. Service
	// keeps Metadata out of the godbus properties: godbus stores a new
	// map into the old one, so a key of the old track stays, and a Get
	// reply that godbus encodes after it unlocks reads the map while the
	// store writes it. A stored map never changes, so the D-Bus handlers
	// read it without mu.
	metadata atomic.Value

	lastStatus  playback.Status
	lastTrack   playback.Track
	lastVol     float64
	lastRate    float64
	lastCanSeek bool
	trackSeq    int64           // bumped on each track change
	trackID     dbus.ObjectPath // current track's MPRIS object path
}

const introspectXML = `
<node>
  <interface name="org.mpris.MediaPlayer2">
    <method name="Raise"/>
    <method name="Quit"/>
    <property name="Identity" type="s" access="read"/>
    <property name="CanQuit" type="b" access="read"/>
    <property name="CanRaise" type="b" access="read"/>
    <property name="HasTrackList" type="b" access="read"/>
    <property name="SupportedUriSchemes" type="as" access="read"/>
    <property name="SupportedMimeTypes" type="as" access="read"/>
  </interface>
  <interface name="org.mpris.MediaPlayer2.Player">
    <method name="Next"/>
    <method name="Previous"/>
    <method name="Pause"/>
    <method name="PlayPause"/>
    <method name="Stop"/>
    <method name="Play"/>
    <method name="Seek"><arg direction="in" type="x"/></method>
    <method name="SetPosition"><arg direction="in" type="o"/><arg direction="in" type="x"/></method>
    <signal name="Seeked"><arg type="x"/></signal>
    <property name="PlaybackStatus" type="s" access="read"/>
    <property name="Rate" type="d" access="readwrite"/>
    <property name="Metadata" type="a{sv}" access="read"/>
    <property name="Volume" type="d" access="readwrite"/>
    <property name="Position" type="x" access="read"/>
    <property name="MinimumRate" type="d" access="read"/>
    <property name="MaximumRate" type="d" access="read"/>
    <property name="CanGoNext" type="b" access="read"/>
    <property name="CanGoPrevious" type="b" access="read"/>
    <property name="CanPlay" type="b" access="read"/>
    <property name="CanPause" type="b" access="read"/>
    <property name="CanSeek" type="b" access="read"/>
    <property name="CanControl" type="b" access="read"/>
  </interface>
` + introspect.IntrospectDataString + `</node>`

type root struct{ svc *Service }

func (r root) Raise() *dbus.Error { return nil }
func (r root) Quit() *dbus.Error {
	r.svc.dispatch(playback.QuitMsg{})
	return nil
}

// objectPath and playerInterface name the MPRIS object and its Player
// interface.
const (
	objectPath      = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	playerInterface = "org.mpris.MediaPlayer2.Player"
)

type playerIface struct{ svc *Service }

func (p playerIface) Next() *dbus.Error {
	p.svc.dispatch(playback.NextMsg{})
	return nil
}

func (p playerIface) Previous() *dbus.Error {
	p.svc.dispatch(playback.PrevMsg{})
	return nil
}

func (p playerIface) Pause() *dbus.Error {
	p.svc.dispatch(playback.PauseMsg{})
	return nil
}

func (p playerIface) PlayPause() *dbus.Error {
	p.svc.dispatch(playback.PlayPauseMsg{})
	return nil
}

func (p playerIface) Stop() *dbus.Error {
	p.svc.dispatch(playback.StopMsg{})
	return nil
}

func (p playerIface) Play() *dbus.Error {
	p.svc.dispatch(playback.PlayMsg{})
	return nil
}

func (p playerIface) DoSeek(offset int64) *dbus.Error {
	p.svc.dispatch(playback.SeekMsg{Offset: time.Duration(offset) * time.Microsecond})
	return nil
}

func (p playerIface) SetPosition(trackID dbus.ObjectPath, position int64) *dbus.Error {
	// Ignore a seek aimed at a track that is no longer current (the MPRIS
	// spec treats a mismatched TrackId as stale).
	p.svc.mu.Lock()
	cur, length := p.svc.trackID, p.svc.lastTrack.Duration
	p.svc.mu.Unlock()
	if trackID != cur {
		return nil
	}
	// The MPRIS spec also ignores a position outside the track. A length of
	// 0 is unknown.
	if position < 0 || (length > 0 && position > length.Microseconds()) {
		return nil
	}
	p.svc.dispatch(playback.SetPositionMsg{Position: time.Duration(position) * time.Microsecond})
	return nil
}

// busName is the well known name one cliamp owns.
const busName = "org.mpris.MediaPlayer2.cliamp"

// instanceName is the name a second cliamp takes. The MPRIS specification
// reserves the well known name for a single player and tells an application
// that can run more than once to append ".instance<pid>".
func instanceName(pid int) string {
	return fmt.Sprintf("%s.instance%d", busName, pid)
}

// nameClaimer is the part of *dbus.Conn that claiming a name needs, so the
// fallback below can be exercised without a session bus.
type nameClaimer interface {
	RequestName(name string, flags dbus.RequestNameFlags) (dbus.RequestNameReply, error)
}

// requestName claims the well known name, falling back to this process's own
// instance name when another cliamp already holds it.
//
// D-Bus gives the well known name to whoever asks first, so a daemon already
// running left a second cliamp with no media controls at all: no media keys,
// and nothing for a desktop's media widget to read. Taking the instance name
// instead is what the specification asks for and what every MPRIS client
// already looks for.
func requestName(conn nameClaimer) (string, error) {
	for _, name := range []string{busName, instanceName(os.Getpid())} {
		reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
		if err != nil {
			return "", fmt.Errorf("mpris: request name: %w", err)
		}
		if reply == dbus.RequestNameReplyPrimaryOwner {
			return name, nil
		}
	}
	return "", fmt.Errorf("mpris: name already taken")
}

// connectSessionBus connects to the session bus of the user and starts none.
// dbus.ConnectSessionBus runs dbus-launch when there is no bus, and the
// dbus-daemon of that bus stays after cliamp ends.
func connectSessionBus() (*dbus.Conn, error) {
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func New(send func(tea.Msg)) (*Service, error) {
	conn, err := connectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("mpris: session bus: %w", err)
	}

	svc, err := newService(conn, send)
	if err != nil {
		conn.Close()
		return nil, err
	}

	if _, err := requestName(conn); err != nil {
		svc.Close()
		return nil, err
	}
	return svc, nil
}

// initialVolumeFloor is the player default volume_min in dB. A Volume Set
// uses it until the first Update gives the engine floor.
const initialVolumeFloor = -50

// newService exports the MPRIS objects and properties on conn. It starts
// the goroutine that forwards the queued messages to send.
func newService(conn *dbus.Conn, send func(tea.Msg)) (*Service, error) {
	// lastVol, lastRate and lastCanSeek are the initial property values, so
	// that Update publishes the first state that differs from them.
	svc := &Service{
		conn:        conn,
		send:        send,
		wake:        make(chan struct{}, 1),
		done:        make(chan struct{}),
		lastVol:     1.0,
		lastRate:    1.0,
		lastCanSeek: true,
		trackSeq:    1,
		trackID:     trackPath(1),
	}
	svc.volFloor.Store(math.Float64bits(initialVolumeFloor))
	svc.metadata.Store(makeMetadata(playback.Track{}, svc.trackID))
	path := dbus.ObjectPath("/org/mpris/MediaPlayer2")

	if err := conn.Export(root{svc}, path, "org.mpris.MediaPlayer2"); err != nil {
		return nil, fmt.Errorf("mpris: export root: %w", err)
	}
	if err := conn.ExportWithMap(playerIface{svc}, map[string]string{
		"DoSeek": "Seek",
	}, path, "org.mpris.MediaPlayer2.Player"); err != nil {
		return nil, fmt.Errorf("mpris: export player: %w", err)
	}
	if err := conn.Export(introspect.Introspectable(introspectXML), path,
		"org.freedesktop.DBus.Introspectable"); err != nil {
		return nil, fmt.Errorf("mpris: export introspect: %w", err)
	}

	propsSpec := map[string]map[string]*prop.Prop{
		"org.mpris.MediaPlayer2": {
			"Identity":            {Value: "Cliamp", Writable: false, Emit: prop.EmitTrue},
			"CanQuit":             {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanRaise":            {Value: false, Writable: false, Emit: prop.EmitTrue},
			"HasTrackList":        {Value: false, Writable: false, Emit: prop.EmitTrue},
			"SupportedUriSchemes": {Value: []string{}, Writable: false, Emit: prop.EmitTrue},
			"SupportedMimeTypes":  {Value: []string{}, Writable: false, Emit: prop.EmitTrue},
		},
		"org.mpris.MediaPlayer2.Player": {
			"PlaybackStatus": {Value: string(playback.StatusStopped), Writable: false, Emit: prop.EmitTrue},
			"Volume": {Value: svc.lastVol, Writable: true, Emit: prop.EmitTrue, Callback: func(c *prop.Change) *dbus.Error {
				v, ok := c.Value.(float64)
				if !ok {
					return nil
				}
				// The range checks below do not catch NaN, and
				// linearToDb returns NaN for it. The error keeps the
				// published value.
				if math.IsNaN(v) {
					return prop.ErrInvalidArg
				}
				if v < 0 {
					v = 0
				}
				if v > 1 {
					v = 1
				}
				// godbus holds the Properties lock while it runs this callback,
				// and Update needs that lock on the event loop. prog.Send blocks
				// until the event loop reads the message, so a direct send can
				// deadlock the TUI. dispatch only queues the message. The queue
				// is filled under the lock, so it keeps the order of the changes.
				floor := math.Float64frombits(svc.volFloor.Load())
				svc.volSet.Store(true)
				svc.dispatch(playback.SetVolumeMsg{VolumeDB: linearToDb(v, floor)})
				return nil
			}},
			"Position": {Value: int64(0), Writable: false, Emit: prop.EmitFalse},
			"Rate": {Value: svc.lastRate, Writable: true, Emit: prop.EmitTrue, Callback: func(c *prop.Change) *dbus.Error {
				// The error keeps the published value.
				rate, ok := c.Value.(float64)
				if !ok || !(rate >= playback.MinSpeed && rate <= playback.MaxSpeed) {
					return prop.ErrInvalidArg
				}
				svc.rateSet.Store(true)
				svc.dispatch(playback.SetSpeedMsg{Ratio: rate})
				return nil
			}},
			"MinimumRate":   {Value: playback.MinSpeed, Writable: false, Emit: prop.EmitTrue},
			"MaximumRate":   {Value: playback.MaxSpeed, Writable: false, Emit: prop.EmitTrue},
			"CanControl":    {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanPlay":       {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanPause":      {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanGoNext":     {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanGoPrevious": {Value: true, Writable: false, Emit: prop.EmitTrue},
			"CanSeek":       {Value: svc.lastCanSeek, Writable: false, Emit: prop.EmitTrue},
		},
	}

	props, err := prop.Export(conn, path, propsSpec)
	if err != nil {
		return nil, fmt.Errorf("mpris: export props: %w", err)
	}
	svc.props = props
	if err := conn.Export(propsHandler{props, svc}, path, "org.freedesktop.DBus.Properties"); err != nil {
		return nil, fmt.Errorf("mpris: export props handler: %w", err)
	}

	go svc.forwardMessages()
	return svc, nil
}

// dispatch queues msg for send and returns at once. D-Bus handlers use it
// so that no handler waits for the event loop.
func (s *Service) dispatch(msg tea.Msg) {
	s.queueMu.Lock()
	s.queue = append(s.queue, msg)
	s.queueMu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// forwardMessages calls send for each queued message on one goroutine, in
// the order that dispatch queued them.
func (s *Service) forwardMessages() {
	for {
		select {
		case <-s.done:
			return
		case <-s.wake:
		}
		s.queueMu.Lock()
		msgs := s.queue
		s.queue = nil
		s.queueMu.Unlock()
		for _, msg := range msgs {
			select {
			case <-s.done:
				return
			default:
			}
			s.send(msg)
			if vol, ok := msg.(playback.SetVolumeMsg); ok {
				s.republishVolume(vol.VolumeDB)
			}
		}
	}
}

// republishVolume publishes Volume again after send delivered a Volume Set
// that leaves the engine at the published volume. The model then sends no
// Update, because its state does not change.
func (s *Service) republishVolume(db float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
		return
	default:
	}
	if dbToLinear(db, math.Float64frombits(s.volFloor.Load())) != s.lastVol || !s.volSet.Swap(false) {
		return
	}
	s.publish("Volume", s.lastVol)
}

// publish sets a Player property. SetMust panics when the emit fails, for
// example after the bus connection drops. Update runs on the event loop and
// republishVolume on the forward goroutine. A panic on either ends the
// process and leaves the terminal in raw mode, so publish logs the failure.
func (s *Service) publish(name string, v any) {
	defer func() {
		if r := recover(); r != nil {
			applog.Warn("mpris: publish %s: %v", name, r)
		}
	}()
	s.props.SetMust("org.mpris.MediaPlayer2.Player", name, v)
}

// publishMetadata replaces Metadata and emits PropertiesChanged with the new
// map. mu must be held.
func (s *Service) publishMetadata(m map[string]dbus.Variant) {
	s.metadata.Store(m)
	if err := s.conn.Emit(objectPath, "org.freedesktop.DBus.Properties.PropertiesChanged",
		playerInterface, map[string]dbus.Variant{"Metadata": dbus.MakeVariant(m)}, []string{}); err != nil {
		applog.Warn("mpris: publish Metadata: %v", err)
	}
}

// currentMetadata returns the published Metadata. The caller must not change
// the map.
func (s *Service) currentMetadata() map[string]dbus.Variant {
	return s.metadata.Load().(map[string]dbus.Variant)
}

func (s *Service) Update(state playback.State) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A dropped bus connection does not come back, so every emit would fail.
	if s.props == nil || s.conn == nil || !s.conn.Connected() {
		return
	}

	if state.Status != s.lastStatus {
		s.publish("PlaybackStatus", string(state.Status))
		s.lastStatus = state.Status
	}

	if state.Track != s.lastTrack {
		if !sameTrack(state.Track, s.lastTrack) {
			s.trackSeq++
			s.trackID = trackPath(s.trackSeq)
		}
		s.publishMetadata(makeMetadata(state.Track, s.trackID))
		s.lastTrack = state.Track
	}

	s.volFloor.Store(math.Float64bits(state.VolumeMinDB))
	vol := dbToLinear(state.VolumeDB, state.VolumeMinDB)
	if s.volSet.Swap(false) || vol != s.lastVol {
		s.publish("Volume", vol)
		s.lastVol = vol
	}

	if s.rateSet.Swap(false) || state.Speed != s.lastRate {
		s.publish("Rate", state.Speed)
		s.lastRate = state.Speed
	}

	s.publish("Position", state.Position.Microseconds())

	if state.Seekable != s.lastCanSeek {
		s.publish("CanSeek", state.Seekable)
		s.lastCanSeek = state.Seekable
	}
}

// sameTrack reports whether a and b differ at most in Duration, ArtURL or
// UserRating. Those values can change while a track plays; none starts a new
// track, so the track id stays the same, and a client SetPosition with that id
// still applies. Update still republishes metadata when any of them changes.
func sameTrack(a, b playback.Track) bool {
	a.Duration, b.Duration = 0, 0
	a.ArtURL, b.ArtURL = "", ""
	a.UserRating, b.UserRating = 0, 0
	return a == b
}

func (s *Service) Seeked(position time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return
	}
	s.conn.Emit(
		dbus.ObjectPath("/org/mpris/MediaPlayer2"),
		"org.mpris.MediaPlayer2.Player.Seeked",
		position.Microseconds(),
	)
}

func (s *Service) Close() {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		close(s.done)
		// republishVolume checks done under mu so Close waits for any in-flight publish.
		s.mu.Lock()
		if s.conn != nil {
			s.conn.Close()
			s.conn = nil
		}
		s.mu.Unlock()
	})
}

const (
	dbusErrUnknownInterface = "org.freedesktop.DBus.Error.UnknownInterface"
	dbusErrUnknownProperty  = "org.freedesktop.DBus.Error.UnknownProperty"
	dbusErrPropertyReadOnly = "org.freedesktop.DBus.Error.PropertyReadOnly"
	dbusErrInvalidArgs      = "org.freedesktop.DBus.Error.InvalidArgs"
)

// propsHandler replaces the exported Properties object so that property errors
// return standard D-Bus errors with a message body. godbus answers with an
// error that has no body, and playerctld crashes on that reply. It also
// answers for Metadata, which svc keeps.
type propsHandler struct {
	*prop.Properties
	svc *Service
}

// propertyError maps godbus's body-less prop errors to standard D-Bus errors
// with a message body. Other errors pass through.
func propertyError(err *dbus.Error, iface, property string) *dbus.Error {
	if err == nil {
		return nil
	}
	switch err.Name {
	case prop.ErrIfaceNotFound.Name:
		return dbus.NewError(dbusErrUnknownInterface,
			[]any{"no such interface: " + iface})
	case prop.ErrPropNotFound.Name:
		return dbus.NewError(dbusErrUnknownProperty,
			[]any{"no such property: " + iface + "." + property})
	case prop.ErrReadOnly.Name:
		return dbus.NewError(dbusErrPropertyReadOnly,
			[]any{"property is read-only: " + iface + "." + property})
	case prop.ErrInvalidArg.Name:
		return dbus.NewError(dbusErrInvalidArgs,
			[]any{"invalid value for property: " + iface + "." + property})
	default:
		return err
	}
}

// Get implements org.freedesktop.DBus.Properties.Get.
func (h propsHandler) Get(iface, property string) (dbus.Variant, *dbus.Error) {
	if iface == playerInterface && property == "Metadata" {
		return dbus.MakeVariant(h.svc.currentMetadata()), nil
	}
	v, err := h.Properties.Get(iface, property)
	return v, propertyError(err, iface, property)
}

// GetAll implements org.freedesktop.DBus.Properties.GetAll.
func (h propsHandler) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	m, err := h.Properties.GetAll(iface)
	if err == nil && iface == playerInterface {
		m["Metadata"] = dbus.MakeVariant(h.svc.currentMetadata())
	}
	return m, propertyError(err, iface, "")
}

// Set implements org.freedesktop.DBus.Properties.Set.
func (h propsHandler) Set(iface, property string, v dbus.Variant) *dbus.Error {
	if iface == playerInterface && property == "Metadata" {
		return propertyError(prop.ErrReadOnly, iface, property)
	}
	return propertyError(h.Properties.Set(iface, property, v), iface, property)
}
