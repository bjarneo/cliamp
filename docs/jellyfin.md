# Jellyfin

Use cliamp to stream music from a Jellyfin server through Jellyfin's authenticated HTTP API. Jellyfin opens in an artists-first hierarchy by default: artist, then album, then songs.

> **Quick start:** Run `cliamp setup`. Select API-token or username+password authentication. The TUI validates `/Users/Me` and writes the `[jellyfin]` block. Manual steps follow.

## Prerequisites

- A reachable Jellyfin server
- At least one library with `CollectionType = music`
- A Jellyfin API token, or a username and password
- The permission to download media for that user. cliamp plays each track through the download route of the server. Jellyfin turns this permission on by default.

## Configuration

Add a `[jellyfin]` section to `~/.config/cliamp/config.toml`:

```toml
[jellyfin]
url = "https://jellyfin.example.com"
user = "finamp"
password = "your_password_here"
# optional alternatives:
# token = "xxxxxxxxxxxxxxxxxxxx"
# user_id = "00000000000000000000000000000000"
```

| Key | Description |
|-----|-------------|
| `url` | Base URL of your Jellyfin server |
| `user` | Jellyfin username. Use it for password login and to select the account for an API token. |
| `password` | Jellyfin password for password login |
| `token` | Optional Jellyfin API token. Use it instead of a username and password. |
| `user_id` | Optional Jellyfin user id to skip discovery |
| `start_view` | Optional browse mode at start: `artist_album` (default), `artist`, `album` or `playlists` |

## Usage

After configuration, **Jellyfin** appears in the provider list.

To start cliamp with Jellyfin selected:

```bash
cliamp --provider jellyfin
```

Or set the provider in configuration:

```toml
provider = "jellyfin"
```

Jellyfin opens directly in **By Artist / Album** mode. Artists are listed alphabetically; selecting one opens their albums, and selecting an album opens its songs.

When Jellyfin is the default provider, cliamp remembers the most recently played Jellyfin track, its playback position, and the complete album or track list it was chosen from. Queued tracks retain their own source context, including duplicate entries. cliamp saves the list when a track starts and during a normal exit. During confirmed playback, it saves only the position, every two seconds. A pause writes nothing. `q` and `Ctrl+C` save the current position; terminal closure or an abrupt exit restores the last checkpoint. Buffering and unfinished seeks do not overwrite it with an unconfirmed position.

On the next launch with no explicit files, URLs, or playlist, cliamp restores that context with the last track selected. Press `Enter` to continue from the saved position. An explicitly configured `auto_play` setting is ignored for restored context so reopening cliamp stays silent. cliamp signs in when playback or preloading starts, so the restoration does not wait for the server.

The provider pane has a `Favorites` row at the top. It plays the songs that you marked as favorites on the server. Jellyfin opens the artist browser first, so press `Esc` 2 times to close the browser and see the pane. Select `Favorites` to load every favorite song of the user, in pages of 500. cliamp asks the server each time that you open the row, so a new favorite shows when you open it again. The heart in cliamp does not change the favorites on the server.

> **AI-written code:** An AI model, Claude Opus 5.6 from Anthropic, wrote the support for server playlists in the Jellyfin and Emby providers. It wrote the code, the tests and this part of the guide. A person directed the work and tried it with a Jellyfin server.

Below `Favorites` are your playlists from the server, in the section `Playlists`. The albums follow in the section `Albums`. cliamp keeps the order of the songs in a playlist, leaves out items that are not songs, and hides playlists that the server marks as video, photo or book playlists. It asks the server for the songs each time that you open a playlist. To show a new or renamed playlist, press `Ctrl+R` in the provider pane. cliamp cannot create or change playlists on the server.

Press `N` while browsing Jellyfin to temporarily switch to **By Album** or **By Artist**. These alternate modes apply only to the current session. To change the view that opens at start, set `start_view` in `[jellyfin]`:

