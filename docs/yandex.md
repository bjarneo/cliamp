# Yandex Music

Install the [Yandex Music Wasm provider](https://github.com/cliamp/provider-yandex) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-yandex
cliamp plugins setup yandex
cliamp --provider yandex
```

Provide an OAuth token for your Yandex Music account. The plugin lists playlists, liked tracks and the personal wave. It also reports playback and synchronizes favorites. The account determines playback availability.

Use `[plugins.yandex]` for ordinary settings. Enter secrets with `cliamp plugins setup yandex`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-yandex#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
