# Plex Media Server

Use cliamp to stream music from Plex Media Server, including any library served by PlexAmp. Streaming uses the Plex HTTP API. You do not need extra software.

> **Quick start:** Run `cliamp setup`, select **Sign in with Plex**, approve
> cliamp in the browser, and select a server. cliamp discovers and verifies
> local, remote, and relay connections automatically. Manual setup remains
> available.

## Prerequisites

- Plex Media Server running and signed in to your Plex account
- At least one music library configured in Plex

For access away from home, enable Plex Remote Access. Plex Relay is the
fallback when no direct connection answers in time.

## Browser sign-in

Run `cliamp setup`, select **Plex Media Server**, and keep the recommended
browser sign-in option. cliamp opens the Plex-hosted authorization page and
waits for approval. If more than one server is available, select one in the
wizard. The chosen server and a stable identifier for this cliamp installation
are saved in `[plex]`:

```toml
[plex]
url       = "https://192-168-1-10.0123abcd.plex.direct:32400"
token     = "xxxxxxxxxxxxxxxxxxxx"
client_id = "written-by-sign-in"
server_id = "written-by-sign-in"
```

Setup writes `client_id` and `server_id`; do not set them by hand. With both
set, cliamp finds the server through plex.tv and does not use `url`.

On every start, cliamp asks Plex for the selected server's current connection
addresses and checks them at the same time. It prefers a secure local address,
then a plain-HTTP local address, then a secure direct remote address, and
finally a secure relay. It does not wait long for a better address: when one
address has answered, a better one must answer within 100 ms. A slow secure
local address can therefore lose to a plain-HTTP local one, and a slow direct
address to a relay. A local address gets more time: when a remote address
answers first, cliamp waits up to one second for a local one, so at home it
does not send the music through the internet connection or a VPN. Away from
home this adds up to a second to the search. Public plain-HTTP addresses are never selected. Before cliamp sends the token to an address, it asks the address,
without the token, whether it is the selected server.

If the address stops answering during a session, for example after a network
change, a Plex request that gets no answer in 5 seconds checks the address
with one small request. When the address fails this check, cliamp stops the
request within 10 seconds, asks Plex for the current addresses again, and
retries once on the best one that answers. When the address answers the
check, the server is slow. The request then keeps its full 30 seconds, and
cliamp does not ask Plex. After a network change, a broken connection to an
address that still answers can also wait the full 30 seconds. The retry also
waits the full 30 seconds. When plex.tv cannot be reached, or answers that
cliamp must try again later, cliamp keeps the last address as long as it
still answers as the selected server.
Before each track starts, cliamp checks the address with one small request, so
playback moves on to the next track without a restart. Pressing `Ctrl+R` also
finds the server again. A manual setup has one fixed URL and makes no such
check.

Before each request to a plain-HTTP local address, cliamp asks the address
again, without the token, whether it is still the selected server; another
host at the same address gets no token. A secure address needs no such check:
its certificate belongs to the server.

On a plain-HTTP local address the token travels unencrypted inside the local
network. Use the manual setup with an `https://` URL where you do not trust
that network.

This means the same configuration can move between home and work without
hard-coding a `192.168.x.x` address. Remote playback still requires the Plex
server to advertise a reachable remote or relay connection.

## Change the music libraries

Run `cliamp setup`, select **Plex Media Server**, and choose **Change music
libraries**. Setup shows this option while `[plex]` holds a token. It changes
only `libraries` and keeps the saved login. Leave the field blank to load
every music library. Restart cliamp if it is running.

## Sign out

Run `cliamp setup`, select **Plex Media Server**, and choose **Sign out and
remove saved credentials**. To change the server or the login type, sign out
and sign in again.

- After a browser sign-in, cliamp asks Plex to revoke the token, checks that
  Plex no longer accepts it, and removes `token`, `server_id`, `url`, and
  `libraries` from `[plex]`.
- A manual token was copied from Plex Web and belongs to that session, so
  cliamp does not revoke it. It removes `token` and `libraries` and keeps the
  server URL.

