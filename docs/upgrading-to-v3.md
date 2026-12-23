# Upgrade from cliamp 2.5 to 3.0

cliamp 3.0 has 3 changes that can stop a cliamp 2.5 setup from working:

- 11 music providers moved out of cliamp. Each one is now a WebAssembly plugin that you install.
- cliamp loads WebAssembly plugins only. It ignores Lua plugins.
- The remote control protocol is version 3. Scripts, status bars and apps that send version 2 requests fail.

cliamp 3.0 reads the `config.toml`, playlists, favorites, history and themes of cliamp 2.5. You do not convert them.
Local files, streams, radio, cliamp radio, podcasts, Spotify, Navidrome, Plex, Jellyfin and Emby work as before.

cliamp 3.0 shows no warning for an old provider section or a Lua plugin. Do the steps below to find what you must change. Later versions also list these parts at the end of `cliamp upgrade`.

The examples use the config directory `~/.config/cliamp`. On Windows, use `%APPDATA%\cliamp`. When `XDG_CONFIG_HOME` is set, use `$XDG_CONFIG_HOME/cliamp`.

## Upgrade steps

1. Back up the config directory:

   ```sh
   cp -r ~/.config/cliamp ~/.config/cliamp-2.5-backup
   ```

2. Install cliamp 3.0 with the method that you used for cliamp 2.5. The `cliamp upgrade` command of cliamp 2.5 also installs 3.0.
3. Find the provider sections that cliamp 3.0 ignores. No output means that you have none:

   ```sh
   grep -nE '^\[(audiobookshelf|bandcamp|lyrion|mixcloud|netease|qobuz|soundcloud|telegram|tidal|yandex|ytmusic|youtube|yt)\]' ~/.config/cliamp/config.toml
   ```

   Move each provider that you use to its plugin. See [Music providers](#music-providers).
   cliamp 3.0 also ignores `LYRION_URL`, `LYRION_USER` and `LYRION_PASS`. When you set these variables for cliamp 2.5, install the Lyrion plugin.
4. Find the Lua plugins that cliamp 3.0 ignores. No output means that you have none:

   ```sh
   find ~/.config/cliamp/plugins -maxdepth 2 -name '*.lua' 2>/dev/null
   ```

   Replace each Lua plugin that you use. See [Lua plugins](#lua-plugins).
5. Update the scripts, status bar modules, key bindings and apps that call cliamp. See [Scripts and remote control](#scripts-and-remote-control).
6. Start cliamp. Play a track from each source that you use.

## Music providers

These providers are now WebAssembly plugins. Each plugin has a repository in the [cliamp organization](https://github.com/cliamp) on GitHub.

| Provider | 2.5 section | Install command |
|---|---|---|
| [Audiobookshelf](audiobookshelf.md) | `[audiobookshelf]` | `cliamp plugins install cliamp/provider-audiobookshelf` |
| [Bandcamp](bandcamp.md) | `[bandcamp]` | `cliamp plugins install cliamp/provider-bandcamp` |
| [Lyrion](lyrion.md) | `[lyrion]` | `cliamp plugins install cliamp/provider-lyrion` |
| [Mixcloud](mixcloud.md) | `[mixcloud]` | `cliamp plugins install cliamp/provider-mixcloud` |
| [NetEase Cloud Music](netease.md) | `[netease]` | `cliamp plugins install cliamp/provider-netease` |
| [Qobuz](qobuz.md) | `[qobuz]` | `cliamp plugins install cliamp/provider-qobuz` |
| [SoundCloud](soundcloud.md) | `[soundcloud]` | `cliamp plugins install cliamp/provider-soundcloud` |
| [Telegram](telegram.md) | `[telegram]` | `cliamp plugins install cliamp/provider-telegram` |
| [Tidal](tidal.md) | `[tidal]` | `cliamp plugins install cliamp/provider-tidal` |
| [Yandex Music](yandex.md) | `[yandex]` | `cliamp plugins install cliamp/provider-yandex` |
| [YouTube and YouTube Music](youtube-music.md) | `[ytmusic]`, `[youtube]` or `[yt]` | `cliamp plugins install cliamp/provider-ytmusic` |

The new iBroadcast provider is a plugin too. See [Music providers](providers.md).

### What changes for a moved provider

- cliamp ignores the 2.5 section of the provider and leaves it in `config.toml`. The plugin reads `[plugins.<id>]` and its own credential store.
- cliamp does not give the tokens, cookies or sessions of cliamp 2.5 to a plugin. You sign in again.
- The API and sign-in requests of a plugin do not use `HTTP_PROXY`, `HTTPS_PROXY` and `ALL_PROXY`. cliamp 2.5 used them. See [Proxy](configuration.md#proxy).
- When `provider` in `config.toml` names a provider that is not installed, cliamp opens cliamp radio. The status line shows the install command. Headless mode shows no message. Later versions also write the command to `cliamp.log`.
- The `Shift` shortcut of a provider that is not installed shows the same install command. For example, `Q` opens Qobuz.
- With yt-dlp installed, direct links play without a plugin. This includes YouTube, YouTube Music, SoundCloud, Mixcloud, Bandcamp and NetEase links.
- yt-dlp sends your browser cookies for YouTube, SoundCloud, Mixcloud and NetEase links only when the plugin of the site sets `cookies_from`. Without the plugin, SoundCloud Go+ tracks and other signed-in tracks do not play.

### Move a provider to its plugin

The steps use Lyrion. Replace `lyrion` with the ID of your provider.

1. Install the plugin:

   ```sh
   cliamp plugins install cliamp/provider-lyrion
   ```

   cliamp shows the source, the SHA-256 and the permissions. Review them and approve the plugin.
2. Run `cliamp setup lyrion`. Enter the values of the old `[lyrion]` section. Press `Ctrl+S` to save.
3. When the server has a private address, allow the address for plugins. See [Servers on your network](#servers-on-your-network).
4. Restart cliamp. Select the provider. Sign in when the provider asks.
5. When the provider plays, delete the old `[lyrion]` section from `config.toml`.

The wizard writes plain values to `[plugins.lyrion]`. It keeps passwords and tokens in the credential store of the plugin, not in `config.toml`.

Most plugins use the setting names of the 2.5 section. These providers need other values:

| Provider | Change |
|---|---|
| Qobuz | Enter the ID and the secret of your own registered Qobuz application. cliamp 2.5 got them from the Qobuz web player. |
| Telegram | Enter `api_id`, `api_hash` and `phone`, then sign in again. The plugin does not read the session file of cliamp 2.5. |
| NetEase Cloud Music | Set `cookies_from`. The plugin does not read `cookies_file`. |
| YouTube and YouTube Music | Move `expand_playlist` to the top level of `config.toml`. cliamp still reads it from the 2.5 section when the top level has no value. |

### Servers on your network

A plugin cannot connect to a loopback, private or link-local address. You must allow the exact IP address and port. This applies to a Lyrion, Audiobookshelf or other server on your network or on the same computer.

Add the address to the `[plugins]` section of `config.toml`:

```toml
[plugins]
allowed_private_addresses = ["192.168.1.20:9000"]
```

cliamp checks the IP address that the host name resolves to. A host name such as `nas.local` is not valid in the list. Use the IP address and the port of the server.
For a server on the same computer, add `127.0.0.1` and the port. Restart cliamp after the change.

When the address is not in the list, the error contains `blocked request to non-public address`.

### Saved tracks

Playlists, ♥ favorites and Recently Played keep the tracks of the moved providers.

- Tracks with a `qobuz://`, `tidal://`, `lyrion://`, `telegram:` or `yandex:track:` path play again after you install and set up the plugin. Later versions show the install command when you play such a track without the plugin.
- YouTube, YouTube Music, SoundCloud, Mixcloud and NetEase tracks use a web link as the path. They play through yt-dlp without the plugin.

### Removed commands

| cliamp 2.5 | cliamp 3.0 |
|---|---|
| `cliamp qobuz reset`, `cliamp tidal reset`, `cliamp ytmusic reset` | Delete the credential store of the plugin. See [Clear the sign-in of a plugin](#clear-the-sign-in-of-a-plugin). |
| `cliamp tidal probe`, `cliamp bandcamp probe` | No replacement. |

cliamp 3.0 and 3.1 read the words of a removed command as files to play. For example, `cliamp qobuz reset` fails with `stat audio path "qobuz"`. Later versions print `unknown command or file "qobuz"`.

### Files that cliamp 3.0 does not read

Delete these files of cliamp 2.5 when the plugins work:

- `qobuz_credentials.json`, `tidal_credentials.json`, `ytmusic_credentials.json`, `ytmusic_cache.json` and `ytmusic_classification.json` in the config directory
- `~/.local/share/cliamp/telegram.session`, or the `session_file` of the old `[telegram]` section

## Lua plugins

cliamp 3.0 loads `.wasm` plugins only. It ignores `.lua` files and `init.lua` directories in `~/.config/cliamp/plugins/`. It shows no error for them, and `cliamp plugins list` does not show them.

For each Lua plugin that you use:

1. Find a `.wasm` file in the repository of the plugin. [Community plugins](community-plugins.md) links to each repository.
2. Install the WebAssembly version. Use the repository of the plugin:

   ```sh
   cliamp plugins install user/cliamp-plugin-name
   ```

3. Review the permissions and approve the plugin. An approval of the Lua plugin does not approve the new file.
4. Delete the `.lua` file or the plugin directory.

A WebAssembly plugin with the ID of the Lua plugin keeps the `[plugins.<id>]` settings and the stored data of the Lua plugin.
When a plugin has no WebAssembly version, ask its author or port it yourself. See [Port a Lua plugin](plugin-development.md#port-a-lua-plugin).

### Example plugins

cliamp 2.5 included 4 example Lua plugins: `auto-eq`, `now-playing`, `status-messages` and `webhook`. cliamp 3.0 includes WebAssembly versions with the same IDs and settings.
Build them from the cliamp repository with Go 1.26.12 or later:

```sh
git clone --branch v3.0.0 https://github.com/bjarneo/cliamp.git
cd cliamp
cliamp plugins build plugins/webhook
cliamp plugins install plugins/webhook/webhook.wasm
```

Replace `webhook` with `auto-eq`, `now-playing` or `status-messages`.

## Scripts and remote control

cliamp 3.0 serves version 3 of the remote control protocol. It answers a version 2 request with `invalid_version`. Check these clients:

- Scripts that call `cliamp remote call` or write to `cliamp.sock`
- Status bar modules that read `cliamp status --json`
- Key bindings that call `cliamp remote call`
- Apps that use the protocol

The basic commands keep their names: `play`, `pause`, `toggle`, `stop`, `next`, `prev`, `status`, `volume`, `seek`, `speed`, `shuffle`, `repeat`, `mono`, `eq`, `device`, `theme`, `vis`, `load` and `queue`.

These are the common changes:

| cliamp 2.5 | cliamp 3.0 |
|---|---|
| `cliamp remote call volume.adjust --params '{"value":3}'` | `cliamp volume up 3` |
| `cliamp remote call volume.adjust --params '{"value":-3}'` | `cliamp volume down 3` |
| `cliamp remote call seek.absolute --params '{"value":90}'` | `cliamp seek --to 90` |
| `cliamp remote call save --wait` | `cliamp save` |
| `cliamp remote call <operation> --wait` | `cliamp remote call <method>`. The command waits for the result. |
| `cliamp remote events runtime.state` | `cliamp remote events state` |
| `cliamp status --json \| jq -r .state` | `cliamp status --json \| jq -r .player.state` |

`cliamp status --json` prints the version 3 state. The `track` object has 4 new names: `duration_secs` is now `duration`, `bookmark` is `favorite`, `queue_position` is `play_next` and `realtime` is `live`. The playback fields are in `player`, the queue fields are in `queue` and the settings are in `settings`.
For example, `.volume` is now `.settings.volume`. The [state map](upgrading-ipc-v3.md#state-map) lists each field.

A status bar module can run `cliamp status --watch --json`. The command prints the state at each change, so the module needs no poll interval. See [Waybar, Polybar and i3blocks](headless.md#waybar--polybar--i3blocks-status-modules).

The commands also changed in these ways:

- A command waits up to 10 seconds for its result. cliamp 2.5 waited up to 30 seconds. A command that uses the network or the disk waits up to 5 minutes.
- A command exits with 1 when the call fails, 2 for a usage error and 3 when cliamp does not run.
- `cliamp remote call` takes `key=value` arguments, such as `cliamp remote call player.volume db=-6`.

[Upgrade IPC clients to version 3](upgrading-ipc-v3.md) maps each method, state field and event topic of version 2 to version 3.

## Other changes

- A `cliamp://queue?url=...` link adds the URL after the current track. cliamp 2.5 added it to the end of the queue.
- cliamp checks a playlist file before it saves an edit. It refuses to rewrite a file with an unknown field or a broken section. Files that cliamp 2.5 wrote pass this check.
- To build cliamp from source, use Go 1.26.12 or later.

## Troubleshooting

| Problem | Fix |
|---|---|
| The status line shows a `cliamp plugins install` command. | Run the command. Then run `cliamp setup <id>`. |
| The status line shows that a plugin is disabled or not trusted. | Do the step in the message. Then restart cliamp. |
| cliamp opens cliamp radio, not your default provider. | Install the plugin of the default provider. |
| A plugin cannot connect to your server. The error contains `blocked request to non-public address`. | Allow the IP address and the port. See [Servers on your network](#servers-on-your-network). |
| Qobuz asks for an application ID. | The plugin needs your own Qobuz application. See [Sign in to Qobuz](qobuz.md#sign-in). |
| Tidal sign-in fails with `device authorization failed`. | Run `cliamp plugins update tidal`. Then clear `client_id` in `cliamp setup tidal`, so the plugin uses its built-in client. |
| A saved Qobuz, Tidal, Lyrion, Telegram or Yandex Music track does not play. | Install and set up the plugin of the provider. |
| A SoundCloud Go+ track or another signed-in link does not play. | Install the plugin of the site and set `cookies_from`. |
| A Lua plugin does nothing. | Install its WebAssembly version. See [Lua plugins](#lua-plugins). |
| A script fails with `invalid_version`. | The script sends version 2 requests. Change it to version 3. |
| A call fails with `unknown_method`. | The method has a new name. The error message gives the new name. |
| A status bar module is empty. | Read `.player.state`, not `.state`. |
| `cliamp qobuz reset` fails with `stat audio path` or `unknown command or file`. | Clear the credential store of the plugin. See [Clear the sign-in of a plugin](#clear-the-sign-in-of-a-plugin). |
| A playlist edit fails with `invalid, duplicate or unsupported field`. | Run `cliamp playlist doctor` to find the line. Remove the field from the file. |

### Clear the sign-in of a plugin

A plugin keeps its passwords and tokens in its own file in the config directory. `cliamp plugins remove` does not delete this file. It prints the path. To clear the sign-in of a plugin:

1. Quit cliamp.
2. Delete the credential file of the plugin. Replace `qobuz` with the plugin ID:

   ```sh
   rm ~/.config/cliamp/plugin_$(printf %s qobuz | sha256sum | cut -d' ' -f1)_credentials.json
   ```

   On macOS, use `shasum -a 256` in place of `sha256sum`.
3. Run `cliamp setup qobuz`. Enter the secrets again.

## Return to cliamp 2.5

1. Download the binary for your system from the [v2.5.0 release](https://github.com/bjarneo/cliamp/releases/tag/v2.5.0).
2. Restore the backup of the config directory.
