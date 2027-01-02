# WebAssembly plugins

Install one `.wasm` file to add a provider, visualizer, command or playback hook. One module can combine these features.
The player embeds wazero. Only plugin authors need a compiler.

To write a plugin, follow [Make a plugin](plugin-development.md). This page is the reference for users and authors.

## Configure an installed plugin

You install plugins at your own risk. Review the source and permissions before you approve a plugin.

```sh
cliamp plugins install cliamp/provider-lyrion
cliamp setup
```

1. Select **Lyrion** under **Provider Plugins**. For a hook or visualizer, use **Installed Plugins**.
2. Press `Enter` to open the form. Press `/` in the menu to find a plugin by name or ID.
3. Use `Tab` to move between fields. Use `Left` and `Right` to cycle choices.
4. Press `Ctrl+S` to save. A required field has an asterisk. A blank saved secret keeps its current value.
5. For a provider, press `p` to open it or `d` to make it the startup source.

Run `cliamp setup plugins` to jump to the first plugin. Run `cliamp setup lyrion` to open its form directly.
If another setup target has the same name, use `cliamp setup plugins.lyrion`.
Use `x` in the menu to disable or enable a plugin. An entry in `[plugins] disabled` takes precedence over the local switch.

**Startup & Folders** lists configured providers and their separate views. **Appearance & Theme** lists enabled visualizers. Plugin previews run in the player.
The wizard reads the approved file without executing plugin code. For an unapproved file, it shows the installed ID and the trust command.
An older plugin without setup hints still gets a form for its declared fields. If there are no fields, the wizard shows how to use it.

## Quick start

Create a Go plugin with Go 1.26:

```sh
cliamp plugins new --lang go hello
cliamp plugins build hello
cliamp plugins check hello/hello.wasm
cliamp plugins install hello/hello.wasm
```

For Rust, use these commands instead:

```sh
rustup target add wasm32-unknown-unknown
cliamp plugins new --lang rust hello
cliamp plugins build hello
cliamp plugins install hello/hello.wasm
```

Start cliamp. In another terminal, run `cliamp plugins call hello ping`. Both templates return `pong`.
[Make a plugin](plugin-development.md) continues from here with a hook, a visualizer, a provider and the release steps.

## Plugin commands

```sh
cliamp plugins list
cliamp plugins install ./hello.wasm
cliamp plugins install user/cliamp-plugin-hello@v1
cliamp plugins install gitlab:user/cliamp-plugin-hello
cliamp plugins install codeberg:user/cliamp-plugin-hello
cliamp plugins install https://example.org/hello.wasm
cliamp plugins trust hello
cliamp plugins setup hello
cliamp plugins test hello/hello.wasm
cliamp plugins dev hello
cliamp plugins reload hello
cliamp plugins update --check
cliamp plugins update hello
cliamp plugins update --all
cliamp plugins info hello
cliamp plugins permissions hello
cliamp plugins disable hello
cliamp plugins enable hello
cliamp plugins commands
cliamp plugins call hello ping
cliamp plugins logs hello
cliamp plugins remove hello
```

`install`, `trust` and `remove` take 1 or more arguments, for example `cliamp plugins install cliamp/provider-lyrion cliamp/provider-qobuz`. They handle each argument, also after a failure.
`check` takes a file or the ID of an installed plugin, for example `cliamp plugins check hello`.

Install one source per ID. A repository supplies `<id>.wasm` in its root. The repository name can start with `cliamp-plugin-`. The web address of a repository on GitHub, GitLab or Codeberg also works. A GitLab source can name a subgroup, for example `gitlab:group/subgroup/cliamp-plugin-hello`.
`cliamp plugins list` shows the switch of each plugin in the column `ENABLED`. `disable` and `enable` take effect at the next start of cliamp. The switch stays after a removal, so a new install of a disabled plugin is also disabled. The install then prints the step that enables it.
The installer records the source for updates. An update with the same file reports that the plugin is up to date and asks nothing. A manual copy needs `trust` and manual updates, and `cliamp plugins update --all` skips it.
cliamp does not look for plugin updates on its own. `cliamp plugins update --check` compares each plugin with its source and names the new versions. It installs nothing. When a plugin is up to date but not trusted, it names the command to approve it. Add an ID to check one plugin.

