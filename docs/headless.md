# Headless Daemon Mode

Run cliamp without a TUI. Headless mode runs the same player as the TUI, but
it does not render a terminal UI. It listens on the same Unix socket as the
interactive player, and the playback, queue, library and remote commands work.
Use this mode to control playback through IPC from a status bar, a script, a
hotkey daemon or a cron job.

```sh
cliamp --daemon                              # no TUI, IPC only
cliamp -d                                    # short form
cliamp --daemon --auto-play --playlist Lofi  # start playing on launch
cliamp --daemon ~/Music --auto-play          # auto-play a directory
```

To stop the daemon, press `Ctrl+C` or send `SIGINT`, `SIGTERM` or `SIGHUP`. The shell sends `SIGHUP` to a background daemon when its terminal closes. cliamp saves the resume position, as the `q` key does in the TUI. A second `SIGINT` or `SIGTERM` stops a daemon that does not exit.

To keep the daemon after its terminal closes, start it with `nohup` or `setsid`. `nohup` makes cliamp ignore `SIGHUP`:

```sh
nohup cliamp --daemon --auto-play ~/Music >/dev/null 2>&1 &
```

## What works

The daemon serves the same protocol as the TUI: the methods, the jobs and the
events. See [Remote Control](remote-control.md) for the methods and
[CLI](cli.md#remote-control-ipc) for the commands:

- Playback: `play`, `pause`, `toggle`, `stop`, `next`, `prev`, `seek`, `quit`
- Queue: `queue add`, `queue list`, `queue move`, `playnext add`, `load "Name"`
- Settings: `volume`, `mute`, `speed`, `shuffle`, `repeat`, `mono`, `eq`, `device`, `sleep`
- Library: `provider search`, `provider refresh`, `favorite`, `rate`, `save`, `lyrics`
- Status: `status`, `status --json`, `status --watch`
- Plugins: `plugins call`, and the hooks of the plugins in `~/.config/cliamp/plugins/`

### Read the library again

cliamp keeps the lists and the tracks of a provider in memory. Headless mode has
no `Ctrl+R` key, so run this command after a change on the server:

```sh
cliamp provider refresh navidrome
```

The command also sends a password again that the server refused. The other
commands never do this, because Jellyfin can disable an account after 3 wrong
passwords.

## What doesn't

Headless mode has no theme and no visualizer to change. These commands fail
with `headless mode has no theme or visualizer to change`:

- `cliamp theme <name>`
- `cliamp vis <name|next>`

`cliamp theme list` and `cliamp vis list` still work. They read the theme files
and the built-in modes. A Wasm plugin gets the same error from `ipc.theme.set`
and the `ipc.visualizer.*` calls.

Headless mode has no screen and no keys either. `cliamp keymap` fails with
`headless mode has no screen and no keys`, and the state has no `screen` field.

The daemon enables MPRIS on Linux, NowPlaying on macOS, and hardware media key hotkeys on Windows when the platform service is available. You can also bind media keys directly to `cliamp` subcommands. See [Hotkeys](#hotkeys-window-manager--sxhkd--hyprland).

## Same behavior as the TUI

Headless mode runs the same player as the TUI. These features work the same
way in both modes:

- Wasm plugins load from `~/.config/cliamp/plugins/`. Their hooks see playback events.
- Navidrome, Jellyfin, Emby and Plex get now-playing and scrobble reports. Jellyfin, Emby, Plex and Podcasts also get a progress report every 15 seconds. Installed Wasm providers can also request reports.
- A track enters Recently Played when it starts. See [Recently Played](history.md).
- `cliamp save` and the `track.save` method write to the `[downloads]` directory. See [configuration.md](configuration.md#download-directory).
- The next track preloads, so playback is gapless. A Spotify track that plays through [Soloist](spotify.md#soloist-audio-routing) does not preload. A podcast episode with a [stored position](podcasts.md#listening-position) does not preload either, so that it starts at this position.
- cliamp saves shuffle, repeat, mono, speed, EQ, and output device changes to `config.toml`. A device switch saves `audio_device`. When a save fails, the change lasts until cliamp ends, and `~/.config/cliamp/cliamp.log` names the error.

The view settings in `config.toml`, such as `visualizer`, `simplified`, and
`expanded`, do not apply. `spectrum.get` and `cliamp visstream` always use the
default `Bars` analysis.

## Use cases

### Background music daemon

Start cliamp once at login, for example with `~/.config/systemd/user/cliamp.service` or desktop-environment autostart. Keep it running. Control it from any terminal:

```sh
cliamp toggle      # play/pause from anywhere
cliamp next
cliamp volume -3   # set the volume to -3 dB
```

Use this minimal systemd user unit:

```ini
[Unit]
Description=cliamp headless music player

[Service]
ExecStart=%h/.local/bin/cliamp --daemon --auto-play --playlist "Lofi"
Restart=on-failure

[Install]
WantedBy=default.target
```

```sh
systemctl --user enable --now cliamp.service
```

Headless mode never offers to install yt-dlp. If you configured YouTube, install yt-dlp before you start the service.

A provider plugin such as Tidal or Qobuz loads at its first use. It then takes 60 to 180 MB of memory until cliamp ends. With 5 of them in use, the daemon takes about 700 MB. To free the memory, restart the daemon.

### Waybar / Polybar / i3blocks status modules

Run `cliamp status --watch` to print a line at each change, or poll
`cliamp status --json` at an interval. Render the fields that you need.

**Waybar** (`~/.config/waybar/config`):

```jsonc
"custom/cliamp": {
  "exec": "cliamp status --watch --json | jq --unbuffered -r 'if .player.state == \"playing\" then \"  \" + (.track.title // \"\") else \"\" end'",
  "on-click": "cliamp toggle",
  "on-click-right": "cliamp next",
  "on-scroll-up": "cliamp volume up 3",
  "on-scroll-down": "cliamp volume down 3"
}
```

`--watch --json` prints the state as one line of JSON at each change, and
`null` while cliamp does not run. So the module needs no `interval`. The
scroll actions step the volume by 3 dB. Do not use `cliamp volume +3` for a
step, because it sets the volume to +3 dB.

**Polybar**:

```ini
[module/cliamp]
type = custom/script
exec = cliamp status --json | jq -r 'if .player.state == "playing" then .track.title // "" else "" end'
interval = 2
click-left = cliamp toggle
click-right = cliamp next
```

#### Radio stream metadata

A radio station playlist entry only has the station name. During playback,
`.track` reports the station now-playing metadata. The station sends this data
inline as SHOUTcast/Icecast ICY metadata:

| Field | Description |
|-------|-------------|
| `title` | Current song from the ICY tag. A tag without the ` - ` separator is the whole title. Before a tag arrives, and while the tag has an empty artist or title part, this is the station name. |
| `artist` | Current artist when the ICY tag uses `"Artist - Title"` and both parts are set. cliamp trims both parts. |
| `station` | Station name. Present only after a song replaces `title`. |
| `stream_title` | Raw, unsplit ICY value, or the title a plugin set with `player.set_stream_title` |

A status bar can show the station and song together:

```sh
cliamp status --json | jq -r '(.track // {}) | if .station then (if .artist then "\(.station): \(.artist) - \(.title)" else "\(.station): \(.title)" end) else (.title // "") end'
```

### Hotkeys (window manager / sxhkd / Hyprland)

Bind media keys directly to IPC subcommands.

**Hyprland** (`~/.config/hypr/hyprland.conf`):

```ini
bind = , XF86AudioPlay,  exec, cliamp toggle
bind = , XF86AudioNext,  exec, cliamp next
bind = , XF86AudioPrev,  exec, cliamp prev
bind = , XF86AudioRaiseVolume, exec, cliamp volume up 3
bind = , XF86AudioLowerVolume, exec, cliamp volume down 3
```

**sxhkd**:

```
XF86AudioPlay
    cliamp toggle

XF86AudioNext
    cliamp next
```

### Sleep / wake timers via cron

```cron
# cron sets no XDG_RUNTIME_DIR. Without it, cliamp cannot reach PipeWire or
# PulseAudio. Replace 1000 with the output of `id -u`.
XDG_RUNTIME_DIR=/run/user/1000

# Start lofi playback at 8am on weekdays
0 8 * * 1-5  /home/me/.local/bin/cliamp --daemon --auto-play --playlist Lofi >/home/me/cliamp-cron.log 2>&1 &

# Stop at 6pm
0 18 * * *   pkill -TERM -f 'cliamp --daemon'
```

### Scripted playlists

Build a queue from a script, then start it with `cliamp play`. A daemon without
arguments loads the live cliamp radio channels, so clear the queue first.

```sh
cliamp --daemon &
sleep 1                                  # let the socket bind
cliamp queue clear                       # remove the radio channels
find ~/Music/Albums/Daft\ Punk -name '*.flac' -print0 | sort -z | xargs -0 cliamp queue add
cliamp play                              # start the first track
```

To add the files in the order of the folder, pass the folder itself:
`cliamp queue add ~/Music/Albums/Daft\ Punk`.

### Remote control over SSH

The socket is at `~/.config/cliamp/cliamp.sock`, and the CLI accesses it locally. Get a shell on the host with SSH or tmux session attach to control playback:

```sh
ssh kitchen-pi cliamp toggle
ssh kitchen-pi cliamp status --json
```

### Embedded / kiosk audio

Run this mode on a Pi or small Linux computer without a display. The daemon needs no terminal allocation. It needs working ALSA, PipeWire, or PulseAudio output.

```sh
cliamp --daemon --auto-play http://radio.cliamp.stream/lofi/stream
```

## Notes

- When the audio device fails, for example because PipeWire restarts, playback stops. `cliamp status` and `~/.config/cliamp/cliamp.log` then show `audio output lost`. Restart the daemon to play again.
- The daemon and TUI share one Unix socket. Only one cliamp instance can own the socket. A second daemon exits with the error `cliamp is already running`. It exits before it opens the audio device or loads the plugins, so it does not change the running instance. A second TUI runs without the socket and shows this error in its footer. The `cliamp` commands then control the first instance.
- When a track does not start and playback stops, `cliamp status` prints the error. cliamp also writes each failed start and each restart of a stream to `~/.config/cliamp/cliamp.log`.
- When the daemon itself does not start, it exits with status 1. For example, no audio device opens or the playlist does not exist. The daemon prints the error and writes it to `~/.config/cliamp/cliamp.log`.
- cliamp resolves feed, M3U, PLS, and yt-dlp arguments in the background after start. If one of these URLs fails, cliamp adds none of them. The daemon keeps running with the local files and the direct stream URLs. Check `cliamp status`, and look in `~/.config/cliamp/cliamp.log` for the error.
