# Upgrading IPC Clients To Version 3

cliamp 3 serves version 3 of the remote control protocol and drops version 2.
A version 2 request fails with `invalid_version`. A version 2 name in a version
3 request fails with `unknown_method`, and the message names the method that
replaces it:

```json
{"version":3,"id":1,"method":"volume.adjust","params":{"value":3}}
{"version":3,"id":1,"ok":false,"error":{"code":"unknown_method","message":"unknown method \"volume.adjust\": cliamp 3 uses player.volume"}}
```

[Remote control](remote-control.md) describes the protocol. This page lists
what changed. For the other changes of cliamp 3, see
[Upgrade from cliamp 2.5 to 3.0](upgrading-to-v3.md).

## What Changed

- Each operation is a method. `operation.submit` and the `operation` field are
  gone. Send the name in `method` and the parameters in `params`.
- A call waits for its result. The response holds `result` or `error`. To get
  a job at once, as `operation.submit` did, set `"async":true`.
- A parameter has a name for its meaning. `value` is gone. `player.volume`
  takes `db` or `delta`, and `player.seek` takes `position`, `delta` or
  `percent`.
- A call with an unknown parameter fails with `invalid_params`. Version 2
  ignored it.
- The state has the groups `player`, `track`, `queue` and `settings`. A method
  that changes the runtime returns the new state in `result.state`.
- The event topics are `state`, `player`, `queue`, `settings` and `job`.
  `events.subscribe` replaces `subscribe`, and the topics go in `params`.
- `queue.move` moves the track at `from` to `to`, and the tracks between move
  by one place. Version 2 swapped the 2 tracks. The Wasm `queue.move` host
  call moves the track too.
- The repeat modes are `off`, `all` and `one` in lower case.
- `unknown_operation` is now `unknown_method`. The new codes `unsupported` and
  `failed` replace `internal_error` for a provider that cannot do an
  operation and for an external failure.
- A connection runs up to 32 calls at the same time. Match each response to
  its request by `id`.

## Method Map

| Version 2 | Version 3 |
| --- | --- |
| `state.get` | `state.get`. The result is the state itself. |
| `play`, `pause`, `toggle`, `stop`, `next`, `prev` | `player.play`, `player.pause`, `player.toggle`, `player.stop`, `player.next`, `player.prev` |
| `volume` with `value` | `player.volume` with `db` |
| `volume.adjust` with `value` | `player.volume` with `delta` |
| `seek` with `value` | `player.seek` with `delta` |
| `seek.absolute` with `value` | `player.seek` with `position` |
| `speed` with `value` | `player.speed` with `ratio` |
| `speed.adjust` with `value` | `player.speed` with `delta` |
| `mono` with `name` | `player.mono` with `enabled`. Leave it out to toggle. |
| `shuffle` with `name` | `queue.shuffle` with `enabled`. Leave it out to toggle. |
| `repeat` with `name` | `queue.repeat` with `mode`. Leave it out to cycle. |
| `eq` with `name` | `eq.set` with `preset` |
| `eq` with `band` and `value` | `eq.band` with `band` and `gain` |
| `device` with `name` `list` | `device.list` |
| `device` with a device `name` | `device.set` with `name` |
| `theme` | `theme.list`, or `theme.set` with `name` |
| `vis` | `visualizer.list`, `visualizer.next`, or `visualizer.set` with `name` |
| `load` with `playlist` | `queue.load` with `playlist` |
| `queue` with `path` | `queue.add` with `paths` |
| `url.load` with `path` and `"play": true` | `queue.add` with `paths` and `"play": true` |
| `url.load` without `play` or with `"play": false` | `queue.add` with `paths` and `"play_if_stopped": true` |
| `track.play` with `track` | `queue.add` with `tracks` and `play` |
| `track.queue` with `track` | `queue.add` with `tracks` and `next` |
| `queue.enqueue` with `index` | `playnext.add` with `index` |
| `queue.move` with `index` and `to` | `queue.move` with `from` and `to` |
| `playnext.move` with `index` and `to` | `playnext.move` with `from` and `to` |
| `queue.list`, `queue.play`, `queue.remove`, `queue.clear` | The same names |
| `playnext.list`, `playnext.remove`, `playnext.clear` | The same names |
| `provider.load` | `queue.load` with `provider`, `playlist` and `index` |
| `provider.load_album` | `queue.load` with `provider` and `album` |
| `playlist.create` with `playlist` | `playlist.create` with `name` |
| `playlist.rename` with `new_name` | `playlist.rename` with `name` |
| `playlist.add` with `track` | `playlist.add` with `tracks` |
| `playlist.add_many` | `playlist.add` |
| `playlist.bookmark` | `track.favorite` with `track` |
| `save` | `track.save` |
| `lyrics` | `lyrics.get` |
| `history` | `history.list` |
| `plugin.commands` | `plugin.list` |
| `plugin.call` with `name`, `sub` and `args` | `plugin.call` with `plugin`, `command` and `args` |
| `subscribe` with `topics` | `events.subscribe` with `params.topics` |
| `job.get`, `job.cancel` with `job_id` | The same names with `params.id`. The new `job.wait` waits for the end of a job. |
| `runtime.status`, `runtime.snapshot` | `state.get` |
| `runtime.library.search` | `provider.search` |
| The other `runtime.*` names | The method without the `runtime.` prefix, as this table maps it |

