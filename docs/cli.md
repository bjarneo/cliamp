# CLI Flags

To see examples and commands by task, run `cliamp --help`.
For the options of one command, run `cliamp playlist show --help`.
If a flag is invalid, cliamp names the command and shows how to get its help.
If you mistype a command, cliamp names the nearest command.

```sh
cliamp                         # Browse sources
cliamp --auto-play ~/Music     # Play a folder
cliamp --playlist "Mix"        # Load a saved playlist
cliamp setup                   # Choose a source and music folder
```

In the player, press `o` for files or `u` for a URL. Press `?` for the keymap.
Press `Ctrl+K` for help inside a text field.

Override a config option for one session without editing `~/.config/cliamp/config.toml`. Put flags before or after file and URL arguments.

The queue keeps the order of the arguments. The files of a folder have the order of their paths. This order ignores case and reads digits as numbers, so `Track 2.mp3` comes before `Track 10.mp3`. The tracks of a feed, a web page or a remote playlist come last, because they load after the start.

A file in a format that cliamp cannot play and a folder without audio give no track. cliamp then shows a message and writes each path to `cliamp.log`. It does the same for a subfolder that it cannot read.

cliamp turns a relative path into an absolute path. Favorites, history and saved playlists then find the file from every directory.

cliamp loads local files and folders before it opens the player. It also asks a URL without a known extension for its type. When this takes longer than 1 second, a line such as `cliamp: loading /mnt/nas/music` shows what cliamp loads.

An argument can also be a `file://` URL or the `ssh://` path of a remote file, such as `ssh://nas/music/song.mp3`. See [ssh-streaming.md](ssh-streaming.md).

## Playback

```sh
cliamp --vol -5 track.mp3             # startup volume in dB [volume_min, +6]
cliamp --shuffle ~/Music              # enable shuffle
cliamp --repeat all ~/Music           # repeat mode: off, all, one
cliamp --mono track.mp3               # downmix to mono
cliamp --no-mono track.mp3            # force stereo
cliamp --auto-play ~/Music            # start playback immediately
cliamp --playlist "Blade Runner"      # load a local TOML playlist (add --auto-play to start playback)
cliamp --provider podcast             # open on one provider for this session
```

