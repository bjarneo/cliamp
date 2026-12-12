# Yandex Music

Install the [Yandex Music Wasm provider](https://github.com/cliamp/provider-yandex) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-yandex
cliamp setup yandex
cliamp --provider yandex
```

Provide an OAuth token for your Yandex Music account. The plugin lists playlists, liked tracks and the personal wave. It also reports playback and synchronizes favorites. The account determines playback availability.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.yandex]` for ordinary settings. Enter secrets with `cliamp setup yandex`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-yandex#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
