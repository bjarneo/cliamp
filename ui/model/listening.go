package model

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/plugin"
	"github.com/bjarneo/cliamp/provider"
)

type listeningState struct {
	clock        int
	showDetails  bool
	newTracks    bool // tracks joined the queue after the last length probe started
	sleepUntil   time.Time
	sleepMinutes int
	decodedRate  int
	queueSource  string
	lengths      map[string]int
	probeCancel  context.CancelFunc
	probeGen     uint64
	bookmarks    map[string]sourceBookmark
	restoreName  string
}

type sourceBookmark struct {
	tracks         []playlist.Track
	index, seconds int
}

// Duration scans belong to the playlist revision, not to each visualizer frame.
type previewCache struct {
	list              *playlist.Playlist
	revision          uint64
	detached, measure bool
	next              []playlist.Track
	seconds           int
}

func (m *Model) preview() ([]playlist.Track, int) {
	if m.playlist == nil {
		return nil, -1
	}
	rev := m.playlist.Revision()
	var c *previewCache
	if m.caches != nil {
		c = &m.caches.preview
	}
	if c != nil && c.list == m.playlist && c.revision == rev && c.detached == m.playbackDetached && c.measure == m.listening.showDetails {
		return c.next, c.seconds
	}
	next, seconds := m.playlist.Preview(3, m.playbackDetached, m.listening.lengths)
	if c != nil {
		*c = previewCache{list: m.playlist, revision: rev, detached: m.playbackDetached, measure: m.listening.showDetails, next: next, seconds: seconds}
	}
	return next, seconds
}

func (m *Model) listeningLine() string {
	var parts []string
	if !m.listening.sleepUntil.IsZero() {
		left := max(0, time.Until(m.listening.sleepUntil))
		parts = append(parts, "Sleep "+formatClock(left))
	}
	if m.listening.showDetails && m.playlist != nil && m.player != nil {
		_, seconds := m.preview()
		track, _ := m.currentPlaybackTrack()
		dur := playlist.KnownDuration(m.cachedDur)
		if dur <= 0 {
			dur = track.Duration()
		}
		if dur <= 0 {
			dur = time.Duration(playlist.KnownSecs(m.listening.lengths[track.Path])) * time.Second
		}
		left := "Playlist --:--"
		if m.playlist.Repeat() != playlist.RepeatOff {
			left = "Repeat " + m.playlist.Repeat().String()
		} else if seconds >= 0 && dur > 0 && !track.IsLive() && !m.tracksPaging {
			left = "Playlist " + formatClock(time.Duration(seconds)*time.Second+max(0, dur-m.cachedPos)) + " left"
		} else if m.listening.probeCancel != nil {
			left = "Checking lengths…"
		}
		gapless := "Gapless idle"
		if m.player.HasPreload() {
			gapless = "Gapless ready"
		} else if m.preloading {
			gapless = "Preload…"
		}
		parts = append(parts, left, gapless)
	}
	if len(parts) == 0 {
		return ""
	}
	return dimStyle.Render(truncate(strings.Join(parts, " · "), m.layout.panelWidth))
}

func (m *Model) listeningControl(key string) tea.Cmd {
	switch key {
	case "\\":
		m.toggleMute()
	case "Z":
		m.cycleSleep(time.Now())
	case "alt+t":
		m.cycleClock()
	case "alt+l":
		m.listening.showDetails = !m.listening.showDetails
		m.status.Clear()
		m.resetLengthProbe()
		if m.listening.showDetails {
			return m.probeLengths()
		}
	}
	return nil
}

type lengthsMsg struct {
	gen     uint64
	lengths map[string]int
}

func (m *Model) resetLengthProbe() {
	if m.listening.probeCancel != nil {
		m.listening.probeCancel()
	}
	if m.caches != nil {
		m.caches.playlist.valid = false
		m.caches.preview.list = nil
	}
	m.listening.probeCancel = nil
	m.listening.probeGen++
	m.listening.lengths = nil
}

