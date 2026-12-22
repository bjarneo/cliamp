# YouTube Music

Install the [YouTube Music Wasm provider](https://github.com/cliamp/provider-ytmusic) with a cliamp build that supports standalone providers.

```sh
cliamp plugins install cliamp/provider-ytmusic
cliamp setup ytmusic
cliamp --provider ytmusic
```

Install `yt-dlp` and `ffmpeg` on the player host. For your own playlists, set `cookies_from` to the browser where you are signed in, for example `firefox`, or [sign in with Google](#sign-in-with-google). The same module supplies `yt`, `youtube` and `ytmusic`. Press `Y` to cycle views. Public search does not require sign-in.

The `yt`, `youtube` and `ytmusic` flags select the combined, video and music views. `--no-expand-playlist` still applies to direct URLs.

You can also select this provider under **Provider Plugins** in `cliamp setup`. Press `Ctrl+S` to save. Press `p` to open the provider.

Use `[plugins.ytmusic]` for ordinary settings. Enter secrets with `cliamp setup ytmusic`.
Restart the player after setup. See the [repository](https://github.com/cliamp/provider-ytmusic#configuration) for the settings and [provider migration](providers.md#migration) for older installs.

## Sign in with Google

The plugin needs your own Google client for this sign-in. `cookies_from` does not need one.

1. Open the [Google Cloud console](https://console.cloud.google.com/). Create a project or select one.
2. Open **APIs & Services > Library**. Enable **YouTube Data API v3**.
3. Open **Google Auth platform** and click **Get started**. Select the audience **External**.
4. Under **Audience**, add your Google account as a test user.
5. Under **Clients**, create a client of the type **Desktop app**. Copy the client ID and the client secret.
6. Run `cliamp setup ytmusic` and enter both values. Press `Ctrl+S` to save. Press `p` to open the provider.
7. Press `Enter`. Sign in with the browser.

Google ends this sign-in after 7 days while the project has the status **Testing**. Sign in again, or publish the app under **Audience**.