In a terminal, `cliamp plugins setup subsonic` opens the same wizard. With piped input it reads one line per field in manifest order. Blank lines keep saved values. When a line is missing, it saves nothing.
A secret field requires `credentials` and uses the credential store. The wizard never loads a stored secret into the editor. `Ctrl+T` reveals only new input.
`cliamp plugins test hello/hello.wasm` starts an isolated diagnostic host. It exercises lifecycle hooks, `ping`, `test` and a visualizer frame when available.
The diagnostic host keeps the files and the stored values in memory, and it accepts timers and messages. It refuses calls such as `http.get`. When a callback returns that error, the command prints `skipped` for this callback and goes on.
For a Rust project, run `cargo test --manifest-path hello/Cargo.toml` to test guest logic locally. Native tests receive an error for host calls. Use the Wasm diagnostic host to test the callbacks.
`cliamp plugins dev hello` watches source changes and repeats the build and diagnostic test. It does not approve code.
A Rust build keeps the compiled crates of the project, so the next build compiles only the changed crates. They are in `~/.cache/cliamp/plugin-build/<directory>-<hash>` on Linux, `~/Library/Caches/cliamp/plugin-build` on macOS and `%LocalAppData%\cliamp\plugin-build` on Windows. The template needs about 18 MB. You can delete the directory at any time.
After an update or fresh approval, use `cliamp plugins reload hello` to replace the code in the running player. Omit the ID to reload all active plugins. A provider reads its code at its first use, so it needs no reload before that.
Restart cliamp for new plugins, changes to registrations, or new configuration. If verification fails, the old instance continues to run.

cliamp reads `~/.config/cliamp/plugins/<id>.wasm` at startup. The ID must match the file stem. Use 1 to 63 lowercase ASCII letters, digits, underscores or hyphens. Start with a letter or digit.
The trust prompt shows the source or ID, the version, SHA-256 and permissions. It marks each permission that is new since your last approval. `--yes` accepts them without a prompt. With piped input, each prompt reads one line.
When a download uses plain `http://`, also in a redirect, the command shows a warning before the question. Another person on the network can change such a file.
The player checks both bytes and permissions against `plugins/.trust.json`. A changed file needs fresh approval. Removal revokes approval. A cliamp that runs keeps the removed plugin until you restart it.
Removal keeps the saved passwords and tokens, the data and the `[plugins.<id>]` section. A later plugin with the same ID can read them. `cliamp plugins remove` prints where they are, so you can delete them.
If the trust file cannot load, replace it with a valid backup or delete it and approve each plugin again.

## Migration from Lua

For all the changes of cliamp 3, see [Upgrade from cliamp 2.5 to 3.0](upgrading-to-v3.md).

ABI 1 replaces Lua. The player ignores `.lua` files and `init.lua` directories. Install a Wasm release from the plugin author.
A port with the original plugin ID keeps its config and JSON store. Old approvals do not approve new files.

