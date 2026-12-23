# SSH Streaming

Play music from a remote machine through SSH. You do not need to mount a filesystem.

## How It Works

When a track path starts with `ssh://`, cliamp pipes audio through SSH with the system `ssh` binary:

```
ssh://hostname/absolute/path/to/file.mp3
```

The player runs `ssh hostname cat /path/to/file.mp3` and sends the output to the audio decoder. It uses no temporary files or filesystem mounts.

## Playing One File

Give the `ssh://` path of a remote file as an argument, as you do for a local file:

```sh
cliamp --auto-play ssh://nas/srv/music/live/01.flac
cliamp queue add ssh://music@nas:2222/srv/music/live/02.flac
```

A folder needs a playlist, because cliamp does not list a remote folder at start. See the next section.

## Creating SSH Playlists

Use `--ssh HOST` with `playlist create` to scan a remote directory. HOST can be `host`, `user@host`, or `host:port`:

```sh
cliamp playlist create "Blade Runner" --ssh nas "/Volumes/Music/Blade Runner/"
# Created playlist "Blade Runner" with 31 tracks.
cliamp playlist create "Live" --ssh music@nas:2222 /srv/music/live/
```

This runs `ssh nas find -H /path -type f -iname '*.mp3' ...` to find audio files. It then creates a TOML playlist with `ssh://` path prefixes. Each path keeps the user and the port, such as `ssh://music@nas:2222/srv/music/live/01.flac`. Playback and `cliamp playlist enrich` connect to the port in each path.

A remote path without a leading slash, such as `Music/live`, starts in the home folder of the remote user. The playlist holds the absolute path of each file.

As in a local folder, the scan skips each file and folder with a name that starts with a dot. When the scan fails, the command prints the message of `ssh` or `find` and creates no playlist. When `find` cannot read a subfolder, the command prints a warning and adds the other files.

## TOML Format

SSH playlists use regular playlist format with `ssh://` paths:

```toml
[[track]]
path = "ssh://nas/Volumes/Music/Blade Runner/01 - Prologue.mp3"
title = "Prologue And Main Titles"

[[track]]
path = "ssh://nas/Volumes/Music/Blade Runner/02 - Voight Kampff.mp3"
title = "Voight Kampff Test"
```

## SSH Configuration

cliamp uses the system `ssh` binary. It reads `~/.ssh/config`. Host aliases, keys, ports, and ProxyJump work automatically:

```
# ~/.ssh/config
Host nas
    HostName 192.168.1.50
    User music
    IdentityFile ~/.ssh/nas_key

Host mac-mini-ts
    HostName 100.64.0.5
```

## Supported Formats

SSH streaming supports the formats that cliamp decodes without ffmpeg:

- `.mp3`. At a sample rate of 24 kHz or less, ffmpeg decodes it.
- `.flac`
- `.ogg` with Vorbis audio
- `.wav` up to 2 GiB

The other formats, such as `.m4a`, `.opus` and `.wma`, do not play over SSH, because ffmpeg opens only a local file or an HTTP URL. `playlist create --ssh` skips these files and prints how many it skipped. For the same reason, cliamp plays only 2 channels of a surround file over SSH.

## Error Handling

| Scenario | Behavior |
|----------|----------|
| Host unreachable | The track does not start. The error holds the message of `ssh`, such as `Connection refused`. |
| Auth failure | The track does not start. SSH uses `BatchMode=yes` and does not wait for password prompts. |
| Missing remote file | The track does not start. The error holds the message of `cat`. |
| Connection drops mid-stream | The next track starts. The status line and `~/.config/cliamp/cliamp.log` hold the message of `ssh`. |
| Unknown host key | The connection is rejected. Add the host to `~/.ssh/known_hosts` first, or configure it in `~/.ssh/config`. |

When a track ends and the next one does not start, cliamp skips it. A track that you start yourself stops playback and shows the error. `cliamp status` prints the error too, and `~/.config/cliamp/cliamp.log` holds each failed start.

## Mixing Local and SSH Tracks

A playlist can contain local and SSH paths:

```toml
[[track]]
path = "/local/path/track1.mp3"
title = "Local Track"

[[track]]
path = "ssh://nas/remote/path/track2.mp3"
title = "Remote Track"
```
