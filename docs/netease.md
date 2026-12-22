# NetEase Cloud Music

Install the [NetEase Cloud Music Wasm provider](https://github.com/cliamp/provider-netease) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-netease
cliamp setup netease
cliamp --provider netease
```

Install `yt-dlp` and `ffmpeg` on the player host. Enter a numeric `user_id` for public playlists or leave it empty for charts. Search uses NetEase Cloud Music. This build does not import private library data from a browser.

To play songs that need your account, set `cookies_from` to the browser where you are signed in, for example `firefox`.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.netease]` for ordinary settings. Enter secrets with `cliamp setup netease`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-netease#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
