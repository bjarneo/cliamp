# Yandex Music

Install the [Yandex Music Wasm provider](https://github.com/cliamp/provider-yandex) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-yandex
cliamp setup yandex
cliamp --provider yandex
```

To get an OAuth token, open this URL in a browser and authorize the official Yandex Music client:

```text
https://oauth.yandex.ru/authorize?response_type=token&client_id=23cabbbdc6cd418abb4b39c32c41195d
```

The browser then shows the token in the address bar, after `#access_token=`. Enter it in `cliamp setup yandex`. Keep the token private.

The plugin lists playlists, liked tracks and the personal wave. It also reports playback and synchronizes favorites. The account determines playback availability.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.yandex]` for ordinary settings. Enter secrets with `cliamp setup yandex`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-yandex#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
