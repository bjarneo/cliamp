# Audiobookshelf

Install the [Audiobookshelf Wasm provider](https://github.com/cliamp/provider-audiobookshelf) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-audiobookshelf
cliamp setup audiobookshelf
cliamp --provider audiobookshelf
```

Set `url` to the server base URL. Supply `token` or both `user` and `password`. Use a comma-separated `libraries` list to select libraries. The provider supports books, podcasts, chapters, position and progress reports.

For a local server, add its literal IP and port to `[plugins] allowed_private_addresses` in `config.toml`. For example:

```toml
[plugins]
allowed_private_addresses = ["127.0.0.1:13378"]
```

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.audiobookshelf]` for ordinary settings. Enter secrets with `cliamp setup audiobookshelf`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-audiobookshelf#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