`client_id` stays, so a later sign-in is the same Plex device. If Plex cannot be reached or still accepts the
token, cliamp removes it anyway and asks you to remove the device under
**Authorized Devices** in your Plex account. Restart a running cliamp, which
keeps the token in memory.

## Manual token setup

To configure a fixed server URL instead, select the manual option in setup or
find an `X-Plex-Token`:

1. Open Plex Web in a browser and sign in.
2. Browse to an item in the music library.
3. Click the **···** menu → **Get Info** → **View XML**.
4. Copy the `X-Plex-Token` query parameter value from the XML page URL.

You can also follow the [official Plex guide](https://support.plex.tv/articles/204059436-finding-an-authentication-token-x-plex-token/).

## Configuration

Add a `[plex]` section to `~/.config/cliamp/config.toml`:

```toml
[plex]
url   = "http://192.168.1.10:32400"
token = "xxxxxxxxxxxxxxxxxxxx"
libraries = ["Music", "Jazz"]
stations = ["Library Radio", "Random Album Radio"]
```

| Key | Description |
|-----|-------------|
| `url` | Plex Media Server base URL, including port (default `32400`) |
| `token` | `X-Plex-Token` for authentication |
| `client_id` | Written by browser sign-in: the ID of this cliamp installation. Do not set it by hand |
| `server_id` | Written by browser sign-in: the ID of the selected server. Do not set it by hand |
| `libraries` | Optional comma-separated music library names to load. If omitted, cliamp loads all music libraries. Name matching is case-insensitive. Search results are limited to these libraries too. |
| `stations` | Optional library radio stations to list under **Radio**, by name and in this order. The stations come from the libraries that `libraries` selects. If omitted, cliamp lists every station of those libraries. With `stations = []`, it lists none. Name matching is case-insensitive. |

When both `client_id` and `server_id` are set, cliamp finds the server
through plex.tv and does not use `url`. Leave both out for a fixed manual URL. Do not copy them between installations; rerun browser sign-in on
the other computer so Plex lists it as a separate authorized device.

## Usage

After configuration, **Plex** appears in the cliamp provider list.

The provider shows audio playlists, the library radio stations and the music
library under three headers:

```text
── Playlists ──
GOOD
All Music
drums

── Radio ──
Library Radio
Deep Cuts Radio
Time Travel Radio
Random Album Radio

── Albums ──
Browse collections
Artist - Album Title (Year)
```

Select a playlist or album to load its tracks. Smart playlists are included. They resolve to current server content.

Choose **Browse collections** to see the album collections of your configured music libraries. Press `Enter` on a collection to see its albums in the order of the server. Press `Enter` on an album to load its tracks into the main playlist. cliamp does not list artist collections or track collections. `N` opens the same browser.

From the command line, list the album collections and the albums of one collection:

```bash
cliamp provider artists plex
cliamp provider albums plex --artist <collection ID>
```

### Radio stations

The **Radio** section lists the radio stations of the music libraries, such
as Library Radio and Random Album Radio. The server decides which stations a
library has. With more than one library, each station shows its library name.
The `stations` setting picks which stations appear and in which order.

Press `Enter` on a station to load it, then press `Space` to play it. cliamp asks the server for a new play queue, as
Plexamp does, and loads its first tracks, up to 30. When the last loaded
track starts, cliamp appends the next tracks of the same play queue, so the
station plays on. Select the station again for a new selection of tracks.
Each load of a station starts a new play queue on the server, also from
`cliamp provider tracks`.

The station continues only while its last loaded track ends the queue. If you
add tracks after it, the queue ends where you ended it. If the last track ends
or you skip it before the next tracks arrive, they start playing when they
arrive.

If the next tracks cannot be loaded, cliamp shows a warning and the queue
stays as it is. Play the last track again to retry.

The station belongs to the queue of the running cliamp. A station track that
you save as a favorite or in a playlist, or that you play from Recently
Played, plays as one track and does not continue the station. After a
restart, select the station again.

If the stations of a library cannot be loaded, cliamp shows the other lists
with a warning. Press `Ctrl+R` to load the stations again. With
`stations = []`, cliamp sends no station request. A name in `stations` that
no library has is written to `cliamp.log`.

Start cliamp with Plex as the default provider:

```bash
cliamp --provider plex
```

Or set it in configuration:

```toml
provider = "plex"
```

## How it works

cliamp calls the Plex HTTP API to list audio playlists (`/playlists`), the radio stations of each music library (`/hubs/sections/<id>`) and music library albums. A station starts a server play queue (`POST /playQueues`), and cliamp reads it in windows from `/playQueues/<id>`. When you select an entry, cliamp gets its track list from the playlist-items or album-children endpoint. Queues, playlists, favorites, history, resume state and IPC keep only a token-free path:

```
plex:track:<serverID>:<ratingKey>
```

When playback starts, cliamp resolves that path to the Plex part URL in memory and adds your token to the request. The `serverID` is the server's Plex machine identifier, so a saved path from another server is reported as an error instead of playing a different track. The token is not written into new track paths. Entries saved by an earlier cliamp version keep the full stream URL, token included, until you remove them. Logs, plugins and media controls get such a URL without the token. The part URLs serve files directly. Plex serves the original file without transcoding: cliamp asks for it with `download=1`, as Plexamp does, so Plex does not check the file against a client profile. Without it Plex refuses FLAC files it has analyzed with HTTP 500. cliamp handles playback through its HTTP streaming pipeline. cliamp can play MP3, FLAC, AAC, OGG, OPUS, WAV, and other supported source formats. When you replace the file of a track on the server, the next play of the track finds the new file.

## Playback reports

cliamp tells the Plex server what it plays, in the TUI and in headless mode. The server then shows the track under **Now Playing** on its dashboard, and the play is counted once.

| When | What cliamp sends |
|------|-------------------|
| A track starts | The `playing` state with the start position |
| About every 15 seconds while the track plays | The `playing` state with the current position |
| A track ends or you leave it, after half of it played | The `stopped` state, and a scrobble when the server has not counted the play |

Plex counts some plays by itself when the reported position passes half of the track, and others not, for example after a seek. So cliamp reads the play count of a track when it starts and again when it ends, and sends the scrobble only when the count has not grown.

cliamp sends no report while playback is paused and none when you leave a track before half of it played. A part that you skip with a seek did not play. See [Known limitations](#known-limitations).

Each report is sent once. A report that fails is written to `cliamp.log` and is not sent again. A track of unknown length gets no `playing` reports. A track entry saved by an early cliamp version, with the full stream URL as its path, gets no reports.

## Troubleshooting

### macOS: `dial tcp ... connect: no route to host`

If cliamp reports `no route to host` for a Plex server on the LAN, but `curl` works with the same URL, macOS likely denies Local Network access to the app. macOS blocks the connection before it sends a packet and reports a routing error.

Fix: Open **System Settings > Privacy & Security > Local Network**. Enable access for the terminal app, such as Terminal, iTerm2, or Ghostty. Then restart cliamp. If the terminal is not listed, turn an entry off and on. Or reset the permission database with `tccutil reset All`, then restart the terminal so macOS prompts again.

## Known limitations

- **No pause or early stop report**: cliamp does not tell Plex that playback paused. It also sends no `stopped` state when you skip, stop or quit before half of a track played. The Plex dashboard can show such a track as playing until Plex ends the session by itself.
- **A seek shows late**: Plex learns a new position with the next report, up to 15 seconds after the seek.
- **Manual setups share one player name**: With a manual `url` and `token`, every cliamp reports as the same player. Two of them playing on one server at the same time can replace each other on the dashboard. A browser sign-in gives each installation its own identifier.
- **No playlist write-back**: cliamp cannot create or change Plex playlists.
- **Token is long-lived**: Store it safely. It gives full access to the Plex account.
- **No artist browser**: The Albums section lists every album, also the albums of a collection.
