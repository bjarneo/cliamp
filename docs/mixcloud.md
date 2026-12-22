# Mixcloud

Install the [Mixcloud Wasm provider](https://github.com/cliamp/provider-mixcloud) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-mixcloud
cliamp setup mixcloud
cliamp --provider mixcloud
```

Install `yt-dlp` and `ffmpeg` on the player host. Browse shows and creators, search genres and save favorites. Configure an optional username or OAuth access token for account views. Separate favorite `styles` with commas. The browser-only New Shows feed is unavailable.

To play shows that need your account, set `cookies_from` to the browser where you are signed in, for example `firefox`.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.mixcloud]` for ordinary settings. Enter secrets with `cliamp setup mixcloud`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-mixcloud#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
