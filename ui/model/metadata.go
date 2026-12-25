package model

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/playlist"
)

const metadataPaneMaxRows = 8

type metadataField struct {
	label string
	value string
}

// selectedMetadataTrack reads the highlighted row, even while another track is
// playing or a setting has focus. Inspecting metadata never resolves a source.
func (m Model) selectedMetadataTrack() playlist.Track {
	if m.playlist == nil {
		return playlist.Track{}
	}
	track, _ := m.playlist.Track(m.plCursor)
	return track
}

func metadataText(value string) string {
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, ansi.Strip(value))
	return strings.Join(strings.Fields(terminalText(value)), " ")
}

func (m Model) metadataFields() []metadataField {
	track := m.pluginMgr.Enriched(m.selectedMetadataTrack())
	var fields []metadataField
	add := func(label, value string) {
		if value = metadataText(value); value != "" {
			fields = append(fields, metadataField{label, value})
		}
	}
	artist, genre, number := "Artist", "Genre", "Track"
	if track.Meta("podcast.feed") != "" {
		artist, number = "Show", "Episode"
	}
	if track.IsLive() {
		genre = "Tags"
	}
	add("Title", track.Title)
	add(artist, track.Artist)
	if track.Album != track.Artist {
		add("Album", track.Album)
	}
	add(genre, track.Genre)
	if date := track.Meta("podcast.published"); date != "" {
		add("Date", date)
	} else if track.Year > 0 {
		add("Year", strconv.Itoa(track.Year))
	}
	if track.TrackNumber > 0 {
		add(number, strconv.Itoa(track.TrackNumber))
	}
	if secs := track.KnownDurationSecs(); secs > 0 {
		add("Length", formatTrackTime(secs))
	}
	add("ReplayGain", m.replayGainText(track))
	add("Country", track.Meta("radio.country"))
	add("Region", track.Meta("radio.state"))
	codec, bitrate := m.metadataFormat(track)
	add("Codec", strings.ToUpper(metadataText(codec)))
	if bitrate > 0 {
		add("Bitrate", strconv.Itoa(bitrate)+" kbps")
	}
	if track.IsLive() {
		if playlist.IsYTDL(track.Path) {
			add("Type", "Live stream")
		} else {
			add("Type", "Live radio")
		}
		if m.metadataTrackPlaying(track) {
			add("Playing", m.effectiveStreamTitle())
		}
	}
	return fields
}

// metadataFormat returns the codec and bitrate of track when already known.
// Local files use their extension and, when the length is known, the average
// bitrate from the file size. Radio metadata and the playing stream's reported
// format take precedence when present.
func (m Model) metadataFormat(track playlist.Track) (string, int) {
	codec := track.Meta("radio.codec")
	bitrate, _ := strconv.Atoi(track.Meta("radio.bitrate"))
	if bitrate < 0 {
		bitrate = 0
	}
	if m.metadataTrackPlaying(track) && m.pluginFormat != (PluginStreamFormatMsg{}) {
		if m.pluginFormat.Codec != "" {
			codec = m.pluginFormat.Codec
		}
		if m.pluginFormat.Bitrate > 0 {
			bitrate = m.pluginFormat.Bitrate
		}
	}
	if track.Stream || !plainLocalPath(track.Path) || !playlist.IsAudioFile(track.Path) {
		return codec, bitrate
	}
	if codec == "" {
		codec = strings.TrimPrefix(filepath.Ext(track.Path), ".")
	}
	if bitrate == 0 {
		bitrate = m.localFileBitrate(track)
	}
	return codec, bitrate
}

// metadataTrackPlaying reports whether track is the one currently playing.
func (m Model) metadataTrackPlaying(track playlist.Track) bool {
	playing, _ := m.currentPlaybackTrack()
	return m.player != nil && m.player.IsPlaying() && track.Path != "" && track.Path == playing.Path
}

// localFileBitrate returns the average bitrate in kbps of a local file whose
// length is known. It returns 0 when the file or its length is unavailable.
func (m Model) localFileBitrate(track playlist.Track) int {
	secs := track.KnownDurationSecs()
	if secs == 0 && m.metadataTrackPlaying(track) {
		if dur := playlist.KnownDuration(m.cachedDur); dur > 0 {
			secs = int(dur / time.Second)
		}
	}
	if secs == 0 {
		secs = playlist.KnownSecs(m.listening.lengths[track.Path])
	}
	if secs <= 0 {
		return 0
	}
	info, err := os.Stat(track.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return 0
	}
	kbps := int(info.Size() * 8 / (int64(secs) * 1000))
	if kbps <= 0 {
		return 0
	}
	return kbps
}

// metadataPaneRows reserves details only after every direct setting can fit.
// This budget is shared by rendering and Tab navigation.
func (m Model) metadataPaneRows(rows int) int {
	if !m.showMetadata {
		return 0
	}
	controls := 5
	if len(m.providers) > 1 {
		controls++
	}
	available := rows - controls
	if available < 3 {
		return 0
	}
	return min(metadataPaneMaxRows, available)
}

func (m Model) renderMetadataPane(rows int) []string {
	if rows <= 0 {
		return nil
	}
	w := m.layout.settingsWidth
	title := "Metadata"
	if m.ctrlIWorks() {
		title += " [Ctrl+I]"
	}
	lines := []string{fillSeparator(sepHeader(title, w), w)}
	fields := m.metadataFields()
	if len(fields) == 0 {
		return append(lines, dimStyle.Render(truncate("No metadata available", w)))
	}
	count := rows - 1
	if len(fields) > count {
		count-- // keep a route to the complete, scrollable inspector
	}
	for _, field := range fields[:min(len(fields), max(0, count))] {
		label := dimStyle.Render(field.label + repeatSpaces(max(1, 8-len(field.label))))
		lines = append(lines, label+playlistItemStyle.Render(bidi.Field(truncate(field.value, max(1, w-lipgloss.Width(label))))))
	}
	if len(fields) > count {
		lines = append(lines, dimStyle.Render("i: more details"))
	}
	return lines
}

func (m *Model) toggleMetadata() {
	m.SetShowMetadata(!m.showMetadata)
	_ = m.saveConfigBool("show_metadata", m.showMetadata)
	if m.showMetadata && (!m.layout.twoColumn || m.metadataPaneRows(m.effectivePlaylistVisible()) == 0) {
		m.info = infoOverlay{visible: true}
		m.refreshChrome()
	}
}
