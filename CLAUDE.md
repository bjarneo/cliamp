# CLAUDE.md — cliamp

> A retro terminal music player (Go + Bubbletea). This file tells AI agents where things live, what conventions the codebase uses, and which skills to lean on.

## Extended context

**More narrative detail, design notes, and roadmap context for cliamp lives in `~/Documents/bjarne/projects/cliamp/`.** Read files in that directory when you need background that isn't captured in code or in `docs/`. Treat it as the project's long-form knowledge base (goals, decisions, TODOs). If a question feels strategic rather than tactical, check there first.

`AGENTS.md` is a symlink to this file. Edit `CLAUDE.md` only.

---

## What cliamp is

A TUI music player inspired by Winamp. It plays local files, `ssh://` paths, HTTP streams, HLS, podcasts and internet radio. It also plays from these providers: Spotify, Qobuz, Tidal, iBroadcast, Bandcamp, YouTube, YouTube Music, SoundCloud, Mixcloud, NetEase Cloud Music, Yandex Music, Navidrome, Lyrion, Plex, Jellyfin, Emby and Audiobookshelf. yt-dlp adds Bandcamp and Bilibili URLs. `resolve/` plays Xiaoyuzhou episode URLs. cliamp has built-in visualizers, a 10-band parametric EQ, synced lyrics, Wasm plugins, a remote control protocol over IPC and a headless mode. Media controls use MPRIS on Linux, NowPlaying on macOS and media-key hotkeys on Windows.

- Site: https://cliamp.stream
- Install: `curl -fsSL https://cliamp.stream/install.sh | sh`
- Module: `github.com/bjarneo/cliamp`. Package `main` sits at the repo root.
- Entry point: `main.go` → `run(...)`. The TUI and headless mode both start there.
- CLI: `urfave/cli/v3` in `commands.go`.

---

## Architecture map

Package `main` at the repo root:

| File | Responsibility |
|------|----------------|
| `main.go` | `run(...)` for the TUI and headless mode: config, player, playlist, Model, Bubbletea program, IPC server and exit save. It also holds `startIPC`, the dispatcher `newIPCDispatcher`, the method set `ipcMethods` and `runPluginCall` for the `plugin.*` methods |
| `providers.go` | `buildProviders` registers native sources. `addPlugins` registers installed Wasm providers. The player hooks are `registerPlayerHooks` and `isBufferedProviderURL`. This file also owns Spotify sign-in messages and the Jellyfin and Emby resume context |
| `plugin_wiring.go` | The Wasm state, control and UI providers. `newOrderedSender` queues the plugin messages for `prog.Send`, so a plugin never waits on the event loop. `pluginOperation` runs the `ipc.<method>` and `library.<method>` host calls through the method registry |
| `commands.go` | The root flags, the command tree, and the subcommands that do not call IPC |
| `commands_player.go` | The IPC commands: playback, `status`, the queue, play-next, the settings, `provider`, `remote` and `visstream` |
| `ipc_client.go` | The shared code of the IPC commands: `dial`, `callIPC` with the time limit of each method, the exit codes, the argument parsers and the `status` output |
| `open.go` | `cliamp open` for `cliamp://` links. It maps each parsed link to a fixed set of methods |
| `welcome.go` | The `welcome_track` of the first launch that has nothing to play |
| `stdio_unix.go`, `stdio_windows.go` | `leadsTerminal` and `readerGone`: a window that starts cliamp without a shell, and an output pipe without a reader |
| `main_darwin.go` | Locks the main goroutine to the main OS thread on macOS with cgo |

Each directory below is a Go package:

