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

Then start cliamp with Navidrome as the provider:

```sh
cliamp --provider navidrome
```

To open Navidrome at each start, set `provider = "navidrome"` in `~/.config/cliamp/config.toml`.

You can combine local files with a Navidrome session:

```sh
NAVIDROME_URL=http://localhost:4533 NAVIDROME_USER=admin NAVIDROME_PASS=secret cliamp ~/Music/extra.mp3
```

## How It Works

cliamp authenticates with the Navidrome server through the Subsonic API. When Navidrome is the active provider, cliamp gets the playlists and shows them in the TUI.

Use the arrow keys to browse playlists. Press `Enter` to load one. Its tracks replace the current playlist. Press `Space` to start playback. Navidrome streams the original file or a transcode, depending on its [transcoding settings](#transcoding).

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

When Navidrome is the active provider, press `N` to open the full-screen Navidrome browser. Browse the library in three modes:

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
| `Enter` | Play the selected track and queue the rest of the list |
| `q` | Queue the selected track to play next |
| `a` | Append all tracks to the playlist |
| `R` | Replace the playlist with all tracks and start from the top |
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
| `byYear` | Chronological by release year. Albums without a year come first. |
| `random` | Random |

Cliamp saves the selected sort as `browse_sort` in the `[navidrome]` section of `~/.config/cliamp/config.toml`. It restores the sort at the next start.

## Start view

With `provider = "navidrome"`, cliamp opens on the Navidrome playlists. To open the browser instead, set `start_view` in the `[navidrome]` section of `~/.config/cliamp/config.toml`:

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

The Subsonic client in `internal/subsonicapi/client.go` implements this interface. `external/navidrome/client.go` gives it the settings of the `[navidrome]` section. The client creates authenticated Subsonic API requests with MD5 token authentication (password + random salt). It parses JSON responses into playlist and track structs.

Bubbletea commands get playlists and tracks asynchronously. The UI remains responsive while the server responds.

Queues, playlists, favorites, history, resume state, exports, plugins and IPC keep only a path without a login:

```
navidrome:track:<songID>
```

When playback starts, cliamp builds the stream URL in memory from the current address, user and password. A saved song therefore still plays after you change the password or the address of the server.

Older versions saved the full stream URL, which holds a token of your password. cliamp reads such an entry as the same song with the new path. The URL must have the current address, or the current user and password. Such a URL on the command line or in an M3U or PLS file gets the new path too. The URL of another server stays as it is, but logs, plugins and media controls get it without the login.

The old URL leaves `favorites.toml` and `history.toml` when cliamp next writes the file, and a playlist file when you next edit the playlist. An old export or log file keeps it. To make each old token invalid, change your password.

A cover URL holds the same token. cliamp therefore downloads the cover of the song that plays to `~/.local/share/cliamp/album-art/`, and the media controls and plugins get the path of that file.

The path does not name the server, and a saved song plays only while a server is configured. If you change to a different server, remove the saved songs of the old server.

For another Subsonic-compatible server, such as Airsonic or Gonic, use the same `[navidrome]` section with the URL and the account of that server.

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

When the server refuses a report, cliamp writes the reason to `cliamp.log`.

## Custom HTTP headers

To reach a server behind a proxy that checks headers, such as Cloudflare Access, add a `[navidrome.headers]` table to `~/.config/cliamp/config.toml`. Put it after the other `[navidrome]` keys.

```toml
[navidrome]
url = "https://music.example.com"
user = "alice"
password = "${NAVIDROME_PASSWORD}"

[navidrome.headers]
CF-Access-Client-Id     = "$CF_ACCESS_CLIENT_ID"
CF-Access-Client-Secret = "$CF_ACCESS_CLIENT_SECRET"
```

Rules:

- cliamp sends the headers on each API request, each cover request and each stream request to the server of `url`. Stream requests include the download of a track, a seek and a gapless preload.
- The scheme, host and port must equal those of `url`. If `url` has a path, such as `https://host/navidrome`, the request path must be under it. A request to another application on the same host gets none of the headers. If the server redirects to another origin, cliamp sends none of the headers there.
- A value that is exactly `$NAME` or `${NAME}` reads the environment variable. See [Secrets from Environment Variables](configuration.md#secrets-from-environment-variables). Keep the secret out of `config.toml` this way.
- A key can be bare or in quotes. cliamp keeps the letter case of the name. If 2 names differ only in letter case, cliamp keeps the first in sort order and writes a warning for the other.
- cliamp skips a header and writes a warning to `cliamp.log` when the name is not a valid header name, when the value is empty or when the value has a control character such as a line break. The warning never shows a value. It never shows an invalid name either, and it gives the position of the entry in sorted order. A valid name that cliamp skips for another reason appears in the warning.
- cliamp skips `Host`, `Content-Length`, `Transfer-Encoding`, `Connection`, `Keep-Alive`, `Proxy-Authorization`, `Proxy-Connection`, `Te`, `Trailer`, `Upgrade`, `Expect`, `Range`, `If-Range`, `User-Agent`, `Accept-Encoding` and `Icy-Metadata`, because cliamp or Go sets them. `Authorization` and `Cookie` are allowed.
- The `NAVIDROME_URL`, `NAVIDROME_USER` and `NAVIDROME_PASS` variables work with this table. The headers go to the host of `NAVIDROME_URL`.
- The table applies to the server in `url`. When you change the server, by hand or with `cliamp setup`, update or remove the table, because cliamp sends the headers to the new server.
- cliamp plays a track from this server through its own download. ffmpeg never gets the URL, so no header appears in a process list.
- An `http://` server URL sends the header values in clear text. Use `https://`.
- `cliamp setup` sends no custom headers. For a server that needs them, edit `config.toml` by hand. `cliamp setup` shows the count of the headers of the table and never edits the table.

## Requirements

You need only a running Navidrome instance. The client uses the Go standard `net/http` and `crypto/md5` packages. The Navidrome server must have the Subsonic API enabled. This is the default.

## Troubleshooting

### `http status 301 Moved Permanently to https://...`

The address in `url` redirects to the address in the error. cliamp sends your login only to the server in `url`. It follows a redirect from `http` to `https` on the same host.

Fix: Set `url` to the address in the error. If that address is a sign-in page in front of the server, see [Custom HTTP headers](#custom-http-headers).

### `the server sent an error: ...`

The server refuses to send a song. The text after the colon is the message of the server, for example `Wrong username or password`. cliamp also writes it to `cliamp.log`.

Fix: After a password change, set the new `password` in the `[navidrome]` section and start cliamp again. When the server no longer has the song, press `Ctrl+R` to load the list again.

### macOS: `dial tcp ... connect: no route to host`

If cliamp reports `no route to host` for a Navidrome server on the LAN, but `curl` works with the same URL, macOS likely denies Local Network access to the app. cliamp then adds a hint to the error.

Fix: Open **System Settings > Privacy & Security > Local Network**. Enable access for the terminal app, then restart cliamp. For more steps, see [Plex troubleshooting](plex.md#troubleshooting).
