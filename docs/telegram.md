# Telegram

Install the [Telegram Wasm provider](https://github.com/cliamp/provider-telegram) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-telegram
cliamp setup telegram
cliamp --provider telegram
```

Register your Telegram client application. Supply its `api_id` and `api_hash` and your phone in international format. Use `password` only for two-step verification. Press Enter in the provider pane to submit your code. `Ctrl+P` selects chats. The guest runs gotd and uses connections restricted to Telegram data centers. It supplies encoded audio chunks to the player. Local native caches and sign-ins do not transfer.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.telegram]` for ordinary settings. Enter secrets with `cliamp setup telegram`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-telegram#configuration) for the settings and [provider migration](providers.md#migration) for older installs.
