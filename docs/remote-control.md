# Remote Control (IPC)

Control a running cliamp from a terminal, a script, a status bar or a GUI.

cliamp listens on the Unix socket `~/.config/cliamp/cliamp.sock` with `0600`
permissions. The protocol is version 3: one JSON object on each line in both
directions. To control cliamp over SSH, run the client on the host that owns
the socket.

The socket path can have at most 107 bytes on Linux and Windows and 103 bytes
on macOS. When the path is longer, cliamp and its client commands stop with
`socket path is too long`. Set `CLIAMP_CONFIG_DIR` to a shorter directory.

To move a client from the version 2 protocol, read
[Upgrading IPC clients to version 3](upgrading-ipc-v3.md).

## Quick Start

The named commands cover the common tasks. The [CLI reference](cli.md) lists
them.

```sh
cliamp status
cliamp next
cliamp volume -6
cliamp queue add --play ~/Music/album
```

`cliamp remote` sends any method of the protocol:

```sh
cliamp remote methods
cliamp remote call player.seek delta=30
cliamp remote call queue.add --params '{"paths":["/music/a.flac"],"next":true}'
cliamp remote events state job
```

A raw client needs only a socket and a JSON encoder. This example uses the
OpenBSD version of `nc`. On macOS, use `cliamp remote state`.

```sh
printf '%s\n' '{"version":3,"id":1,"method":"state.get"}' | nc -NU ~/.config/cliamp/cliamp.sock
```

## Requests And Responses

Each request is one JSON object on one line:

```json
{"version":3,"id":7,"method":"player.volume","params":{"db":-6}}
```

