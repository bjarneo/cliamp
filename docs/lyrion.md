# Lyrion

Install the [Lyrion Wasm provider](https://github.com/cliamp/provider-lyrion) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-lyrion
cliamp setup lyrion
cliamp --provider lyrion
```

Set `url` to the Lyrion Music Server base URL. Set `user` and `password` if your server requires them. Set `show_unplayable` to `true` to include remote tracks. Search tracks and browse saved playlists, albums and artists.

For a local server, add its literal IP and port to `[plugins] allowed_private_addresses` in `config.toml`. For example:

```toml
[plugins]
allowed_private_addresses = ["127.0.0.1:9000"]
```

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.lyrion]` for ordinary settings. Enter secrets with `cliamp setup lyrion`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-lyrion#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