// SetLengthCachePath makes the cache of local file lengths persist at path, so
// the next run does not probe the same files again.
func (m *Model) SetLengthCachePath(path string) {
	m.ensureRuntime().lengths.SetStore(path)
}

// Only an explicit request for remaining time starts local file probes. The
// result is display metadata, not a playlist edit that would invalidate undo.
// A probe goes on where the one before it stopped. The lengths that are known
// stay until its result arrives.
func (m *Model) probeLengths() tea.Cmd {
	m.listening.newTracks = false
	if m.listening.lengths == nil {
		m.listening.lengths = make(map[string]int)
	}
	if m.playlist == nil || m.playlist.Len() == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.listening.probeCancel = cancel
	gen, list, cache := m.listening.probeGen, m.playlist, &m.ensureRuntime().lengths
	return func() tea.Msg {
		defer cancel()
		msg := lengthsMsg{gen: gen, lengths: make(map[string]int)}
		if _, err := exec.LookPath("ffprobe"); err != nil {
			return msg
		}
		var paths []string
		seen := make(map[string]bool)
		for i, n := 0, list.Len(); i < n; i++ {
			track, ok := list.Track(i)
			if !ok || seen[track.Path] || track.Stream || track.Unplayable || track.KnownDurationSecs() > 0 || !plainLocalPath(track.Path) {
				continue
			}
			seen[track.Path] = true
			paths = append(paths, track.Path)
		}
		msg.lengths = cache.Durations(ctx, paths)
		return msg
	}
}

func (m *Model) jumpToPlaying() {
	if !m.isPlaying() && !m.startPending() {
		m.status.Warning("No track is playing.", statusTTLShort)
		return
	}
	idx := m.playlist.Index()
	if m.playbackDetached {
		idx = trackIndexByPath(m.playlist.Tracks(), m.playingTrack.Path)
	}
	if idx < 0 {
		m.status.Warning("The track is outside this playlist.", statusTTLDefault)
		return
	}
	m.focus, m.plCursor = focusPlaylist, idx
	m.recomputeLayout()
	m.plScroll = max(0, m.plCursorRow()-m.effectivePlaylistVisible()/2)
	m.adjustScroll()
}

func (m *Model) toggleMute() {
	m.player.SetMuted(!m.player.Muted())
	if m.player.Muted() {
		m.status.Show("Muted. Press \\ to unmute.", statusTTLShort)
	} else {
		m.status.Showf(statusTTLShort, "Volume %s dB", gainText(m.player.Volume()))
	}
}

func (m *Model) cycleSleep(now time.Time) {
	for _, minutes := range []int{15, 30, 45, 60, 90} {
		if minutes > m.listening.sleepMinutes {
			m.listening.sleepMinutes = minutes
			m.listening.sleepUntil = now.Add(time.Duration(minutes) * time.Minute)
			m.status.Showf(statusTTLDefault, "Sleep timer: %d min. Z changes it.", minutes)
			return
		}
	}
	m.listening.sleepMinutes = 0
	m.listening.sleepUntil = time.Time{}
	m.status.Show("Sleep timer off", statusTTLShort)
}

// setSleep sets the sleep timer to stop playback minutes from now. 0 turns
// the timer off.
func (m *Model) setSleep(minutes int, now time.Time) {
	if minutes <= 0 {
		m.listening.sleepMinutes = 0
		m.listening.sleepUntil = time.Time{}
		m.status.Show("Sleep timer off", statusTTLShort)
		return
	}
	m.listening.sleepMinutes = minutes
	m.listening.sleepUntil = now.Add(time.Duration(minutes) * time.Minute)
	m.status.Showf(statusTTLDefault, "Sleep timer: %d min. Z changes it.", minutes)
}

func (m *Model) expireSleep(now time.Time) bool {
	if m.listening.sleepUntil.IsZero() || now.Before(m.listening.sleepUntil) {
		return false
	}
	m.listening.sleepUntil = time.Time{}
	m.listening.sleepMinutes = 0
	m.stopByUser()
	m.status.Show("Sleep timer stopped playback.", statusTTLDefault)
	return true
}