```toml
[jellyfin]
start_view = "artist"
```

Valid values are `artist_album` (default), `artist`, `album` and `playlists`. Setting `playlists` opens the provider pane instead of the hierarchical browser.

## How it works

cliamp authenticates with a configured token or the supplied username and password. It resolves the active Jellyfin user, lists music library views, derives an alphabetical artist index from the album catalog, lists your playlists, then gets tracks for the selected album or playlist. Playback uses Jellyfin's authenticated download endpoint and streams through the cliamp HTTP pipeline.

cliamp sends a random device ID with each request. The first request creates the ID in `~/.local/share/cliamp/device_id`. Jellyfin 10.9 and later ends the older session when the same user signs in again with the same device ID. Do not copy this file to another computer.

An administrator can end the session of a device on the server. cliamp then signs in again with `user` and `password` and repeats the request. When the server refuses the password, cliamp sends it again only after you press `Ctrl+R` in the provider pane, run `cliamp provider refresh jellyfin` or restart cliamp. Jellyfin can disable an account after 3 wrong passwords.

Queues, playlists, favorites, history, resume state, exports, plugins and IPC keep only a path without a login:

```
jellyfin:track:<itemID>
```

When playback starts, cliamp builds the download URL in memory from the current address and token. A saved song therefore still plays after a new sign-in or after you change the address of the server.

Older versions saved the full download URL, which holds the token. cliamp reads such an entry as the same song with the new path when the URL starts with the `url` in `config.toml`. Such a URL on the command line or in an M3U or PLS file gets the new path too. The URL of another server stays as it is, but logs, plugins and media controls get it without the login.

The old URL leaves `favorites.toml` and `history.toml` when cliamp next writes the file, and a playlist file when you next edit the playlist. An old export or log file keeps it. To make an old token invalid, revoke the API key or remove the cliamp device in the Jellyfin dashboard.

The path does not name the server, and a saved song plays only while a server is configured. If you change to a different server, remove the saved songs of the old server.

Jellyfin API tokens apply to the server and have no current user. Without `user`, cliamp selects the first user that the server lists. On a server with more than one user, type your username in `cliamp setup`, or set `user` or `user_id` in `[jellyfin]`. Otherwise favorites and play reports can go to the account of another person.

## Troubleshooting

### `no permission to download media`

The server lists its library, but it refuses to send the tracks to your account. cliamp plays each track through the download route of the server.

Fix: Ask the administrator to select **Allow media downloads** for your account. The setting is on the page of the account in **Dashboard > Users**.

### `http status 301 Moved Permanently to https://...`

The address in `url` redirects to the address in the error. cliamp sends your login only to the server in `url`. It also cannot sign in through a 301 or 302 redirect from `http` to `https`.

Fix: Set `url` to the address in the error. If that address is a sign-in page in front of the server, use an address that reaches the server without the page.

If the error adds a path to the address in `url`, such as `/jellyfin/web/`, the server has a base path. Add the base path to `url`, for example `https://example.com/jellyfin`.

### macOS: `dial tcp ... connect: no route to host`

If cliamp reports `no route to host` for a Jellyfin server on the LAN, but `curl` works with the same URL, macOS likely denies Local Network access to the app. cliamp then adds a hint to the error.

Fix: Open **System Settings > Privacy & Security > Local Network**. Enable access for the terminal app, then restart cliamp. For more steps, see [Plex troubleshooting](plex.md#troubleshooting).

## Known limitations

- **Playback reporting**: cliamp reports now-playing status at the start of a
  track, a progress report every 15 seconds while the track plays, and the
  progress and stop events when you leave a track after half of it played. A
  part that you skip with a seek did not play. cliamp sends no report while
  playback is paused, buffers or seeks, and no pause or seek report. A refused
  report does not stop playback. It writes a line to `cliamp.log`.
- **Token-based access**: Store the API token safely.
