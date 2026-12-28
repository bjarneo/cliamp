# Emby

Use cliamp to stream music from an Emby server through Emby's authenticated HTTP API. The provider pane shows your playlists and a flat album list, like the Plex provider.

> **Quick start:** Run `cliamp setup`. Select API-key or username+password authentication. The TUI validates `/System/Info` and writes the `[emby]` block. Manual steps follow.

## Prerequisites

- A reachable Emby server
- At least one library with `CollectionType = music`
- An Emby API key or user credentials
- The permission to download media for that user. cliamp plays each track through the download route of the server.

## Configuration

Add an `[emby]` section to `~/.config/cliamp/config.toml`:

```toml
[emby]
url = "https://emby.example.com"
user = "alice"
password = "your_password_here"
# optional alternatives:
# token = "xxxxxxxxxxxxxxxxxxxx"
# user_id = "00000000000000000000000000000000"
```

| Key | Description |
|-----|-------------|
| `url` | Base URL of your Emby server |
| `user` | Emby username. Use it for password login and to select the account for an API key. |
| `password` | Emby password for password login |
| `token` | Emby API key. Use it instead of a username and password. |
| `user_id` | Optional Emby user id to skip discovery |

## Usage

After configuration, **Emby** appears in the provider list.

To start cliamp with Emby selected:

```bash
cliamp --provider emby
```

Or set the provider in configuration:

```toml
provider = "emby"
```

The provider shows your playlists and a flat album list:

```text
Artist — Album Title (Year)
```

Select an album to load its tracks. Press `E` to select Emby.

The first row of the pane is `Favorites`. It plays the songs that you marked as favorites on the server. Select it to load every favorite song of the user, in pages of 500. cliamp asks the server each time that you open the row, so a new favorite shows when you open it again. The heart in cliamp does not change the favorites on the server.

> **AI-written code:** An AI model, Claude Opus 5.6 from Anthropic, wrote the support for server playlists in the Jellyfin and Emby providers. It wrote the code, the tests and this part of the guide. A person directed the work and tried it with a Jellyfin server.

Below `Favorites` are your playlists from the server, in the section `Playlists`. The albums follow in the section `Albums`. cliamp keeps the order of the songs in a playlist, leaves out items that are not songs, and hides playlists that the server marks as video, photo or book playlists. It asks the server for the songs each time that you open a playlist. To show a new or renamed playlist, press `Ctrl+R` in the provider pane. cliamp cannot create or change playlists on the server.

When Emby is the default provider, cliamp remembers the most recently played Emby track, its playback position, and the album or track list it was chosen from. cliamp saves the list when a track starts and during a normal exit. During confirmed playback, it saves only the position, every two seconds. A pause writes nothing.

On the next launch with no explicit files, URLs, or playlist, cliamp restores that list with the last track selected. Press `Enter` to continue from the saved position. An `auto_play` setting is ignored for a restored list. cliamp signs in when playback or preloading starts. This works as it does for [Jellyfin](jellyfin.md#usage).

Press `N` in the Emby pane to open the Emby browser. Select **By Album**, **By Artist**, or **By Artist / Album**. In **By Artist / Album**, the artists are in alphabetical order. Select an artist to open the albums of that artist. Select an album to open its songs.

## How it works

cliamp authenticates with an API key or the supplied username and password. It resolves the active Emby user and lists the music library views. It reads the albums of each view in pages of 500 and derives an alphabetical artist index from them. It lists your playlists with one more request. Then it gets the tracks for the selected album or playlist. Playback uses Emby's authenticated download endpoint and streams through the cliamp HTTP pipeline.

cliamp sends a random device ID with each request, so the server keeps the sessions of 2 computers apart. The first request creates the ID in `~/.local/share/cliamp/device_id`. Do not copy this file to another computer.

An administrator can end the session of a device on the server. cliamp then signs in again with `user` and `password` and repeats the request. When the server refuses the password, cliamp sends it again only after you press `Ctrl+R` in the provider pane, run `cliamp provider refresh emby` or restart cliamp.

Queues, playlists, favorites, history, resume state, exports, plugins and IPC keep only a path without a login:

```
emby:track:<itemID>
```

When playback starts, cliamp builds the download URL in memory from the current address and token. A saved song therefore still plays after a new sign-in or after you change the address of the server.

Older versions saved the full download URL, which holds the token. cliamp reads such an entry as the same song with the new path when the URL starts with the `url` in `config.toml`. Such a URL on the command line or in an M3U or PLS file gets the new path too. The URL of another server stays as it is, but logs, plugins and media controls get it without the login.

The old URL leaves `favorites.toml` and `history.toml` when cliamp next writes the file, and a playlist file when you next edit the playlist. An old export or log file keeps it. To make an old token invalid, revoke the API key or remove the cliamp device in the Emby dashboard.

The path does not name the server, and a saved song plays only while a server is configured. If you change to a different server, remove the saved songs of the old server.

## Troubleshooting

### `no permission to download media`

The server lists its library, but it refuses to send the tracks to your account. cliamp plays each track through the download route of the server.

Fix: Ask the administrator to allow media downloads for your account.

### `http status 301 Moved Permanently to https://...`

The address in `url` redirects to the address in the error. cliamp sends your login only to the server in `url`. It also cannot sign in through a 301 or 302 redirect from `http` to `https`.

Fix: Set `url` to the address in the error. If that address is a sign-in page in front of the server, use an address that reaches the server without the page.

If the error adds a path to the address in `url`, such as `/emby/web/`, the server has a base path. Add the base path to `url`, for example `https://example.com/emby`.

### macOS: `dial tcp ... connect: no route to host`

If cliamp reports `no route to host` for an Emby server on the LAN, but `curl` works with the same URL, macOS likely denies Local Network access to the app. cliamp then adds a hint to the error.

Fix: Open **System Settings > Privacy & Security > Local Network**. Enable access for the terminal app, then restart cliamp. For more steps, see [Plex troubleshooting](plex.md#troubleshooting).

## Known limitations

- **Playback reporting**: cliamp reports now-playing status at the start of a
  track, a progress report every 15 seconds while the track plays, and the
  progress and stop events when you leave a track after half of it played. A
  part that you skip with a seek did not play. cliamp sends no report while
  playback is paused, buffers or seeks, and no pause or seek report. A refused
  report does not stop playback. It writes a line to `cliamp.log`.
- **Token-based access**: Store the API key safely.
- **API key user selection**: Emby API keys apply to the server and have no "current user". Without `user`, cliamp selects the first user returned by `/Users`. This is correct for a single-user server. On a multi-user server, set `user_id` in `[emby]` to select an account.
