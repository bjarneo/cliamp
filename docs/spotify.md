# Spotify Integration

Use Cliamp to stream your [Spotify](https://www.spotify.com/) library from the terminal. You need a [Spotify Premium](https://www.spotify.com/premium/) account.

Cliamp supports two playback backends under `[spotify]`:

| Feature | `librespot` default | `soloist` optional |
|---|---|---|
| Audio quality | Up to 320 kbps Ogg Vorbis | Up to 24-bit 44.1 kHz lossless FLAC where supported |
| External binary | None | Official Spotify Soloist binary, 90-day build lifetime |
| Audio key refusals | Affected accounts fail with `aes key with code 1` | Plays through the official Spotify playback engine |
| EQ, visualizers, mono, device switching | Linux, macOS, and Windows | Linux with PipeWire capture and macOS 14.2 or later with a Core Audio tap. Direct OS output on Windows |
| Authentication | Browser OAuth | One-time Spotify Connect pairing and single-step Web API OAuth |
| Song radio | Supported | Not available |

> **Windows:** Every Windows source build needs CGO enabled and the MSYS2 MinGW64 toolchain because the Spotify provider is compiled in even when it is not configured. See [Building from source](../README.md#building-from-source) in the README. Pre-built Windows binaries from Releases include Spotify support.
>
> **Quick start:** Run `cliamp setup spotify` and follow the prompts. Choose the built-in `librespot` backend for zero external dependencies, or choose **Spotify Soloist** for lossless audio and accounts that receive audio key refusals.

## Setup

### Recommended: bring your own client ID

Register a Spotify Developer app. Set its `client_id` in `~/.config/cliamp/config.toml`:

```toml
[spotify]
client_id = "your_client_id_here"
bitrate = 320
```

To register an app:

1. Go to [developer.spotify.com/dashboard](https://developer.spotify.com/dashboard) and sign in.
2. Click **Create app**.
3. Enter a name, such as "cliamp", and a description.
4. Add `http://127.0.0.1:19872/login` as a **Redirect URI**.
5. Select **Web API** under "Which API/SDKs are you planning to use?".
6. Click **Save**.
7. Open the app **Settings** and copy the **Client ID**.

`bitrate` is optional. If omitted, cliamp uses `320`. Supported values are `96`, `160`, and `320`. Values less than or equal to zero use `320`. cliamp rounds other positive values to the nearest supported bitrate.

Run `cliamp`, select Spotify, and press Enter to sign in. With your own `client_id`, the browser completes two authorization steps in one tab: one for Web API access and one for playback. The built-in client path needs one step. cliamp stores credentials in `~/.config/cliamp/spotify_credentials.json`. Later launches refresh them without a message.

### Personal tier search page size

A registered app starts in the Personal tier of Spotify. Until December 2026, Spotify called this tier Development Mode. See the Spotify [Web API changelog](https://developer.spotify.com/documentation/web-api/references/changes/december-2026) for the current rules.

`/v1/search` accepts at most **10 results per request** from an app in the Personal tier. A larger request returns `400 "Invalid limit"`. This does not mean search is blocked. Cliamp uses `offset` to page results in groups of 10. <kbd>Ctrl+F</kbd> asks for 20 results of each kind — albums, tracks, episodes, and shows — so an app in the Personal tier fetches them as two pages of 10.

### Alternative: built-in shared client ID

To use no registered app, omit the `client_id` line:

```toml
[spotify]
bitrate = 320
```

cliamp uses a built-in `client_id`. [librespot](https://github.com/librespot-org/librespot) and [spotify-player](https://github.com/aome510/spotify-player) use the same client ID.

> **Shared rate limit:** The built-in `client_id` is shared by librespot, spotify-player, and cliamp users worldwide. Spotify applies its per-app quota globally. A busy pool can cause `429 Too Many Requests` during search or playlist loading. Cliamp retries with backoff. Persistent 429 errors indicate a busy pool. Your own `client_id` has a separate quota.

### Sign in on a remote machine

The sign-in callback listens on `127.0.0.1:19872` of the machine that runs cliamp. When cliamp runs on a remote machine over SSH, the browser on your computer cannot reach this callback. To sign in, forward the port from your computer to the remote machine:

```sh
ssh -L 19872:127.0.0.1:19872 user@remote-host
```

1. Connect with the command above.
2. In this SSH session, run `cliamp`, select Spotify, and press `Enter`.
3. Open the sign-in URL from the provider panel in the browser on your computer. The panel wraps a long URL over several rows. In a terminal that supports OSC 8 hyperlinks, click any row of the URL to open the full URL. Some terminals need a modifier key, such as `Ctrl` or `Cmd`. In other terminals, join the rows when you copy them. cliamp also writes the URL to `~/.config/cliamp/cliamp.log` on the remote machine.
4. Approve the sign-in. Spotify sends the browser to `http://127.0.0.1:19872/login`, and SSH forwards this request to cliamp on the remote machine.

If another program on the remote machine uses port `19872`, cliamp uses a free port with the built-in `client_id`. The footer shows the number of this port. Keep cliamp open, and forward this port from a second terminal.

cliamp stores the credentials on the remote machine. You need the forwarded port again only for a new sign-in.

## Spotify Soloist backend

[Spotify Soloist](https://developer.spotify.com/documentation/soloist) is the official headless Spotify player from Spotify. Use it in place of `go-librespot` when you want lossless FLAC audio or when your account receives audio key refusals.

Supported systems are Linux on `amd64`, `arm64`, and `arm`, macOS on Apple Silicon `arm64`, and Windows on `amd64`. Spotify does not publish a Soloist build for Intel macOS or for Windows on `arm64`. On Windows on `arm64`, use the default `librespot` backend.

### Set up Spotify Soloist

1. Open [developer.spotify.com/dashboard/soloist](https://developer.spotify.com/dashboard/soloist) and generate a personal Soloist API key with a Premium account.
2. Run `cliamp setup spotify` and select **Spotify Soloist**.
3. Enter your Soloist API key, or enter `$SOLOIST_API_KEY` to read it from the environment.
4. Enter an optional Developer app `client_id` if you want a private Web API search and library quota.
5. Accept the prompt to download and install the official Soloist binary from Spotify.
6. Accept the pairing prompt, open Spotify on a phone or computer on the same local network, and pick your device name in the device picker.

To configure `[spotify]` directly in `~/.config/cliamp/config.toml`, add these lines:

```toml
[spotify]
backend = "soloist"
soloist_api_key = "${SOLOIST_API_KEY}"
soloist_quality = "lossless"
soloist_device = "cliamp"
# Optional: set your own Developer app client_id for a private Web API quota
# client_id = "your_client_id_here"
```

Then install and pair Soloist from the terminal:

```sh
cliamp spotify soloist install
cliamp spotify soloist pair
```

Settings in `[spotify]` for Soloist:

| Key | Default | Description |
|---|---|---|
| `backend` | `librespot` | Playback backend: `librespot` or `soloist`. |
| `soloist_api_key` | unset | Personal Soloist API key. Falls back to `SOLOIST_API_KEY` in the environment. |
| `soloist_quality` | `lossless` | Requested quality: `normal`, `high`, `very_high`, or `lossless`. |
| `soloist_device` | `cliamp` | Spotify Connect device name shown during pairing. |
| `soloist_path` | unset | Explicit path to the `soloist` binary. Blank uses `~/.local/share/cliamp/soloist/soloist` or `PATH`. |
| `soloist_capture` | auto | PCM capture: PipeWire on Linux, a Core Audio tap on macOS. Set to `false` to play directly through OS audio. |

By default, cliamp requests lossless FLAC on metered and unmetered connections and asks Soloist to disable automatic quality downgrades.
If cliamp cannot apply the audio settings, it reports an error before it starts Soloist.
`cliamp spotify soloist status` shows the requested quality.
When Soloist reports the current track's codec, cliamp shows it below the title, for example `Spotify · FLAC · Lossless · 44.1 kHz`.
Only a confirmed FLAC stream gets the `Lossless` label. A sample rate alone does not identify the codec.
If Soloist omits the codec, check **Playing quality** in Spotify Connect.
Lossless availability depends on your plan and the track.

With `backend = "soloist"`, cliamp opens one browser OAuth tab for the Spotify Web API to browse playlists, saved albums, search, Liked Songs, and lyrics. It does not open a `go-librespot` playback session. Cliamp owns the queue, disables Soloist shuffle and repeat, handles Spotify track relinking, stops Spotify Autoplay when a track finishes, and plays Spotify tracks alongside local files, radio, and other providers in one queue.

> **API key privacy:** Keep your Soloist API key private. Prefer `soloist_api_key = "${SOLOIST_API_KEY}"` or `SOLOIST_API_KEY` in your shell environment rather than committing a raw key to dotfiles. Cliamp never writes the key to `cliamp.log` or status output.
>
> Cliamp gives the key to Soloist as a command-line argument. While Soloist runs or pairs, other users of the same machine can read the key there, for example with `ps aux`. If you share the machine with users that you do not trust, use `backend = "librespot"`, which needs no key.

### Soloist audio routing

Spotify Soloist has no raw PCM stdout mode. It outputs audio to the operating system audio server: PipeWire or PulseAudio on Linux, Core Audio on macOS, and WASAPI on Windows.

| Feature | Linux with PipeWire capture, macOS with the Core Audio tap | Windows and direct mode |
|---|---|---|
| Play, pause, stop, seek, volume, progress | Yes | Yes |
| Queue advance across mixed providers | Yes | Yes |
| Synced lyrics, playlists, search, favorites, IPC | Yes | Yes |
| Lossless FLAC audio | Yes | Yes |
| Visualizers | Yes, they follow the audio | A random animation that does not follow the audio |
| 10-band EQ and mono output | Yes | No |
| Playback speed | No, always 1.0x | No, always 1.0x |
| Gapless playback | No | No |
| Cliamp output device switching | Yes | Linux direct forwards `audio_device` at start |

- **Linux with PipeWire**: When `pactl` and `parec` or `pw-record` are installed and PipeWire responds, cliamp creates a private virtual sink and captures raw 44.1 kHz float32 stereo PCM into its Beep audio pipeline. The 10-band EQ, all visualizers, mono output, volume, and output device switching work as they do for local files. Set `soloist_capture = false` to bypass PipeWire capture and send Soloist audio straight to the OS output device.
- **macOS 14.2 or later**: After you allow the [System Audio Recording permission](#macos-system-audio-recording-permission), cliamp reads the audio of the Soloist process through a Core Audio process tap. While cliamp reads the tap, macOS mutes the direct output of Soloist, so you hear the audio only through cliamp. The PCM enters the Beep audio pipeline at the sample rate of the output device. The 10-band EQ, all visualizers, mono output, volume, and output device switching work as they do for local files. Set `soloist_capture = false` to send Soloist audio straight to Core Audio.
- **Windows, earlier macOS versions, and direct mode**: Soloist plays straight to WASAPI, Core Audio, PipeWire, or PulseAudio without routing PCM through cliamp. The visualizers show a random animation that does not follow the audio, and cliamp EQ, mono, and playback speed do not process the audio. Use `backend = "librespot"` if you need visualizers and EQ on Windows and your account does not receive audio key refusals. On Linux in direct mode, cliamp forwards `audio_device` to Soloist with `--pipewire-device`.

When cliamp captures the audio, it stops Soloist and the capture after 5 minutes without a Spotify track. The next Spotify track starts them again.

#### macOS System Audio Recording permission

**What cliamp asks.** The first time you start cliamp with `backend = "soloist"` on macOS 14.2 or later, macOS shows a prompt for `cliamp` before the player opens. The prompt comes from macOS and is for the **System Audio Recording** permission.

**Why cliamp asks.** Soloist sends its audio straight to Core Audio, so cliamp cannot see the samples. cliamp reads them through a Core Audio tap, and macOS protects each tap with this permission. cliamp uses the samples for these functions only:

- The visualizers, which draw the audio.
- The 10-band EQ, mono output, and the cliamp volume, which change the audio before you hear it.

**What cliamp reads.** cliamp taps only the Soloist process that it started. It does not read the microphone, and it does not read the audio of other apps. The samples stay in memory on your computer. cliamp does not save them and does not send them to a server.

**If you click Allow.** cliamp starts with the capture active. The visualizers follow the music and the EQ works.

**If you click Don't Allow.** cliamp starts as usual and plays Spotify through Soloist directly. Playback, the queue, lyrics, and search work. The EQ and mono output do not process Spotify audio. The visualizers show a random animation that does not follow the music, because cliamp has no samples to draw.

**To change your answer.** Open **System Settings > Privacy & Security > Screen & System Audio Recording** and change the entry for `cliamp`. Then restart cliamp. If `cliamp` is not in the list, run `tccutil reset AudioCapture`. macOS then asks again at the next start of cliamp. This command resets the answer of all apps for this permission, so other apps that record system audio also ask again. To skip the capture without an answer, set `soloist_capture = false`.

macOS connects the permission to the cliamp binary and its path. After an update of cliamp, macOS asks again at the next start. `cliamp spotify soloist status` shows the audio mode and the state of the permission.

The capture runs in a helper process, `cliamp spotify soloist tap`, that cliamp starts and stops. The helper reads only a Soloist process that the same cliamp started. Do not run it yourself.

### Manage, update, and switch back

Spotify Soloist builds expire 90 days after release. Cliamp logs a warning when 7 days or fewer remain and stops playback with an error when the build expires.

```sh
cliamp spotify soloist install         # prompt and install the official binary
cliamp spotify soloist install --yes   # install without prompting
cliamp spotify soloist update          # download a newer build after expiry
cliamp spotify soloist pair            # pair or re-pair through Spotify Connect
cliamp spotify soloist status          # inspect binary, expiry, pairing, and audio mode
```

Cliamp stores the managed binary, paired Connect session data, and a 512 MB bounded playback cache under `~/.local/share/cliamp/soloist/`. Updating the binary keeps your API key and Connect pairing.

When `soloist_path` names your own copy of Soloist, `install` and `update` stop with an error, because they write only the managed binary. Put a newer build at that path, or remove `soloist_path` and run the command again.

To switch back to `go-librespot`, set `backend = "librespot"` or remove `backend` from `[spotify]`, or re-run `cliamp setup spotify`. Your Soloist binary and Connect pairing stay on disk for later use.

## Usage

After authentication, Spotify appears in the provider list. Press `Esc`/`b` to open the provider browser and select Spotify.

The provider panel lists your Spotify playlists and saved albums. Use the arrow keys to select one and press `Enter` to load it. Tracks stream through the cliamp audio pipeline. EQ, the visualizer, mono, and other effects work as they do for local files.

Cliamp opens each Spotify stream in the background and shows `Buffering...` until audio starts. The UI stays responsive while it waits. After a seek to a part that is not loaded, cliamp plays silence until the audio arrives. If the connection drops mid-track, cliamp plays the loaded audio and then silence. It reconnects and resumes at the same position. After 5 failed attempts, it moves to the next track.

## Controls

When focused on the provider panel:

| Key | Action |
|---|---|
| `Up` `Down` / `j` `k` | Navigate playlists |
| `Enter` | Load the selected playlist. On the sign-in prompt, sign in. |
| `Ctrl+R` | Reload playlists and tracks from Spotify |
| `Tab` | Return to playback controls, starting at Source when visible ([navigation](keybindings.md#navigation)) |
| `Esc` / `b` | Return to the playlist |

After you load a playlist, Cliamp returns to the standard playlist view. Use the usual controls for seek, volume, EQ, shuffle, repeat, queue, search, and lyrics.

Large playlists fill in as they load. Cliamp shows the first tracks, appends the remaining pages in the background, and stays usable while the list arrives. The load continues when you switch to another source.

## Playlists and albums

The provider lists both playlists and saved albums in the Spotify library. Playlists include those you created and saved, or followed. If a public playlist is missing, open Spotify and click **Save** first.

Spotify lets apps read the tracks of a user playlist that your account can open. A playlist that belongs to Spotify can fail to open. To play it, add its tracks to your own playlist in Spotify.

Saved albums appear under a **Saved albums** section, labelled `Artist - Album` and sorted alphabetically by artist. These are the albums in **Your Library**. To add one, open the album in Spotify and click **Save**. Selecting a saved album loads all of its tracks in disc and track order.

An album in the <kbd>Ctrl+F</kbd> results is added to the end of the playlist when you press `Enter`, and its first track starts. Press `R` instead to replace the playlist with the album. When the playlist is not empty, `R` asks first, and `Enter` confirms.

## Add tracks to a playlist

In the <kbd>Ctrl+F</kbd> results, select a track and press `w`. The picker lists only the playlists that you own or collaborate on. Select `+ New Playlist...` to create a private playlist. If the add fails, the error shows on the picker.

## Favorites and Liked Songs

Press `f` on a Spotify track to toggle its favorite ♥. cliamp saves the favorite
locally and also saves the track to **Liked Songs**. Press `f` again to remove
the favorite and remove the track from Liked Songs. The key works in the
playlist, the Local playlists, and `Ctrl+F` results.

cliamp calls `PUT` and `DELETE /v1/me/library` with the `user-library-modify`
scope, which cliamp requests at sign-in. The local favorite is the source of
truth. If Spotify rejects the call, the local favorite stays and the status bar
shows a warning. To fix a scope error, run `cliamp spotify reset` and sign in
again. A like that you add in the Spotify app does not appear as a favorite in
cliamp. Episodes stay local favorites only.

## Podcasts

Press `Ctrl+F` to search Spotify for a show or episode. Under **Tracks**, matching episodes appear alongside songs. Under **Podcasts**, press `Enter` on a show to browse its episodes. Choose **More episodes…** to extend the list or press `Backspace` to return to the search results. Press `Enter` on an episode to play it. Playlists can include both songs and episodes.

## Troubleshooting

- **"OAuth failed"**: Ensure the Spotify dashboard redirect URI is exactly `http://127.0.0.1:19872/login`, without a trailing slash. The temporary callback server listens only on this local address and does not accept connections from the network. On a remote machine, see [Sign in on a remote machine](#sign-in-on-a-remote-machine).
- **`port 19872 is busy`**: Another program uses the port of the sign-in callback. With your own `client_id`, Spotify accepts only the port of the registered redirect URI. Close the other program, then press `Enter` again. With the built-in `client_id`, cliamp uses a free port instead.
- **Two authorization steps**: This is expected with your own `client_id`. After you approve Web API access, the same browser tab redirects to create a playback credential with the required Spotify built-in identity.
- **Playlist not showing**: Save or follow the playlist in Spotify. The provider lists only library playlists.
- **Playback issues**: Spotify integration needs a Premium account. Free accounts cannot stream.
- **Re-authenticate**: When cliamp asks you to sign in, select Spotify and press `Enter`. If the sign-in fails, the prompt stays, so press `Enter` again to retry. To clear stored credentials, run `cliamp spotify reset`. This is the same as deleting `~/.config/cliamp/spotify_credentials.json`.
- **Expired or revoked authorization**: When Spotify rejects the access token with `401 Unauthorized` or revokes the refresh token, cliamp asks for a new sign-in. The provider list and playback both show the prompt. Press `Enter` on the prompt to sign in again. If another source is open when a track needs the sign-in, the status line names Spotify. Open Spotify to see the prompt. You do not need to restart cliamp.
- **`Spotify refused the audio key for this track`**: Spotify accepted the sign-in but refused the audio key of the track. `cliamp.log` shows `failed retrieving aes key with code 1`. On some accounts, Spotify refuses the key for every track under `go-librespot`. Switch to the official [Spotify Soloist backend](#spotify-soloist-backend) with `cliamp setup spotify` to play these accounts.
- **`Soloist binary not found`**: Run `cliamp spotify soloist install` or `cliamp setup spotify` to download the official binary, or set `soloist_path` to an existing executable.
- **`Soloist build expired`**: Spotify Soloist builds expire 90 days after release and exit with code `10`. Run `cliamp spotify soloist update` to download a newer build. If you set `soloist_path`, put a newer build at that path. Your API key and Connect pairing stay intact.
- **`Soloist check failed`** in the setup, or **`Version:  unknown`** in `cliamp spotify soloist status`: Soloist does not start. The message gives the reason, for example a missing library or a binary for another CPU architecture. Remove the cause, or run `cliamp spotify soloist update` to download the official build again.
- **`Soloist is not paired`**: Run `cliamp spotify soloist pair` and select the device name in the Spotify app on the same local network. If the device does not appear, confirm both devices share the same LAN, check that your router or VPN does not block mDNS on UDP port 5353, and allow `soloist.exe` through Windows Firewall.
- **`Soloist did not log in to Spotify within 10s`**: Soloist is paired but does not reach Spotify. Check the network connection and play the track again. If the error stays while the network works, run `cliamp spotify soloist pair`.
- **`another Soloist process is already using cliamp's Soloist data directory`**: Close the other cliamp or Soloist process that uses `~/.local/share/cliamp/soloist/data`. After a crash of cliamp on macOS or Windows, Soloist can still run. Stop the `soloist` process in that case.
- **`Soloist API key is missing`**: Generate a key at [developer.spotify.com/dashboard/soloist](https://developer.spotify.com/dashboard/soloist) and set `soloist_api_key` in `[spotify]` or `SOLOIST_API_KEY` in the environment.
- **Visualizer does not follow the music and EQ has no effect with Soloist on Windows**: This is expected. Soloist sends audio straight to WASAPI without passing PCM samples through cliamp, so cliamp visualizers, EQ, mono, and speed do not process it. If your account does not receive audio key refusals, set `backend = "librespot"` to route Spotify through cliamp's Beep pipeline with full visualizers and EQ.
- **Visualizer does not follow the music and EQ has no effect with Soloist on macOS**: Run `cliamp spotify soloist status` to inspect the active audio mode. The Core Audio tap requires macOS 14.2 or later, the [System Audio Recording permission](#macos-system-audio-recording-permission) for `cliamp`, and `soloist_capture` not set to `false`. Restart cliamp after you change the permission.
- **No EQ or visualizer with Soloist on Linux**: Run `cliamp spotify soloist status` to see the active audio mode and what the capture needs. PipeWire PCM capture requires `pactl` plus `parec` or `pw-record` on `PATH` and a running PipeWire server, and requires `soloist_capture` not set to `false`.
- **`403` when you open a followed playlist**: Spotify does not let the app read this playlist. Add the tracks to your own playlist in Spotify, then open that playlist.
- **`429 Too Many Requests`, including `rate-limited on /v1/me`**: Spotify accepted the credentials and throttled the *app*, so re-authenticating does not help. With the built-in `client_id`, the quota is shared with librespot- and spotify-player-based clients worldwide, and a busy pool limits every client that uses it. Cliamp retries with exponential backoff, honoring `Retry-After`. If `Retry-After` is longer than 1 minute, cliamp shows the error at once and does not wait. A `Retry-After` of hours (for example `86400`) means the app has no quota left for that window: register a developer app and set `client_id` in `[spotify]`. Your app has a separate quota.
- **`web api answered 503`, or a different `5xx` status**: Spotify has a problem on its side. Cliamp sends a read request up to 3 more times, after 1, 2 and 4 seconds. If the error stays, press <kbd>Ctrl+R</kbd> later.
- **`400 "Invalid limit"` on <kbd>Ctrl+F</kbd>**: Spotify limits `/v1/search` to 10 results per request for an app in the Personal tier. Cliamp pages results automatically. This error means the limit is now less than 10. Open an issue.

## Requirements

- Spotify Premium account
- A registered app at [developer.spotify.com/dashboard](https://developer.spotify.com/dashboard) is **optional**: cliamp has a built-in fallback `client_id`
- Built-in `librespot` backend: no extra system dependencies beyond cliamp itself
- Optional `soloist` backend: a personal Soloist API key from [developer.spotify.com/dashboard/soloist](https://developer.spotify.com/dashboard/soloist), the official `soloist` binary installed by `cliamp setup spotify` or `cliamp spotify soloist install`, and `pactl` plus `parec` or `pw-record` on Linux for PipeWire PCM capture
