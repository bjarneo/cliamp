package spotify

import (
	"strconv"
	"strings"
)

type soloistFormat struct {
	uri, codec string
	sampleRate int
}

// Soloist reports the decoder fields separately. A prefetch can describe a
// different item before the current track ends. Keep its fields separate.
func (t *soloistTrackTracker) decoderField(key, value string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.active || t.finished {
		return
	}
	if key == "track_uri" {
		t.decoderURI = value
		return
	}
	if t.decoderURI == "" || (t.playingURI != "" && !t.matchesCurrentTrackLocked(t.decoderURI)) {
		return
	}
	switch key {
	case "codec":
		t.format = soloistFormat{uri: t.decoderURI}
		switch codec := strings.ToLower(value); codec {
		case "flac", "vorbis", "aac", "opus", "mp3":
			t.format.codec = codec
		}
	case "sample rate":
		if t.format.uri == t.decoderURI {
			hz, _, _ := strings.Cut(value, " ")
			t.format.sampleRate, _ = strconv.Atoi(hz)
		}
	}
}

// PlaybackFormat returns the decoder format for the requested URI, including
// when Spotify substitutes a different recording for the same request.
func (p *SpotifyProvider) PlaybackFormat(uri string) (string, int) {
	c := p.soloist
	// Daemon startup can hold the controller lock for the entire login timeout.
	if c == nil || !c.mu.TryLock() {
		return "", 0
	}
	d := c.daemon
	c.mu.Unlock()
	if d == nil {
		return "", 0
	}
	t := d.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.active || !t.started || t.finished || t.lastErr != nil || uri != t.targetURI ||
		t.format.codec == "" || !t.matchesCurrentTrackLocked(t.format.uri) {
		return "", 0
	}
	return t.format.codec, t.format.sampleRate
}
