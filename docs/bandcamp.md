# Bandcamp

Install the [Bandcamp Wasm provider](https://github.com/cliamp/provider-bandcamp) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-bandcamp
cliamp setup bandcamp
cliamp --provider bandcamp
```

Use the Subsonic credentials from your Bandcamp fan settings. These differ from your account password. The URL defaults to the Bandcamp Subsonic API. Browse purchases, search and edit playlists.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.bandcamp]` for ordinary settings. Enter secrets with `cliamp setup bandcamp`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-bandcamp#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
