# Music providers

cliamp includes local music, streams and links, radio, podcasts, Spotify, Navidrome, Jellyfin, Emby and Plex. Run `cliamp setup` to configure a native service.

The following providers ship as independent WebAssembly files. Each one has a repository in the [cliamp organization](https://github.com/cliamp) on GitHub.
Each repository includes source, tests, setup instructions and an installable file.
You install plugins at your own risk. Review the source and permissions before you approve a plugin.

```sh
cliamp plugins install cliamp/provider-lyrion
cliamp setup lyrion
cliamp --provider lyrion
```

| Provider | ID | Repository |
|---|---|---|
| [Audiobookshelf](audiobookshelf.md) | `audiobookshelf` | [cliamp/provider-audiobookshelf](https://github.com/cliamp/provider-audiobookshelf) |
| [Bandcamp](bandcamp.md) | `bandcamp` | [cliamp/provider-bandcamp](https://github.com/cliamp/provider-bandcamp) |
| [iBroadcast](ibroadcast.md) | `ibroadcast` | [cliamp/provider-ibroadcast](https://github.com/cliamp/provider-ibroadcast) |
| [Lyrion](lyrion.md) | `lyrion` | [cliamp/provider-lyrion](https://github.com/cliamp/provider-lyrion) |
| [Mixcloud](mixcloud.md) | `mixcloud` | [cliamp/provider-mixcloud](https://github.com/cliamp/provider-mixcloud) |
| [NetEase Cloud Music](netease.md) | `netease` | [cliamp/provider-netease](https://github.com/cliamp/provider-netease) |
| [Qobuz](qobuz.md) | `qobuz` | [cliamp/provider-qobuz](https://github.com/cliamp/provider-qobuz) |
| [SoundCloud](soundcloud.md) | `soundcloud` | [cliamp/provider-soundcloud](https://github.com/cliamp/provider-soundcloud) |
| [Telegram](telegram.md) | `telegram` | [cliamp/provider-telegram](https://github.com/cliamp/provider-telegram) |
| [Tidal](tidal.md) | `tidal` | [cliamp/provider-tidal](https://github.com/cliamp/provider-tidal) |
| [Yandex Music](yandex.md) | `yandex` | [cliamp/provider-yandex](https://github.com/cliamp/provider-yandex) |
| [YouTube Music](youtube-music.md) | `ytmusic` | [cliamp/provider-ytmusic](https://github.com/cliamp/provider-ytmusic) |

Find installed services under **Provider Plugins** in `cliamp setup`. Press `/` to filter by name. For a service that is not installed, the filter shows the install command. Press `Ctrl+S` to save.
Press `p` to open the provider or `d` to make it the default. **Startup & Folders** lists individual views.
Some providers open a page in your browser to sign in. If you closed the page, select the provider again and press Enter for a new one.
cliamp compiles a provider plugin when you first use it after a start. On a slow computer, the first list can take more than a minute.
The YouTube Music module supplies three views: `yt`, `youtube` and `ytmusic`. `abs` selects the Audiobookshelf module.
Direct links and public `yt-dlp` search work without a provider plugin.
Playlists, ♥ favorites and Recently Played keep the tracks of a plugin that you remove. When such a track needs the plugin, the error shows the install command.

To add a service that is not in the table, write a provider plugin in your own repository. See [Add a music provider](plugin-development.md#add-a-music-provider).

## Migration

For all the changes of cliamp 3, see [Upgrade from cliamp 2.5 to 3.0](upgrading-to-v3.md).

1. Install the provider with `cliamp plugins install cliamp/provider-lyrion`. Replace `lyrion` with the ID in the table.
2. Run `cliamp setup lyrion`. The plugin reads `[plugins.lyrion]` and its own credential store.
3. For a private server, add its exact IP and port to `allowed_private_addresses` under `[plugins]`.
4. Restart cliamp. Select the provider to sign in if necessary.

cliamp ignores old provider sections and leaves their values on disk. It does not give prior credentials or sessions to downloaded code.
Keep `expand_playlist` at the top level. The old YouTube setting still works if the top-level option is absent.

Update with `cliamp plugins update lyrion`. To look for new versions first, run `cliamp plugins update --check`. To install a file that you built locally, use `cliamp plugins install ./lyrion.wasm`. If the provider is already installed, run `cliamp plugins remove lyrion` first.
Each new version requires approval for its content and permissions. See [plugin management](plugins.md#plugin-commands).
