# Tidal

Install the [Tidal Wasm provider](https://github.com/cliamp/provider-tidal) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-tidal
cliamp setup tidal
cliamp --provider tidal
```

Supply your own Tidal application client ID and client secret for device authorization. Select the provider and press Enter to sign in. Choose `low`, `high`, `lossless` or `hires` for `quality`. The account and track determine the available stream.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.tidal]` for ordinary settings. Enter secrets with `cliamp setup tidal`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-tidal#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
