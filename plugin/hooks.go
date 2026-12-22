package plugin

const eventQueueSize = 256

// outputQueueSize is the number of output lines of programs that can wait for
// a plugin. A program waits while the queue is full.
const outputQueueSize = 4096

// Event name constants.
const (
	EventAppStart      = "app.start"
	EventAppQuit       = "app.quit"
	EventPlaybackState = "playback.state"
	EventTrackChange   = "track.change"
	EventTrackScrobble = "track.scrobble"
	EventPlayerSeek    = "player.seek"   // data: position, duration (seconds)
	EventPlayerVolume  = "player.volume" // data: db
	EventPlayerEQ      = "player.eq"     // data: bands (10-array), preset
	EventPlayerMode    = "player.mode"   // data: shuffle (bool), repeat ("Off"/"All"/"One")
	EventQueueChange   = "queue.change"  // data: count, index, queued
	EventQueueEnd      = "queue.end"     // data: the finished track (same shape as track.change)
	EventPlaybackStop  = "playback.stop" // data: none; an explicit stop by the user, never a queue running out
	EventThemeChange   = "theme.change"  // data: the theme.get keys Name, BG, Accent, BrightFG, FG, Green, Yellow, Red
)
