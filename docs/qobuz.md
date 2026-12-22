# Qobuz

Install the [Qobuz Wasm provider](https://github.com/cliamp/provider-qobuz) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-qobuz
cliamp setup qobuz
cliamp --provider qobuz
```

Use a numeric `quality` such as `6` for FLAC. Playback requires an eligible subscription.

Use `[plugins.qobuz]` for ordinary settings. Enter secrets with `cliamp setup qobuz`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-qobuz#configuration) for the settings and [provider migration](providers.md#migration) for older installs.

## Sign in

The plugin needs the ID and the secret of your own Qobuz application. cliamp and the plugin do not contain an application. cliamp 2.5 got these values from the Qobuz web player, and the plugin does not. Without your own application you cannot sign in.

1. Ask Qobuz to register an application for you. You get an application ID and a secret.
2. Run `cliamp setup qobuz`. You can also select this provider under **Provider Plugins** in `cliamp setup`.
3. Enter the application ID and the secret. Set the private key only if the OAuth exchange for your application needs one.
4. Press `Ctrl+S` to save. Press `p` to open the provider.
5. Press `Enter`. Authorize the application in the browser.
