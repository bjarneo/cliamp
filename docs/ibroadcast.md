# iBroadcast

Install the [iBroadcast Wasm provider](https://github.com/cliamp/provider-ibroadcast) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-ibroadcast
cliamp plugins setup ibroadcast
cliamp --provider ibroadcast
```

## Usage

Create a device-code application in your iBroadcast developer settings. Supply `client_id` and, if needed, `client_secret`. Use `128`, `192`, `256`, `320` or `original` for `bitrate`. Select the provider and press Enter to sign in.

Use `[plugins.ibroadcast]` for ordinary settings. Enter secrets with `cliamp plugins setup ibroadcast`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-ibroadcast#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
