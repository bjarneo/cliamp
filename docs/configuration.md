# Configuration

Use the setup wizard for Navidrome, Plex, Jellyfin, Emby and Spotify:

```sh
cliamp setup
```

The wizard writes provider keys into their section and prefills saved values on later runs while preserving `$ENV_VAR` references. It keeps your other keys and comments, and it leaves the rest of your config unchanged. When the wizard rewrites a key line in a section, it drops the comment at the end of that line.

The wizard checks connections for Navidrome, Plex, Jellyfin and Emby. Spotify signs in inside the player. Installed providers and other plugins appear in the same wizard. See [plugin setup](plugins.md#configure-an-installed-plugin).

## Config directory

cliamp searches for its config directory in this order:

- `CLIAMP_CONFIG_DIR`
- `XDG_CONFIG_HOME/cliamp`
- On Windows, `%APPDATA%\cliamp`, unless `HOME` names a directory other than the profile directory. If `%APPDATA%\cliamp` has no persisted config or resources yet and `HOME/.config/cliamp` does, cliamp keeps the existing directory.
- `HOME/.config/cliamp`

The examples below use `~/.config/cliamp`. On Windows, use `%APPDATA%\cliamp` unless you set a custom `HOME`.

The config directory can be a symlink, for example to a directory in a dotfiles repository. cliamp sets the mode of the directory to `0700`, because it holds the [IPC socket](remote-control.md). Both the symlink and the directory must belong to you. In a directory of another user, cliamp saves its files but does not open the socket. The daemon then does not start, and the TUI runs without remote control.

For other settings, copy and edit the example config:

```sh
mkdir -p ~/.config/cliamp
cp config.toml.example ~/.config/cliamp/config.toml
```

## Options

```toml
# Default volume in dB (range: volume_min to 6)
volume = 0

# Minimum volume floor in dB (range: -90 to 0, default: -50)
# Controls how low the volume control can go.
volume_min = -50

# Repeat mode: "off", "all", or "one"
repeat = "off"

# Start with shuffle enabled
shuffle = false

# Start with mono output (L+R downmix)
mono = false

# Audio output device name. Empty uses the system default output.
# Run cliamp --audio-device list and copy a name from the second column.
# See "Audio output device" below.
audio_device = ""

# Loudness normalisation from ReplayGain tags: "off", "track" or "album".
# Album mode uses the track gain when a file has no album gain, and the reverse.
replaygain = "off"

# dB added on top of the ReplayGain adjustment (-15 to 15). The adjustment is
# lowered where needed so a track's peak never clips.
replaygain_preamp = 0

# Initial directory for the file browser ('o' key). An empty value opens your
# home directory.
initial_directory = "~/Music"

# Shift+Left/Right seek jump in seconds (6-600)
seek_large_step_sec = 30

# Playback speed (0.25-2.0)
speed = 1.0

# EQ preset: "Flat", "Rock", "Pop", "Jazz", "Classical",
#             "Bass Boost", "Treble Boost", "Vocal", "Electronic", "Acoustic",
#             "Hip-Hop", "R&B", "Loudness", "Late Night", "Podcast",
#             "Small Speakers"
# Leave empty or "Custom" to use manual eq values below
eq_preset = "Flat"

# 10-band EQ gains in dB (range: -12 to 12)
# Bands: 70Hz, 180Hz, 320Hz, 600Hz, 1kHz, 3kHz, 6kHz, 12kHz, 14kHz, 16kHz
# Saved Custom curve; applied when eq_preset is "Custom" or empty
eq = [0, 0, 0, 0, 0, 0, 0, 0, 0, 0]

# Manual EQ changes update this curve automatically. Cycling presets with e
# keeps it available, and both values are restored after restart.

# Visualizer mode (leave empty for default Bars)
# Options: Bars, BarsDot, Rain, BarsOutline, Bricks, Columns, ClassicPeak, Wave, Scatter, Flame, Retro, Pulse, Matrix, Binary, Sakura, Firework, Bubbles, Logo, Terrain, Scope, Heartbeat, Butterfly, Ascii, Firefly, Mosaic, Sand, Geyser, ClassicLED, Stereo, Mirror, Omarchy, RedSector, YinYang, Ethereal, DreamWarp, EmberScope, FractalBloom, LightSynth, PetalStream, ScopeForms, SmokeChasers, Transmute, WaveSheet, IonCloud, None
# Mirror draws tapered Braille bars around a persistent horizontal center axis.
# ClassicPeak uses smooth bars and floating peak caps, with sampling aligned
# to audible playback and adaptive redraws for smooth motion.
# ClassicLED updates its LED physics at 30 Hz during playback, like the Winamp LED meter.
# Neighboring bands are averaged into each bar.
# YinYang koi chase each other across a wide strip, leaving on the right and
# coming back on the left. Taller panels have them circle a lily pad whose
# lotus follows recent bass levels, including after silence or time in the strip.
# Ethereal draws Flame-style Braille pixels: drifting clouds with bright
# highlights and treble-reactive stars, leaving the background untouched.
# Inspired by Omarchy's Ethereal cosmic wallpaper.
# It follows terminal colors by default and the selected UI theme.
# Omarchy is not required.
# DreamWarp, EmberScope, FractalBloom, LightSynth, PetalStream, ScopeForms,
# SmokeChasers, Transmute, WaveSheet, and IonCloud are classic-style Braille
# visualizers featuring morphing warps, fluid flows, 3D scopes, wireframe
# surfaces, and orbiting particle clouds.
visualizer = "Bars"

# Visualizer volume linking (default: true)
# When true, bar height follows the current volume level (classic behavior).
# Set to false to decouple the visualizer from volume — bars stay visible
# even at very low volume levels.
vis_volume_linked = true

# Visualizer height in rows (default: 7), used at the full layout tier.
# Extra rows are taken from the playlist below, and the layout caps the value
# at what the terminal can spare, always leaving one playlist row. Range 1-40.
# The full screen visualizer (V) is unaffected: it always fills the terminal.
vis_rows = 7

# Reduce CPU usage by lowering UI cadence and disabling visualization.
# This has the same effect as starting with --low-power.
low_power = false

# Simplified mode: artist/title and time strip without a visualizer or playlist.
# No visualizer or playback controls are shown.
simplified = false

# Hide the key-binding hint bar above the status line.
hide_help_bar = false
# Start with the playlist expanded, the state Ctrl+X toggles (default: false).
# The simplified playback screen has no playlist, but its provider and overlay
# lists do, and they start expanded too.
expanded = false

# Album headers above each album in a track list (default: "auto").
# "auto" shows them when the list holds whole albums. "always" shows them.
# "never" hides them. Ctrl+H toggles them for the session and does not save.
# Shuffle hides them in every case.
album_headers = "auto"

# Order and join right-to-left text (default: "auto"). "auto" follows the
# terminal, "on" always does it, "off" never does.
# See "Right-to-left text" below.
bidi = "auto"

# Close the Settings pane beside the playlist (Ctrl+B toggles and saves).
hide_settings_pane = false

# Keep the Ctrl+F search results open after q (queue next) or a (append).
keep_search_open = false

# Show highlighted-playlist metadata below Settings (Ctrl+I toggles and saves).
show_metadata = false

# Show local file names (without the extension) in track rows instead of the
# artist and title tags (default: true). Set to false to use the tags. Row
# numbers, markers and durations stay. Now-playing and metadata keep the tags.
playlist_filenames = true

# Empty space around the UI: columns on the left and right (0-10, default 3)
# and rows above and below (0-5, default 1).
padding_horizontal = 3
padding_vertical = 1

# UI theme name. `cliamp theme list` prints the names.
theme = "tokyo-night"

# Start playing the first track automatically on launch (default: false)
auto_play = false

# A file or direct audio URL to play on the first launch with nothing else
# to play. See "Welcome track" below.
welcome_track = ""

# Synced lyrics drift adjustment in milliseconds (-10000 to 10000, default: 0)
lyrics_offset_ms = 0

# Log level: "debug", "info", "warn", or "error" (default "info")
# Logs are written to ~/.config/cliamp/cliamp.log
log_level = "info"

# Expand a YouTube playlist when a URL includes a list parameter.
expand_playlist = true

# yt-dlp binary to run (default: "yt-dlp" from PATH)
# Set this only when your distribution ships an outdated yt-dlp; an unset key
# keeps the PATH lookup. See yt-dlp.md.
# ytdlp_path = "~/.local/bin/yt-dlp"

```

`Stereo` shows separate left and right horizontal LED meters with held peak markers.

## Right-to-left text

Many terminals draw Arabic, Persian, Urdu and Hebrew text from left to right
with separate letters. cliamp can put this text in display order and join the
Arabic letters itself. The `bidi` key selects when:

| Value | Effect |
| --- | --- |
| `"auto"` | On, except in a terminal that orders the text itself |
| `"on"` | Always on |
| `"off"` | Always off. The terminal gets the text as it is stored |

`"auto"` detects the terminal from its environment variables:

| Terminal | `"auto"` |
| --- | --- |
| foot, Alacritty | On |
| Konsole, GNOME Terminal and other VTE terminals, iTerm2, Apple Terminal, mlterm | Off |
| kitty | Off. kitty orders and joins the text itself |
| Other terminals | On |

In kitty, keep `"auto"` or `"off"`. If you set `force_ltr yes` in `kitty.conf`,
use `"on"`. A multiplexer such as tmux can hide the terminal from cliamp. When
titles come out reversed, set `bidi` to the other value.

The setting changes only the text on the screen: the player, `cliamp setup`,
`cliamp radio --globe`, and the output of commands in a terminal. Files, search,
scrobbles, the window title, MPRIS, remote control, JSON, `status --format` and
piped output keep the stored text. In a terminal, the commands break a long line
with such text at the terminal width.

- When you copy such text from the terminal, it comes out reversed and with
  joined letter forms. Use `cliamp status --json` to get the original title.
- The Arabic letters join without gaps in a monospace font that has the Arabic
  presentation forms, such as DejaVu Sans Mono. When your font has no Arabic
  letters, add such a font as the fallback of your terminal.
- foot 1.28 can draw only the vowel mark of an Arabic or Hebrew letter that has
  one, and not the letter. This is a fault of foot. It places the letter one cell
  too far left when the font puts the mark before it. To see both, add this to
  `foot.ini`:

  ```ini
  [tweak]
  grapheme-shaping=no
  ```

  Then foot splits joined emoji, such as families, flags and skin tones, into
  their parts, which take more cells than cliamp expects. Scripts that need
  shaping, such as Devanagari, also look worse.

## Terminal Layout

cliamp adapts its playback screen to the terminal size:

| Terminal size | Layout |
| --- | --- |
| At least `80x24` | Two columns below the seek bar, seven visualizer rows (see `vis_rows`), and detailed source controls |
| At least `56x16` | Compact controls and three to five visualizer rows |
| At least `40x10` | Minimal playback, list, seek bar, and help layout |
| Smaller than `40x10` | Resize message only |

The tiers use the full terminal size. `padding_horizontal` and
`padding_vertical` set the empty space between the terminal edge and the UI,
in columns and rows. The defaults are 3 and 1. cliamp clamps
`padding_horizontal` to 0-10 and `padding_vertical` to 0-5. On a small
terminal, cliamp reduces the vertical padding to keep the selection and status
messages visible. At `40x10` and `56x16`, the list has four rows with the default settings.

At the full tier the playback screen splits below the seek bar: the playlist
fills the left column and a `Settings` pane fills the right one. The pane reads
as a signal chain: the source (`SRC`), then volume (`VOL`) and the EQ preset
with its ten bands, then how the list plays — shuffle (`SHF`), repeat (`RPT`),
view order (`SRT`),
and speed (`SPD`) — and last the live network counters for a stream (`NET`).
Shuffle and repeat move out of the playlist header here, which keeps its
counts: queue, favorites, and position. The rows those
controls used to occupy above and below the playlist go to the playlist itself.
The title, track line, time, visualizer, seek bar, and hint bar stay full width.
The full and compact layouts put playback status beside the title. The second row shows album details and time.
Artist names use the theme's normal text color. Album details and durations use the secondary color.
The settings pane aligns the values and marks the focused control with `▸`.
Themes with a background color add a subtle tint to the selected row.

When available, the track details include the audio format, station bitrate and decoder sample rate.
The decoder rate can differ from the output device rate. The source appears beside the details when you browse another provider.
Single-artist albums share a heading. Wider playlists use separate artist and title columns.
`playlist_filenames = false` shows the artist and title tags in playlist, queue, search and provider track rows instead of the local file name without its extension (the default is `true`). Row numbers, markers and durations stay; now-playing, metadata, saved files, Track Info and IPC keep the tags and full path.

With space below Settings, **Up next** previews up to three playable tracks. The preview follows the queue, shuffle and repeat modes.
At the end of a shuffle cycle, the preview stops before the next random order.

Press `Alt+L` for remaining playlist time and gapless status. The total includes the remaining part of the current track and the play-next queue.
When needed, cliamp uses `ffprobe` in the background to check local file lengths. It stops the check after 20 seconds.
For a long list, press `Alt+L` 2 times to continue the check. cliamp keeps the lengths that it found until it exits.
When you add files, cliamp checks them too.
Unknown durations show `--:--`. Repeat mode replaces the estimate when playback has no fixed end.
`Gapless ready` means the player has preloaded the next track.

`Alt+T` changes the clock display. The full and compact layouts put the alternate clocks beside the seek bar for seekable tracks.
`Z` cycles the sleep timer. When time expires, cliamp stops playback and stays open.
These controls apply to the current session.

If a stream drops, the player shows the retry number, the countdown and the cause. cliamp restarts the stream up to 5 times, after 1, 2, 4, 8 and 16 seconds, and writes each restart to `cliamp.log`.
When a restart gives 10 seconds of new audio, the count starts again. After the last restart, cliamp plays the next track.
A live station stops instead. A yt-dlp track that fails to start again also stops, unless the video is unavailable. Press `Space` to retry.
For a drained live yt-dlp stream, cliamp tries three restarts before it advances. Press `s` in the playlist to stop retries.
A pause holds the next restart. When you resume, cliamp restarts the stream at once.
A podcast feed that you play also holds it, because its first episode plays next. When the feed does not load, cliamp restarts the stream.

A local file gets no restart. If it fails in the middle, cliamp shows the reason and plays the next track.
A song or an episode that breaks in its last 3 seconds counts as played, so it also gets no restart.
When a yt-dlp track of unknown length fails after it started to play, cliamp shows the reason and plays the next track. A restart would play it from 0:00.
When a track ends and the next one does not start, cliamp skips it. A sign-in error or a yt-dlp error that can hit each video stops playback instead. cliamp also skips an unavailable video that you start yourself. Such a video is, for example, private, removed, blocked in your country or for members only.
When no track of the queue starts, playback stops on the first one that failed and shows its error. Any other track that you start yourself also stops with its error.

The default Bars visualizer shows a static baseline when playback stops.
When you pause, the main built-in visualizer keeps a dim copy of the last frame.

Narrower terminals, simplified mode, overlays, and list views keep the stacked
single-column layout, with shuffle and repeat back in the header. The bottom row
shows the speed and the network counters. At 1.0x and without a stream, the list
gets this row.

In full and compact playback layouts, `Tab` cycles from Playlist through Source,
Volume, EQ, Shuffle, Repeat, Sort, and Speed, then returns to Playlist. `Shift+Tab`
reverses the order. Only visible controls participate; Source is skipped when
only one provider is available. See [keybindings](keybindings.md#navigation) for
each control's keys.

The pane is open unless `hide_settings_pane = true`. `Ctrl+B` toggles it and
writes the new value back to that key, so it comes back the way you left it.
With the pane closed the playlist takes the full
frame width and one chrome row is kept above it: the active source on the left
and the volume meter on the right. The EQ readout, the speed indicator, and the
download counters are not drawn — `e` still cycles the EQ preset and `[` / `]`
still change speed, but their readouts are gone, so `Tab` skips the EQ and
speed stops rather than landing on a control you cannot see. Shuffle and repeat
return to the playlist header. The two rows this frees go to the playlist.
Closing Settings also hides Metadata without changing `show_metadata`.

A short body — a tall `vis_rows` leaves the pane few rows — sheds rows by how
readily they are missed rather than by position: the network counters go first,
then the EQ band gains, then the view order, then shuffle and repeat together. Hidden controls are
also skipped by `Tab` and `Shift+Tab`. Those groups drop whole, so the pane can end
up a row shorter than it was given. A playlist header too narrow for all its
badges drops whole badges off the tail rather than clipping one mid-word.

`simplified = true` replaces the main playback view with the current track
artist/title, time, and seek-progress strip. It hides the visualizer, playback
controls, and playlist. Provider browsing and overlays keep their list-focused
layout. Start one session with `cliamp --simplified`.

`hide_help_bar = true` removes the key-binding hint bar above the status line
and gives that row back to the playlist or to the full-screen visualizer. The full keymap stays available with
`?`. `Ctrl+G` toggles the bar and writes the new value back to this key, so the
bar comes back the way you left it. Use `cliamp --no-help-bar` to hide it for
one session, or `cliamp --help-bar` to show it despite this setting. Simplified
mode draws neither the hint bar nor a playlist, so it is unaffected by this
setting.

`keep_search_open = true` keeps the `Ctrl+F` search results open after `q`
(queue next) or `a` (append), with the same query and cursor, so you can queue
several results without searching again. This covers provider search and the
YouTube search. The status line confirms each added track.
`Enter` still plays the selected result and closes the search.

`expanded = true` starts with the playlist at the expanded height, so the list
gets every body row the terminal has left instead of the shorter default, and
`Ctrl+X` is not needed on every launch. The key keeps working and collapses the
view as before. Start one session with `cliamp --expanded`, or `--no-expanded`
to start collapsed despite this setting.

List views such as provider browsing, file selection, queues, playlists, search
results, themes, and keybindings use a content-first layout. This layout replaces
the visualizer and detailed controls with a compact now-playing summary. It leaves
more rows for navigation. The visualizer picker keeps its live preview. Lyrics and
Track Info use this layout only when the terminal is too short to show 10 rows of
text below the visualizer.

### Metadata

The read-only `Metadata` section sits below Settings and is hidden by default.
In the main playback view, `Ctrl+I` toggles it and saves the
top-level `show_metadata` preference. The default is `show_metadata = false`,
so the existing layout stays unchanged until you enable it. Metadata is not a
separate Tab stop, and the toggle is inactive while an input field is active.

`Ctrl+I` requires enhanced keyboard reporting to distinguish it from `Tab`.
On terminals that send both keys identically, `Tab` navigation takes precedence;
use lowercase `i` for full info or set `show_metadata = true` in the config.

Metadata describes the **highlighted playlist item**, not necessarily the item
currently playing: a song, podcast episode, or radio stream. Moving the highlight
uses fields already loaded on that track, with no provider or network lookup.
Provider browsers and other list views do not show the section.

Available fields are Title, Artist (Show for podcast episodes), Album, Genre
(Tags for live radio), Date or Year, Track or Episode, Length, Codec, and
Bitrate in kbps. Album is omitted when it duplicates the artist/show. A podcast
publication Date takes precedence over Year. Codec and Bitrate appear when
known: a local file uses its extension and average bitrate from the file size
and length, radio uses its station metadata, and the playing plugin stream uses
the format the plugin reports. Radio can also show Country, Region, and Type:
Live radio. A yt-dlp stream that is live shows Type: Live stream. Live
now-playing text appears as Playing only when the selected stream is the one
playing. Unknown fields are omitted.

In the full two-column layout, opening Metadata can borrow visualizer rows,
keeping at least one row when the visualizer is enabled. It does not overwrite
`vis_rows`; closing Metadata restores the configured height as space allows.
It never removes the six direct settings (Source, Volume, EQ, Shuffle, Repeat,
Speed) to make room. If there is no room for details after those controls, the
section stays hidden. When fields exceed the section's row budget, it shows
`i: more details`.

The compact Metadata section omits Path. From the playlist, lowercase `i` opens
the full, scrollable info view for the same highlighted item, including Path.
Use `Up`/`Down` or `j`/`k` to scroll, and `i` or `Esc` to close it.

When enabling Metadata in a narrow or simplified layout, with Settings closed,
or with a sidebar too short for details, `Ctrl+I` opens that full info overlay
instead. The preference remains saved so the section appears when you return
to a wide playback layout with enough room and Settings open.

## Audio output device

`audio_device` selects the output device when cliamp starts. Leave it empty to
use the system default output. To find the device names, run this command:

```sh
cliamp --audio-device list
```

The command prints the description and the name of each device, then exits.
A `*` marks the active device. On Linux, the first device is `default`, the
system default output. Put the name in `audio_device`:

```toml
audio_device = "alsa_output.usb-FiiO_K5_Pro-00.analog-stereo"
```

- On Linux, cliamp sets `PIPEWIRE_NODE` to the name before it opens the audio
  output. PipeWire then sends the cliamp stream to that device. Without
  PipeWire, the key has no effect. The `d` device picker moves only the cliamp
  stream. It fails when cliamp has no stream in PipeWire or PulseAudio. To get
  one, install `pipewire-alsa` or `pulseaudio-alsa`.
- On macOS, cliamp makes the device the system default output while it runs.
  It restores the previous default output when it exits. When you select another
  default output in macOS meanwhile, cliamp keeps your choice. The value can be
  the name or the description.
- On Windows, the key has no effect at startup. The `d` device picker changes
  the system default output instead. It needs a PowerShell module. To install
  the module, run `Install-Module AudioDeviceCmdlets -Scope CurrentUser` in
  PowerShell.

When you select a device with `d` or `cliamp device <name>`, the TUI saves it to
`audio_device`. cliamp then opens this device at each start, also when another
device is the system default output. To use a different device for one session,
run `cliamp --audio-device <name>`.

To follow the system default output again on Linux, select `System default` with
`d` or run `cliamp device default`. An empty `audio_device` alone is not enough
after a switch, because PipeWire and PulseAudio store the last device of each
program. On macOS, set `audio_device = ""`.

`cliamp device` prints the selected device. The mark in the device picker and in
`cliamp device list` shows the device that plays. The two differ when the
selected device is disconnected.

## Value syntax

cliamp reads a subset of TOML. These rules apply to every key:

- Put a string in double quotes or single quotes. cliamp removes one pair of quotes.
- Inside double quotes, write `\\` for a backslash and `\"` for a double quote. cliamp keeps every other backslash as you type it, so `"D:\new"` stays a Windows path.
- Single quotes are literal. cliamp decodes no escapes inside them.
- An unquoted string also works. cliamp keeps all of its text, including a `#`.
- The name of a key or a section can be in quotes too, as in `"theme" = "nord"`. A section header can have spaces inside the brackets, as in `[ navidrome ]`.
- cliamp reads no dotted keys and no inline tables. Write a section header such as `[navidrome]`, and put each key on its own line below it.
- A bool is `true`, `false`, `t` or `f` in any letter case. `1` and `0` also work. cliamp ignores any other value and keeps the default.
- A number such as `volume`, `speed` or an `eq` band must be finite. It can have an underscore between digits, as in `96_000`. cliamp ignores `nan`, `inf` and any other text and keeps the default.
- In a list, a comma inside a quoted item stays part of the item, as in `libraries = ["Rock, Pop", "Jazz"]`.
- A list in square brackets can continue on the next lines. Each of these lines can end with a comment, and the last item can end with a comma. When the closing bracket is missing, cliamp reads only the line with the key.
- To add a comment at the end of a line, put whitespace and then `#`. This works after a quoted string, a number, a bool, a list in square brackets such as `eq` or `libraries`, or a section header such as `[navidrome]`. After a closing quote or a closing square bracket, the whitespace is optional. After an unquoted string, the `#` and the text after it stay part of the value. This rule also applies to an unquoted last string item of a list without square brackets, such as `libraries = Music, Jazz # x`.
- When cliamp saves a key above the first section header, such as `theme` or `speed`, it keeps the comment at the end of the line.
- When cliamp saves a list, it writes the list on one line and removes the comments between the items.
- Save the file as UTF-8, with or without a byte order mark. cliamp also reads UTF-16, which Windows PowerShell 5.1 writes for `>` and `Out-File`. The next save writes the file as UTF-8.
- A plugin gets each key of its `[plugins.<name>]` section as a string. A list on more than one line reaches the plugin as one line without the comments. cliamp reads `enabled`, and the `disabled`, `allowed_binaries`, `allowed_private_addresses` and `allowed_ipc` lists of `[plugins]`, with these rules. In `allowed_ipc`, cliamp ignores a quoted item that has a comma, in a list or as a quoted string. An unquoted value still splits at commas. See [local IPC](plugins.md#local-ipc) for the rules of this list.

cliamp ignores a line with a wrong key, a wrong section name or a value that it cannot read. At start, it names each ignored line in `~/.config/cliamp/cliamp.log`, for example `config.toml line 12: unknown key shufle`. The status line and the first screen of `cliamp setup` show the first one and the count. Headless mode and the commands that read the config, such as `cliamp playlist`, print it to stderr.

A message never holds the value, because a value can be a password. The keys of plugins and the provider sections of older versions give no message.

```toml
volume = -6                       # quieter start
shuffle = True                    # any letter case
eq = [3, 2, 0, 0, 0, 0, 0, 0, 1, 2]  # custom curve
initial_directory = 'D:\Music'    # single quotes keep backslashes

[navidrome]                       # home server
password = "back\\slash\"quote"   # reads as back\slash"quote

[plex]
libraries = [
  "Music",                        # one item on each line
  "Rock, Pop",
]
```

## Secrets from Environment Variables

Set a string value in `config.toml` to `$VAR_NAME` or `${VAR_NAME}` to read it from an environment variable. This keeps passwords, tokens, and client secrets out of the file.

```toml
[navidrome]
url = "https://music.example.com"
user = "alice"
password = "${NAVIDROME_PASSWORD}"

[plugins.lyrion]
url = "http://nas.local:9000"
user = "alice"
password = "${LYRION_PASSWORD}"
# show_unplayable = true  # include plugin-contributed tracks and playlists

[plex]
url = "http://plex.local:32400"
token = "$PLEX_TOKEN"

[jellyfin]
url = "https://jelly.example.com"
token = "${JELLYFIN_TOKEN}"

[emby]
url = "https://emby.example.com"
token = "${EMBY_TOKEN}"

[plugins.audiobookshelf]
url = "https://abs.example.com"
token = "${AUDIOBOOKSHELF_TOKEN}"

[plugins.ytmusic]
client_id = "${YTMUSIC_CLIENT_ID}"
client_secret = "${YTMUSIC_CLIENT_SECRET}"

[spotify]
backend = "soloist"
soloist_api_key = "${SOLOIST_API_KEY}"

[plugins.mixcloud]
access_token = "${MIXCLOUD_ACCESS_TOKEN}"
```

Rules:

- Interpolation occurs only when the **entire** value is `$NAME` or `${NAME}`. cliamp keeps mixed values such as `"p@$$word"` literally. No escaping is required.
- Variable names match `[A-Za-z_][A-Za-z0-9_]*`.
- If the variable is unset, the value is empty (the same as if you had left it blank).
- cliamp always reads a whole `$NAME` or `${NAME}` value from the environment. A password such as `$Secret1` cannot be stored as literal text.
- `cliamp setup` accepts a `$NAME` or `${NAME}` value and writes it as you type it. It checks the server with the value of the variable. It rejects a reference to an unset or empty variable.
- Works for any string field, including plugin config under `[plugins.<name>]`.
- Works for the values of `[navidrome.headers]`, which holds custom HTTP headers for the Navidrome server. See [Custom HTTP headers](navidrome.md#custom-http-headers).

## Provider enable rules

Local files, radio, podcasts and links are built in. Configure Navidrome, Plex, Jellyfin and Emby with server credentials. Add `[spotify]` to enable Spotify.

To open the Navidrome browser at start, set `start_view` in `[navidrome]` to `artist`, `album` or `artist_album`. See [start view](navidrome.md#start-view). To change the browse mode that Jellyfin opens at start, set `start_view` in `[jellyfin]` to `artist_album` (default), `artist`, `album` or `playlists`. See [Jellyfin](jellyfin.md#usage).

Install a [Wasm provider](providers.md) to enable its service. Use `cliamp plugins disable lyrion` to turn one off. Removing it revokes its approval.

## Welcome track

`welcome_track` names one audio file, or a direct link to one, that cliamp plays the first time it opens with nothing else to play or open: no files or URLs on the command line, no `--playlist`, no `--provider`, not a [`cliamp://` link](url-scheme.md), and not `--daemon`. A directory, a playlist, or a feed or page URL is not played. It starts at once, as with `auto_play`, on the normal start view rather than the queue, and plays once: it stops at the end even when `repeat` is on. It takes the place of a restored [Jellyfin](jellyfin.md#usage) or [Emby](emby.md) list on that launch only: quitting during it keeps the saved list for the next launch. A leading `~` and environment variables are expanded, and a relative path is taken from the config directory, so the file can sit beside `config.toml`.

```toml
welcome_track = "https://example.com/welcome.mp3"
```

When the track starts playing, cliamp writes `welcome_played` in the config directory and does not play it on any later launch. Playing something else first does not count. A launch where it could not start, for example with no network, leaves it for the next launch, and after three such launches cliamp gives up on it. Delete `welcome_played` to start over. A track that cannot be read at all is logged to `cliamp.log`, and cliamp opens as usual.

cliamp has no way to tell a new user from one whose config just gained the key, so whoever adds `welcome_track` to an existing config greets that user too. It is meant for a distribution to put in the config it gives new installs, so a new user is greeted with a song the first time they open cliamp.

## Default Provider

Set the provider that cliamp opens at start:

```toml
provider = "cliamp"
```

The default, `cliamp`, opens on the cliamp radio channels. See [radio.md](radio.md#cliamp-radio).

`radio` loads the live cliamp radio channels into the playlist and shows the playlist. Press `Esc` to open the station directory.

Valid values: `cliamp` (default), `radio`, `podcast`, `navidrome`, `plex`, `jellyfin`, `emby`, `spotify`. You can also use any installed Wasm provider ID. The `--provider` flag accepts `abs` for Audiobookshelf. In `config.toml`, `local` is also valid. It opens on your local playlists, and cliamp then asks no radio server at start.

You can also override this setting on the CLI: `cliamp --provider jellyfin`.

When `provider` names a provider that is not configured, cliamp opens on cliamp radio. The status line then shows the setup step for that provider. If its plugin is installed but disabled or not trusted, the line shows the step that starts the plugin. `cliamp.log` keeps the step.

## Volume Normalization (ReplayGain)

cliamp can even out loudness between tracks using ReplayGain values:

```toml
replaygain = "track"      # "off" (default), "track" or "album"
replaygain_preamp = 0     # dB added on top, -15 to 15
```

- **Local files**: read from the file's tags when the track starts — ID3v2
  `TXXX` frames (MP3), Vorbis comments (FLAC, Ogg), MP4 freeform atoms, and
  Opus `R128_TRACK_GAIN` / `R128_ALBUM_GAIN` when no ReplayGain tag is present.
- **Streams** that cliamp downloads as it plays, such as Navidrome tracks: the
  same tags, read from the start of the stream before playback. Navidrome sends
  them whether it transcodes or not, so tracks played from a saved playlist,
  favorites or history keep their gain. An MP4 file that stores its tags after
  the audio plays when its download is complete, and cliamp reads the tags
  then.
- **Spotify** normalizes on its own and ignores this setting.

`album` keeps the level differences within an album; `track` levels every track
on its own. Each mode falls back to the other value when a track has only one.
The adjustment is lowered where needed so a track's peak never clips. A track
with a gain but no peak, such as an Opus file with only R128 tags, is made
quieter but never louder. A track with no values plays unchanged. Track Info
(`i`) and the Metadata section show the gain applied to the playing track, or
`none` when it has no values. The gain belongs to the track, so a gapless
transition switches it on the first sample of the next one.

## Podcasts

Podcasts is always registered: no `enabled` setting, API key, account, or setup
wizard is needed. Start with `cliamp --provider podcast`, or set the top-level
`provider = "podcast"` in `config.toml`.

The optional `[podcast]` block selects the country for Apple's top 100 chart:

```toml
[podcast]
country = "no"
```

`country` is a two-letter country code, defaulting to `"us"` without location
detection. It affects charts only, not show searches, categories, subscriptions,
or publisher feeds. Subscriptions are saved in `podcast_subscriptions.json` in
the config directory. See [podcasts.md](podcasts.md) for discovery and controls.

## SoundCloud

See the [SoundCloud plugin](soundcloud.md).

## Mixcloud

See the [Mixcloud plugin](mixcloud.md).

## NetEase Cloud Music

See the [NetEase plugin](netease.md).

## Radio

The Radio provider is always on. The `[radio]` block only tunes it:

```toml
[radio]
country = "NO"
```

`country` is your home country as an ISO 3166-1 alpha-2 code. It puts a "near you" row at the top of the radio pane and offers that country's regions in the country browser.

Leave it unset and cliamp does not work out where you are. It offers instead: the radio pane shows a "Use my location" row, and only if you accept does it read your country from the system timezone, then the locale, with no network call. Your answer is written here either way, so you are asked once. Set it to `"none"` to decline up front. See [radio.md](radio.md#using-your-location).

Pinned countries live in `~/.config/cliamp/radio_countries.toml` and are written by pressing `f` in the country browser, so you do not normally edit that file by hand.

## Custom Radio Stations

Add stations to `~/.config/cliamp/radios.toml`:

```toml
[[station]]
name = "Jazz FM"
url = "https://jazz.example.com/stream"

[[station]]
name = "Ambient Radio"
url = "https://ambient.example.com/stream.m3u"
```

These stations appear with the built-in cliamp radio in the Radio provider. Each one needs its own `[[station]]` header, a `name` and a `url`. cliamp warns about a station without one of them and skips it. It also warns about any other section header in this file, such as `[[stations]]`, and skips the entries under it.

See [audio-quality.md](audio-quality.md) for sample rate, buffer, bit depth, and resample quality settings.

## WSL2 (Windows Subsystem for Linux)

cliamp uses ALSA for audio on Linux. WSL2 does not expose ALSA hardware directly. WSLg provides a PulseAudio server that ALSA can use.

If you see `ALSA lib pcm.c: Unknown PCM default`, use these two steps:

**1. Install the ALSA PulseAudio plugin:**

```sh
sudo apt install libasound2-plugins
```

**2. Create `~/.asoundrc` to route ALSA through PulseAudio:**

```sh
cat > ~/.asoundrc << 'EOF'
pcm.default pulse
ctl.default pulse
EOF
```

WSLg must be active. `echo $PULSE_SERVER` should print a path. If it is empty, use Windows 11 with WSLg enabled. Run `wsl --shutdown`, then reopen the terminal.

## ffmpeg (optional)

AAC, ALAC (`.m4a`), Opus, WMA, WavPack (`.wv`), Matroska audio (`.mka`), and the audio
streams of `.mp4`, `.mkv` and `.webm` files require [ffmpeg](https://ffmpeg.org/):

```sh
# Arch
sudo pacman -S ffmpeg
# Debian/Ubuntu
sudo apt install ffmpeg
# macOS
brew install ffmpeg
```

MP3, WAV, FLAC, and OGG work without ffmpeg. An MP3 file at 8, 11.025, or 12 kHz
needs ffmpeg. An MP3 file at 22.05 kHz needs it when the bit rate is 8, 16, 24,
32, 80, 96, 144, or 160 kb/s.

A WAV file over 2 GiB needs ffmpeg. A WAV file without a data size in its header
needs it too, for example an unfinished recording. ffmpeg also mixes surround
FLAC, WAV, and OGG files to stereo. Without ffmpeg, cliamp plays only 2 channels
of a surround file.

A recording of an OGG station can hold 2 or more songs. cliamp plays all of them,
but it shows no length and cannot seek in such a file.

cliamp starts each local file in the background and shows `Buffering...` until
audio arrives. The UI stays responsive on a slow disk or network mount.

## Download directory

By default, TUI `Ctrl+S` saves yt-dlp downloads and temporary audio files in
`~/Music/cliamp`. To use another directory, add this setting and restart cliamp:

```toml
[downloads]
directory = "/media/usb/CLAPt/Music"
```

An empty value keeps the default. Use an absolute path or a path that starts with
`~/`. cliamp refuses any other path and creates a missing directory. Mount external
drives first because cliamp does not check mount status. `cliamp save` and the `track.save` method
use the same directory, in the TUI and in headless mode. Files remain ordinary local audio
files and are not automatically substituted into online playlists.

A save never replaces a file. When another file has the same name, the new file
gets a number, such as `Artist - Song (1).m4a`. cliamp cuts an artist name after
60 bytes and a title after 150 bytes. yt-dlp writes to a hidden directory inside
the download directory, and cliamp moves the finished file out of it.

cliamp runs one save of a track at a time. When you quit, cliamp stops the
downloads that still run and removes their partial files.

## Proxy

cliamp reads the proxy variables `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY` and
`NO_PROXY`. The lowercase names also work. Audio streams, the API and sign-in
requests of the built-in providers, lyrics, radio and podcast directories,
feeds, remote playlists, plugin installs and `cliamp upgrade` use them. Wasm
plugins do not use them for their own requests. This includes the provider
plugins, such as Tidal, Qobuz and NetEase.

```sh
ALL_PROXY=socks5h://127.0.0.1:1080 cliamp
HTTPS_PROXY=http://proxy.example:3128 cliamp
```

- `HTTP_PROXY` applies to `http://` requests, and `HTTPS_PROXY` applies to
  `https://` requests.
- `ALL_PROXY` applies when the variable for the scheme is not set. Audio
  streams use `ALL_PROXY` only for a `socks5://` or `socks5h://` proxy.
- `NO_PROXY` lists the hosts that cliamp connects to directly. cliamp does not
  send a request for `localhost` or a loopback address through a proxy.
- API requests accept a user and password in a SOCKS5 proxy URL, such as
  `socks5h://user:pass@proxy.example:1080`. Audio streams refuse a SOCKS5 proxy
  URL with a user and password, because SOCKS5 sends them as clear text.
- yt-dlp reads these variables itself, also when it loads a list for a plugin
  such as SoundCloud.
- ffmpeg opens HLS streams, and remote streams in a format that cliamp does
  not decode itself. ffmpeg reads only the lowercase `http_proxy` and
  `no_proxy` variables. It uses only an `http://` proxy, and it ignores
  `HTTPS_PROXY`, `ALL_PROXY` and SOCKS5 proxies.
- The Spotify playback connection does not follow these rules.
- The `http`, `websocket` and `telegram` calls of a Wasm plugin connect directly,
  because cliamp checks the address of each connection. In a network that permits
  only the proxy, the API and sign-in requests of a provider plugin fail. In other
  networks, the service sees your own address. The audio URLs that the plugin
  returns follow the rules above.
- A program that a plugin starts with `exec.run` does not get these variables.

To send the ffmpeg streams through a proxy too, also set `http_proxy`:

```sh
HTTPS_PROXY=http://proxy.example:3128 http_proxy=http://proxy.example:3128 cliamp
```

## Wasm providers

See the [provider list and migration guide](providers.md). The plugin manager requests approval before it installs a module.

Run `cliamp setup plugins` to find installed providers and other plugins. A provider can supply more than one source in **Startup & Folders**.
The wizard writes ordinary settings to `[plugins.<id>]`. It stores passwords and tokens separately. A blank saved secret keeps its value.
For a provider with a local server, list its IP and port under `[plugins] allowed_private_addresses`. See [WebAssembly plugins](plugins.md).