The other `provider.*` methods, `playlist.delete`, `playlist.remove`,
`playlist.replace`, `history.clear` and `capabilities` keep their names and
their parameters.

## Result Map

Version 2 had a field for each kind of data and an `ok` field in each result.
Version 3 has one shape for lists: the entries are in `items`.

| Version 2 result | Version 3 result |
| --- | --- |
| `tracks`, `playlists`, `providers`, `artists`, `albums`, `history` and `devices` | `items` |
| `items` of the theme and visualizer lists, with names only | `items`, with `name` and `active` |
| `lyrics` | `lines`, with `synced` next to it |
| `output` of `save` | `path` of `track.save` |
| `total` | `total`. It is absent when the source does not know the length. `next_offset` is the offset of the next page. |
| `total` and `skipped:<n>` of `playlist.add_many` | `added` and `skipped` of `playlist.add` |
| `playlists` and `total` of `provider.catalog` | `added` counts the new playlists, and `total` counts all of them. Get the list from `provider.playlists`. |
| Provider `searchable`, `browse_artists`, `browse_albums` | Provider `search`, `artists`, `albums`. `favorites` and `writable` are new. |
| Playlist `duration_secs` | Playlist `duration` |

The fields of a track are in the state map below.

## State Map

`cliamp status --json` and `cliamp remote state` print the version 3 state.

| Version 2 snapshot | Version 3 state |
| --- | --- |
| `state` | `player.state` |
| `position`, `duration`, `seekable`, `stream_error` | `player.position`, `player.duration`, `player.seekable`, `player.stream_error` |
| `track` | `track` |
| `logical_track` | `queue.current` while `player.detached` is `true`. Otherwise `track`. |
| `playlist_revision` | `queue.revision` |
| `index`, `total`, `play_next_total` | `queue.index`, `queue.length`, `queue.play_next` |
| `shuffle`, `repeat` | `queue.shuffle`, `queue.repeat` |
| `playlist` | `queue.source` |
| `volume`, `speed`, `mono` | `settings.volume`, `settings.speed`, `settings.mono` |
| `eq_preset`, `eq_bands` | `settings.eq.preset`, `settings.eq.bands` |
| `visualizer`, `theme`, `device` | `settings.visualizer`, `settings.theme`, `settings.device` |
| Track `bookmark` | Track `favorite` |
| Track `queue_position` | Track `play_next` |
| Track `duration_secs` | Track `duration` |
| Track `realtime` | Track `live` |

A job has `method` in place of `operation`, and no `snapshot`. Read the state
from the result of a method that returns it.

## Topic Map

| Version 2 | Version 3 |
| --- | --- |
| `runtime.state` | `state` |
| `runtime.playback` | `player` |
| `runtime.playlist` | `queue` |
| `runtime.settings` | `settings` |
| `runtime.job` | `job` |
| `system.overflow` with `resync_required` | `events.overflow` with `resubscribe` |
| `plugin.<id>.<event>` | The same name |

A subscription to a version 2 topic fails with `invalid_params`, and the
message names the topic that replaces it.

## Wasm Plugins

The `ipc.<method>` and `library.<method>` host calls take the version 3
method names and parameters. Use the method map above. For example,
`ipc.shuffle` is now `ipc.queue.shuffle`, and `library.provider.load` is now
`library.queue.load`. A call with a version 2 name fails with
`unknown_method`, and the message names the method that replaces it.

The `control` permission covers the playback, queue and settings methods.
The `library` permission covers `provider.*`, `playlist.*`, `queue.load`,
`lyrics.get` and `history.*`. [Plugins](plugins.md) lists the methods of each
permission.

## CLI Changes

- `cliamp queue <path>` still adds the paths to the end of the queue, and
  `cliamp queue` alone lists the queue. The subcommands `list`, `add`, `play`,
  `remove`, `move`, `clear` and `reverse` edit the queue. Positions count
  from 1.
- `cliamp remote call` waits for the result, so `--wait` is gone. `--async`
  prints the job. The command prints the result on stdout, or the error as
  JSON on stderr.
- `cliamp remote call` takes `key=value` arguments, such as
  `cliamp remote call player.volume db=-6`.
- `cliamp volume up` and `cliamp volume down` step the volume. A script that
  called `volume.adjust` can use them.
- `cliamp seek --to 1:30` seeks to a time. A script that called
  `seek.absolute` can use it.
- The commands exit with 1 when the call fails, 2 for a usage error and 3 when
  cliamp does not run.
- `cliamp remote events` takes the topics of version 3. Without topics it
  prints `state`.
