# iBroadcast Integration

Use cliamp to play the music library of your [iBroadcast](https://www.ibroadcast.com/) account through its audio pipeline. EQ, the visualizer, and other effects apply.

cliamp plays iBroadcast tracks with the same buffer-while-playing and `ffmpeg` pipeline as other provider files, so you can seek. Put `ffmpeg` on `PATH`.

## Setup

iBroadcast has no shared app that cliamp can use, so you create your own app once. It takes a minute and needs no code:

1. Open [media.ibroadcast.com](https://media.ibroadcast.com/) and sign in.
2. Open the side menu and click **Apps**.
3. Click **developer** at the bottom of the view and create a new app.
4. For **Grant Type**, pick **Device Code**.
5. Copy the generated `client_id`.

Run `cliamp setup`, select **iBroadcast**, and paste the `client_id`. Or add it to `~/.config/cliamp/config.toml`:

```toml
[ibroadcast]
client_id = "your-ibroadcast-app-client-id"
```

The value can be an environment reference, such as `client_id = "$IBROADCAST_CLIENT_ID"`. The developer page also shows a `client_secret`. A Device Code app does not need it. Set `client_secret` only when sign-in fails with a client error.

Run `cliamp`, select iBroadcast, and press `Enter` to sign in. cliamp shows an `oauth.ibroadcast.com` URL that holds a short code, and opens it in a browser. Approve the device there. The code is valid for about 3 minutes. After you approve it, cliamp stores the tokens in `~/.config/cliamp/ibroadcast_credentials.json`. Later launches refresh them without a message.

cliamp asks only for the `user.library:read` scope. It reads your library and plays it. It does not change your library.

### Bitrate

`bitrate` selects the stream format. If you omit it, cliamp uses `"128"`. Any other value uses `"128"` and writes a warning to the log.

| Value | Format | Account |
|---|---|---|
| `"128"` | MP3 128 kbps | Free or Premium |
| `"96"`, `"192"`, `"256"`, `"320"` | MP3 at that bitrate, transcoded from your upload | Premium |
| `"orig"` or `"original"` | The file as you uploaded it, such as FLAC or MP3 320 | Premium |

```toml
[ibroadcast]
client_id = "your-ibroadcast-app-client-id"
bitrate = "320"
```

A free account streams only at 128 kbps. cliamp does not check your plan, so set a Premium value only on a Premium account.

iBroadcast transcodes `"96"` to `"320"` from the file you uploaded and does not upscale: a 256 kbps upload plays at 256 kbps when you ask for `"320"`.

## Usage

Start cliamp with iBroadcast selected:

```sh
cliamp --provider ibroadcast
```

While cliamp runs, press `I` to open iBroadcast. You can also press `Tab` to focus Source (`SRC`), choose iBroadcast with `Left` `Right` / `h` `l`, and press `Enter`.

The provider pane shows your library:

- **Recently Added**: the 200 tracks you uploaded last.
- **Artists** and **Albums**: open the hierarchical browser, also reachable with `N`. Albums sort by artist, name, upload date, or year.
- **Playlists**: your iBroadcast playlists, including the ones iBroadcast makes.
- **Tags**: your tags that are not archived.

cliamp downloads the whole library once when you select the provider. Browsing and search then work on that copy. Tracks in the iBroadcast trash do not show.

Press `Ctrl+F` while iBroadcast is active to search your library. A track matches when its title, artist, album, or genre contains every word of the query.

## Controls

When focused on the provider panel:

| Key | Action |
|---|---|
| `Up` `Down` / `j` `k` | Navigate |
| `Enter` | Load the selected list or play the selected track |
| `Ctrl+F` | Search your iBroadcast library |
| `Ctrl+R` | Download the library again |
| `N` | Browse artists and albums |
| `Tab` | Return to playback controls, starting at Source when visible ([navigation](keybindings.md#navigation)) |

## Troubleshooting

- **Sign-in fails at once**: Check `client_id` in `[ibroadcast]`. The app must use the Device Code grant type.
- **Code expired**: Press `Enter` on the iBroadcast provider again to get a new code.
- **New uploads do not show**: Press `Ctrl+R` to download the library again.
- **Re-authenticate**: Run `cliamp ibroadcast reset` to clear the stored tokens. Then restart cliamp, select iBroadcast, and sign in again. Changing `client_id` also needs a new sign-in.
- **Long-idle sessions**: cliamp signs each stream URL when the track starts, so queued tracks play after an idle period.

## Requirements

- An iBroadcast account
- An iBroadcast app with the Device Code grant type, for its `client_id`
- `ffmpeg` on `PATH`

## A note on the app

cliamp is a third-party client, not an official iBroadcast app. iBroadcast's developer guidelines say that it approves an app before users can access it. If sign-in to your app is refused, check the app's status on the developer page.
