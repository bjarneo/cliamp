# SoundCloud

Install the [SoundCloud Wasm provider](https://github.com/cliamp/provider-soundcloud) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-soundcloud
cliamp setup soundcloud
cliamp --provider soundcloud
```

Install `yt-dlp` and `ffmpeg` on the player host. Leave `user` empty for search-backed genre lists, or enter a public profile name for tracks, likes and reposts. The player performs searches and media resolution.

To play tracks that need your account, such as SoundCloud Go+ tracks, set `cookies_from` to the browser where you are signed in, for example `firefox`.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.soundcloud]` for ordinary settings. Enter secrets with `cliamp setup soundcloud`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-soundcloud#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
