---
name: cliamp-make-plugin
description: Build, port, test or debug a cliamp WebAssembly plugin. Use for music providers, visualizers, event hooks, commands, shortcuts, panes, screens, lyrics, artwork, playlist formats, stream resolvers and plugin setup forms. Includes Go and Rust examples, ABI 1 packaging and local verification. Use for Lua-to-Wasm ports and for adding a source without a new cliamp build. Excludes plugins for other players and ordinary player configuration.
---

# Create a cliamp plugin

Produce a standalone project, a tested `<id>.wasm` file and exact install instructions. Use the cliamp CLI to generate the SDK. It supplies the guest exports and memory management for the installed ABI.

## Choose the contract

| Request | Start from | Contract |
|---|---|---|
| A catalog or music service | `assets/streambox/` | `provider.playlists`, `provider.tracks` and declared capabilities |
| A hook, command or integration | `assets/track-note/` | Named events and `command.<name>` |
| A visualizer or a pane | `assets/meter/` | `vis.init`, binary frames, `vis.destroy` |
| Lyrics, artwork, metadata, playlist format or resolver | `references/extensions.md` | Named `extensions` in the manifest |

Combine capabilities when the same account and settings serve more than one function. Use one stable ID across releases. The ID owns config, approvals, storage and IPC topics.

1. In a cliamp checkout, read `docs/plugins.md`. Read `internal/pluginservice/api.md` before using HTTP, files, sockets, credentials or processes.
2. Inspect `plugin.json`, `setup.json` and any existing tests in the target project. Preserve existing IDs and user changes.
3. Identify the smallest useful operation. Choose a test case with a known result before implementation.
4. Use the requested language. Prefer Go for clients and Rust for frame rendering when the request gives no preference.

## Start a project

Use Go 1.26 or a Rust toolchain with `wasm32-unknown-unknown`. For an unreleased feature in this checkout, build the host first:

```sh
mise exec -- make build
export PATH="$PWD:$PATH"
```

Set `SKILL_DIR` to the absolute path of this skill. From the cliamp repository root:

```sh
export SKILL_DIR="$PWD/.agents/skills/cliamp-make-plugin"
```

Run one of these commands in the destination parent directory. The starter script refuses an existing destination.

```sh
sh "$SKILL_DIR/scripts/starter.sh" streambox
sh "$SKILL_DIR/scripts/starter.sh" track-note
sh "$SKILL_DIR/scripts/starter.sh" meter
```

For another ID, run `cliamp plugins new --lang go my-source` or `cliamp plugins new --lang rust my-meter`. Use the matching example as a reference. Keep the generated SDK import path. Place `plugin.json` and the optional `setup.json` beside `go.mod` or `Cargo.toml`.

## Implement the guest

In Go, register `cliamp.Handle` in `init`. Decode `params` into a typed value. Call `cliamp.Call(method, params, &result)` and propagate errors. In Rust, use `plugin!(handle)` or `plugin!(handle, draw)`. Return a `Reply` from the handler.

The player accepts host calls after initialization. Read config in an event or request. Use a command named `test` for a deterministic check. The diagnostic host supplies no real credentials or network access.

- **Providers:** Return stable playlist IDs and arrays of tracks. Read `references/provider.md` for search, auth, track IDs, metadata and byte streams.
- **Hooks:** Subscribe only to events you use. `playback.state` repeats each second. Deduplicate side effects and use `track.change` for a successful start.
- **Commands:** `command.ping` receives an array of CLI arguments. Return a string for plain output. Register `ping` in `commands`.
- **Other extensions:** Read `references/extensions.md` for the callbacks, controls and screen results.
- **Visualizers:** Read `references/visualizer.md`. Keep I/O outside the frame callback. The player keeps the previous frame if the worker is busy.

## Add the setup form

Declare `abi: 1`, `id`, `name`, `version` and a short description in `plugin.json`. Use a lowercase ID with digits, hyphens or underscores. Start with a letter or digit. Limit it to 63 characters.

Declare public and secret fields in display order in `fields`. Each field needs `key` and `label`. Add `secret: true` and the `credentials` permission for passwords or tokens. Read them with `credentials.get` and the field key. `config` returns ordinary settings as strings.

Use `setup.json` for `intro`, `needs`, `next`, an optional uppercase `shortcut`, and help keyed by field name. Add `required`, `required_unless`, `min`, `max`, `choices` or `default` only when appropriate. Use strings for choices and defaults. Never supply a default secret. A fieldless plugin still appears in setup.

Setup reads the embedded metadata without executing guest code. Apply defaults in the guest too. A user can start a plugin without opening the wizard. Never put a credential, account export or personal path in an example, log or artifact.

## Verify and deliver

Build in the normal toolchain environment. Replace `streambox` with the project ID.

```sh
cliamp plugins build streambox
cliamp plugins check streambox/streambox.wasm
cliamp plugins test streambox/streambox.wasm
```

Use the isolated runner for cliamp commands in this checkout. It sets a temporary home and config so tests do not affect a real player. Do not run Go, Cargo or mise under that home. See `scripts/isolated.sh`.

```sh
export CLIAMP_SANDBOX="$(mktemp -d)"
sh "$SKILL_DIR/scripts/isolated.sh" plugins install --yes ./streambox/streambox.wasm
sh "$SKILL_DIR/scripts/isolated.sh" setup streambox
sh "$SKILL_DIR/scripts/isolated.sh" --provider streambox
```

Use `--yes` only for your own test build in the isolated directory. Test with an offline fixture before a live service. Open a second terminal with the same sandbox to check IPC. Use `cliamp plugins commands` and `cliamp plugins call streambox test` there. Verify failure, cancellation and restart behavior. Confirm form saves, disabled state, secret masking and startup selection where applicable.

If a test needs a server or device you cannot access, identify the missing check in the result. Report the source path, artifact, SHA-256, permissions and checks. Publish only when asked. A repository named `cliamp-plugin-<id>` serves `<id>.wasm` from its root. Official providers use `cliamp/provider-<id>`.