`--provider` overrides `provider` in config.toml. It accepts the values in [Default Provider](configuration.md#default-provider), plus `abs` for `audiobookshelf`. Run `cliamp --help` to see the list.

## Audio engine

```sh
cliamp --sample-rate 48000 track.mp3      # output sample rate (0=auto, 22050, 44100, 48000, 96000, 192000)
cliamp --buffer-ms 2000 track.mp3         # speaker buffer in ms (50-5000; useful for unstable radio)
cliamp --resample-quality 1 track.mp3     # resample quality factor (1–4)
cliamp --bit-depth 32 track.m4a           # PCM bit depth: 16 (default) or 32 (lossless)
cliamp --audio-device list                # print the output devices, then exit
cliamp --audio-device NAME track.mp3      # use one output device for this session
```

`--audio-device` overrides `audio_device` in config.toml. See [Audio output device](configuration.md#audio-output-device) for the platform rules.

## Appearance

```sh
cliamp --simplified ~/Music                  # no visualizer or playlist
cliamp --expanded ~/Music                    # start with the playlist expanded (Ctrl+X state)
cliamp --eq-preset "Bass Boost" ~/Music
cliamp --visualizer Wave ~/Music             # start with one visualizer mode
```

The visualizer redraws at a maximum of 20 FPS on the screen.

## Diagnostics

```sh
cliamp --log-level debug                     # raise log verbosity for one session
```

cliamp writes logs to `~/.config/cliamp/cliamp.log`. Use `debug`, `info` (default), `warn`, or `error`.

When the log is larger than 5 MB, the next start moves its last 5 MB to `cliamp.log.1` and empties `cliamp.log`. cliamp keeps 1 old file.

## Low-power mode

```sh
cliamp --low-power track.mp3                 # reduce CPU load for this session
```

This reduces CPU load. It lowers the UI and render rate and sets the visualizer to `none`. Use it on battery power, slow terminals, or SSH sessions. Press `v` in the player to enable a visualizer again.

To make this persistent, set it in `~/.config/cliamp/config.toml`:

```toml
low_power = true
```

## Headless daemon mode

```sh
cliamp --daemon                              # no TUI, IPC only
cliamp --daemon --auto-play --playlist Lofi  # start playing on launch
cliamp -d ~/Music --auto-play                # short flag form
```

Run cliamp without a UI. It runs the same player as the TUI and listens on the Unix socket that the TUI uses. All `cliamp <subcommand>` IPC clients work. Plugins, scrobbling, and Recently Played work as in the TUI. `cliamp theme <name>` and `cliamp vis <name|next>` return an error. The `list` forms still work. See [Headless Daemon Mode](headless.md) for use cases and configuration examples for Waybar, Hyprland, systemd, and cron.

## Search

Search for a track from the command line. cliamp loads the first match. Add `--auto-play` to play it at once. This requires [yt-dlp](https://github.com/yt-dlp/yt-dlp):

```sh
cliamp search "never gonna give you up"       # search YouTube
cliamp --auto-play search-sc "lofi beats"      # search SoundCloud and play the match
```

To play only one video of a YouTube URL with a `list=` parameter, add `--no-expand-playlist`. `--expand-playlist` loads the whole playlist, which is the default. See [YouTube Music](youtube-music.md).

```sh
cliamp --no-expand-playlist 'https://www.youtube.com/watch?v=VIDEO&list=PLAYLIST'
```

Press `Ctrl+F` in the player for context-aware search. cliamp uses the active provider search when available. Otherwise, it searches YouTube.

## Updates

```sh
cliamp upgrade                # latest stable release
cliamp upgrade --prerelease   # newest release, betas and release candidates included
```

cliamp checks the SHA-256 value of the new binary and starts it with `--version`. Only then does it replace the installed binary. When the new binary does not start, for example because a library is missing, the command shows the reason and keeps the installed version.

At the end, the command lists the provider sections and the Lua plugins of cliamp 2 that no installed plugin replaces. [Upgrade from cliamp 2.5 to 3.0](upgrading-to-v3.md) shows how to replace them.

`cliamp upgrade` does not update your plugins. When you have plugins, it names the command that does: `cliamp plugins update --all`. To see which plugins have a new version, run `cliamp plugins update --check`. See [plugin commands](plugins.md#plugin-commands).

Select prerelease updates for each upgrade. `--prerelease` installs the release with the highest SemVer version, stable or prerelease. Normal installs, package-manager updates, and `cliamp upgrade` use stable releases only.

`cliamp upgrade` never installs a release that is older than the installed cliamp. When you run a release candidate or a source build of a later commit, the command says so and changes nothing. A build from a source archive has the version `dev`, and `make build` in a clone without tags names only the commit. The command has nothing to compare, so it replaces such a build. To go back to the latest stable release, run the [install script](../README.md#install) again.

When Homebrew, Nix, pacman or dpkg owns the installed file, `cliamp upgrade` changes nothing. It names the command that upgrades the package. The install script also keeps such a file, and it names another cliamp in your `PATH`.

Maintainers publish a prerelease by tagging the release commit with a SemVer prerelease tag such as `v1.5.0-beta.1` or `v1.5.0-rc.1`. The release workflow builds binaries for all platforms and creates a GitHub prerelease. It does not update Homebrew, AUR, or the public changelog.

## General

| Flag | Short | Description |
|------|-------|-------------|
| `--help` | `-h` | Show help and exit |
| `--version` | `-v` | Print version and exit |

## Shell completion

Generate completion scripts for supported shells.

```sh
cliamp completion bash
cliamp completion zsh
cliamp completion fish
cliamp completion pwsh
```

Source the generated script directly or install it as your shell documentation describes.

## Mixing flags and files

Put flags before, after, or between positional arguments:

```sh
cliamp --shuffle track.mp3 --vol -5
cliamp track.mp3 --repeat all --mono ~/Music
```

These flags set up the player that `cliamp` starts. A command such as
`cliamp queue` does not take them before or after its name, and exits with
code 2. To start the setup wizard with a theme, put the flag before the
command: `cliamp --start-theme dracula setup`.

## Exit codes

Every command ends with one of these codes:

| Code | Meaning |
| --- | --- |
| 0 | The command succeeded. |
| 1 | The command failed. The message gives the reason. |
| 2 | An option or an argument is unknown, missing or not valid. The command changes nothing. |
| 3 | The command controls a running cliamp, and cliamp is not running. |

A command refuses an argument that it does not use. Put a name with a space in
quotes, such as `cliamp playlist show "Road trip"`.

## Flag reference

| Flag | Type | Default | Range / Values |
|------|------|---------|----------------|
| `--vol` | float | 0 | -90 to +6 dB. A value below `volume_min` (default -50) sets the volume to `volume_min`. |
| `--shuffle` / `--no-shuffle` | bool | false | |
| `--repeat` | string | off | off, all, one |
| `--mono` / `--no-mono` | bool | false | |
| `--auto-play` / `--no-auto-play` | bool | false | |
| `--simplified` / `--no-simplified` | bool | false | artist/title and time strip; no visualizer or playlist |
| `--help-bar` / `--no-help-bar` | bool | true | show or hide the key-binding hint bar; `?` still opens the full keymap |
| `--expanded` / `--no-expanded` | bool | false | start with the playlist expanded (the `Ctrl+X` state) |
| `--provider` | string | cliamp | a [native provider key](configuration.md#default-provider) or an [installed Wasm provider ID](providers.md) |
| `--visualizer` | string | Bars | visualizer mode, such as Bars, Wave or None. See [configuration.md](configuration.md#options) for all modes. |
| `--start-theme` | string | | theme name |
| `--eq-preset` | string | | preset name |
| `--sample-rate` | int | 0 | 0, 22050, 44100, 48000, 96000, 192000. 0 reads the rate of the default output device on macOS and uses 44100 on other platforms. |
| `--buffer-ms` | int | 250 | 50-5000 |
| `--resample-quality` | int | 4 | 1-4 |
| `--bit-depth` | int | 16 | 16, 32 |
| `--audio-device` | string | | a device name from `--audio-device list`. `list` prints the devices and exits. |
| `--playlist` | string | | local TOML playlist name |
| `--log-level` | string | info | debug, info, warn, error |
| `--expand-playlist` / `--no-expand-playlist` | bool | true | expand YouTube and YouTube Music `list=` URLs to the full playlist. `--no-expand-playlist` plays only the video. |
| `--low-power` / `--no-low-power` | bool | false | lower UI cadence; disable visualization |
| `--daemon` / `-d` | bool | false | run headless; IPC only, no TUI |

cliamp does not start with a value that is out of range, or with an unknown visualizer or preset name. It names the flag and exits with code 2.

CLI flags override config file values for the current session only. Persisted boolean options accept matching `--no-*` flags, such as `--no-shuffle` and `--no-low-power`. cliamp does not save them.

## Setup wizard

Press `p` in the setup menu to open the player with your startup source. Local files, radio, and podcasts need no account.
To configure a service, press the uppercase letter beside its name. For example, press `S` for Spotify.
When the result screen offers `p`, press it to open that provider once. Press `d` to make it the startup source.

In **Appearance**, press `Tab` to switch between themes and visualizers. The preview runs the selected visualizer with a silent sample signal.
Press `/` to filter either list. Press `Enter` to apply a match or `Esc` to restore the previous selection.
Press `Ctrl+S` to save both choices. In **System & Tools**, press `Ctrl+R` to check the edited `yt-dlp` path before you save it.

Setup needs at least `40x10` terminal cells. Short terminals show the active field and the key hints in place of the outer frame.
Press `Ctrl+K` to see the shortcuts for the current setup screen. Outside text fields, `?` also works. Press `Esc` to return.
The setup menu and appearance filters support paste and the same [text input keys](keybindings.md#text-input) as the player.
Use `PageUp` and `PageDown` to move through lists. `Ctrl+U` and `Ctrl+D` also work outside text fields in these lists.

The wizard configures Navidrome, Plex, Jellyfin, Emby, Spotify and [installed plugins](plugins.md#configure-an-installed-plugin). It validates the server connection for Navidrome, Plex, Jellyfin and Emby. Spotify signs in from the player. See [Plex sign-out](plex.md#sign-out).

```sh
cliamp setup              # open the onboarding hub
cliamp setup navidrome    # jump directly to a provider
cliamp setup appearance   # jump directly to theme and visualizer
cliamp setup startup      # jump directly to startup provider and folders
cliamp setup tools        # jump directly to ffmpeg and yt-dlp readiness
cliamp setup plugins      # jump to the installed plugins
cliamp setup lyrion       # configure an installed provider
cliamp setup plugins.demo # open an installed plugin by its exact ID
```

Use the arrow keys to move through lists. Press `/` to filter the menu by setting or provider name.
Press `Enter` to open a match. When you return, the full menu keeps that selection.
When a provider is a plugin that you did not install, the filter and `cliamp setup <id>` show its install command.
Press `Ctrl+S` to save a form from any field. Press `Ctrl+T` to reveal the active secret. The secret hides again when you leave the field.
Press `Esc` to go back. When a form has changes, setup asks first whether to save them. In the menu, press `x` to disable an opt-in provider or `q` to quit.

Setup prefills saved settings without expanding `$ENV_VAR` references. It keeps other keys and comments in the section, such as `browse_sort`, drops end-of-line comments on rewritten keys, and removes managed keys that the new choice does not use, such as `token` after switching to password login. In `[jellyfin]` and `[emby]` it keeps `user_id` while the server URL, the username and the sign-in type stay the same. For another account it removes `user_id`.

## Playlist Management

Manage local TOML playlists from the command line without opening the TUI.

```sh
cliamp playlist list                          # list playlists with track counts
cliamp playlist create "Name"                 # create an empty playlist
cliamp playlist create "Name" file1 dir/ ...  # create from files/folders (recursive, skips duplicate paths)
cliamp playlist create "Name" --ssh HOST /dir # create from remote machine via SSH
cliamp playlist create "Name" --dir ~/Music   # reference a directory as a [[dir]] source (scanned at load)
cliamp playlist add "Name" file1 ...          # append tracks to existing playlist, skipping duplicates
cliamp playlist add "Name" --dir ~/Music      # add another directory source
cliamp playlist dirs "Name"                   # list directory sources
cliamp playlist rename "Old" "New"            # rename a playlist
cliamp playlist copy "Mix" "Live"             # keep directory sources
cliamp playlist copy "Mix" "Static" --snapshot # save the current tracks as explicit entries
cliamp playlist show "Name"                   # display tracks
cliamp playlist show "Name" --json            # machine-readable output
cliamp playlist remove "Name" --index 3       # remove track by index
cliamp playlist dedupe "Name"                 # remove duplicate paths, keeping the first
cliamp playlist sort "Name" --by album         # sort in place
cliamp playlist doctor [Name]                  # report missing local files
cliamp playlist doctor "Name" --fix            # prune missing local files
cliamp playlist export "Name" -o mix.m3u       # export as M3U
cliamp playlist export "Name" --format pls     # export as PLS to stdout
cliamp playlist import mix.m3u --name "Name"   # import local M3U/M3U8/PLS
cliamp playlist favorite "Name" --index 3      # toggle the favorite of a track
cliamp playlist favorites                       # list favorite tracks
cliamp playlist enrich "Name"                   # probe duration/album 
cliamp playlist enrich "Name" --source metadata   # probe duration/album (forces to use the file's metadata as source)
cliamp playlist delete "Name"                   # delete entire playlist
```

`create` and `add` take files and folders, not URLs. To save a stream, play it and press `w`.

Sort keys: `track`, `title`, `artist`, `album`, `artist+album`, `path`.

`cliamp playlist doctor --fix` removes missing files with absolute paths from saved playlists. It reports unavailable directories, unresolved relative paths and missing favorites without removal. To remove a favorite, run `cliamp playlist favorite Favorites --index N`.

When the folder of a file is missing or empty, `--fix` keeps the track and names it as unavailable. The folders of a disconnected drive look like this. To remove such a track, run `cliamp playlist remove "Name" --index N`.

`--ssh` takes `host`, `user@host`, or `host:port`. A remote path without a leading slash starts in the home folder of the remote user. `playlist enrich` connects to the port in each `ssh://` track path.

See [playlists.md](playlists.md) for the TOML format. See [ssh-streaming.md](ssh-streaming.md) for remote playback.

## Recently Played

```sh
cliamp history                                # show the 50 most recent plays
cliamp history --limit 200                    # show the 200 most recent
cliamp history --limit 0                      # show all (capped at 200 entries on disk)
cliamp history --json                         # machine-readable output
cliamp history clear                          # wipe ~/.config/cliamp/history.toml
```

cliamp adds a track to the history when the track starts. In the TUI, the Local
Playlists provider shows this data in the virtual "Recently Played" entry. See
[history.md](history.md).

## Provider credentials

```sh
cliamp spotify reset                          # clear stored Spotify credentials
cliamp spotify soloist install [--yes]        # download and install Spotify Soloist
cliamp spotify soloist update [--yes]         # update an expiring or expired Soloist build
cliamp spotify soloist pair [--yes]           # pair Soloist through Spotify Connect
cliamp spotify soloist status                 # inspect Soloist binary, pairing, and audio mode
```

Use `spotify reset` for stale authentication errors, such as `401 Unauthorized` or a repeated sign-in prompt. Then restart cliamp and select Spotify to sign in again. It does not fix `rate-limited on /v1/me` warnings: those are `429` responses to an accepted token, so the app is out of quota rather than unauthorized. Use `cliamp spotify soloist` to install, update, pair, or inspect the official [Spotify Soloist](spotify.md#spotify-soloist-backend) backend. Pass `--yes` to `install`, `update`, or `pair` to download the official binary without prompting. Without a terminal, for example in a cron job, the download needs `--yes`. If you decline the download, the command stops with an error. `install` and `update` also stop with an error when `soloist_path` names your own copy. See [spotify.md](spotify.md) for the setup guide.

Use `cliamp setup <id>` to configure a Wasm provider. See [standalone providers](providers.md).

## cliamp:// Links

Open a song from a browser, a script, or anything that can open a URL:

```sh
cliamp open 'cliamp://play?url=https://example.com/s.mp3'    # play a stream
cliamp open 'cliamp://play?provider=navidrome&album=a1b2c3'  # play an album
cliamp open 'cliamp://queue?provider=ytmusic&q=aphex+twin'   # queue a search hit
cliamp protocol status                                       # where it is registered
cliamp protocol register                                     # register the scheme
cliamp protocol unregister                                   # remove it
```

install.sh registers the scheme. See [url-scheme.md](url-scheme.md) for the
URI format and what links cannot do.

## Remote Control (IPC)

These commands control a running cliamp, the TUI or `cliamp --daemon`, from
another terminal or a script. A command that reads or changes a value prints it
in plain text. `play` without a path, `pause`, `toggle`, `stop`, `next`, `prev`
and `quit` print nothing when they succeed. `queue remove`, `queue move`,
`queue clear`, `queue reverse` and the edits of `playnext` print nothing too.
Positions on the command line count from 1.

The text output has no escape codes and no control characters from titles, tags
or paths. A line break or a tab in a title becomes a space. Use `--json` when a
script needs the exact text.

### Playback

```sh
cliamp play                            # resume playback
cliamp play ~/Music/album              # add files, folders or URLs and play the first
cliamp pause                           # also: toggle, stop, next, prev
cliamp seek 30                         # 30 seconds forward. A negative value seeks back.
cliamp seek --to 1:30                  # seek to a time: 90, 1:30 or 1:02:03
cliamp seek --to 50%                   # seek to half of the track
cliamp status                          # show the state
cliamp quit                            # save the resume position and quit
```

`cliamp status --json` prints the state object of the protocol. `--format`
prints one line with `{field}` placeholders, and `--watch` prints the state
again at each change. On Linux and macOS, the watch ends when the program that
reads its output closes the pipe:

```sh
cliamp status --format '{artist} - {title} [{position}/{duration}]'
cliamp status --watch --format '{state} {title}'
```

The fields are `state`, `position`, `duration`, `volume`, `muted`, `speed`,
`shuffle`, `repeat`, `mono`, `eq`, `visualizer`, `index`, `length`, `title`,
`artist`, `album`, `path`, `station` and `stream_title`. An unknown field
gives a usage error.

To see the keys of the screen that owns the keyboard, run `cliamp keymap`. It
lists the same rows as the `Ctrl+K` keymap, grouped by section. `--json` prints
the screen and the rows, with the key names that a client can send. Headless
mode has no keys, so the command fails there.

```sh
cliamp keymap                          # show the keys of the active screen
cliamp keymap --json                   # print the screen and the rows as JSON
```

### Queue

```sh
cliamp queue list                      # list the queue. --json prints JSON.
cliamp queue add song.flac ~/Music/ep  # add to the end of the queue
cliamp queue add --next --play a.flac  # add after the current track and play it
cliamp queue play 3                    # play the third track
cliamp queue remove 3                  # remove the third track
cliamp queue move 5 1                  # move the fifth track to the top
cliamp queue clear                     # stop playback and empty the queue
cliamp queue reverse                   # reverse the order
cliamp playnext list                   # list the play-next order
cliamp playnext add 7                  # play the seventh track next
cliamp playnext move 2 1               # reorder the play-next order
cliamp playnext remove 1               # also: playnext clear
cliamp load "Road Trip"                # replace the queue with a saved playlist
cliamp load --provider navidrome --album 7 --track 3
```

`cliamp queue add` and `cliamp play` take files, folders, globs, M3U and PLS
files, feeds, URLs, `ssh://` paths and provider URIs. A relative path becomes an
absolute path, because the running cliamp has its own working directory. A URL
or another URI, such as `spotify:track:...`, goes unchanged. A missing file
gives an error and sends nothing.

These commands send a list with more than 1000 paths in more than one call, in
order. If a call fails, the tracks of the calls before it stay in the queue. The
command prints their number and the error.

`cliamp play` with a path waits until the track plays. When the track does not
start, the command prints the reason and exits with code 1. After 1 minute, it
stops the wait and prints `Loading` instead of `Playing`. `cliamp queue play`,
`cliamp load`, `cliamp queue add --play` and `cliamp provider search --play` do
the same. With `--json`, a command prints the result of its call and does not
wait.

`cliamp load` continues at the position that the provider stored for the
playlist, for example in an audiobook. With `--track`, it starts with that track
instead.

`cliamp queue move` moves one track. The tracks between the two positions
move by one place. While shuffle is on, a move fails.

### Settings

```sh
cliamp volume                          # show the volume
cliamp volume -6                       # set the volume to -6 dB
cliamp volume up                       # 1 dB up. "down 3" lowers it by 3 dB.
cliamp mute [on|off|toggle]
cliamp speed 1.5                       # 0.25 to 2. "up" and "down" step by 0.25.
cliamp shuffle [on|off|toggle]
cliamp repeat [off|all|one|cycle]
cliamp mono [on|off|toggle]
cliamp eq Rock                         # select a preset. "cliamp eq list" lists them.
cliamp eq --band 0 6                   # set band 0 to +6 dB
cliamp eq --bands 4,3,2,0,0,0,0,1,2,3  # set all 10 bands
cliamp device list                     # list the output devices
cliamp device "My DAC"                 # switch the output device
cliamp device default                  # follow the system default output again. Linux only.
cliamp theme Nord                      # also: theme list
cliamp vis Wave                        # also: vis next, vis list
cliamp sleep 30                        # stop playback in 30 minutes. "off" ends the timer.
```

`cliamp volume -6` sets an absolute level. A sign does not make the value
relative. Absolute values must be from -90 to +6 dB. The player then applies
the configured `volume_min` floor. Use `up` and `down` to step the volume.

`cliamp mute`, `cliamp shuffle` and `cliamp mono` toggle without an argument.
`cliamp repeat` goes to the next mode. These commands accept only the values in
brackets, in any letter case. Another value gives a usage error and changes
nothing.

`cliamp theme list` and `cliamp vis list` work when cliamp does not run. Then
`theme list` reads the theme files and prints each file that it skips on
stderr. `vis list` prints the built-in modes.

### Library

```sh
cliamp provider list                         # the providers and what they support
cliamp provider playlists navidrome
cliamp provider refresh navidrome            # read the library again after a change on the server
cliamp provider tracks navidrome 42
cliamp provider search spotify aphex twin    # --play, --next or --add use the first match
cliamp provider artists navidrome
cliamp provider albums navidrome --sort newest
cliamp provider albums navidrome --artist a1 # the albums of one artist
cliamp provider album navidrome 7            # the tracks of an album
cliamp provider favorite radio ID           # flip the favorite of a playlist or a station
cliamp provider catalog radio                # load the next page of the radio directory
cliamp favorite [on|off|toggle]              # the ♥ favorite of the track that plays
cliamp rate 4                                # rate the track that plays. 0 removes the rating.
cliamp save                                  # save the yt-dlp track that plays to the download folder
cliamp lyrics                                # print the lyrics of the track that plays
```

cliamp keeps the lists and the tracks of a provider in memory.
`provider refresh` drops them and reads the playlists again, as `Ctrl+R` does in
the player. It also sends a password again that the server refused.

`provider list` accepts `--json` and always lists all providers.
The `playlists`, `tracks`, `artists`, `albums`, `album` and `search` subcommands
accept `--offset`, `--limit` and `--json`. Search returns 25 matches by default.

`cliamp provider albums navidrome` returns the first 100 albums by default.
Use `cliamp provider albums navidrome --offset 100` for the next page.
Use `cliamp provider albums navidrome --limit 0` for all albums.
The other paged commands except search return all items by default, including
`provider albums` with `--artist`.

`provider playlists` prints partial results and sends the provider warning to
stderr. With `--json`, the response includes the `warning` field instead.

`cliamp save` downloads a track that plays through [yt-dlp](yt-dlp.md), such as
a YouTube or SoundCloud track. For any other track, it fails with exit code 1.

### Exit codes and time limits

These commands end with the [exit codes](#exit-codes) of every command. Code 1
means that the running cliamp refused or failed the call, or that the track did
not start. A command checks each value against the protocol before it connects.
When a value is not valid, it ends with code 2 and sends nothing.

A command waits up to 10 seconds for its result. A command that uses the
network or the disk, such as `queue add`, `load`, the `provider` commands and
`save`, waits up to 5 minutes. `cliamp plugins call` waits up to 6 minutes.
When the time passes, the command fails with exit code 1.

### Raw protocol calls

`cliamp remote` sends any method of the protocol and prints JSON:

```sh
cliamp remote methods                          # the methods and their parameters
cliamp remote call player.volume db=-6
cliamp remote call queue.add --params '{"paths":["/music/a.flac"],"next":true}'
cliamp remote state                            # the state as JSON
cliamp remote events state job                 # events as NDJSON
```

See [remote-control.md](remote-control.md) for the protocol.

## WebAssembly plugins

See [Plugin commands](plugins.md#plugin-commands) for local builds, installation and updates.
An installed Wasm provider ID also works with `--provider`.