| Path | Responsibility |
|------|----------------|
| `config/` | Loads `config.toml` with a hand-written parser in `config.go`. CLI overrides are in `flags.go`. `config` is the only config writer: `save` and `SaveSection` in `config.go`, and the typed savers in `saver.go` |
| `player/` | The audio engine: decoding, FFmpeg and yt-dlp pipelines, the buffered provider pipeline, gapless, the 10-band EQ, volume, speed, ICY and the visualizer tap. `audio_device_*.go` holds the platform audio devices |
| `playlist/` | The `Track` model, the queue with shuffle, repeat and play-next, M3U and PLS, the track TOML format, and the base `playlist.Provider` interface in `provider.go` |
| `provider/` | The optional capability interfaces in `interfaces.go`, `Entry`, the `ProviderMeta` keys in `types.go`, and `AddTracks` |
| `external/<name>/` | Native packages: `emby`, `jellyfin`, `local`, `navidrome`, `plex`, `podcast`, `radio`, `spotify`. `radio` also serves cliamp radio. `radiometa` supplies station metadata. `resolve/` handles streams and links. The other providers live in `cliamp/provider-<id>` repositories. See `docs/providers.md` |
| `favorites/`, `history/` | The ♥ favorites and Recently Played stores in the config directory. `buildProviders` makes one of each and shares them with the local provider and the Model |
| `resolve/` | Turns the user arguments into tracks: files, directories, globs, URLs, M3U, PLS, feeds, yt-dlp playlists and Xiaoyuzhou |
| `tracksave/` | Saves a downloaded track in the download directory |
| `ui/` | The visualizer engine: `visualizer.go`, the drivers in `vis_driver.go`, the mode table in `vis_registry.go`, one `vis_*.go` file per mode, and the Wasm modes in `vis_plugin.go`. Also the shared styles, the frame padding and the tick intervals |
| `ui/model/` | The Bubbletea `Model`. See [ui/model by concern](#uimodel-by-concern). This is the biggest package. Start here for UI behavior |
| `plugin/` | The Wasm modules, the sandbox, the per-plugin event queues, the plugin visualizers and the plugin APIs in `host.go` and `internal/pluginservice/` |
| `plugins/` | First-party example plugins. `wasm_provider_test.go` checks the Subsonic guest |
| `sdk/` | The Go and Rust templates of `cliamp plugins new` |
| `pluginmgr/` | `cliamp plugins install`, `remove`, `list` and `trust`. Resolves GitHub, GitLab, Codeberg and direct URL sources |
| `ipc/` | The version 3 protocol over a Unix socket: the frames, the method registry with the parameter schemas, the jobs, the event broker and the Go client. See [IPC](#ipc) |
| `mediactl/` | Media controls: MPRIS over D-Bus on Linux, NowPlaying on macOS with cgo, media-key hotkeys on Windows, and `service_stub.go` for the other builds |
| `lyrics/` | The lyrics lookup: embedded lyrics, the provider sources, LRCLIB and NetEase |
| `theme/` | The theme loader and the built-in themes in `themes/` |
| `cmd/` | The bodies of the `setup`, `playlist`, `history`, `radio` and `protocol` subcommands. `usage.go` holds the usage error, which ends with exit code 2 |
| `applog/` | The log file `cliamp.log` in the config directory. `CaptureLibraryLog` sends the messages of libraries there, so they do not cover the TUI |
| `upgrade/` | Self-update for `cliamp upgrade`. `owner.go` finds the package manager that owns the binary |
| `e2e/` | The end-to-end suite. It builds cliamp and runs the binary in an isolated home: headless mode, the TUI in a pseudo-terminal, IPC, MPRIS, Wasm plugins and HTTP sources. ALSA writes the audio output to a FIFO that the tests read at the real-time rate, so the tests check the samples. It is Linux only. `make e2e` runs it |
| `internal/` | Private helpers: `appdir` for the config, data and plugin directories, `appmeta` for the version, `audioinfo` for the length of local files, `authurl` for sign-in URLs, `bidi` to order and join right-to-left text for the terminal, `browser`, `credstore` for provider credential files, `deeplink` for `cliamp://` parsing, `embyapi` for the shared Emby and Jellyfin client, `subsonicapi` for the shared Navidrome and Bandcamp client, `fileutil`, `fuzzy`, `globe` and `worldmap` for `cliamp radio --globe`, `httpclient` for the stream client and `NewAPI`, `kittyimg` for images in a Kitty terminal, `netdiag`, `playback` for the shared messages and `Notifier`, `pluginipc` for the local IPC permission of plugins, `plugintrust`, `replaygain`, `resume`, `sshurl`, `tags` to read the tags of audio files, `termtext` for clean text on a terminal, `tomlutil` for `[[section]]` files, `wasm` for the plugin sandbox, `wasmtest` for its tests, `ytdlbin` to find and start yt-dlp, `ytdlcookies`, and `ytdlp` for yt-dlp helpers without audio code |

Other directories: `docs/` holds the user docs, one `.md` per feature. `docs/README.md` is their index, and `TestDocsIndex` fails when it misses a guide. `site/` is the static website for cliamp.stream. **Keep it synced with `docs/` on user-facing changes.** `nix/package.nix` and `flake.nix` build the Nix package. `.github/workflows/` holds CI, release, AUR, Nix and Pages.

`.github/scripts/licenses.sh` writes `cliamp-licenses.txt`, the license texts of all parts of the binaries, for the release and its Windows zip files. When you add ported code, embedded data or a static C library, add its text to `.github/scripts/licenses/` and a line to this script.

### Runtime flow (read this before touching `main.go`)

1. `main()` sets the version and runs `buildApp()` from `commands.go`. Most subcommands are thin IPC clients in `commands_player.go` and `ipc_client.go`. They talk to the running instance over the socket.
2. `run(overrides, positional, headless)` is the path of the TUI and of headless mode:
   1. Load `config.toml`, apply the CLI overrides and open `cliamp.log`. In headless mode `checkNotRunning` ends the run when another instance serves the socket.
   2. Create the IPC broker and discover plugins with `plugin.New`. Call `buildProviders` and `addPlugins` in `providers.go`. cliamp radio, Radio, Local and Podcasts always register. The host compiles provider modules on first use.
   3. Resolve the positional arguments with `resolve.Args`. Feeds, M3U, PLS and yt-dlp pages go to `Pending` and resolve after start.
   4. Build the start playlist from `--playlist`, the cliamp radio channels or a saved Jellyfin or Emby context.
   5. Open the `player.Player` in `newPlayer`. `registerPlayerHooks` adds the stream factories, source resolvers and URL matchers of the providers.
   6. Register Wasm source resolvers with the other player hooks.
   7. Build the Model with `model.New` and `config.SaveFunc{}`. `configureModel` applies the settings. In headless mode it calls `SetHeadless(true)`.
   8. Create the Bubbletea program with `programOptions`. In both modes `quitOnSignals` turns SIGINT, SIGTERM and SIGHUP into `playback.QuitMsg`, so the exit save runs. Each further SIGHUP has no effect, because a closed terminal sends more than one. `hangupLimit` ends cliamp when it hangs after SIGHUP.
   9. Attach the sign-in URL observers, the media controls in `wireMediaCtl`, and the Wasm control and UI providers from `plugin_wiring.go`.
   10. Start the IPC server in `startIPC`. In headless mode a failed bind ends the run.
   11. `runProgram` runs the program until it quits. The Model calls `saveOnExit` before it closes the player, so a closed terminal does not lose the resume position. `runProgram` also sends the quit message when a lost terminal ends the program with a read error.

### Headless mode

`cliamp --daemon` or `cliamp -d` runs the same `model.Model` as the TUI. The program has no renderer and no input. `SetHeadless(true)` makes `View` return nothing and uses the low-power tick. Headless mode loads the Wasm plugins, sends now-playing and scrobble reports, records history when a track starts and preloads the next track, as the TUI does. It differs from the TUI in these ways:

- It does not open the provider browser at start or restore a Jellyfin or Emby context.
- It never offers to install yt-dlp.
- `ipcMethods` disables the theme and visualizer methods in `ipc.HeadlessUnavailable`. The Model refuses them too, so a plugin cannot call them.

`docs/headless.md` is the user guide.

### IPC

The socket is `cliamp.sock` in the config directory. `ipc.DefaultSocketPath` returns the path. The protocol is version 3: one JSON object per line with `"version": 3`, a `method` and its `params`. The server answers any other version with `invalid_version`. `docs/remote-control.md` is the protocol reference. The methods live in these places:

| Place | What it owns |
|-------|--------------|
| `ipc/protocol.go`, `ipc/types.go` | The request, the response, the error codes, `ipc.Params`, and the shapes of the results and the state |
| `ipc/methods.go` | `DefaultRegistry`: the schema of each method, the parameter checks, the topics, and the hints for renamed version 2 methods |
| `ipc/server.go`, `ipc/conn.go` | The socket, the calls in flight of each connection, and the server methods `capabilities`, `job.*` and `events.*`. `hangup_*.go` lets a client that closed only its write side get its responses |
| `ipc/jobs.go`, `ipc/pubsub.go` | The job store and the event broker |
| `ipc/client.go`, `ipc/stream.go` | The Go client and the loop of `cliamp visstream` |
| `main.go` | `newIPCDispatcher` sends each call to the Model as `model.IPCCallMsg`, and runs the `plugin.*` methods with `runPluginCall`. `ipcMethods` disables the methods that the runtime cannot serve |
| `ui/model/ipc_runtime.go` | `handleIPCCall`, the player, EQ and settings methods, the state and the runtime events |
| `ui/model/ipc_queue.go` | The `queue.*` and `playnext.*` methods |
| `ui/model/ipc_extended.go` | The `track.*`, `lyrics.get`, `provider.*`, `playlist.*` and `history.*` methods |
| `commands_player.go`, `ipc_client.go`, `open.go` | The CLI side |

To add a method:

1. Add it to `catalog` in `ipc/methods.go` with the schema of its parameters. Mark it `state` when it returns the state, `long` when it uses the network or the disk, and `control` or `library` when plugins may call it.
2. Add new parameter fields to `ipc.Params` in `ipc/types.go`, and a result type when the method returns data.
3. Handle it in the switch of its group. `handleIPCCall` in `ui/model/ipc_runtime.go` picks the group by the name prefix. Run slow work in `ipcWork` or `ipcApply`, so the event loop does not wait. End the job with `succeedWithState` or `j.finish`.
4. For a queue edit, add `if_revision` to the parameters. `handleIPCCall` then checks the revision.
5. When headless mode cannot serve the method, add it to `ipc.HeadlessUnavailable`.
6. Add a CLI command in `commands_player.go` when users need one.
7. Add table-driven tests in `ui/model/`, and in `ipc/` for a protocol change. `TestIPCModelServesEveryRuntimeMethod` fails when the Model does not serve a method.
8. Add a row to the method tables of `docs/remote-control.md`. `ipc/docs_test.go` fails when a method has no row.

### ui/model by concern

| Concern | Files |
|---------|-------|
| State and setup | `model.go` holds the `Model` struct, the screens, the focus areas and the `ConfigSaver` seam. `state.go` groups the sub-structs. `init.go` holds `New`, the setters, `SetHeadless` and `Init`. `runtimeServices` in `runtime_session.go` holds the state that all copies of the Model share. `TestModelCopyFootprint` limits the size of the Model, so put new session state there |
| Update loop | `update.go` holds `Update` and `handleUIMsg`. `handleRuntimeMsg` in `runtime_session.go` gets each message first and runs in both modes. `handleUIMsg` gets the other messages and runs only in the TUI. Put a message that headless mode needs in `handleRuntimeMsg`. After each message `Update` lays out the frame, drops a stale preload, tells the media controls, emits the plugin events and publishes the IPC and plugin state. `update_load.go`, `update_nav.go`, `update_playback.go`, `update_provider.go` and `update_search.go` hold the message bodies. `tick.go` runs the frame tick. `commands.go` holds the `tea.Cmd` constructors and their messages |
| Actions | `actions.go` holds one verb for each user intent that more than one entry point starts: keys, media controls, Wasm and IPC. `queue_ops.go` holds the one queue edit rule for keys, IPC and Wasm. `playback.go`, `playback_state.go`, `preload.go`, `seek.go` and `audio.go` run playback, the gapless preload, seek, EQ and speed. `eq_presets.go` holds the built-in EQ presets. `ytdl_batch.go` loads a long YouTube playlist in batches, and `ytdl_artist.go` looks up the uploader of a page. `queue_continue.go` loads the next tracks of an endless list. `local_load.go` reads the local playlists outside the event loop |
| Reports | `notifications.go` updates the media controls. At track start it records history and sends the now-playing report. When a track that played past half its length is left, it sends the scrobble. `report_queue.go` keeps the provider reports in order. `favorites.go` copies a ♥ favorite to the service, and `ratings.go` a star rating |
| Keys | `keys.go` holds `handleKey` and the global keys. `keys_*.go` hold the keys of each screen. `command_registry.go` lists every key with its mode. It feeds the help bar, the `Ctrl+K` keymap in `keymap.go` and `ReservedKeys` for plugins |
| Overlays | `overlays_table.go` holds `overlayStack`. The first open overlay in it renders, gets the keys and gets pasted text. `overlays.go`, `inline_overlays.go`, `inline_overlays_nav.go`, `filebrowser.go`, `pl_picker.go`, `plmgr_append.go`, `lyrics.go`, `metadata.go`, `jump.go`, `pick.go`, `plugin_modal.go`, `plugin_screen.go` and the `*_subs.go` files implement the overlays. `filter_list.go` holds the cursor, the scroll and the `/` filter of a list overlay. `search.go` filters the playlist for the `/` search |
| View | `view.go`, `view_columns.go`, `view_helpers.go`, `view_nav.go`, `view_overlays.go`, `layout.go`, `scroll.go`, `playlist_rows.go`, `styles.go` and `title.go`. `listening.go` shows the next tracks and the track details, `replaygain.go` the applied gain, and `panes.go` the panes of plugins. `render_cache.go` keeps the texts that seldom change, and its keys must hold each input of a text. `terminal_colors.go` reads the colors of the terminal. `textinput.go` edits the inline text inputs and draws their cursor |
| Providers | `providers.go` switches providers, loads the provider pane and maps the `Shift+letter` shortcuts. `keys_radio.go` handles the catalog, the favorites and the location consent. `nav_labels.go` names the browse levels |
| IPC | `ipc_runtime.go` and `ipc_extended.go`. See [IPC](#ipc) |
| Plugins | `plugin_events.go` emits the Wasm events after each Update. `plugin_state.go` publishes the `PluginState` snapshot that Wasm reads. `plugin_queue.go` applies `PluginQueueMsg` |

Overlays are rows in `overlayStack`, not a mode stack. `handleRuntimeMsg` and `handleUIMsg` dispatch with a type switch, not a message-handler interface.

### Provider contract

Every provider implements `playlist.Provider` in `playlist/provider.go`. Use `provider.As` to find optional capabilities of native and Wasm providers. Use `docs/plugin-development.md` and `docs/plugins.md` for a standalone provider. Use `docs/provider-development.md` for native sources. Set `CLIAMP_TEST_PROVIDER_ROOT` to the parent of the provider checkouts to run `TestProviderDistributions`.

### Plugin surface

Wasm plugins run in isolated `wazero` VMs. A crash stays in its plugin. Each plugin runs its events and key presses in order from its own queue, and each callback has a timeout. Plugins read the `PluginState` snapshot that the Model publishes. Their controls reach the Model as messages through `plugin_wiring.go`. Plugins can register visualizers. When you add or change a plugin API, update **all three** of:
1. `plugin/host.go` and its tests.
2. `docs/plugins.md`, the user-facing reference.
3. `site/src/components/PluginAPI.astro`, the plugin API reference. `plugin/hooks_site_test.go` checks the event count on the site.

`docs/plugin-development.md` is the step-by-step guide for plugin authors. Update its examples and its permission table when they change. `site/src/data/providers.ts` lists the `cliamp/provider-<id>` repositories for the site. `site/src/data/community.ts` lists the community plugins for the `/community-plugins/` page, in the same order and with the same format as `docs/community-plugins.md`.

---

## Build, test, and local workflow

`mise.toml` pins Go 1.26.12 and shellcheck 0.10.0. Run the targets through mise to use the pins, for example `mise exec -- make ci`.

| Target | What it does |
|--------|--------------|
| `make build` | `go build -trimpath` with the version ldflags into `./cliamp` |
| `make test` | `go test ./...` |
| `make e2e` | The end-to-end suite in `e2e/`. It builds cliamp first. Add `CLIAMP_E2E_RACE=1` to build cliamp with the race detector |
| `make vet` | `go vet ./...` |
| `make lint` | `vet`, then `staticcheck` when it is installed |
| `make staticcheck` | `staticcheck ./...`. It fails when staticcheck is missing |
| `make tools` | Installs the pinned `staticcheck` and `govulncheck` |
| `make fmt` | `gofmt -l -w` on the Go files that git tracks or would track |
| `make fmt-check` | Fails when a Go file that git tracks or would track needs `gofmt` |
| `make tidy-check` | `go mod tidy -diff`. Fails when `go.mod` or `go.sum` is not tidy |
| `make coverage` | Tests with a coverage profile and a summary for each function |
| `make security` | `govulncheck ./...` |
| `make ci` | What CI runs: `fmt-check`, `tidy-check`, `vet`, `staticcheck`, `security`, race tests with coverage, `shellcheck site/public/install.sh` and `git diff --exit-code` |
| `make check` | `fmt`, `vet` and `test` |
| `make install` | Builds and installs the binary into `~/.local/bin` |
| `make clean` | Removes the binary |

Keep these versions in step:

- The `go` line in `go.mod`, the `go` pin in `mise.toml`, and `STATICCHECK_VERSION` in the `Makefile`. CI reads the Go version from `go.mod`.
- The `shellcheck` pin in `mise.toml` and `SHELLCHECK_VERSION` in `.github/workflows/ci.yml`.
- `GOVULNCHECK_VERSION` in the `Makefile` sets the govulncheck that `make tools` installs.

On Linux the build needs the ALSA, FLAC, Vorbis, Ogg and mpg123 headers: `libasound2-dev libflac-dev libvorbis-dev libogg-dev libmpg123-dev` on Debian and Ubuntu. For audio on PipeWire or PulseAudio, install `pipewire-alsa` or `pulseaudio-alsa`. The README troubleshooting section has the details. Optional runtime tools are `ffmpeg` for AAC, ALAC, Opus and WMA, and `yt-dlp` for YouTube, YouTube Music, SoundCloud, Mixcloud, Bandcamp, Bilibili and NetEase.

Tests are colocated with sources (`*_test.go`). Favor table-driven tests — the codebase already uses them heavily in `player/`, `playlist/`, `config/`, `ui/model/`, and `plugin/`. Tests read `site/src/components/FeatureList.astro` and `PluginAPI.astro` to check the counts of visualizers, EQ presets, themes and plugin events. `TestSiteCommunityPlugins` compares `site/src/data/community.ts` with `docs/community-plugins.md`, and `TestSiteGoVersion` reads the footer in `site/src/layouts/Layout.astro`. `config/config_golden_test.go` loads every setting of `config.toml.example`. Other tests check the lists and defaults that `docs/*.md` and `config.toml.example` name, and the anchor links of `docs/*.md` and `README.md`. A docs edit can therefore fail `make test`. `TestLicenseTexts` runs `.github/scripts/licenses.sh`, so a new module without a license file fails it too.

`make e2e` runs the binary end to end. `go test ./...` skips `e2e/` unless `CLIAMP_E2E=1` is set. The suite needs ALSA. ffmpeg enables the encoded-format and ICY tests, and dbus-daemon enables the MPRIS tests. Set `CLIAMP_E2E_BIN` to test a built binary, and `CLIAMP_E2E_KEEP=1` to keep the directory of a failed test. A data race in a race build of cliamp fails the test that started the process. Run `make e2e` after a change to playback, IPC, MPRIS, plugins or the TUI.

The Astro website has 3 pages in `site/src/pages/`: `index.astro`, `community-plugins.astro` and `404.astro`. `site/src/layouts/Layout.astro` holds their shared head, header and footer. See `site/README.md` for the local commands. The Pages workflow publishes `site/dist/`.

Config lives at `~/.config/cliamp/config.toml` (example at `config.toml.example`); plugins at `~/.config/cliamp/plugins/`; custom radios at `~/.config/cliamp/radios.toml`; themes at `~/.config/cliamp/themes/`. The IPC socket is `~/.config/cliamp/cliamp.sock`, and the log is `~/.config/cliamp/cliamp.log`. A log above 5 MB moves to `cliamp.log.1` at the next start. Set HOME and every `XDG_*` directory to a temp directory when you run a cliamp binary. Build the binary first in the normal environment, for example with `mise exec -- make build`. Do not run `mise exec` or `go` under the isolated HOME. mise then loses its installed tools, and go loses its build cache and module cache. `CLIAMP_CONFIG_DIR` and `XDG_CONFIG_HOME` move only the config directory, which holds the socket and the log. The data directory `~/.local/share/cliamp`, the `~/Music/cliamp` save directory and `~` in local music paths still follow HOME.

---

## Conventions to follow

- **Package naming:** lowercase, single-word, matches directory. No internal suffix gymnastics — use `internal/` for genuinely private helpers.
- **Error handling:** wrap with `fmt.Errorf("context: %w", err)`. Surface user-facing messages from `main.go` / `run(...)` only.
- **Build tags:** a platform file uses the GOOS suffix `_linux.go`, `_darwin.go` or `_windows.go`. `player/audio_device_macos.go` is the one exception, with `//go:build darwin && !ios`. The file for the other platforms uses `_stub.go`, `_other.go` or `_unix.go`, with a `//go:build` line such as `!windows`. Follow these patterns. Do not invent new conditional-compile styles.
- **Bubbletea messages:** put shared message types in `internal/playback/` so UI code and non-UI callers (Wasm, IPC) can both send them via `prog.Send(...)`.
- **Keep `docs/` and `site/src/` in sync** on any user-visible change (keybindings, plugin APIs, providers, config keys). This is recorded as user feedback — the automation depends on it.
- **Don't add emojis** to code or docs unless the user asks for them.
- **Minimal diffs:** prefer editing in place over rewriting files. No speculative abstractions.

---

## Skills to use

When working in this repo, prefer these skills over ad-hoc approaches:

- **`/golang`** — Best practices for production Go (error handling, concurrency, naming, testing patterns). Use for any Go code you write, review, or refactor here. Pair with `everything-claude-code:golang-patterns` and `everything-claude-code:golang-testing` for deeper pattern work.
- **`/simplify`** — Review changed code for reuse, quality, and efficiency, then fix what it finds. Run after non-trivial edits in `player/`, `ui/model/`, or `plugin/` — those packages accumulate complexity fastest.
- **Refactoring** — For dead-code cleanup and consolidation, dispatch the `everything-claude-code:refactor-cleaner` agent. For broader architectural restructuring, use `everything-claude-code:architect` first to plan, then execute with narrow edits. Always run `make check` after a refactor — gofmt, vet, and tests all need to pass before you stop.
- **`/go-review`** — For comprehensive idiomatic Go review (concurrency safety, error handling, security) before landing larger changes.
- **`/docs`** — When touching an external library (Bubbletea, Beep, go-librespot, urfave/cli, wazero), look up current docs via Context7 rather than relying on training data.

Golden path for a non-trivial change:
1. Read relevant `docs/*.md` + skim the target package.
2. Plan (optionally via `everything-claude-code:plan`).
3. Implement the narrowest change that works. Add/extend table-driven tests.
4. Run `make check`.
5. Invoke `/simplify` on the diff.
6. If user-visible: update both `docs/` and `site/src/`.

---

## Where to look first

| Question | Start here |
|----------|-----------|
| How does the player decode X? | `player/decode.go`, `player/ffmpeg.go`, `player/ytdl.go`, `player/pipeline.go` |
| How does the EQ work? | `player/eq.go` and `player/eq_test.go`. The presets are in `ui/model/eq_presets.go` |
| How is the UI laid out? | `ui/model/layout.go`, `ui/model/view.go`, `ui/model/view_columns.go`, `ui/styles.go` |
| How do keybindings work? | `ui/model/command_registry.go`, `ui/model/keys.go`, `ui/model/keys_*.go`, `ui/model/keymap.go`, and the user-facing `docs/keybindings.md` |
| Which overlay gets a key? | `ui/model/overlays_table.go` |
| Where does a key, IPC or Wasm action land? | `ui/model/actions.go` and `ui/model/queue_ops.go` |
| How do I add a provider? | `docs/provider-development.md`, `provider/interfaces.go`, `providers.go` |
| How does IPC work? | `ipc/methods.go`, `ipc/conn.go`, `ipc/server.go`, `ui/model/ipc_runtime.go`, `docs/remote-control.md` |
| How does headless mode work? | `configureModel`, `programOptions` and `ipcMethods` in `main.go`, `SetHeadless` in `ui/model/init.go`, and `docs/headless.md` |
| How do Wasm plugins reach the Model? | `plugin_wiring.go`, `ui/model/plugin_state.go`, `ui/model/plugin_events.go` |
| How are Wasm plugins sandboxed? | `internal/wasm/`, the write rules in `internal/pluginservice/fs.go`, the queues and timeouts in `plugin/manager.go`, and `internal/plugintrust/` |
| Where are bundled plugins? | `plugins/` |
| What visualizers exist? | `ui/vis_registry.go`, `ui/vis_*.go`, `ui/vis_driver.go` |
| How is configuration resolved and saved? | `config/config.go` for `Load`, `save` and `SaveSection`. `config/flags.go` for the CLI overrides. `config/saver.go` for the typed savers |
| Why does my audio break silently on Linux? | The README troubleshooting section |

---

## Things to know about the maintainer's preferences

- Keep responses and commits terse; no trailing "here's what I did" summaries unless asked.
- Bundled PRs for refactors in one area are preferred over many small ones (per feedback memory).
- User-facing changes must update `docs/` *and* `site/src/` in the same change.
- Avoid adding new top-level dependencies casually — the dependency list in `go.mod` is intentional.

## Commits

Every commit must have a description body, not just a subject line.
Subject: `area: what changed` (50 chars or less, e.g. `fix(ui): ...`). Body: what was wrong,
what the fix does, and how it was verified (`make check`: fmt, vet, tests).