| Field | Description |
| --- | --- |
| `version` | Always `3`. Any other value fails with `invalid_version`. |
| `id` | A string, number or `null`. The encoded ID must leave 256 bytes for the response within the 1 MiB frame. |
| `method` | The name of the method, for example `queue.add`. |
| `params` | An object with the parameters of the method. Leave it out when the method has none. |
| `async` | `true` starts the call as a job and returns the job at once. See [Jobs](#jobs). |

The server sends one response for each request:

```json
{"version":3,"id":7,"ok":true,"result":{"state":{"revision":42,"player":{"state":"playing"}}}}
{"version":3,"id":8,"ok":false,"error":{"code":"invalid_params","message":"player.volume needs exactly one of \"db\" or \"delta\""}}
```

`ok` tells which of `result` and `error` the response holds. A method with no
result returns `{}`.

A client can send more requests before the responses arrive. Each connection
runs up to 32 calls at the same time. The server stops reading a connection
that has 32 calls in flight until one of them ends. Responses come in the
order that the calls end, so match each response to its request by `id`.

A frame is at most 1 MiB. A larger frame fails with `invalid_request` and
ends the connection. Use `offset` and `limit` to read a long list in pages.

The server serves up to 64 connections at the same time. Additional connections
normally receive an `unavailable` error without an `id` before closing. The server
handles up to 64 such refusals at once. If those slots are also occupied, it closes
new connections without a frame; retry after a delay.

### Parameters

The server checks the parameters against the schema of the method before the
call starts. These calls fail with `invalid_params` and change nothing:

- A call with a parameter that the method does not have.
- A call without a required parameter.
- A value with the wrong type, out of range or not in the list of the parameter.

Indexes count from 0. Send an explicit `0` for the first index. Some methods
take exactly one parameter of a set, for example `db` or `delta` of
`player.volume`. Their schema lists the set in `one_of`.

`capabilities` returns the schema of each method: the name, the type, the
range, the allowed values and the description of each parameter. `cliamp
remote methods` prints the same list as a table.

The schema of a list has its exact length in `items` or its longest length in
`max_items`. `paths` and `tracks` hold at most 1000 items. To add more, send
them in more calls of `queue.add` or `playlist.add`.

### Errors

Clients branch on `error.code`. The `message` is for people and can change.

| Code | Meaning |
| --- | --- |
| `invalid_version` | The request has no version, or a version that is not 3. |
| `invalid_request` | The frame is not a valid request object, or it exceeds 1 MiB. |
| `unknown_method` | The server has no method with this name. A version 2 name gets a message that names its replacement. |
| `invalid_params` | The parameters do not match the method, or an index is out of range. |
| `not_found` | The named provider, playlist, album, artist, theme, device, plugin or job does not exist. |
| `unsupported` | The provider cannot do this operation. |
| `conflict` | The current state does not allow the call, or the queue changed after the revision that the call names. |
| `unavailable` | This runtime does not serve the method, or cliamp is busy or shutting down. |
| `canceled` | A client or a shutdown canceled the call. |
| `failed` | The call ran and failed for an external reason, such as a network error. |
| `internal_error` | An unexpected error in cliamp. |

`error.data` holds details for 3 errors:

- An index out of range has `{"index":9,"length":4}`.
- A stale `if_revision` has `{"revision":43}`, the current queue revision.
- A `queue.add` that finds no playable track has `{"added":0}`.

## Jobs

Each call to the runtime runs as a job. Without `async`, the server answers
when the job ends. With `"async":true`, the server answers at once with the
job:

```json
{"version":3,"id":3,"method":"provider.search","params":{"provider":"spotify","query":"lofi"},"async":true}
{"version":3,"id":3,"ok":true,"result":{"job":{"id":"8f0d…","method":"provider.search","state":"queued","created_at":"2026-12-13T20:21:28Z"}}}
```

A job is `queued`, `running`, `succeeded`, `failed` or `canceled`. A job that
ends keeps its `result` or its `error`. Read or control a job with these
methods:

| Method | Parameters | Result |
| --- | --- | --- |
| `job.get` | `id` | `{"job":{…}}` |
| `job.wait` | `id`, `timeout` in seconds from 0 to 600, default 30 | `{"job":{…}}` when the job ends or the timeout passes |
| `job.cancel` | `id` | `{"job":{…}}` |
| `job.list` | none | `{"jobs":[…]}`, newest first. Each summary omits `result` and `error`. Use `job.get` for the full job. |

An async job keeps running when its connection ends. The server keeps it for
up to 15 minutes after it ends. The server holds at most 256 jobs.
When the store is full, a new job replaces the oldest completed job.
When all of them are active, a new call fails with `unavailable`.

A call without `async` ends with its connection. When the client closes the
connection, cliamp cancels the call. When the client closes only its write
side, cliamp still answers the calls in flight, then closes the connection.
This lets a one-shot client such as `nc -N` receive its response.

Windows cannot tell these 2 cases apart, so on Windows a closed connection
does not cancel its calls. They run to the end, and cliamp drops the
responses. To stop a long call on Windows, make it async and call
`job.cancel`.

When cliamp quits, the server stops accepting calls. It cancels unfinished
calls with `canceled` and the message `cliamp is quitting`. It allows up to
one second to send pending responses, including the response to `app.quit`.

`capabilities`, `job.*` and `events.*` are methods of the server itself. They
answer at once, except `job.wait`. They fail with `invalid_request` when the
call sets `async`.

A method that is `long` in its schema can take seconds, because it uses the
network or the disk. In a GUI, call these methods with `async`, or give the
call a time limit in the client.

## State

`state.get` returns the runtime state. Each runtime event carries the same
object. Each method that changes the runtime returns it in the `state` field
of its result.

```json
{
  "revision": 42,
  "player": {"state":"playing","position":42.5,"duration":183,"speed":1,"seekable":true,"buffering":false,"detached":false},
  "track": {"path":"/music/song.flac","title":"Song","artist":"Artist","index":3},
  "queue": {"revision":7,"index":3,"length":12,"play_next":1,"shuffle":false,"repeat":"off","source":"navidrome:42"},
  "settings": {"volume":-6,"muted":false,"speed":1,"mono":false,"eq":{"preset":"Flat","bands":[0,0,0,0,0,0,0,0,0,0]},"visualizer":"Bars","theme":{"name":"Nord"}},
  "screen": {"id":"playlist","label":"Playlist"}
}
```

| Field | Description |
| --- | --- |
| `revision` | Increases each time the state changes. A change of the position alone does not count. |
| `player.state` | `playing`, `paused` or `stopped`. After a pause, a track that loads or that waits for a restart is also `paused`. |
| `player.position`, `player.duration` | Seconds. `duration` is 0 for a live stream. |
| `player.speed` | The speed of the track that plays. It stays 1 for a Spotify track that Soloist plays. `settings.speed` is the speed for the other tracks. |
| `player.seekable` | `false` for a stream that cannot seek. |
| `player.buffering` | `true` while a stream fills its buffer. |
| `player.detached` | `true` when the track that plays is not the current track of the queue, for example after a `queue.load` while the old track plays. |
| `player.stream_error` | The error of the stream that plays. When nothing plays, the reason why the last track did not start. The next start or a stop clears it. `audio output lost` stays. It means that the audio device failed and playback stopped. Restart cliamp to play again. |
| `track` | The active track. It can be paused, buffering or waiting for a restart. After stop, this field is `null`. |
| `queue.revision` | Changes with each change to the queue, to the details of its tracks or to the play-next order. |
| `queue.index` | The current track of the queue, or `-1` when the queue has none. |
| `queue.length`, `queue.play_next` | The number of tracks in the queue and in the play-next order. |
| `queue.repeat` | `off`, `all` or `one`. |
| `queue.source` | The loaded saved playlist, or `<provider>:<id>` and `<provider>:album:<id>` after a `queue.load`. |
| `queue.current` | The selected queue track, even when playback stops or the player is detached. |
| `settings.volume` | The volume in dB. |
| `settings.eq` | The preset and the gain of the 10 bands in dB. |
| `screen` | The screen or overlay that owns the keyboard: `id` is stable and `label` is the text that the interface shows. Headless mode has no screen and leaves this field out. See [Screens](#screens). |
| `settings.device` | The selected output device. It is empty when cliamp uses the system default output. |
| `settings.visualizer`, `settings.theme` | The visualizer, and the theme with its colors. |
| `settings.sleep_until` | The RFC 3339 time at which the sleep timer stops playback. |

The `player`, `queue` and `settings` objects include zero numbers and `false`
flags. Track objects always include `path` and `index`. They omit other fields
with empty, zero or `false` values, including `favorite`, `year` and `duration`.

### Tracks

A track has a `path` and the metadata that its source knows: `title`,
`artist`, `album`, `genre`, `year`, `track_number`, `duration` in seconds and
`album_art_url`. The `path` is a file path, a URL or a URI of the provider, such
as `navidrome:track:4f1c`. A provider URI holds no login. These fields describe
the track further:

| Field | Description |
| --- | --- |
| `index` | The position in the list that the track came from. Provider lists count from the page offset. |
| `play_next` | The position in the play-next order, from 1. It is left out when the track is not in that order. |
| `disc_number` | The disc of the track, from 2. It is left out for disc 1 and for a source that gives no disc. |
| `stream`, `live`, `feed` | The track is a network stream, a live stream or a podcast feed. |
| `favorite` | The track is a ♥ favorite. |
| `restricted` | The provider can refuse to play the track, such as an exclusive Mixcloud show. |
| `unplayable` | The provider reports that the track cannot play. cliamp skips it. |
| `dir_sourced` | A directory source of the loaded saved playlist supplies the track. |
| `stream_title`, `station` | The ICY title and the station name of a radio stream. |
| `provider_meta` | The provider identity of the track. |

Send a track that a provider list returned to `queue.add`, `playlist.add` or
`playlist.replace` without a change. cliamp keeps its provider identity. When
cliamp saves such a track to a local playlist, the favorites or the history,
it keeps only the `provider_meta` keys that hold letters, digits, `.`, `_` and
`-`. cliamp ignores `favorite` in a track that a client sends. Use
`track.favorite` to change a favorite.

## Methods

Run `cliamp remote methods` for the full schema of the running cliamp. A
method with ✓ in the State column returns `{"state":{…}}`. For paged lists,
`offset` starts at 0 and can exceed 500. The `limit` range is 1 to 500,
except for `provider.search` and `provider.related`, which accept 1 to 100.
A page looks like this:

```json
{"items":[…],"offset":0,"total":120,"next_offset":100}
```

The default `limit` is 100. It is 50 for `provider.catalog` and `history.list`,
and 25 for `provider.search` and `provider.related`.
`total` is left out when the source does not know the length of the list.
`next_offset` is left out on the last page.

### Player

| Method | Parameters | State |
| --- | --- | --- |
| `player.play` | none. A stream that waits for a restart restarts at once. | ✓ |
| `player.pause` | none. A track that still loads then starts paused. A stream that waits for a restart waits until `player.play`. | ✓ |
| `player.toggle` | none | ✓ |
| `player.stop` | none | ✓ |
| `player.next` | none | ✓ |
| `player.prev` | none. After the first seconds of a track, it restarts the track. | ✓ |
| `player.seek` | one of `position` from 0 to 9223372036 seconds, `delta` from -9223372036 to 9223372036 seconds or `percent` from 0 to 100 | ✓ |
| `player.volume` | one of `db` from -90 to 6 or `delta` in dB. It also unmutes. | ✓ |
| `player.mute` | `enabled`. Without it, the method toggles. | ✓ |
| `player.speed` | one of `ratio` from 0.25 to 2 or `delta` | ✓ |
| `player.mono` | `enabled`. Without it, the method toggles. | ✓ |
| `state.get` | none. It returns the state itself. | |
| `keymap.get` | none. It returns `{"screen":{"id","label"},"items":[{"keys","label","action","section"}]}`. See [Screens](#screens). Headless mode fails with `unavailable`. | |
| `spectrum.get` | none. It returns `{"visualizer":"Bars","bands":[…]}` with bands from 0 to 1. While Spotify Soloist plays without PCM capture, the bands come from a random signal, not from the audio. | |

A seek ends after the decoder completes it. Overlapping decoder restarts share
the latest target. The calls wait until that target takes effect. A track change,
stop or `seekable: false` causes `conflict`. The player keeps the
volume from the configured floor to +6 dB.

### Queue

The protocol calls the loaded playlist the queue. The TUI shows it as
`Playlist`, and its `Queue` screen shows the play-next order.

| Method | Parameters | Result |
| --- | --- | --- |
| `queue.list` | `offset`, `limit` | A page of tracks with the queue `index` and `revision` |
| `queue.add` | one of `paths` or `tracks`, `next`, `play`, `play_if_stopped`, `if_revision` | `{"added","index","items","state"}` |
| `queue.load` | `provider`, one of `playlist` or `album`, `index` | `{"added","index","items","state"}` |
| `queue.play` | `index`, `if_revision` | State |
| `queue.remove` | `index`, `if_revision` | State |
| `queue.move` | `from`, `to`, `if_revision` | State |
| `queue.reverse` | `if_revision` | State |
| `queue.clear` | `if_revision` | State |
| `queue.shuffle` | `enabled`. Without it, the method toggles. | State |
| `queue.repeat` | `mode`: `off`, `all` or `one`. Without it, the method goes to the next mode. | State |
| `playnext.list` | `offset`, `limit` | A page of tracks in the play-next order |
| `playnext.add` | `index` of a queue track, `if_revision` | State |
| `playnext.remove` | `index` in the play-next order, `if_revision` | State |
| `playnext.move` | `from`, `to` in the play-next order, `if_revision` | State |
| `playnext.clear` | `if_revision` | State |

`queue.add` resolves `paths` as the command line does: files, folders, globs,
M3U and PLS files, podcast feeds, URLs, `ssh://` paths, `ytsearch:` searches and
provider URIs. Give absolute paths, because cliamp has its own working directory.
`tracks` takes tracks as a provider list returns them. `items` holds the first
200 new tracks, and `index` is the queue index of the first one.

By default, `queue.add` appends tracks without starting playback.
`"play_if_stopped": true` starts the first new track only if the player is
stopped, no track or feed is loading and no stream waits for a restart. cliamp
checks this when it adds the resolved tracks. `"play": true` always starts the
first new track and takes precedence.
While shuffle is on, the track that starts goes directly after the current track
in the play order, so the tracks that wait still play.
`"next": true` puts all new tracks in play-next order except the one that starts now.
With `next` and `play_if_stopped` together, cliamp adds tracks in request order
even if a later URL resolves first. An explicit `"play": true` skips this wait.

`queue.load` replaces the queue with a playlist or an album of a provider and
plays it. The default provider is `local`. `index` selects the first track to
play. While shuffle is on, that track plays first and the others follow in
shuffled order. An `index` past the last track fails with `invalid_params`,
and the queue does not change. Without `index`, a playlist continues at the
position that the provider stored, for example in an audiobook. A playlist
without a stored position starts with its first track. When a newer `queue.load`
starts, an older one that still loads fails with `conflict`.

The loaded list can be 1 station whose URL is an M3U or PLS file. When that file
has more than 1 stream, the queue gets each channel of it. `l:0` of the provider
`radio` is such a station. `index` then selects the channel.

`queue.*` methods use queue indexes. `playnext.*` methods use positions in the
play-next order. Both count from 0. In `playnext.list`, the `index` of each
track is its queue index.

To refuse an edit when another client changed the queue first, send
`if_revision` with the edit. The edit then fails with `conflict`, and
`error.data.revision` holds the current revision. New details of a track, such
as the length that cliamp reads when a file starts, do not refuse an edit.

The queue edits follow the same rules as the keys and the Wasm `queue`
functions:

- `queue.move` moves the track at `from` to `to`. The tracks between them
  move by one place. A move to the same index succeeds and changes nothing.
  While shuffle is on, the move fails with `conflict`, because the rows show
  the play order.
- When the queue mirrors a saved local playlist, `queue.move`,
  `queue.reverse` and `queue.remove` save the change to that playlist. When
  the save fails, the edit fails with `failed` and changes nothing. The
  favorites list is not a playlist file, so an edit of a loaded favorites list
  changes only the queue.
- A track that a directory source of the loaded playlist supplies cannot move
  or go away. The edit fails with `conflict`.
- `queue.remove` of the track that plays stops playback.
- `queue.add` ends the link between the queue and a saved playlist.
- `queue.clear` stops playback and discards the results of a load that is
  still in progress.
- An edit records no undo, so `Ctrl+Z` in the TUI does not undo it.
- When an edit changes the next track, cliamp prepares the gapless preload
  again.

### Tracks And History

| Method | Parameters | Result |
| --- | --- | --- |
| `track.favorite` | `track`, `enabled`. The default track is the one that plays. | `{"favorite","state"}` |
| `track.rate` | `rating` from 0 to 5, `track` | State |
| `track.save` | none | `{"path"}` of the saved file |
| `lyrics.get` | none | `{"synced","lines":[{"start","text"}]}` |
| `history.list` | `limit` from 1 to 500, default 50 | A page of `{"track","played_at"}`, the newest first |
| `history.clear` | none | `{}` |

`track.favorite` toggles the ♥ favorite, as the `f` key does. A radio station
changes its station favorite. A provider that keeps favorites gets the change
too. `track.rate` needs a provider that keeps ratings. Otherwise it fails with
`unsupported`. A `track.*` call with no track while no track plays fails with
`conflict`. `track.save` works for yt-dlp tracks, such as YouTube or SoundCloud
tracks. It fails with `failed` for any other track, and with `conflict` while
another save of the same track runs. `lyrics.get` fails with `not_found` when no
source has lyrics for the track.

### Settings

| Method | Parameters | Result |
| --- | --- | --- |
| `eq.get` | none | `{"preset","bands","frequencies","presets"}` |
| `eq.set` | one of `preset` or `bands` with 10 gains from -12 to 12 | State |
| `eq.band` | `band` from 0 to 9, `gain` from -12 to 12 | State |
| `device.list` | none | `{"items":[{"name","active"}]}`. On Linux, the first item is `default`, the system default output. |
| `device.set` | `name` from `device.list` | State |
| `theme.list` | none | `{"items":[{"name","active"}]}` |
| `theme.set` | `name` from `theme.list` | State |
| `visualizer.list` | none | `{"items":[{"name","active"}]}` |
| `visualizer.set` | `name` from `visualizer.list` | State |
| `visualizer.next` | none | State |
| `sleep.set` | `minutes` from 0 to 1440. `0` turns the timer off. | State |
| `app.quit` | none | `{}`. Then cliamp saves the resume position and quits. |

`eq.set` accepts the presets that `eq.get` lists, and `Custom` for the saved
custom curve. An unknown preset fails with `not_found`, and the EQ does not
change. `eq.band` and `eq.set` with `bands` select the `Custom` preset.
For a plugin curve, `eq.get` identifies the preset as `Custom`.
The state keeps the plugin label in `settings.eq.preset`.

`theme.list` returns `Default - Terminal colors` first. `visualizer.list`
returns the built-in modes and then the visualizers of the Wasm plugins, in
the order of the `v` key. A Wasm visualizer can have the name of a built-in
mode, so read `active` to find the mode in use.

`device.set`, `theme.set` and `visualizer.set` save the choice in
`config.toml`. cliamp saves shuffle, repeat, mono, the speed and the EQ too.

### Providers

| Method | Parameters | Result |
| --- | --- | --- |
| `provider.list` | none | `{"items":[{"key","name","search","artists","albums","catalog","favorites","writable"}]}` |
| `provider.playlists` | `provider`, `offset`, `limit` | A page of playlists. `warning` is set when the provider returned part of its list. |
| `provider.refresh` | `provider` | `{"total"}`. List the result with `provider.playlists`. |
| `provider.tracks` | `provider`, `playlist`, `offset`, `limit` | A page of tracks |
| `provider.search` | `provider`, `query`, `offset`, `limit` from 1 to 100 with default 25 | A page of tracks |
| `provider.related` | `provider`, `track`, `limit` from 1 to 100 with default 25 | A page of tracks. The queue does not change. |
| `provider.artists` | `provider`, `offset`, `limit` | A page of `{"id","name","album_count"}` |
| `provider.artist_albums` | `provider`, `artist`, `offset`, `limit` | A page of albums |
| `provider.albums` | `provider`, `sort`, `offset`, `limit` | A page of albums with `sort` and the `sorts` of the provider |
| `provider.album_tracks` | `provider`, `album`, `offset`, `limit` | A page of tracks |
| `provider.catalog` | `provider`, `offset`, `limit`. The default `limit` is 50. | `{"added","total"}`. List the result with `provider.playlists`. |
| `provider.favorite` | `provider`, `playlist` | `{"favorite"}` |

The flags of `provider.list` tell which methods each provider serves. A method
that the provider cannot serve fails with `unsupported`. A Wasm provider reports
each error only as text, so an unknown ID also fails with `failed`. Use the IDs
that `provider.playlists` returns in the other calls. The IDs of radio
favorites, catalog stations and search results end in the station URL, such as
`f:<station URL>`. So an ID still names the same station when the list changes.

cliamp keeps the lists and the tracks of a provider in memory.
`provider.refresh` drops them and reads the playlists again, as `Ctrl+R` does in
the TUI. It also sends a password again that the server refused. The call fails
with the error of the server when the playlists do not load. The queue does not
change. A provider that keeps nothing in memory, such as `local`, fails with
`unsupported`.

`provider.related` returns the tracks that the provider relates to `track`,
such as the song radio of Spotify. The provider is the one that owns the
track. The call fails with `unsupported` when the provider has no such
feature or cannot relate that track. A local file, a Spotify track on the
`soloist` backend and a podcast episode all fail this way. A plugin with the
`library` permission calls it as `library.provider.related`.

```json
{"version":3,"id":4,"method":"provider.related","params":{"provider":"spotify","track":{"path":"spotify:track:4uLU6hMCjMI75M1A2tKUQC"},"limit":2},"async":true}
```

The job result has the shape of a `provider.search` page:

```json
{"items":[{"path":"spotify:track:7qiZfU4dY1lWllzX7mPBI3","title":"Shape of You","artist":"Ed Sheeran","album":"Divide","duration":234,"index":0},{"path":"spotify:track:0VjIjW4GlUZAMYd2vXMi3b","title":"Blinding Lights","artist":"The Weeknd","album":"After Hours","duration":200,"index":1}],"offset":0,"total":2}
```

`provider.search` returns up to 100 matches across all pages.

### Saved Playlists

| Method | Parameters | Result |
| --- | --- | --- |
| `playlist.create` | `provider`, `name` | `{"id","name","provider"}` |
| `playlist.rename` | `provider`, `playlist`, `name` | `{}` |
| `playlist.delete` | `provider`, `playlist` | `{}` |
| `playlist.add` | `provider`, `playlist`, `tracks` | `{"added","skipped"}` |
| `playlist.remove` | `provider`, `playlist`, `index` | `{}` |
| `playlist.replace` | `provider`, `playlist`, `tracks` | `{}` |

The default `provider` is `local`. Another provider needs `writable` in
`provider.list`. `playlist.add` skips a track that the playlist has.
`playlist.replace` saves a new order, a sort or a deduplication in one call.
It keeps the directory sources of the playlist. A track from another
directory becomes an explicit entry, unless the playlist already supplies it.
A saved track of a local playlist keeps its `user_rating`, `embedded_lyrics` and
`bookmark` keys, which the protocol does not have.

An edit of a playlist that does not exist fails with `not_found`.
`playlist.add` and `playlist.replace` create a local playlist instead. A new
name that is in use fails with `conflict`. A name that cannot be a file name
fails with `invalid_params`. `Favorites` and `Recently Played` accept no edit,
so an edit fails with `unsupported`. A track that a directory source supplies
cannot go away, so `playlist.remove` fails with `conflict`.

When an edit changes the playlist in the queue, playback continues on a copy.
A rename keeps the link to the new name. Use `queue.load` to load the edited
playlist again.

### Plugins

| Method | Parameters | Result |
| --- | --- | --- |
| `plugin.list` | none | A page of `{"plugin","command"}` |
| `plugin.call` | `plugin`, `command`, `args` including empty strings | `{"output"}` |
| `plugin.reload` | `plugin`. Without it, all plugins reload. | `{}` |

An unknown plugin or command fails with `not_found`. When the plugins did not
start, these methods fail with `unavailable`.

### Server

| Method | Parameters | Result |
| --- | --- | --- |
| `capabilities` | none | `{"protocol":3,"app","version","mode","methods","topics"}` |
| `events.subscribe` | `topics` | `{"topics"}`, the topics of the connection |
| `events.unsubscribe` | `topics`. Without it, all topics go. | `{"topics"}` |

`mode` is `tui` or `headless`. `methods` holds the schema of each method that
this runtime serves.

## Events

A connection that subscribes gets event frames between its responses:

```json
{"version":3,"id":"sub","method":"events.subscribe","params":{"topics":["state","job"]}}
{"version":3,"id":"sub","ok":true,"result":{"topics":["job","state"]}}
{"version":3,"event":"state","seq":118,"time_ms":1765657288992,"retained":true,"data":{"revision":42,…}}
```

An event frame has no `id`. `seq` increases with each event of the server.
After the subscribe response, the server sends the last event of each topic
that keeps one, with `retained` set. So a client gets the current state at once
and then each change.

| Topic | When | Data |
| --- | --- | --- |
| `state` | Any change of the state | The state |
| `player` | A change of `player` or `track` | The state |
| `queue` | A change of `queue` | The state |
| `settings` | A change of `settings` | The state |
| `job` | An async job ends | `{"job":{…},"truncated":false}` |
| `plugin.<id>.<event>` | A Wasm plugin publishes an event | The data of the plugin |

A change of the position alone sends no event. While `player.state` is
`playing`, a GUI moves its clock from the last `player` event at `player.speed`.

A `job` event larger than 64 KiB has no `result` and no `error`, and
`truncated` is `true`. Read the job with `job.get`.

A connection holds one subscription with at most 32 topics. To add topics,
call `events.subscribe` again. A topic that is not in this table fails with
`invalid_params`. When a client reads its events too slowly, the
server sends `events.overflow` with `{"resubscribe":true}` and ends the
subscription. Subscribe again to get the retained state. The subscription
also ends when the client closes its write side.

An idle connection closes after 60 seconds. A connection with a call in flight
or a subscription stays open.

## CLI Client

`cliamp remote` sends raw protocol calls:

| Command | Description |
| --- | --- |
| `cliamp remote call <method> [key=value ...]` | Calls a method and prints its result as JSON |
| `cliamp remote state` | Prints the state as JSON |
| `cliamp remote capabilities` | Prints the result of `capabilities` |
| `cliamp remote methods [prefix]` | Lists the methods and their parameters |
| `cliamp remote job <job-id>` | Prints a job |
| `cliamp remote jobs` | Lists the jobs, the newest first |
| `cliamp remote wait <job-id>` | Waits up to 30 seconds until a job ends and prints it. `--timeout` sets another limit, up to `10m`. |
| `cliamp remote cancel <job-id>` | Cancels a job |
| `cliamp remote events [topic ...]` | Prints events as NDJSON. The default topic is `state`. |

`remote call` takes the parameters in one of these forms:

```sh
cliamp remote call player.volume db=-6
cliamp remote call queue.add --params '{"paths":["/music/a.flac"],"play":true}'
cliamp remote call playlist.replace --params-file order.json
printf '{"query":"lofi","provider":"spotify"}' | cliamp remote call provider.search --params-stdin
```

A `key=value` value that is valid JSON keeps its type, so `db=-6` sends a
number and `play=true` sends a boolean. Any other value is a string. Use
`--params-file` or `--params-stdin` for parameters that must not show in the
process list.

`--async` starts the call as a job and prints the job. `--timeout` sets the
time limit of the call. The default is 10 seconds, or 5 minutes for a `long`
method. When the limit passes, the command stops the wait and exits with
code 1. An async job continues, so check it with `cliamp remote job`.

On success, `remote call` prints the result on stdout and exits with 0. When
the call fails, it prints the error object as JSON on stderr and exits with 1.
A usage error exits with 2. When cliamp does not run, the command exits
with 3.

## Spectrum Stream

`cliamp visstream` prints one NDJSON frame of visualizer bands for each tick,
30 times each second by default. Use `--fps` to set a rate from 1 to 60. It
reads `spectrum.get`, for status bars and external visualizers.

## Screens

The `screen` field of the state names the screen or overlay that owns the
keyboard now. Use it to show the keys of the focused app.

| `screen.id` | Screen |
| --- | --- |
| `playlist` | The playlist, which is the main screen |
| `provider`, `provider_filter`, `source` | The provider pane, its filter and the source selector |
| `equalizer`, `volume`, `shuffle`, `repeat`, `speed` | The focused control of the main screen |
| `file_browser`, `file_browser_filter` | The file browser and its filter |
| `nav_browser`, `nav_browser_filter` | The provider browser and its filter |
| `playlist_manager`, `playlist_manager_input`, `playlist_manager_dirs` | The playlist manager, its text field and its folders |
| `playlist_picker`, `playlist_picker_input` | The save-to-playlist picker and its text field |
| `queue`, `playlist_filter`, `online_search`, `provider_search` | The queue, the playlist filter and the two search screens |
| `jump`, `load_url`, `auth_code` | The jump, URL and sign-in text fields |
| `lyrics`, `track_info`, `audio_device` | The lyrics, track details and audio device screens |
| `theme_picker`, `theme_picker_filter`, `visualizer_picker`, `visualizer_picker_filter` | The theme and visualizer pickers and their filters |
| `subscriptions`, `subscriptions_filter` | The podcast subscriptions and their filter |
| `full_visualizer` | The full-screen visualizer |
| `plugin_screen`, `plugin_selector` | A screen or a selector that a Wasm plugin opens. The label is fixed text and never the title that the plugin sets |
| `keymap`, `keymap_filter` | The keymap overlay and its filter |

The `state` event fires when the screen changes. While the keymap overlay is
open, `screen` is `keymap`. While a plugin screen or selector is open, it owns
every key except `Ctrl+C`, which quits cliamp.

`keymap.get` returns the rows that the `Ctrl+K` keymap overlay lists for the
screen under it, in the same order. It leaves out commands that are disabled
now. At a confirmation prompt, it returns only the answers of the prompt, also
while the overlay is open. While a plugin screen or selector is open, it returns
only the keys of that screen. Each row has these fields:

| Field | Description |
| --- | --- |
| `keys` | The key names that a client can send, such as `space` and `ctrl+k` |
| `label` | The keys as the interface shows them, such as `Space` |
| `action` | What the keys do |
| `section` | `current` for the commands of the screen, `main` for the player and library commands, or `plugins` for the key bindings of Wasm plugins |

A `main` row lists a player or library command. Some of them work on every
screen, such as `Ctrl+Z`. Others work only on the playlist, such as `w` for
the save to a playlist. On another screen, the overlay lists those rows but
does not run them, and a client must not send their keys there.

```json
{
  "screen": {"id":"file_browser","label":"Files"},
  "items": [
    {"keys":["esc","q"],"label":"Esc","action":"Back","section":"current"},
    {"keys":["enter"],"label":"Enter","action":"Open","section":"current"},
    {"keys":["ctrl+z"],"label":"Ctrl+Z","action":"Undo last edit","section":"main"}
  ]
}
```

Run `cliamp keymap` for the same list as text, or `cliamp keymap --json`.
Plugins cannot call `keymap.get`.

## Headless Mode

```sh
cliamp --daemon --auto-play --playlist Lofi
```

Headless mode runs the same player with no screen and serves the same
protocol. It has no theme, no visualizer, no screen and no keys. So `theme.list`,
`theme.set`, `visualizer.list`, `visualizer.set`, `visualizer.next` and
`keymap.get` fail with `unavailable`, and `capabilities` leaves them out of
`methods`. The state has no `screen` field.
`capabilities` returns `"mode":"headless"`. See [Headless mode](headless.md).