To port your own plugin, see [Port a Lua plugin](plugin-development.md#port-a-lua-plugin).
To build the bundled Rust visualizer, run `cliamp plugins build plugins/spectrum` from the repository root.

## Music visualizers

For a terminal version of Music's [Skull](https://github.com/cliamp/cliamp-plugin-skull), install the standalone cliamp plugin:

```sh
cliamp plugins install cliamp/cliamp-plugin-skull
cliamp --visualizer Skull
```

Press `V` for full screen. Press `f` to hide the controls. Run `cliamp setup skull` to choose a color or turn off the code rain.

Use an existing import-free Music visualizer for ABI 1 directly:

```sh
cliamp plugins test ../Music/plugins/aurora/aurora.wasm
cliamp plugins install ../Music/plugins/aurora/aurora.wasm
cliamp --visualizer aurora
```

The file stem supplies the name and ID. The adapter translates 64 bands, peaks, beat, track information and timing into the Music input block.
The terminal draws the field with ANSI palette colors. cliamp owns the layout. The adapter does not supply cover tones or place Music screen elements.

## Manifest and configuration

For a complete starter project, use the [cliamp-make-plugin skill](../.agents/skills/cliamp-make-plugin/SKILL.md). It includes a Go provider, a Go event hook and a Rust visualizer.

`cliamp plugins build` compiles the project and attaches `plugin.json` as a custom section named `cliamp`.
For another compiler, run `cliamp plugins package module.wasm plugin.json`.
The host validates the manifest, exports and imports without executing the guest.

```json
{
  "abi": 1, "id": "hello", "name": "Hello", "version": "1.0.0",
  "description": "Report the current song",
  "permissions": ["keymap", "http"],
  "events": ["track.change"], "commands": ["ping"],
  "keys": {"alt+h": "Show song"},
  "fields": [{"key": "url", "label": "Webhook URL"}]
}
```

`config` returns string values for this ID. Use `[plugins.<id>]` for the values:

```toml
[plugins]
disabled = ["example"]
allowed_private_addresses = ["127.0.0.1:4533"]
allowed_binaries = "ffprobe"
allowed_ipc = ["ipc:$XDG_RUNTIME_DIR/app.sock"]

[plugins.hello]
enabled = true
url = "https://example.org/hook"
```

The global disabled list takes precedence. Only an exact IP and port allows a private HTTP or WebSocket destination.
A plugin connects directly and does not use the [proxy variables](configuration.md#proxy).

### Guide users through setup

Declare fields in `plugin.json` in the order in which people should fill them in. Each field has a `key`, `label` and optional `secret` flag.
Put optional `setup.json` next to `plugin.json`. For the webhook URL above, use:

```json
{
  "intro": "Choose where to send the current track.",
  "needs": ["An endpoint that accepts JSON"],
  "next": "Play a track and check the receiver.",
  "fields": {
    "url": {"required": true, "help": "Use the full HTTPS address."}
  }
}
```

`cliamp plugins build` and `cliamp plugins package` embed this file in the optional `cliamp.setup` section. Distribute only the resulting `.wasm` file.
`cliamp plugins check hello/hello.wasm` shows the embedded setup guide. An edit to setup metadata changes the file hash and requires a new approval.

| Option | Meaning |
|---|---|
| `intro`, `needs`, `next` | Short form introduction, list of prerequisites and a next step after save |
| `shortcut` | One uppercase letter for the setup menu. Existing shortcuts take precedence. |
| `fields.<key>.help` | Help for the focused input. The key must exist in `plugin.json`. |
| `required`, `required_unless` | Require a value, or require it only when the named alternative field is empty. |
| `choices`, `default` | String choices and a default value. Secrets support neither. |
| `min`, `max` | Inclusive integer limits. A field with a limit accepts only whole numbers. |

Read plain values with `config`. Read a secret with `credentials.get` and its field key. Apply defaults in the plugin too, because a user can skip setup.

## Events and commands

The SDK receives a method and JSON parameters. Return a result or an error. In Go set `cliamp.Handle` in `init`. In Rust use `plugin!(handle)`.
The host sends these event methods only to subscribers:

| Method | Parameters |
|---|---|
| `app.start`, `app.quit` | Empty object after setup or before shutdown |
| `track.change` | Track after a successful start, including gapless transitions |
| `track.scrobble` | Track plus `played_secs` when a track ends or you leave it, after at least half of it played. A part that a seek skips did not play |
| `playback.state` | Status, track, position and stream title on change and once per second during playback |
| `playback.stop` | Empty object on an explicit stop |
| `queue.end` | Last track that started when playback runs out of tracks. Playback can start again after this event, for example when the next tracks of a radio station arrive |
| `queue.change` | `count`, `index`, `queued` after each change of the queue: its tracks, their order or details, the current track, the play-next tracks, shuffle or repeat |
| `player.volume` | `db` |
| `player.seek` | `position`, `duration` in seconds |
| `player.eq` | `bands`, `preset` |
| `player.mode` | `shuffle`, `repeat` |
| `theme.change` | The new theme with the keys of `theme.get` |

The `theme.change` event goes out once when the active theme changes, for example when the user picks a theme in the theme picker or an IPC client calls `theme.set`. The theme picker preview and a cancel send no event. Start and a pick of the active theme send none. The event data has the same keys as `theme.get`.
Track events carry `title`, `artist`, `album`, `genre`, `year`, `path`, `duration`, `stream` and `album_art_url`. The `path` is a file path, a URL or a provider URI such as `navidrome:track:4f1c`.
Track events, `track.get`, `queue.list` and [extensions](#standalone-extensions) never get the login of a Navidrome, Jellyfin, Emby or Plex server. An old playlist can hold a stream URL with a login. cliamp removes the login from its `path`, so the URL does not play when a plugin adds it to the queue again. cliamp leaves out a cover URL that needs a login. The results of `ipc.<method>` and `library.<method>` keep the complete `path`, because a plugin can write these tracks back.
`command.ping` receives the argument array from `cliamp plugins call hello ping`. The CLI prints the result.
`key` receives `{"key":"alt+h"}`. Use lowercase Bubbletea names. cliamp reserves core keys. Descriptions appear in `Ctrl+K`.
For example: `"alt+h"`, `"ctrl+n"` and `"shift+f1"`.
It also reserves the text-editor keys `Ctrl+A`, `Ctrl+E`, `Ctrl+W`, `Ctrl+U`, `Home`, `End`, `Delete` and `Backspace`.
The cursor aliases include `Ctrl+N`, which is available to plugins.

## Host calls

Pass an object with the listed keys. Pass `{}` when a method needs no input.
The host queues player controls in order. Read the next event for the new state. Queue indices start at zero.

| Method | Input or result | Permission |
|---|---|---|
| `player.get` | `status`, `position`, `duration`, `volume`, `speed`, `mono`, `shuffle`, `repeat`, `eq_bands`, `stream_title` | None |
| `track.get` | Track plus `track_number`, `disc_number` and `live`. `disc_number` is 0 on the first disc | None |
| `theme.get` | Current theme with the keys `Name`, `BG`, `Accent`, `BrightFG`, `FG`, `Green`, `Yellow` and `Red`. The color values are hex strings. The default terminal theme has the name `Default - Terminal colors` and empty colors | None |
| `audio.get` | Visible visualizer snapshot with `bands`, `peaks`, `stereo`, `loudness`, `beat` and `delta`. Returns `null` before the first analysis. While Spotify Soloist plays without PCM capture, the values come from a random signal, not from the audio | None |
| `queue.get`, `queue.list` | `count`, `index`, `has_next` or an array of tracks with `track_number`, `disc_number`, `live`, `index` and `queued` | None |
| `player.next`, `player.prev`, `player.stop`, `player.play_pause`, `player.toggle_mono` | No input | `control` |
| `player.set_volume`, `player.seek`, `player.set_speed` | `db`, `seconds` or `ratio` respectively | `control` |
| `player.set_eq_preset`, `player.set_eq_band` | `name` and optional 10 `bands`, or `band` from 1 to 10 and `db` | `control` |
| `player.set_stream_title` | `title` for streams without inline metadata | `control` |
| `player.set_stream_format` | `codec`, `sample_rate` in Hz, `bit_depth` and `bitrate` in kbps: the format that the source really plays, for a stream that cliamp does not decode itself. Zero fields are unknown; `{}` clears it. Track start and stop clear it too | `control` |
| `queue.add`, `queue.jump`, `queue.remove`, `queue.move` | `path` or `track` for add. A `track` has the keys of a `queue.list` row, and `queue.add` ignores `index` and `queued`. Otherwise `index`, plus `to` for move. A move puts the track at `to`, and the tracks between move by one place | `control` |
| `ipc.<method>` | A [protocol method](remote-control.md#methods) of `player.*`, `queue.*` except `queue.load`, `playnext.*`, `track.favorite`, `track.rate`, `eq.*`, `device.*`, `theme.*`, `visualizer.*` or `sleep.set`, such as `ipc.queue.shuffle` | `control` |
| `ipc.connect` | `path`. Returns `id` and cliamp's `pid` | `ipc:<pattern>` |
| `ipc.read` | `id`, optional `max_bytes` and `timeout_ms`. Returns base64 `data` and `eof` | `ipc:<pattern>` |
| `ipc.write` | `id`, base64 `data`, optional `timeout_ms` | `ipc:<pattern>` |
| `ipc.close` | `id` | `ipc:<pattern>` |
| `library.<method>` | A protocol method of `provider.*`, `playlist.*`, `queue.load`, `lyrics.get` or `history.*`, such as `library.provider.search` | `library` |
| `config`, `time` | Plugin config or Unix milliseconds | None |
| `browser.open` | `url` for HTTP or HTTPS sign-in in interactive mode | `browser` |
| `http.get`, `http.request` with GET and `browser_cookies:true` | HTTPS GET using host-held browser cookies; optional `headers`, `binary` and `reload`. Same text/base64 reply conventions | `http` |
| `log`, `ui.message` | `level` and `message` for logs, `text` and optional `seconds` for status | None |
| `publish` | `topic`, `payload`, optional `retain`. The broker adds `plugin.<id>.` | None |
| `keymap.bind`, `keymap.unbind` | `key`, optional `description` | `keymap` |
| `timer.after`, `timer.every`, `timer.cancel` | String `id` and `seconds` except for cancel. `timer` receives `id` | None |
| `sleep` | `seconds`, at most 10 and subject to the callback deadline | None |
| `crypto.md5`, `crypto.sha256`, `crypto.hmac_sha256` | `data` and `key` for HMAC. Returns hex | None |
| `ui.select` | `title`, `options`, optional `cursor` from 1 and `token`. `ui.selected` returns `token` and zero-based `index` or -1 | `ui` |
| `ui.screen`, `ui.form`, `ui.confirm` | Open a full screen with text, a filterable table, inputs, progress and actions | `ui` |
| `vis.list`, `vis.set` | List names or select `name` | `ui` for set |
| `layout.add`, `remove`, `list`, `set_weight`, `set_vis`, `set_builtin` | Use the `layout.` prefix. Supply `region`, `weight`, `position`, `vis` or `enabled` as applicable | `layout` |
| `image.show`, `image.blocks`, `image.block`, `image.clear` | `source`, `cols`, `rows` for an image or `id` for a placement | `image` |

`image.show` needs a terminal with the [Kitty graphics protocol](https://sw.kovidgoyal.net/kitty/graphics-protocol/) and its Unicode placeholders, such as kitty or Ghostty. In tmux, screen and the Linux console it returns an error. Other terminals without the protocol show no image, and the plugin gets no error. `image.blocks` returns the image as colored text for each terminal.
See [host service arguments and limits](../internal/pluginservice/api.md) for `fs`, `http`, `websocket`, `ipc`, `notify`, `exec`, `store` and `credentials`.
`notify` runs `notify-send`. macOS and Windows do not supply this program, so the call returns an error there.
Each service needs its matching permission except `store`. The `fs` permission can read local files. The `exec` permission runs allowed external programs with your user privileges.
Protocol calls through `ipc.<method>` or `library.<method>` take the params object of the method and return its result. The host checks the params as the socket does. A refused call returns the protocol error, such as `invalid_params` or `conflict`. A plugin cannot call its own provider this way, because its worker waits for the call. Call the function in the guest instead. Plugins cannot call `state.get`, `spectrum.get`, `track.save`, `app.quit`, the `plugin.*` methods or the methods of the server. See [remote control](remote-control.md#methods) for the parameters and the results of each method.
`queue.add` returns before cliamp reads the `path`. When the path gives no track, `plugins.log` holds the reason. To wait for the result, call `ipc.queue.add`.

### Browser-session HTTP

Set `browser_cookies:true` on `http.get`, or on `http.request` with `method:"GET"`, to send an HTTPS GET using the browser configured in `[plugins.<id>] cookies_from`. This works for any plugin ID and uses only the existing `http` permission; there is no separate permission or origin allowlist. The browser does not perform the request: the host imports its cookies and uses its HTTP client.

For example, pass `{"method":"GET","url":"https://api.example.org/items?cursor=next","browser_cookies":true,"binary":true,"headers":{"Accept":"application/json"},"reload":false}`. The provider owns paths, queries and response parsing. Browser-cookie mode rejects non-GET methods, `body` and `json`, URL credentials and fragments. Browser selection and credentials cannot be supplied as arguments. The usual resolved-address guard still applies, redirects are never followed, and caller-supplied `Cookie`, `Cookie2`, `Authorization`, `Proxy-Authorization` and `Host` headers are rejected, ignoring case.

The reply keeps the existing HTTP conventions: integer `status`, text `body` by default (base64 with `binary:true`), and a `headers` object whose values are arrays of strings. The host strips `Set-Cookie`, `Set-Cookie2` and `Cookie`; other headers, including `Retry-After`, remain. Normal HTTP time and body limits apply, including browser export time. Errors omit URLs and private transport or export diagnostics while retaining cancellation, timeout and oversized-body categories.

The host loads a separate cookie session for each plugin and normalized HTTPS origin. Origins are cache keys, not authorization grants. Consecutive requests reuse the session, including response-cookie updates; `reload:true` re-exports cookies. An empty or expired session, a canceled or failed request, or a non-2xx status clears the affected cache. Ending or releasing the guest clears all its browser sessions. The host does not serialize its cookie jar into replies. Origins control response bodies and unfiltered headers and may echo cookie values. When `browser_cookies` is absent or false, ordinary `http.get`, `http.post` and `http.request` behaviour is unchanged; browser cookies never populate their client.

### Local IPC

A plugin opens a local socket with `ipc.connect`. The call needs 2 checks. The manifest must hold an approved `ipc:<pattern>` permission, and the `allowed_ipc` list of `[plugins]` in `config.toml` must match the path. cliamp reads `allowed_ipc` at start. Restart cliamp after you change it.

```toml
[plugins]
allowed_ipc = ["$XDG_RUNTIME_DIR/discord-ipc-*"]
```

A pattern names a path under `$XDG_RUNTIME_DIR`, `$TMPDIR`, `$TMP`, `$TEMP` or `/tmp`. On Windows it can also name a path under `\\.\pipe\`. Only the last segment can hold `*`. A bare name such as `discord-ipc-*` has no root. On Unix, it matches a direct child of any of those roots. On Windows, it matches a pipe directly under `\\.\pipe\`, and the match ignores ASCII case. cliamp ignores a quoted `allowed_ipc` item that has a comma. If no other item remains, `ipc.connect` fails with `ipc allowlist required`.

The host resolves symlinks before it checks a path. It refuses a resolved path outside the allowed roots. The manifest permission and the `allowed_ipc` list must both match the resolved path. On Unix, the host checks the allowed root and each directory between the root and the endpoint. It refuses such a directory when its owner is neither the current user nor root. It also refuses such a directory when the group or other users can write it and it has no sticky bit. `/tmp` has the sticky bit. It refuses TCP. It refuses the socket and the files of cliamp. It also refuses an endpoint that the current user does not own.

Each plugin opens up to 8 connections. A connect waits at most 5 s. A read or a write moves up to 1 MiB, and a timeout is at most 5000 ms. `ipc.read` reads 4096 bytes and waits 100 ms by default. It returns base64 `data` and `eof`. After `eof` is true, the connection keeps its slot until the plugin calls `ipc.close`.

The host closes the connections of a plugin when a callback passes its deadline, on `cliamp plugins reload` and when cliamp quits.

Warning: if you add a socket such as a D-Bus session bus or an SSH agent, the plugin gets the rights of your user. Add only the sockets that the plugin needs.

### Interactive screens

Pass a screen description to `ui.screen`. For example:

```json
{"title":"Choose a track","token":"pick","columns":["Title","Artist"],"rows":[["First","Band"],["Second","Band"]],"actions":["Play","Queue"]}
```

Use `fields` for form inputs. Each input takes `key`, `label`, optional `value` and optional `secret`. Use `progress` from 0 to 1.
Press `Tab` to change focus. Type to filter rows. Use the arrow keys to select a row and action.
`Enter` sends `ui.result` with `token`, `action`, original row `index` and field `values`. `Esc` cancels with an empty action and no values.
`ui.confirm` supplies `Cancel` and `Confirm`. Headless mode rejects interactive requests.

The host cuts a text of `ui.message`, `ui.select` or a screen after 4 KiB, and the `text` of a screen after 64 KiB. A screen with a field `value` longer than 64 KiB returns an error. cliamp shows these texts without colors, and it keeps the line breaks only in the `text` of a screen.

## Standalone extensions

An extension adds a service without a provider pane. Combine names in the manifest, for example `"extensions":["lyrics","metadata"]`.

| Extension | Contract |
|---|---|
| `lyrics` | `lyrics` receives a `playlist.Track`. Return LRC or plain text. Return an empty string for no match. |
| `metadata` | `metadata` receives the track at playback start. Return `title`, `artist`, `album`, `genre`, `year` or `track_number` for display. The player, the terminal title, the media controls and `cliamp status` show them. The playlist, the history, the favorites, the scrobbles and the lyrics lookup keep the original values. |
| `artwork` | `artwork` receives the track at playback start. Return a cover URL. |
| `resolver` | Handle `provider.resolve` for `plugin://<id>/<track>`. Declare `provider` permission. A module with a provider should use its `resolve` feature instead. |
| `playlist` | `playlist.export` receives `args` and queue `tracks`. Return text. With `control`, `playlist.import` receives `args` and returns tracks to append, with the same keys as the `track` of `queue.add`. |

For a playlist plugin named `formats`, run `cliamp plugins call formats export` or `cliamp plugins call formats import songs.txt`.

## Providers

See the [standalone providers](providers.md) for installation and migration. For `cliamp/provider-<id>`, the installer fetches `<id>.wasm` from the repository root.

Optional `provider` manifest fields:

- `views` adds IDs and names to the provider pane. Each request includes its `view` ID.
- `album_sort` and `genre_sort` list `{id,name}` options. `labels` supplies the artist and album labels.
- `legacy_prefix` handles a previous provider URI such as `lyrion://track/`. New entries use the stable plugin URI.
- Track results can include a `meta` map keyed by the provider ID prefix. They can also include `unplayable` and `restricted` flags. With the `artists` feature, set `<id>.artist_id` and optionally `<id>.artist_name` in `meta`, and `N` on the track opens that artist. cliamp then calls `artist_albums` with that `id`.
- A bad row does not stop the list. The host leaves out a value of a wrong type, a `duration` below 0 and a `rating` outside 0 to 5. A row without a valid `path` or `id` stays in the list as unavailable. `cliamp plugins logs <id>` names the first bad row. When no row can play, the request returns an error.

`window` enables `provider.window` with `id,offset,limit` and a `tracks,more` result. `chats` enables `dialogs`, `chats` and `set_chats` with `ids`. The pane shows the new filter after `set_chats` returns, and an error keeps the old filter. When `dialogs`, `chats` or `playlists` fails, the picker closes and shows the error.
`genre_search` and `genre_favorite` enable server search and a saved category toggle.

`catalog` allows `catalog.batch` to resolve a supported media URL or search with yt-dlp. 2 features work only for fixed plugin IDs:

- `catalog.playlists` returns the YouTube lists of the user. It works for the ID `ytmusic`, and other plugins get `host operation unavailable`.
- The setting `cookies_from` lets yt-dlp send the cookies of a browser. It works for the IDs `ytmusic`, `soundcloud`, `mixcloud` and `netease`, each for its own site. In other plugins it has no effect.

Those fixed-ID restrictions concern catalog/playback only. The [browser-cookie HTTP option](#browser-session-http) uses `cookies_from` for any plugin ID.

`browser.oauth` uses the `browser` permission to open an HTTPS authorization page and receive a code on a temporary loopback redirect.
`telegram` permits up to eight connections to Telegram production data centers on port 443. The guest implements MTProto.

The [Navidrome example](../plugins/navidrome) uses the ID `subsonic`. To try it, set the following values in `config.toml`:

```toml
[plugins.subsonic]
url = "https://music.example.org"
username = "listener"
password = "${MUSIC_PASSWORD}"
```

From the repository root:

```sh
cliamp plugins build plugins/navidrome
cliamp plugins install plugins/navidrome/subsonic.wasm
cliamp --provider subsonic
```

Declare `"permissions":["provider"]` and `"provider":{"features":["search","resolve"]}`. Add `http` for API requests.
The ID and display name must be distinct from built-in providers. `cliamp plugins check`, `install` and `trust` refuse a provider with a reserved ID or name. The same provider works in the TUI and through IPC in headless mode.

Implement `provider.playlists` to return an array of `{id,name,trackCount,section}`. Implement `provider.tracks` to receive `id` and return an array of tracks.
Return `path` for direct HTTP audio or `id` for a resolved track. A resolved track persists as `plugin://<id>/<escaped-track-id>`.
The player calls `provider.resolve` with `id` and `uri` at playback time. Return `url` and optional `buffered`, or an ordered `segments` array of HTTP URLs.
The provider permission lets the player fetch these audio sources. The player handles audio transport, buffering and decoding.

For a custom transport, return `{"stream":"opaque-handle","size":123456}` instead of a URL. Use a known byte count up to 16 GiB.
`provider.read` receives `stream`, `offset` and `limit` in bytes. Return a base64 string with 1 to `limit` bytes. Go encodes `[]byte` automatically.
`provider.close` receives the handle on completion or cancellation. The download worker reads the guest. FFmpeg decodes the file as the buffer fills.
For binary HTTP data, call `http.request` with `method`, `url`, `binary:true` and optional range headers.

Each optional feature enables the following methods with the `provider.` prefix:

| Feature | Methods and arguments |
|---|---|
| `search`, `related` | `search` with `query,limit` or `related` with `track,limit` |
| `artists`, `albums` | `artists`, `artist_albums` with `id`, `albums` with `sort,offset,limit`, `album_tracks` with `id` |
| `genres` | `genres`, `genre_tracks` with `id,sort` |
| `page` | `page` with `id,offset` returns `tracks,next`. Zero ends the list |
| `auth`, `refresh` | `authenticate`, `refresh`. Return the error `auth_required` to request sign-in |
| `artwork`, `lyrics` | `artwork` returns a cover URL. After an error or an empty answer, cliamp asks again in 10 seconds, then in 20, 40 and so on. `lyrics` returns plain text or LRC. Both receive `track` |
| `favorite`, `rating` | `favorite` with `track,favorite` or `rating` with `track,rating` |
| `report`, `progress` | `now_playing` with `track,position,seekable`, `scrobble` with `track,elapsed,duration,seekable`. `progress` adds `progress` with `track,position` |
| `position`, `resume` | `position` with `track` returns seconds. `resume` with `id,tracks` returns `index,position` |
| `write`, `create`, `delete` | `add` with `id,track`, `create` with `name` returns an ID, `delete` with `id`, `remove` with `id,index` |
| `rename`, `save` | `rename` with `id,name`, `save` with `id,tracks` |

cliamp sends `provider.scrobble` when a track ends or the listener leaves it, under the same rule as the event `track.scrobble`. For a provider with the `position` feature, a position past half of the track also counts, for example after a seek.
cliamp sends `provider.progress` every 15 seconds while a track plays. A provider with the `position` feature also gets it when the listener leaves a track and cliamp sends no `provider.scrobble`.

Track arguments from the provider bridge use the exported fields of `playlist.Track`. The original track ID is `ProviderMeta["plugin.track"]`.

For device authorization, return `auth_required` from `provider.playlists`. The TUI offers sign-in. Use `browser.open` in `provider.authenticate` to open the verification page.
For a typed code, add `code_prompt` to the `provider` object. cliamp collects the code before it calls `provider.authenticate` with `{"code":"..."}`.
Authentication has a five-minute deadline. While a sign-in without a code runs, the guest gets no other provider call. cliamp handles such a call as `auth_required`. A new sign-in cancels the one that runs.
Keep tokens in `credentials` and handle refresh and logout in the guest. `cliamp setup` shows a provider with the `auth` feature as `Not signed in` at first. The provider is ready when `credentials` holds a value that is not a setting field, or when the user sets `cookies_from`.

## ABI and limits

Export `memory`, `cliamp_alloc(i32) -> i32` and `cliamp_handle(i32) -> i64`. The host passes the byte count to both functions.
The guest retains the buffer and returns its address from `cliamp_alloc`. The host writes `{"method":"...","params":{}}` there.
Return the output pointer in the high 32 bits and length in the low 32 bits. Keep the output valid until the next call.
Return `{"result":...}` or `{"error":"..."}`. To call the host, import `cliamp.call(ptr,len) -> i32` and `cliamp.read(ptr,len) -> i32`.
The first returns the reply length. The second copies that many bytes into guest memory once. Use the same JSON envelopes in both directions.

For `"visualizer":true`, also export `cliamp_render(i32) -> i64`. The guest receives little-endian rows and columns as two `u32` values, a `u64` frame number and ten `f32` bands.
Set `"bands":64` or `"bands":128` in the manifest for a higher resolution spectrum. Both SDKs derive the count from the input size.
Return UTF-8 text or byte `0xff` and one cell per position in row order. Each cell holds a little-endian `u32` code point and two ANSI palette bytes for foreground and background.
Set bit 24 of the code point for the default foreground of the terminal, and bit 25 for the default background. The host then ignores that palette byte.
A theme with a background sets the default colors. Keep bits 26 to 31 at zero. cliamp 3.0.0 does not read these bits and draws `�` in the cell.
A text frame keeps SGR escapes, so `\x1b[39m` and `\x1b[49m` select the default colors there.
`vis.init` supplies `rows,cols`. `vis.destroy` runs on deselection. Render calls run off the UI thread. A busy plugin keeps its previous frame.

The player loads at most 64 modules. The normal limits are 8 MiB per file, 64 MiB of linear memory and 256 queued events. A provider larger than 8 MiB can use a 64 MiB file and 256 MiB of linear memory. Messages have an 8 MiB limit.
Events and keys run in order. A full queue drops new events. The output of a program has its own queue and no line is lost. While 4,096 lines wait for the plugin, the program waits too. The host allows 5 seconds per hook, 50 ms per frame and 5 minutes per command.
A provider request can run for 20 minutes, but it ends after 90 seconds without new data. Each `http`, `catalog` or `library` call that succeeds restarts the 90 seconds. A `telegram.read` or an `ipc.read` restarts them when it returns data.
The first call of a provider after a start of cliamp compiles the module. The limits start after the compile.
cliamp ends these requests earlier: `lyrics` after 10 seconds, and `search`, `genre_search`, `related` and the `album_tracks` of a search result after 30 seconds. An `add` or a `create` from the search results has 15 seconds. This time starts with the request, so it includes the compile and the wait for another request.
An HTTP request takes at most 5 seconds, and its response body has at most 1 MiB. With the `provider` permission, the limits are 30 seconds and 6 MB. A longer body returns an error. Load a long list in pages.
A skip, an edit of a search, a list that the user leaves or a client can cancel a provider request. The host keeps the instance when the guest returns within 10 seconds. A canceled command has 250 ms. The host ends a running `GET`, `catalog` call, `sleep` or `browser.oauth` with an error, and it refuses new HTTP requests. A running `POST` still finishes, so the guest can store a new token. `time.Sleep` in a Go guest uses no CPU time, but a cancel does not end it. For a wait that a cancel must end, call `sleep`.
The WASI runtime supplies no directories, terminal or environment. A timeout, a panic or a late return after a cancel closes the instance and its IPC, WebSocket and Telegram connections. The next event or command starts a fresh instance. A frame starts one at most once per second. A fresh instance gets `vis.init` before its first frame, also after a reload.
A plugin with a WebSocket then gets `websocket.close`, so connect again there. After `cliamp plugins reload`, it gets `app.start` instead.
A hook that computes until its limit 3 times in sequence stops until a reload. The host shows a message and writes a log line. The other hooks, the requests and the commands of the plugin go on. A hook that waits for a host call does not stop.
Read `plugins.log` in the config directory for errors and timeouts. Each message is 1 line of at most 4 KB, and a line break in it becomes a space. When the file is larger than 5 MB, cliamp moves its last 5 MB to `plugins.log.1` and keeps 1 old file.
