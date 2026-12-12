# NetEase Cloud Music

Install the [NetEase Cloud Music Wasm provider](https://github.com/cliamp/provider-netease) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-netease
cliamp plugins setup netease
cliamp --provider netease
```

Install `yt-dlp` on the player host. Enter a numeric `user_id` for public playlists or leave it empty for charts. Search uses NetEase Cloud Music. This build does not import private library data from a browser.

Use `[plugins.netease]` for ordinary settings. Enter secrets with `cliamp plugins setup netease`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-netease#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
