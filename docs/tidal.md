# Tidal

Install the [Tidal Wasm provider](https://github.com/cliamp/provider-tidal) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-tidal
cliamp setup tidal
cliamp --provider tidal
```

Select the provider and press Enter to sign in. Approve the device code in your browser. Choose `low`, `high`, `lossless` or `hires` for `quality`. The account and track determine the available stream.

The sign-in uses a built-in device client, so you need no Tidal developer account. An app from the TIDAL Developer Portal cannot sign in, because TIDAL allows the device flow only for its own clients. If TIDAL revokes the built-in client, set `client_id` and `client_secret` of another device client in `cliamp setup tidal`.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.tidal]` for ordinary settings. Enter secrets with `cliamp setup tidal`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-tidal#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
