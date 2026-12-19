# Navidrome Integration

Use Cliamp to connect to a [Navidrome](https://www.navidrome.org/) server and stream music from your library. Navidrome is a self-hosted music server that supports the Subsonic API.

> **Quick start:** Run `cliamp setup`. Enter the server URL, username, and password. The TUI validates the connection and writes the `[navidrome]` block. Manual steps follow.

## Setup

Set these three environment variables before you start Cliamp:

```sh
export NAVIDROME_URL="http://your-server:4533"
export NAVIDROME_USER="your-username"
export NAVIDROME_PASS="your-password"
```

Then start Cliamp without file arguments:

```sh
cliamp
```

You can combine local files with a Navidrome session:

```sh
NAVIDROME_URL=http://localhost:4533 NAVIDROME_USER=admin NAVIDROME_PASS=secret cliamp ~/Music/extra.mp3
```

## How It Works

When these environment variables are set, Cliamp authenticates with the Navidrome server through the Subsonic API. At startup, it gets playlists and shows them in the TUI.

Use the arrow keys to browse playlists. Press Enter to load one. Cliamp adds its tracks to the local playlist and starts playback. Navidrome streams the original file or a transcode, depending on its [transcoding settings](#transcoding).

From the native search overlay (`Ctrl+F`) you can also add tracks to your server playlists or create new ones with the `p` key — changes are written back to Navidrome via the Subsonic `createPlaylist`/`updatePlaylist` endpoints.

## Controls

When focused on the provider panel:

| Key | Action |
|---|---|
| `Up` `Down` / `j` `k` | Navigate playlists |
| `Enter` | Load the selected playlist |
| `Tab` | Return to playback controls, starting at Source when visible ([navigation](keybindings.md#navigation)) |
| `N` | Open the Navidrome browser |

After you load a playlist, Cliamp returns to the standard playlist view. Use the usual controls for seek, volume, EQ, shuffle, repeat, queue, and search.

## Navidrome Browser

Press `N` at any time, or from the provider panel, to open the full-screen Navidrome browser. Browse the library in three modes:

- **By Album**: Browse a paginated list of albums. Open an album to view its tracks.
- **By Artist**: Browse artists. Select an artist to load tracks from all albums, grouped by album with separator headers.
- **By Artist / Album**: Browse artist, album list, then track list.

### Browser controls

**Mode menu:**

| Key | Action |
|---|---|
| `↑` `↓` / `j` `k` | Navigate |
| `Enter` | Select mode |
| `Esc` / `N` | Close browser |

**Artist or album list:**

| Key | Action |
|---|---|
| `↑` `↓` / `j` `k` | Navigate |
| `Enter` / `→` | Drill in |
| `s` | Cycle album sort order (album list only) |
| `Esc` / `←` | Back |

**Track list:**

| Key | Action |
|---|---|
| `↑` `↓` / `j` `k` | Navigate |
| `Enter` | Append selected track to playlist |
| `a` | Append all tracks to playlist |
| `R` | Replace playlist with all tracks and start playing |
| `f` | Toggle the favorite ♥ on the selected track |
| `Esc` / `←` | Back |

### Favorites and stars

Press `f` on a Navidrome track to toggle its favorite ♥. cliamp saves the
favorite locally and also stars the song on the server with the Subsonic `star`
call. Press `f` again to remove the favorite and unstar the song. The key works
in the playlist, the Local playlists, and the browser track list.

The local favorite is the source of truth. If the server rejects the call, the
local favorite stays and the status bar shows a warning. A song that you star in
the Navidrome web UI does not appear as a favorite in cliamp.

### Ratings

In the playlist, press `*` and then `0` through `5` to rate the selected
Navidrome track. `0` removes its rating. cliamp waits for Navidrome to accept the
change before updating the playlist, the `★N` playing-track label, and Linux
MPRIS `xesam:userRating`. A failed request leaves the prior rating in place and
names the error in the status line.

### Album sort order

In the global album list, press `s` to cycle through sort modes:

| Value | Description |
|---|---|
| `alphabeticalByName` | A to Z by album title (default) |
| `alphabeticalByArtist` | A to Z by artist name |
| `newest` | Most recently added |
| `recent` | Most recently played |
| `frequent` | Most frequently played |
| `starred` | Starred / favourited |
| `byYear` | Chronological by release year |
| `byGenre` | Grouped by genre |
| `random` | Random |

Cliamp saves the selected sort as `browse_sort` in the `[navidrome]` section of `~/.config/cliamp/config.toml`. It restores the sort at the next start.

## Start view

By default Cliamp opens on the Navidrome playlists. To open the browser instead, set `start_view` in the `[navidrome]` section of `~/.config/cliamp/config.toml`:

```toml
[navidrome]
start_view = "artist"
```

| Value | Opens |
|-------|-------|
| `playlists` | The playlist list. This is the default. |
| `artist` | The browser in By Artist mode |
| `album` | The browser in By Album mode |
| `artist_album` | The browser in By Artist / Album mode |

An unknown value acts like `playlists`. Cliamp does not save the last mode that you open. Set the mode that you want in the key.

The browser opens at start when Navidrome is the default provider and you pass no file arguments, URLs or `--playlist`. It also opens when you switch to Navidrome with its provider key. Both rules apply to Jellyfin too.

With `start_view` set, `N` inside the browser opens the browse mode menu. It does not switch to Navidrome. `Esc` goes back one level. At the top of a mode, `Esc` returns to the mode menu. At the mode menu, `Esc` closes the browser and shows the playlist list.

## Architecture

The integration uses a `Provider` interface in the `playlist` package:

```go
type Provider interface {
    Name() string
    Playlists() ([]PlaylistInfo, error)
    Tracks(playlistID string) ([]Track, error)
}
```

The Navidrome client (`external/navidrome/client.go`) implements this interface. It creates authenticated Subsonic API requests with MD5 token authentication (password + random salt). It parses JSON responses into playlist and track structs.

Bubbletea commands get playlists and tracks asynchronously. The UI remains responsive while the server responds.

To support another Subsonic-compatible server, such as Airsonic or Gonic, implement the same `Provider` interface for that server API.

## Transcoding

By default, Navidrome decides which format to stream. If you configure transcoding for the cliamp player in Navidrome's web UI, that setting applies. Otherwise, Navidrome sends the original file.

To always request the original file, add `format = "raw"` to your existing `[navidrome]` section in `~/.config/cliamp/config.toml`. If you use environment variables for credentials, you can create the section with just this setting:

```toml
[navidrome]
format = "raw"
```

Other values, such as `"mp3"`, `"aac"`, or `"opus"`, are sent as the requested format, but transcoding configured for the player in Navidrome takes precedence. Only `"raw"` bypasses that server setting. Format values are case-insensitive; surrounding whitespace is ignored.

## Scrobbling

Navidrome scrobbling is enabled by default. To disable now-playing and scrobble reports for Navidrome, add `scrobble = false` to your `[navidrome]` section in `~/.config/cliamp/config.toml`:

```toml
[navidrome]
scrobble = false
```

## Requirements

You need only a running Navidrome instance. The client uses the Go standard `net/http` and `crypto/md5` packages. The Navidrome server must have the Subsonic API enabled. This is the default.

## Troubleshooting

### macOS: `dial tcp ... connect: no route to host`

If cliamp reports `no route to host` for a Navidrome server on the LAN, but `curl` works with the same URL, macOS likely denies Local Network access to the app. cliamp then adds a hint to the error.

Fix: Open **System Settings > Privacy & Security > Local Network**. Enable access for the terminal app, then restart cliamp. For more steps, see [Plex troubleshooting](plex.md#troubleshooting).
