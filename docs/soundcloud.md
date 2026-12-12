# SoundCloud

Install the [SoundCloud Wasm provider](https://github.com/cliamp/provider-soundcloud) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-soundcloud
cliamp plugins setup soundcloud
cliamp --provider soundcloud
```

Install `yt-dlp` on the player host. Leave `user` empty for search-backed genre lists, or enter a public profile name for tracks, likes and reposts. The player performs searches and media resolution.

Use `[plugins.soundcloud]` for ordinary settings. Enter secrets with `cliamp plugins setup soundcloud`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-soundcloud#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
