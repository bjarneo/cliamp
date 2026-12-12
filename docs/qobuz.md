# Qobuz

Install the [Qobuz Wasm provider](https://github.com/cliamp/provider-qobuz) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-qobuz
cliamp setup qobuz
cliamp --provider qobuz
```

Supply your registered Qobuz application ID and secret. Set the private key if the OAuth exchange for your application needs one. Select the provider and press Enter to authorize it in the browser. Use a numeric `quality` such as `6` for FLAC. Playback requires an eligible subscription.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.qobuz]` for ordinary settings. Enter secrets with `cliamp setup qobuz`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-qobuz#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
