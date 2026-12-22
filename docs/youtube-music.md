# YouTube Music

Install the [YouTube Music Wasm provider](https://github.com/cliamp/provider-ytmusic) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-ytmusic
cliamp setup ytmusic
cliamp --provider ytmusic
```

Install `yt-dlp` and `ffmpeg` on the player host. Use `cookies_from` for the configured browser or enter a Google Desktop OAuth client ID and secret with the YouTube Data API enabled. The same module supplies `yt`, `youtube` and `ytmusic`. Press `Y` to cycle views. Public search does not require sign-in.

The `yt`, `youtube` and `ytmusic` flags select the combined, video and music views. `--no-expand-playlist` still applies to direct URLs.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.ytmusic]` for ordinary settings. Enter secrets with `cliamp setup ytmusic`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-ytmusic#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
