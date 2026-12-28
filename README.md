A retro terminal music player inspired by Winamp. Play local files, streams, radio, podcasts, Spotify, Navidrome, Plex, Jellyfin and Emby. Add 12 [standalone Wasm providers](docs/providers.md) for other services.

**[cliamp.stream](https://cliamp.stream)** | **[docs](docs/README.md)** | **[android](https://github.com/cliamp/kleeamp)** | **[discord](https://discord.gg/4VpCzXPuj2)**

On a phone, run [kleeamp](https://github.com/cliamp/kleeamp). It is a native Android client for radio, podcasts, and the same servers this player talks to.

cliamp uses [Bubbletea](https://github.com/charmbracelet/bubbletea), [Lip Gloss](https://github.com/charmbracelet/lipgloss), [Beep](https://github.com/gopxl/beep), and [go-librespot](https://github.com/devgianlu/go-librespot).

<a href="https://cliamp.stream/cliamp-v3.0.0.mp4">
  <img src="site/src/assets/cliamp-cover.webp" alt="cliamp v3.0.0" width="960"><br>
  Watch the demo · 1:02
</a>

## Sponsors

<div align="center">
  <br>
  <p>
    <a href="https://n8n.io/">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="site/public/sponsors/n8n-logo-white-accent.svg">
        <source media="(prefers-color-scheme: light)" srcset="site/public/sponsors/n8n-logo-black-accent.svg">
        <img src="site/public/sponsors/n8n-logo-black-accent.svg" alt="n8n" width="220">
      </picture>
    </a>
  </p>
</div>

## Install

To upgrade from cliamp 2.5, read [Upgrade from cliamp 2.5 to 3.0](docs/upgrading-to-v3.md) first.
cliamp 3 moves 11 providers of cliamp 2.5 to plugins, ignores Lua plugins and changes the remote control protocol.

```sh
curl -fsSL https://cliamp.stream/install.sh | sh
```

**Homebrew**

```sh
brew install bjarneo/cliamp/cliamp
```

On macOS, the formula installs all required runtime libraries. On Linux, cliamp also needs the ALSA library of your distribution, such as `libasound2` or `alsa-lib`.

**Arch Linux (AUR)**

```sh
yay -S cliamp
```

**Nix**

```sh
nix run github:bjarneo/cliamp
```

For a declarative NixOS configuration, add `github:bjarneo/cliamp` as a flake
input. Install its default package:

```nix
inputs.cliamp.url = "github:bjarneo/cliamp";

environment.systemPackages = [
  inputs.cliamp.packages.${pkgs.stdenv.hostPlatform.system}.default
];
```

**Pre-built binaries**

Download from [GitHub Releases](https://github.com/bjarneo/cliamp/releases/latest).

> **macOS on Apple Silicon:** The pre-built binary links dynamically to FLAC,
> Vorbis, Ogg, and mpg123 from Homebrew. If you download from Releases or use
> `install.sh`, install these libraries first. Otherwise, you can see errors such as
> `Library not loaded: /opt/homebrew/opt/libvorbis/lib/libvorbisenc.2.dylib`:
>
> ```sh
> brew install flac libvorbis libogg mpg123
> ```
>
> `brew install bjarneo/cliamp/cliamp` installs these libraries.
>
> **macOS on Intel:** The pre-built binary needs no extra codec packages.
>
> **Linux:** Pre-built binaries link FLAC, Vorbis, Ogg, and mpg123 statically. No
> extra codec packages are required. You can still need an ALSA bridge for your
> sound server. See [Troubleshooting](#troubleshooting).
>
> **Windows:** Download `cliamp-windows-amd64.exe` from Releases. Rename it to
> `cliamp.exe`. On Windows on Arm, use `cliamp-windows-arm64.exe` instead. The
> exe needs no other files. The zip files hold the same `cliamp.exe` and the
> [license texts](#license). On Windows, cliamp stores its config under
> `%APPDATA%\cliamp` unless `HOME` names another directory.

**Optional runtime dependencies** for all platforms and install methods:

- [ffmpeg](https://ffmpeg.org/) for AAC, ALAC, Opus, WMA, WavPack and Matroska playback, for MP3 files with a low sample rate, and for the stereo mix of surround files
- [yt-dlp](https://github.com/yt-dlp/yt-dlp) for YouTube, YouTube Music, SoundCloud, Mixcloud, Bandcamp, Bilibili, and NetEase Cloud Music. These sites also need ffmpeg.

On macOS, run `brew install ffmpeg yt-dlp`. On Linux, use your distribution package manager.

On Windows, install `ffmpeg` and `yt-dlp` with your package manager. Keep both on `PATH`.

**Build from source**

```sh
git clone https://github.com/bjarneo/cliamp.git && cd cliamp && make build
```

Do not use `go install github.com/bjarneo/cliamp@latest`. It installs version 1.63.2 from August 2026 and not the current release. The module path has no major version suffix, so Go ignores the v2 and v3 tags. Use the install script, a release archive or the `git clone` command above.

## Quick Start

```sh
cliamp --auto-play ~/Music                     # play a directory
cliamp --auto-play *.mp3 *.flac                # play files
cliamp --auto-play https://example.com/stream  # play a URL
```

Without `--auto-play`, cliamp loads the tracks and waits. Press `Space` to start playback.

Press `Ctrl+K` to see all keybindings.

Configure appearance, startup folders, tools and the native services Navidrome, Plex, Jellyfin, Emby and Spotify:

```sh
cliamp setup
```

The wizard checks your tools and server settings. See [setup](docs/cli.md#setup-wizard).

For other services, install a [Wasm provider](#wasm-providers). For example:

```sh
cliamp plugins install cliamp/provider-lyrion
cliamp setup lyrion
cliamp --provider lyrion
```

For podcast discovery and subscriptions, run `cliamp --provider podcast`.
Browse Apple's top 100 shows and 19 categories, search with `/` then `Enter`,
and subscribe with `f`. No account or API key is needed.
See the [Podcasts guide](docs/podcasts.md).

## Wasm providers

Each of these 12 providers is a plugin with its own repository in the [cliamp organization](https://github.com/cliamp):

| Provider | Install |
|---|---|
| [Audiobookshelf](https://github.com/cliamp/provider-audiobookshelf) | `cliamp plugins install cliamp/provider-audiobookshelf` |
| [Bandcamp](https://github.com/cliamp/provider-bandcamp) | `cliamp plugins install cliamp/provider-bandcamp` |
| [iBroadcast](https://github.com/cliamp/provider-ibroadcast) | `cliamp plugins install cliamp/provider-ibroadcast` |
| [Lyrion](https://github.com/cliamp/provider-lyrion) | `cliamp plugins install cliamp/provider-lyrion` |
| [Mixcloud](https://github.com/cliamp/provider-mixcloud) | `cliamp plugins install cliamp/provider-mixcloud` |
| [NetEase Cloud Music](https://github.com/cliamp/provider-netease) | `cliamp plugins install cliamp/provider-netease` |
| [Qobuz](https://github.com/cliamp/provider-qobuz) | `cliamp plugins install cliamp/provider-qobuz` |
| [SoundCloud](https://github.com/cliamp/provider-soundcloud) | `cliamp plugins install cliamp/provider-soundcloud` |
| [Telegram](https://github.com/cliamp/provider-telegram) | `cliamp plugins install cliamp/provider-telegram` |
| [Tidal](https://github.com/cliamp/provider-tidal) | `cliamp plugins install cliamp/provider-tidal` |
| [Yandex Music](https://github.com/cliamp/provider-yandex) | `cliamp plugins install cliamp/provider-yandex` |
| [YouTube Music](https://github.com/cliamp/provider-ytmusic) | `cliamp plugins install cliamp/provider-ytmusic` |

After the install, run `cliamp setup` and select the provider under **Provider Plugins**. See [Music providers](docs/providers.md) for setup and migration.
To add another service, [write a provider plugin](docs/plugin-development.md#add-a-music-provider) in your own repository.

## WebAssembly plugins

You install plugins at your own risk. Review the source and permissions before you approve a plugin.

Install a music provider, visualizer or integration from a `.wasm` file:

```sh
cliamp plugins check ./example.wasm
cliamp plugins install ./example.wasm
cliamp plugins list
```

Open `cliamp setup` to configure installed plugins and providers. Run `cliamp setup plugins` to jump to the first plugin.
To write a plugin in Go or Rust, follow [Make a plugin](docs/plugin-development.md). cliamp does not load Lua plugins. The guide shows how to port one.
The [plugin reference](docs/plugins.md) lists the commands, the events, the host calls and the limits.
The [cliamp-make-plugin skill](.agents/skills/cliamp-make-plugin/SKILL.md) includes three working examples.
The [Subsonic example](plugins/navidrome) adds a Navidrome server as a provider without a new cliamp build.

## Remote Control

Control a running cliamp from a script, a status bar, or a key binding:

```sh
cliamp toggle
cliamp next
cliamp queue add --play ~/Music/album
cliamp status --watch --format '{artist} - {title}'
```

Apps and scripts call the version 3 protocol over a Unix socket. A client of
the version 2 protocol needs changes. See
[docs/upgrading-ipc-v3.md](docs/upgrading-ipc-v3.md).

Media keys work through MPRIS on Linux, Now Playing on macOS, and global
hotkeys on Windows.

Run `cliamp --daemon` to play without a TUI. Headless mode runs the same
player as the TUI. It loads your Wasm plugins, reports plays to Navidrome,
Jellyfin, and the other providers that take play reports, and adds each track
to Recently Played when the track starts. See
[docs/headless.md](docs/headless.md) and
[docs/remote-control.md](docs/remote-control.md).

## Radio

Press `R` in the player to browse more than 60,000 online radio stations in the [Radio Browser](https://www.radio-browser.info/) directory. Press `R` again to return to the previous source.

Cut that down by location or genre: `N` browses by country, **Browse genres &
tags** opens the directory's complete tag index, and `/` filters either list.
`f` pins the countries you listen to, and `Enter` on a country or tag loads its
stations as a playlist. cliamp does not work out where you are unless you pick
"Use my location" and accept; it then reads your country from the system
timezone, never from a geo-IP service. See [docs/radio.md](docs/radio.md).

Add your own stations to `~/.config/cliamp/radios.toml` (or `%APPDATA%\cliamp\radios.toml` on Windows unless `HOME` names another directory). See [docs/configuration.md](docs/configuration.md#custom-radio-stations).

To host a radio station, use [cliamp-server](https://github.com/cliamp/cliamp-server).

## Building from source

**Prerequisites:**

- [Go](https://go.dev/dl/) 1.26.12 or later
- ALSA development headers (Linux only, required by the audio backend)

**Linux (Debian/Ubuntu):**

```sh
sudo apt install build-essential pkg-config libasound2-dev libflac-dev libvorbis-dev libogg-dev libmpg123-dev
```

**Linux (Fedora):**

```sh
sudo dnf install gcc make pkgconf-pkg-config alsa-lib-devel flac-devel libvorbis-devel libogg-devel mpg123-devel
```

**Linux (Arch):**

```sh
sudo pacman -S base-devel alsa-lib flac libvorbis libogg mpg123
```

**macOS:**

```sh
brew install flac libvorbis libogg mpg123 pkg-config
```

**Windows source builds:** Every Windows source build needs CGO and the MSYS2 MinGW64 toolchain because the Spotify provider is compiled in even when it is not configured. `ffmpeg.exe` and `yt-dlp.exe` remain optional runtime dependencies for the same formats and providers as other platforms.

1. Install [MSYS2](https://www.msys2.org/).
2. Open the **MSYS2 MinGW64** terminal, not the standard MSYS2 terminal. Install the toolchain and codec libraries:

   ```sh
   pacman -S make \
     mingw-w64-x86_64-gcc mingw-w64-x86_64-go mingw-w64-x86_64-pkg-config \
     mingw-w64-x86_64-libogg mingw-w64-x86_64-libvorbis \
     mingw-w64-x86_64-flac mingw-w64-x86_64-mpg123
   ```

   To check if Go was installed correctly, run

   ```sh
   go env GOROOT
   ```

   If the command causes the error `go: cannot find GOROOT directory: 'go' binary is trimmed and GOROOT is not set`,
   it means that the environment variable `GOROOT` has to be manually set:

   ```sh
   export GOROOT=/mingw64/lib/go
   ```

   Now, when running `go env GOROOT`, the output should be: `<msys2-install-folder>/mingw64/lib/go`
3. In that MinGW64 terminal, build with CGO enabled. This keeps `gcc` and `pkg-config` on `PATH`:

   ```sh
   CGO_ENABLED=1 go build -o cliamp.exe .
   ```

   Some MSYS2 `libogg` builds provide `libogg-0.dll` without `ogg_stream_iovecin` in its export table. The static `libogg.a` has this symbol. If linking fails with `undefined reference to 'ogg_stream_iovecin'`, use static linking for this library only:

   ```sh
   CGO_LDFLAGS="-Wl,-Bstatic -logg -Wl,-Bdynamic" CGO_ENABLED=1 go build -o cliamp.exe .
   ```

4. `cliamp.exe` links dynamically to codec and MinGW runtime DLLs. Keep `C:\msys64\mingw64\bin` on `PATH` at runtime, or copy each `/mingw64/bin/*.dll` that `ldd cliamp.exe` shows next to `cliamp.exe`. The release build links these libraries statically, so its `cliamp.exe` needs no DLL. `.github/scripts/package-windows.sh` holds the flags.

**Clone and build:**

```sh
git clone https://github.com/bjarneo/cliamp.git
cd cliamp
make && make install
```

Or without Make, run `go build -o cliamp .`. The version of this build is `dev`, the time and the commit, because Go ignores the v2 and v3 tags.

`make install` places the binary in `~/.local/bin/`.

A source build uses the same optional runtime dependencies as the other install methods. See [Install](#install).

## Docs

Read the guides in **[docs](docs/README.md)**.

## Troubleshooting

**No audio output**

cliamp reports `audio output unavailable` when it cannot open an output
device. On Linux systems that use PipeWire or PulseAudio, the cliamp ALSA
backend needs a bridge package to route audio through the sound server:

- **PipeWire:** `pipewire-alsa`
- **PulseAudio:** `pulseaudio-alsa` (`libasound2-plugins` on Debian/Ubuntu)

Install the package for your system:

```sh
# PipeWire (Arch)
sudo pacman -S pipewire-alsa

# PulseAudio (Arch)
sudo pacman -S pulseaudio-alsa

# Debian/Ubuntu (PipeWire)
sudo apt install pipewire-alsa

# Debian/Ubuntu (PulseAudio, including WSL2)
sudo apt install libasound2-plugins
```

On WSL2 see [WSL2 setup](docs/configuration.md#wsl2-windows-subsystem-for-linux)
for the extra ALSA routing step.

When the message says `Host is down` or `Connection refused`, the bridge package
is there, but no sound server answers. Check that PipeWire or PulseAudio runs.
cliamp finds the server through `XDG_RUNTIME_DIR`, which `cron` does not set. To
set it, run `XDG_RUNTIME_DIR=/run/user/$(id -u) cliamp`. Do not start cliamp with
`sudo`, because the server belongs to your user.

**The kernel kills cliamp after the start**

On Linux, the shell prints `Killed`, the exit code is 137 and `cliamp.log` shows
no error. This can occur after you install `rtkit`. The ALSA plugin of PipeWire
then gets a realtime audio thread with a CPU time limit. When the thread passes
the limit, the kernel kills cliamp.

To confirm the cause, stop `rtkit` and start cliamp:

```sh
sudo systemctl mask --now rtkit-daemon
cliamp
sudo systemctl unmask rtkit-daemon
```

When cliamp plays without `rtkit`, set higher values for `rt.time.soft` and
`rt.time.hard` of `libpipewire-module-rt` in the PipeWire `client.conf`.

**Playback stops with `audio output lost`**

The audio device failed while cliamp was running. This happens when PipeWire
restarts, for example. cliamp cannot open the output again in the same process.
Restart cliamp. It keeps the playback position, as it does when you quit.

## Author

[x.com/iamdothash](https://x.com/iamdothash)

## License

The source code of cliamp has the [MIT license](LICENSE).

Each binary contains [go-librespot](https://github.com/devgianlu/go-librespot),
which has the GPL-3.0 license. The GPL-3.0 therefore applies to each binary as
a whole. The packages name both licenses, as `MIT` and `GPL-3.0-only`.

The file `cliamp-licenses.txt` on the
[releases page](https://github.com/bjarneo/cliamp/releases) holds the license
texts of cliamp and of all parts of the binaries. The Windows zip files also
hold this file. The source code of each release is in the Git tag of that
release. The releases page also has it as an archive.

## Disclaimer

Use this software at your own risk. The authors are not responsible for damage or issues that result from its use.
