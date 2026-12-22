# iBroadcast

Install the [iBroadcast Wasm provider](https://github.com/cliamp/provider-ibroadcast) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-ibroadcast
cliamp setup ibroadcast
cliamp --provider ibroadcast
```

## Usage

Create a device-code application in your iBroadcast developer settings. Supply `client_id` and, if needed, `client_secret`. Use `96`, `128`, `192`, `256`, `320` or `original` for `bitrate`. The default is `128`. A higher bitrate needs iBroadcast Premium. Select the provider and press Enter to sign in.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.ibroadcast]` for ordinary settings. Enter secrets with `cliamp setup ibroadcast`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-ibroadcast#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
