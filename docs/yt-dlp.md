# YouTube, SoundCloud, Mixcloud, NetEase, Bandcamp and Bilibili

Install [yt-dlp](https://github.com/yt-dlp/yt-dlp) and [ffmpeg](https://ffmpeg.org/), then play YouTube, SoundCloud, Mixcloud, NetEase, Bandcamp, and Bilibili URLs:

```sh
cliamp https://www.youtube.com/watch?v=dQw4w9WgXcQ
cliamp https://soundcloud.com/artist/track
cliamp https://www.mixcloud.com/creator/show-name/
cliamp 'https://music.163.com/#/song?id=1973665667'
cliamp https://artist.bandcamp.com/album/name   # public quality; see note below
cliamp https://www.bilibili.com/video/BV1xxxxxxxxx
cliamp https://space.bilibili.com/uid/lists/id  # season/series playlists
```

You can play playlists and albums. Press `Ctrl+S` to download the current track to the [download directory](configuration.md#download-directory), `~/Music/cliamp` by default.

> **Bandcamp note:** pasted Bandcamp URLs play at public stream quality through yt-dlp. To browse and stream your *purchased* Bandcamp collection, use the dedicated [Bandcamp provider](bandcamp.md) instead — it uses Bandcamp's official Subsonic API and needs no yt-dlp.

A NetEase playlist URL loads at most 500 tracks, because yt-dlp lists no more. The [NetEase provider](netease.md) loads every track of a playlist. To see the playlists of an account in it, set `user_id` to the ID of the account.

You can also play live streams, such as 24/7 YouTube lofi radios. They have no audio-only formats. cliamp uses the best muxed stream and plays only its audio track. When the connection of a live stream ends, cliamp reconnects. This also applies to live-stream URLs used as stations in `radios.toml`.

A YouTube video with an age limit needs your sign-in. Set `cookies_from` in the [YouTube Music provider](youtube-music.md). yt-dlp then sends your browser cookies for each YouTube link.

## Search

Search from the command line. cliamp loads the first match. Add `--auto-play` to play it at once:

```sh
cliamp search "never gonna give you up"       # search YouTube
cliamp --auto-play search-sc "lofi beats"      # search SoundCloud and play the match
```

In the TUI, press `Ctrl+F` to search the active provider. This searches YouTube for YouTube/YT-Music, SoundCloud for SoundCloud, Mixcloud for Mixcloud, and NetEase for NetEase. These providers have signed-in playback guides: [SoundCloud](soundcloud.md), [Mixcloud](mixcloud.md), and [NetEase](netease.md).

## Choosing which yt-dlp to run

By default cliamp runs the first `yt-dlp` on your `PATH`. Some distributions
ship a yt-dlp that is months behind upstream, and YouTube stops working with
old versions quickly. Point cliamp at a current binary instead of shadowing the
packaged one.

Place `ytdlp_path` at the top level, before the first `[section]` header:

```toml
# ~/.config/cliamp/config.toml
ytdlp_path = "~/.local/bin/yt-dlp"
```

`CLIAMP_YTDLP` overrides the config key for a single run:

```sh
CLIAMP_YTDLP=~/.local/bin/yt-dlp cliamp
```

## Playback fails with HTTP 403

`HTTP Error 403: Forbidden` means the source rejected the media URL yt-dlp
handed to cliamp. cliamp retries a fatal 403 up to three attempts; a warning
mentioning 403 does not trigger retries. The one-row TUI status prioritizes
the last attempt's fatal diagnostic, clipped to the terminal width. This also
works with yt-dlp's `--color always` configuration; terminal color escapes are
removed from the status diagnostic. At PCM EOF, the background reader waits
up to three seconds for the process result before reporting track end. A
yt-dlp failure is reported without waiting for ffmpeg to exit; the speaker
callback and playback controls do not wait for either process. Warnings
and the full captured stderr from each failed attempt are written to
`cliamp.log` in the configuration directory, even with `log_level = "error"`.
The location is `$CLIAMP_CONFIG_DIR/cliamp.log` when that override is set,
otherwise `$XDG_CONFIG_HOME/cliamp/cliamp.log` when set, or normally
`~/.config/cliamp/cliamp.log`. Exits caused by cliamp's own teardown (the
processes it stops on stop, seek, or an abandoned retry) are logged only at
`debug` level. Capture is limited to 64 KiB per process, with a truncation
marker for longer output. On YouTube, common causes include:

- **Outdated yt-dlp.** yt-dlp warns when its version is more than 90 days old.
  Update it, or set `ytdlp_path` to a newer binary.
- **No JavaScript runtime.** yt-dlp solves YouTube's challenges with an
  external runtime, `deno` by default. Install [Deno](https://deno.com), or see
  yt-dlp's [EJS guide](https://github.com/yt-dlp/yt-dlp/wiki/EJS) for the other
  supported runtimes and how to point yt-dlp at one that is not on `PATH`.
- **Missing EJS components.** The runtime executes the
  [yt-dlp-ejs](https://github.com/yt-dlp/ejs) solver scripts. Official yt-dlp
  binaries bundle them; a pip or pipx install needs the `default` dependency
  group, as in `pipx install --force "yt-dlp[default]"`. A distribution package
  may ship an outdated `yt-dlp-ejs` or none at all. The
  [EJS guide](https://github.com/yt-dlp/yt-dlp/wiki/EJS) also covers fetching
  the scripts at runtime with `--remote-components`.
- **Missing PO token.** Some YouTube clients only serve formats to a request
  carrying a proof-of-origin token. See yt-dlp's
  [PO token guide](https://github.com/yt-dlp/yt-dlp/wiki/PO-Token-Guide);
  browser cookies (`cookies_from`) change which clients yt-dlp uses and often
  help.

Run the diagnostics against the binary cliamp actually runs, not whichever
`yt-dlp` your shell resolves first — with `ytdlp_path` set they can be
different installs. The shell does not read cliamp's config. If you configured
`ytdlp_path` and are not overriding it with `CLIAMP_YTDLP`, assign that path to
`YTDLP` explicitly:

```sh
# Uses the environment override, otherwise yt-dlp on PATH (not config.toml).
YTDLP="${CLIAMP_YTDLP:-yt-dlp}"
# With ytdlp_path configured and no environment override, use its value instead:
# YTDLP="$HOME/.local/bin/yt-dlp"
# Expand a literal ~/ prefix, including one supplied through CLIAMP_YTDLP.
case "$YTDLP" in '~/'*) YTDLP="$HOME/${YTDLP#\~/}" ;; esac
"$YTDLP" --version
"$YTDLP" -v --simulate 'https://www.youtube.com/watch?v=dQw4w9WgXcQ'
```

The `-v` header covers the first three, and the `[pot]` lines show which
proof-of-origin providers, if any, are plugged in:

```text
[debug] yt-dlp version stable@2026.08.19 from yt-dlp/yt-dlp (linux_aarch64_exe)
[debug] Optional libraries: ..., yt_dlp_ejs-0.8.0   # absent = no EJS scripts
[debug] JS runtimes: deno-2.9.6                     # "none" = no runtime
[debug] [youtube] [pot] PO Token Providers: none
```

yt-dlp reports the outdated-version and missing-runtime cases as warnings on
stderr. On playback failure, read these warnings in `cliamp.log`; the one-row
status is reserved for the fatal diagnostic. cliamp does not run an automatic
diagnostic probe.

## Disclaimer

**Use at your own risk.** Downloading or streaming copyrighted content can violate the terms of service of these platforms. You are responsible for use of this feature.
