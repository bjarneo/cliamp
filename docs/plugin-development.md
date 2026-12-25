# Make a plugin

Write a plugin in Go or Rust and ship it as one `.wasm` file. The same file runs on Linux, macOS and Windows.

cliamp loads WebAssembly plugins. It does not load Lua plugins. To move a Lua plugin to WebAssembly, see [Port a Lua plugin](#port-a-lua-plugin).

This guide starts with an empty directory and ends with a published plugin. The [plugin reference](plugins.md) lists every event, host call and limit.

## What a plugin can add

One plugin can combine the features in this table.

| Feature | What it does |
|---|---|
| Hook | Runs your code on a player event, such as `track.change` |
| Command | Answers `cliamp plugins call <id> <command>` |
| Shortcut | Runs your code when the user presses a key in the player |
| Visualizer | Draws each frame from the audio spectrum |
| Provider | Adds a music service to the provider pane |
| Extension | Supplies lyrics, artwork, metadata, a stream resolver or a playlist format |

These projects are complete examples:

- Hooks in Go: [auto-eq](../plugins/auto-eq), [now-playing](../plugins/now-playing), [status-messages](../plugins/status-messages) and [webhook](../plugins/webhook).
- Visualizers in Rust: [spectrum](../plugins/spectrum) and [cliamp-plugin-skull](https://github.com/cliamp/cliamp-plugin-skull).
- Providers in Go: the [Subsonic example](../plugins/navidrome) and the [12 providers of the cliamp organization](providers.md).

## Requirements

- cliamp. Run `cliamp plugins --help` to confirm that your build has the plugin commands.
- For a Go plugin, Go 1.26 or later.
- For a Rust plugin, Rust with the WebAssembly target. Run `rustup target add wasm32-unknown-unknown`.

The player contains the WebAssembly runtime. Your users do not need a compiler.

## Create the project

```sh
cliamp plugins new --lang go hello
```

The command creates the directory `hello` with these files:

| File | Purpose |
|---|---|
| `plugin.json` | The manifest. It names the ID, the version, the permissions, the events and the commands. |
| `main_wasip1.go` | Your code. |
| `sdk/plugin_wasip1.go` | The Go SDK. It exports the ABI functions and manages the memory. |
| `go.mod` | The Go module `example.org/guest`. |

For Rust, run `cliamp plugins new --lang rust hello`. The command creates `plugin.json`, `Cargo.toml`, `src/lib.rs` and the SDK crate in `sdk/`.

`hello` is the plugin ID. Use 1 to 63 lowercase ASCII letters, digits, underscores or hyphens. Start with a letter or a digit.
The ID names the `.wasm` file, the config section `[plugins.hello]`, the data store and the approval. Keep the same ID in every release.

## Build and install

1. Build the project. The command compiles the code and puts `plugin.json` into `hello/hello.wasm`.

   ```sh
   cliamp plugins build hello
   ```

2. Validate the file. The command prints the manifest and does not run the code.

   ```sh
   cliamp plugins check hello/hello.wasm
   ```

3. Run the diagnostic host. It calls `app.start`, `app.quit`, the commands `ping` and `test`, and one visualizer frame, when the plugin has them.

   ```sh
   cliamp plugins test hello/hello.wasm
   ```

   ```text
   host: log
   app.start: null in 657.179µs
   command.ping: "pong" in 96.875µs
   hello: initialized ABI 1
   ```

4. Install the file. The command shows the SHA-256 and the permissions, then asks for your approval.

   ```sh
   cliamp plugins install hello/hello.wasm
   ```

5. Start cliamp. In a second terminal, call the command. It prints `pong`.

   ```sh
   cliamp plugins call hello ping
   ```

## Handle an event

The host calls one handler function with a method name and JSON parameters. The method of an event is the event name, such as `track.change`. The method of a command is `command.<name>`.

This example shows a status message when a track starts. Replace the contents of `plugin.json`:

```json
{
  "abi": 1,
  "id": "hello",
  "name": "Hello",
  "version": "0.1.0",
  "description": "Show the title when a track starts.",
  "events": ["track.change"],
  "commands": ["ping", "test"],
  "fields": [{"key": "prefix", "label": "Message prefix"}]
}
```

The host sends only the events in `events`. It accepts only the commands in `commands`.

Replace the contents of `main_wasip1.go`:

```go
package main

import (
	"encoding/json"

	cliamp "example.org/guest/sdk"
)

func main() {}

func init() { cliamp.Handle = handle }

func handle(method string, params json.RawMessage) (any, error) {
	switch method {
	case "command.ping":
		return "pong", nil
	case "command.test":
		return message(json.RawMessage(`{"title":"Example"}`))
	case "track.change":
		text, err := message(params)
		if err != nil {
			return nil, err
		}
		return nil, cliamp.Call("ui.message", map[string]string{"text": text}, nil)
	}
	return nil, nil
}

// message returns the status text for a track.
func message(params json.RawMessage) (string, error) {
	var track struct{ Title string }
	if err := json.Unmarshal(params, &track); err != nil {
		return "", err
	}
	var cfg map[string]string
	if err := cliamp.Call("config", nil, &cfg); err != nil {
		return "", err
	}
	prefix := cfg["prefix"]
	if prefix == "" {
		prefix = "Now playing"
	}
	return prefix + ": " + track.Title, nil
}
```

`cliamp.Call` calls the host. `config` returns the settings of the plugin as strings. `ui.message` shows text in the status line of the player. These two calls need no permission.

In a Rust project, put this code in `src/lib.rs`:

```rust
use cliamp_plugin::{Reply, Value, call, json, plugin};

fn handle(method: &str, params: &Value) -> Reply {
    match method {
        "command.ping" => Ok(json!("pong")),
        "command.test" => message(&json!({"title": "Example"})),
        "track.change" => call("ui.message", json!({"text": message(params)?})),
        _ => Ok(Value::Null),
    }
}

// message returns the status text for a track.
fn message(track: &Value) -> Reply {
    let cfg = call("config", json!({}))?;
    let prefix = match cfg["prefix"].as_str() {
        Some(p) if !p.is_empty() => p,
        _ => "Now playing",
    };
    let title = track["title"].as_str().unwrap_or("");
    Ok(json!(format!("{prefix}: {title}")))
}

plugin!(handle);
```

Build and test again. The `test` command gives the handler a fixed track, so the diagnostic host can check the result:

```sh
cliamp plugins build hello
cliamp plugins test hello/hello.wasm
```

```text
command.ping: "pong" in 459.503µs
host: config
command.test: "Now playing: Example" in 343.395µs
hello: initialized ABI 1
```

See [Events and commands](plugins.md#events-and-commands) for each event and its parameters. See [Host calls](plugins.md#host-calls) for each method that `cliamp.Call` accepts.

### Add a shortcut

To run code on a key press, add the `keymap` permission and a `keys` object to `plugin.json`:

```json
"permissions": ["keymap"],
"keys": {"alt+h": "Show the track title"}
```

The host calls the handler with the method `key` and the parameters `{"key":"alt+h"}`. The description appears in the `Ctrl+K` keymap. cliamp reserves its own keys.

## Add settings

Each entry in `fields` is one input in `cliamp setup hello`. To add help text and a default value, create `setup.json` next to `plugin.json`:

```json
{
  "intro": "Choose the text that comes before the track title.",
  "next": "Play a track. The status line shows the message.",
  "fields": {
    "prefix": {"default": "Now playing", "help": "Text before the track title."}
  }
}
```

The build puts `setup.json` into the `.wasm` file. Ship only the `.wasm` file.

cliamp saves the values in `config.toml`:

```toml
[plugins.hello]
prefix = "Playing"
```

- Read a value with the `config` host call.
- Apply the default value in your code too. A user can start the plugin before setup.
- For a password or a token, add `"secret": true` to the field and the `credentials` permission to the manifest. Read the value with `credentials.get` and the field key.

See [Guide users through setup](plugins.md#guide-users-through-setup) for each option of `setup.json`.

## Request permissions

A plugin reads the playback state, its own config and its own data store without a permission. It can also write logs, show status messages and publish IPC events.
Declare each other capability in `permissions`. The user sees the list before the approval. Request only the permissions that the code uses.

| Permission | Allows |
|---|---|
| `control` | Change playback, the volume, the speed, the EQ and the queue |
| `keymap` | Bind keys in the player |
| `ui` | Open a picker, a screen, a form or a confirmation, and select a visualizer |
| `layout` | Add, remove and resize panes |
| `image` | Show images in the terminal. `image.show` needs a terminal with the Kitty graphics protocol, and `image.blocks` works in each terminal |
| `http` | Send HTTP requests, optionally using host-held browser cookies; see [browser-session HTTP](plugins.md#browser-session-http) |
| `websocket` | Open WebSocket connections |
| `fs` | Read local files and write files in the permitted directories |
| `exec` | Run `yt-dlp`, `ffmpeg` and the programs in `allowed_binaries` |
| `notify` | Send desktop notifications on Linux. The call runs `notify-send`, which macOS and Windows do not supply. Handle the error there |
| `credentials` | Save and read secrets in the credential store of the plugin |
| `library` | Call the `provider.*`, `playlist.*`, `queue.load`, `lyrics.get` and `history.*` methods of the protocol |
| `provider` | Register a music provider or a stream resolver |
| `browser` | Open a sign-in page in the browser |
| `catalog` | Resolve a media URL or search with yt-dlp. `catalog.playlists` and `cookies_from` work only for [fixed plugin IDs](plugins.md#providers) |
| `telegram` | Connect to the Telegram data centers |
| `ipc:<pattern>` | Connect to local sockets and named pipes matching the pattern and the user `allowed_ipc` list. See [local IPC](plugins.md#local-ipc) |

A release with a different permission list needs a new approval from each user.
See the [host service reference](../internal/pluginservice/api.md) for the arguments and the limits of `fs`, `http`, `websocket`, `ipc`, `notify`, `exec`, `store` and `credentials`.

## Draw a visualizer

This example uses Rust. In Go, set `cliamp.Render` in `init`.

1. Create the project.

   ```sh
   cliamp plugins new --lang rust meter
   ```

2. Replace the contents of `meter/plugin.json`:

   ```json
   {
     "abi": 1,
     "id": "meter",
     "name": "Meter",
     "version": "0.1.0",
     "description": "Draw a 64-band spectrum.",
     "visualizer": true,
     "bands": 64
   }
   ```

3. Replace the contents of `meter/src/lib.rs`:

   ```rust
   use cliamp_plugin::{Frame, Reply, Value, plugin};

   fn handle(_: &str, _: &Value) -> Reply {
       Ok(Value::Null)
   }

   fn draw(f: &Frame) -> Vec<u8> {
       let mut cells = Vec::with_capacity(1 + 6 * f.rows * f.cols);
       cells.push(0xff);
       for y in (0..f.rows).rev() {
           for x in 0..f.cols {
               let level = f.bands[x * f.bands.len() / f.cols];
               let lit = level * f.rows as f32 > y as f32;
               let ch = if lit { '█' } else { ' ' };
               cells.extend_from_slice(&(ch as u32).to_le_bytes());
               cells.extend_from_slice(&[45, 234]);
           }
       }
       cells
   }

   plugin!(handle, draw);
   ```

4. Build, test and install the plugin. Then select the visualizer by its name.

   ```sh
   cliamp plugins build meter
   cliamp plugins test meter/meter.wasm
   cliamp plugins install meter/meter.wasm
   cliamp --visualizer Meter
   ```

The host calls `draw` for each frame. `Frame` holds `rows`, `cols`, the frame `number` and the `bands` levels.
Return byte `0xff`, then one cell for each position in row order. A cell is a little-endian `u32` code point, a foreground byte and a background byte. The two color bytes are ANSI palette indexes.

To draw a cell on the default background of the terminal, add `DEFAULT_BG` to its code point with `|`. `DEFAULT_FG` selects the default foreground. The host then ignores that color byte. A theme with a background sets the default colors, so the cell matches the rest of the player. In Go, use `cliamp.DefaultBG` and `cliamp.DefaultFG`.

```rust
cells.extend_from_slice(&(ch as u32 | cliamp_plugin::DEFAULT_BG).to_le_bytes());
```

cliamp 3.0.0 does not have these flags. Its SDK has no constants, and its host draws `�` in a flagged cell.

You can return UTF-8 text as an alternative. A text frame keeps SGR escapes, so `\x1b[39m` and `\x1b[49m` select the default colors. This also works in cliamp 3.0.0.

- Keep each frame below 50 ms. When a frame is late, the player keeps the previous frame.
- Do not call the network, files or processes in `draw`.
- Without `bands`, a frame has 10 bands. Set `bands` to 64 or 128 for a higher resolution.

See [ABI and limits](plugins.md#abi-and-limits) for the frame format.

## Add a music provider

A provider plugin adds a music service to the provider pane. It works in the TUI, in headless mode and through IPC. It needs no change in cliamp.

1. Create the project.

   ```sh
   cliamp plugins new --lang go streambox
   ```

2. Replace the contents of `streambox/plugin.json`:

   ```json
   {
     "abi": 1,
     "id": "streambox",
     "name": "Streambox",
     "version": "0.1.0",
     "description": "Play a saved radio stream.",
     "permissions": ["provider"],
     "provider": {},
     "fields": [{"key": "url", "label": "Audio URL"}]
   }
   ```

3. Replace the contents of `streambox/main_wasip1.go`:

   ```go
   package main

   import (
   	"encoding/json"
   	"errors"

   	cliamp "example.org/guest/sdk"
   )

   func main() {}

   func init() { cliamp.Handle = handle }

   type row = map[string]any

   func handle(method string, params json.RawMessage) (any, error) {
   	switch method {
   	case "provider.playlists":
   		return []row{{"id": "stations", "name": "Stations", "trackCount": 1}}, nil
   	case "provider.tracks":
   		var cfg map[string]string
   		if err := cliamp.Call("config", nil, &cfg); err != nil {
   			return nil, err
   		}
   		if cfg["url"] == "" {
   			return nil, errors.New("run cliamp setup streambox to set the audio URL")
   		}
   		return []row{{"title": "My station", "path": cfg["url"], "live": true}}, nil
   	}
   	return nil, errors.New("unknown method")
   }
   ```

4. Build, install and configure the plugin. Then open the provider.

   ```sh
   cliamp plugins build streambox
   cliamp plugins install streambox/streambox.wasm
   cliamp setup streambox
   cliamp --provider streambox
   ```

`provider.playlists` returns the lists of the provider pane. `provider.tracks` receives the `id` of one list and returns its tracks. A track with a `path` plays that HTTP URL directly.

To extend the provider:

- For API requests, add the `http` permission. For a server on a private address, the user adds its exact IP and port to `allowed_private_addresses` under `[plugins]`.
- For a stream URL that expires, declare the `resolve` feature and return an `id` in place of a `path`. The player calls `provider.resolve` when playback starts.
- For search, albums, artists, favorites, sign-in and playback reports, add the feature name to `features` in the `provider` object. Each feature enables its methods.

See [Providers](plugins.md#providers) for each feature and its methods.

Each provider in the [cliamp organization](https://github.com/cliamp) is a complete project with source, tests and a setup form. [provider-lyrion](https://github.com/cliamp/provider-lyrion) connects to a server with a URL, a user and a password. [provider-tidal](https://github.com/cliamp/provider-tidal) adds a browser sign-in. The [provider list](providers.md) links to all 12 repositories.

## Work on the plugin

| Command | Use |
|---|---|
| `cliamp plugins dev hello` | Watch the source. Build and run the diagnostic test after each change. The command does not approve code. |
| `cliamp plugins install hello/hello.wasm` | Approve and install the first build. |
| `cliamp plugins update hello` | Approve and install a new build of a plugin that you installed from a local file. |
| `cliamp plugins reload hello` | Replace the code in the running player after the approval. |
| `cliamp plugins logs hello` | Show the recent log lines of the plugin. |
| `cliamp plugins commands` | List the commands of the active plugins. |

Restart cliamp after you add a plugin, change its manifest or change its configuration.

- To write a log line, call `log` with a `level` and a `message`.
- In a Rust project, run `cargo test --manifest-path hello/Cargo.toml` to test the logic without the player. A host call returns an error in a native test.
- The first build of a Rust project compiles the SDK and its crates. cliamp keeps them in its cache directory for the next builds. [Plugin commands](plugins.md#plugin-commands) gives the place and the size.
- The host allows 5 seconds for a hook, 50 ms for a frame and 5 minutes for a command. A provider request can run for 20 minutes, but it ends after 90 seconds without new data. The compile of a provider at its first call does not count. A search ends after 30 seconds, and there the compile counts.
- The host allows 5 seconds and a body of 1 MiB for an HTTP request. With the `provider` permission, it allows 30 seconds and 6 MB. A longer body returns an error, so load a long list in pages.
- When a skip, an edit of a search or a list that the user leaves cancels a provider request, return within 10 seconds to keep the instance. The host ends the waits of the plugin and refuses new HTTP requests.
- A new sign-in in the browser cancels the one that runs. Until the sign-in ends, the guest gets no other provider call, and cliamp handles such a call as `auth_required`.
- A timeout or a panic closes the instance and its connections, and the next call starts a new instance. Keep data that must stay in `store.set`, not in a variable.
- The host stops a hook that computes until its limit 3 times in sequence. To start the hook again, reload the plugin.

See [Plugin commands](plugins.md#plugin-commands) for each command.

## Publish the plugin

1. Create a public repository with the name `cliamp-plugin-<id>`, for example `cliamp-plugin-hello`.
2. Commit the source and the built `hello.wasm` to the repository root. The installer downloads `<id>.wasm` from the root.
3. Name the permissions and the settings in the README.
4. Tag each release, for example `v1.0.0`.

Users install the plugin with one of these commands:

```sh
cliamp plugins install user/cliamp-plugin-hello
cliamp plugins install user/cliamp-plugin-hello@v1.0.0
cliamp plugins install gitlab:user/cliamp-plugin-hello
cliamp plugins install codeberg:user/cliamp-plugin-hello
cliamp plugins install https://example.org/hello.wasm
```

Without a tag, the installer reads the default branch.
`cliamp plugins update hello` downloads the file from the same source again. Each new file needs a new approval.

Publish a provider or a visualizer from your own repository. It needs no change in cliamp.
To add the plugin to the [community list](community-plugins.md), open a pull request. Add one row with the format `Wasm` to `docs/community-plugins.md`, and one entry with `format: 'wasm'` to `site/src/data/community.ts`. The [community plugins page](https://www.cliamp.stream/community-plugins/) then shows the install command.

## Port a Lua plugin

ABI 1 replaces the Lua API. The player ignores `.lua` files and `init.lua` directories.

1. Create a project with the ID of the Lua plugin. The plugin then keeps its config and its JSON store.
2. Move each registration to `plugin.json`, and each call to the SDK:

   | Lua | WebAssembly |
   |---|---|
   | `p:on` | `events` in `plugin.json` |
   | `p:bind` | `keys` in `plugin.json` |
   | `p:command` | `commands` in `plugin.json` |
   | `cliamp.*` calls | `cliamp.Call` in Go, `call` in Rust |
   | Environment variables | `fields` in `plugin.json` and the `config` host call |

3. Handle each method in the handler function.
4. Use the guest language for JSON and string operations.
5. Add a permission for files, HTTP and notifications. See [Request permissions](#request-permissions).
6. Build, test and publish the `.wasm` file. An approval of the Lua plugin does not approve the new file.
7. If the [community list](community-plugins.md) has the plugin, change its format to `Wasm` in `docs/community-plugins.md` and to `wasm` in `site/src/data/community.ts`.

The bundled [auto-eq](../plugins/auto-eq), [now-playing](../plugins/now-playing), [status-messages](../plugins/status-messages) and [webhook](../plugins/webhook) plugins are ports from Lua.