func (m *Model) cycleClock() {
	m.listening.clock = (m.listening.clock + 1) % 3
	m.status.Show([]string{"Elapsed / total", "Elapsed / remaining", "Remaining / total"}[m.listening.clock], statusTTLShort)
}

func (m *Model) transportClock(pos, dur time.Duration, live bool) string {
	if live {
		return formatClock(pos) + " / LIVE"
	}
	if dur <= 0 {
		return formatClock(pos) + " / --:--"
	}
	switch m.listening.clock {
	case 1:
		return formatClock(pos) + " / -" + formatClock(dur-pos)
	case 2:
		return "-" + formatClock(dur-pos) + " / " + formatClock(dur)
	default:
		return formatClock(pos) + " / " + formatClock(dur)
	}
}

// Prefer the decoder report over the capture device's sample rate. Only show
// complete fields, with the codec and lossless label first in tight spaces.
func (m *Model) sourceFormat(t playlist.Track, room int) string {
	if m.buffering || !m.isPlaying() {
		return ""
	}
	if m.pluginFormat != (PluginStreamFormatMsg{}) {
		return pluginFormatLabel(m.pluginFormat, room)
	}
	key, _, ok := strings.Cut(t.Path, ":")
	if !ok {
		return ""
	}
	for _, entry := range m.providers {
		if entry.Key != key {
			continue
		}
		reporter, ok := provider.As[provider.PlaybackFormatReporter](entry.Provider)
		if !ok {
			continue
		}
		codec, rate := reporter.PlaybackFormat(t.Path)
		if codec == "" {
			continue
		}
		label := strings.ToUpper(terminalText(codec))
		if label == "FLAC" {
			label += " · Lossless"
			if room < lipgloss.Width(label) {
				label = "Lossless"
			}
		}
		if lipgloss.Width(label) > room {
			return ""
		}
		if full := terminalText(entry.Provider.Name()) + " · " + label; lipgloss.Width(full) <= room {
			label = full
		}
		if rate > 0 {
			if full := label + fmt.Sprintf(" · %g kHz", float64(rate)/1000); lipgloss.Width(full) <= room {
				label = full
			}
		}
		return label
	}
	return ""
}

// pluginFormatLabel joins the known fields of a plugin's format report and
// drops fields from the end until the label fits in room.
func pluginFormatLabel(f PluginStreamFormatMsg, room int) string {
	var parts []string
	if codec := strings.ToUpper(terminalText(f.Codec)); codec != "" {
		parts = append(parts, codec)
	}
	if f.BitDepth > 0 {
		parts = append(parts, fmt.Sprintf("%d-bit", f.BitDepth))
	}
	if f.SampleRate > 0 {
		parts = append(parts, fmt.Sprintf("%g kHz", float64(f.SampleRate)/1000))
	}
	if f.Bitrate > 0 {
		parts = append(parts, fmt.Sprintf("%d kbps", f.Bitrate))
	}
	for ; len(parts) > 0; parts = parts[:len(parts)-1] {
		if label := strings.Join(parts, " · "); lipgloss.Width(label) <= room {
			return label
		}
	}
	return ""
}

func (m *Model) audioDetail(t playlist.Track) string {
	codec := strings.ToUpper(terminalText(t.Meta("radio.codec")))
	if codec == "" && !t.Stream {
		switch ext := strings.ToLower(filepath.Ext(t.Path)); ext {
		case ".flac", ".wav", ".mp3", ".ogg", ".opus", ".aac", ".m4a", ".alac", ".wma":
			codec = strings.ToUpper(ext[1:])
		}
	}
	var parts []string
	if m.playingProvider != "" && m.playingProvider != providerName(m.provider) && (m.isPlaying() || m.buffering) {
		parts = append(parts, terminalText(m.playingProvider))
	}
	if codec != "" {
		parts = append(parts, codec)
	}
	if kbps, err := strconv.Atoi(t.Meta("radio.bitrate")); err == nil && kbps > 0 {
		parts = append(parts, fmt.Sprintf("%d kbps", kbps))
	}
	if rate := m.listening.decodedRate; rate > 0 && m.isPlaying() && !m.buffering {
		parts = append(parts, fmt.Sprintf("%g kHz", float64(rate)/1000))
	}
	return strings.Join(parts, " · ")
}

// Track metadata takes priority over the source of a mixed playlist. The
// provider currently open in the browser can be unrelated to either one.
func (m *Model) trackSource(t playlist.Track) string {
	if name := m.pluginSource(t); name != "" {
		return name
	}
	for _, entry := range m.providers {
		if entry.Key == "" || entry.Provider == nil {
			continue
		}
		if t.Meta(entry.Key+".id") != "" || strings.HasPrefix(t.Path, entry.Key+":") ||
			(entry.Key == "podcast" && t.Meta("podcast.feed") != "") ||
			(entry.Key == "radio" && t.Meta("radio.codec") != "") {
			return entry.Provider.Name()
		}
	}
	if !t.Stream && plainLocalPath(t.Path) && !strings.Contains(t.Path, "://") && m.localProvider != nil {
		return m.localProvider.Name()
	}
	if m.listening.queueSource != "" {
		return m.listening.queueSource
	}
	return providerName(m.provider)
}

// pluginSource returns the name of the source of a track from a plugin, or "".
// One plugin can supply more than one source, as ytmusic does. The track then
// keeps the source of its list or the one that is open.
func (m *Model) pluginSource(t playlist.Track) string {
	var names []string
	for _, entry := range m.providers {
		if s, ok := entry.Provider.(*plugin.Source); ok && s.Owns(t) {
			names = append(names, s.Name())
		}
	}
	for _, name := range []string{m.listening.queueSource, providerName(m.provider)} {
		if slices.Contains(names, name) {
			return name
		}
	}
	if len(names) > 0 {
		return names[0]
	}
	return ""
}

// A source owns the last list actually played from it, even after a switch
// to a different browser. The playback context is immutable after capture.
func (m *Model) rememberSource(elapsed, duration time.Duration) {
	idx := m.playbackContextIndex
	if m.headless || m.playingProvider == "" || idx < 0 || idx >= len(m.playbackContext) || m.playbackContext[idx].Path != m.playingTrack.Path {
		return
	}
	if m.listening.bookmarks == nil {
		m.listening.bookmarks = make(map[string]sourceBookmark)
	}
	b := sourceBookmark{tracks: m.playbackContext, index: idx}
	// The engine is stopped while a broken stream restarts.
	seekable := m.player.Seekable() || m.reconnect.position > 0
	if !m.playingTrack.IsLive() && seekable && (duration <= 0 || elapsed < duration-time.Second) {
		b.seconds = max(0, int(m.savedPosition(elapsed).Seconds()))
	}
	m.listening.bookmarks[m.playingProvider] = b
}

func (m *Model) requestSourceResume() tea.Cmd {
	name := providerName(m.provider)
	if m.playingProvider == name && m.playingTrackStarted && m.player.IsPlaying() {
		m.rememberSource(m.player.PositionAndDuration())
	}
	_, ok := m.listening.bookmarks[name]
	if !ok {
		m.status.Warning("No previous session for this source.", statusTTLDefault)
		return nil
	}
	m.listening.restoreName = name
	if m.playlist.Len() == 0 {
		return m.finishSourceResume(true)
	}
	return nil
}

func (m *Model) finishSourceResume(confirm bool) tea.Cmd {
	name := m.listening.restoreName
	m.listening.restoreName = ""
	m.status.Clear()
	b, ok := m.listening.bookmarks[name]
	if !confirm || !ok || name != providerName(m.provider) {
		return nil
	}
	m.plManager.visible = false
	m.nextTracksRequest()
	m.provPane.loading = false
	m.replaceQueueAt(b.tracks, b.index, queueOrigin{provider: name})
	m.SetResume(b.tracks[b.index].Path, b.seconds)
	return m.playCurrentTrack()
}
