# Community Plugins

People in the cliamp community make these plugins and keep them in their own repositories. [cliamp.stream/community-plugins](https://www.cliamp.stream/community-plugins/) shows the same list with an install command for each Wasm plugin. To add a plugin, open a PR.

cliamp 3 loads WebAssembly plugins and does not load Lua plugins. The Format column shows `Wasm` for a plugin that cliamp 3 loads and `Lua` for a plugin that needs a port. A `herdr` plugin runs cliamp in the [herdr](https://herdr.dev) multiplexer.
To write or port a plugin, see [Make a plugin](plugin-development.md).

| Plugin | Description | Author | Format |
|--------|-------------|--------|--------|
| [cliamp-lastfm](https://github.com/tetsuo76/cliamp-lastfm) | Last.fm scrobbling | [@tetsuo76](https://github.com/tetsuo76) | Lua |
| [cliamp-plugin-scrobbler](https://github.com/demoded/cliamp-plugin-scrobbler) | Last.fm, ListenBrainz and Libre.fm scrobbling with configurable metadata rules | [@demoded](https://github.com/demoded) | Wasm |
| [cliamp-plugin-led-burst](https://github.com/AlexZeitler/cliamp-plugin-led-burst) | Stereo LED matrix visualizer | [@AlexZeitler](https://github.com/AlexZeitler) | Wasm |
| [cliamp-plugin-block-burst](https://github.com/AlexZeitler/cliamp-plugin-block-burst) | Stereo LED block matrix visualizer | [@AlexZeitler](https://github.com/AlexZeitler) | Wasm |
| [cliamp-plugin-vu-meter](https://github.com/AlexZeitler/cliamp-plugin-vu-meter) | Analog multi VU meter style visualizer | [@AlexZeitler](https://github.com/AlexZeitler) | Wasm |
| [cliamp-plugin-nightrider](https://github.com/HANCORE-linux/cliamp-plugin-nightrider) | Nightrider style visualizer | [@HANCORE-linux](https://github.com/HANCORE-linux) | Wasm |
| [cliamp-plugin-tubeamp](https://github.com/8bit64k/cliamp-plugin-tubeamp) | Vacuum-tube amplifier visualizer | [@8bit64k](https://github.com/8bit64k) | Lua |
| [cliamp-plugin-nova](https://github.com/8bit64k/cliamp-plugin-nova) | Concentric-ring spectrum visualizer | [@8bit64k](https://github.com/8bit64k) | Lua |
| [cliamp-plugin-mandelbrot](https://github.com/mikkel-bergmann/cliamp-plugin-mandelbrot) | Zooming psychedelic Mandelbrot set visualizer with braille rendering and bass reactivity | [@mikkel-bergmann](https://github.com/mikkel-bergmann) | Lua |
| [cliamp-plugin-gpodder-sync](https://github.com/sollymay/cliamp-plugin-gpodder-sync) | gpodder.net subscription, progress and download sync (cliamp 2.5 Lua + 3.0 WASM) | [@sollymay](https://github.com/sollymay) | Wasm |
| [cliamp-plugin-discord-rpc](https://github.com/fazaimron27/cliamp-plugin-discord-rpc) | Discord Rich Presence | [@fazaimron27](https://github.com/fazaimron27) | Wasm |
| [herdr-cliamp](https://github.com/coryshaw1/herdr-cliamp) | Floating cliamp for the [herdr](https://herdr.dev) multiplexer that keeps playing when hidden, with now-playing and transport keybinds | [@coryshaw1](https://github.com/coryshaw1) | herdr |
| [cliamp-plugin-autoplay](https://github.com/gaurabxkc/cliamp-plugin-autoplay) | Endless similar-track playback: Last.fm similarity, played from Spotify | [@gaurabxkc](https://github.com/gaurabxkc) | Lua |
| [cliamp-plugin-pomodoro](https://github.com/gaurabxkc/cliamp-plugin-pomodoro) | Focus timer that pauses playback during breaks, with a countdown clock visualizer | [@gaurabxkc](https://github.com/gaurabxkc) | Lua |
| [cliamp-plugin-save-song](https://github.com/dorobica/cliamp-plugin-save-song) | One key saves the playing song, including the live title on radio streams, to a dated list you can search and replay | [@dorobica](https://github.com/dorobica) | Lua |
| [cliamp-plugin-mac-notify](https://github.com/dbarrerap/cliamp-plugin-mac-notify) | macOS Now Playing desktop notifications with local cover art and YouTube thumbnails | [@dbarrerap](https://github.com/dbarrerap) | Wasm |
| [cliamp-plugin-hanami](https://github.com/niteover/cliamp-plugin-hanami) | Pixel cherry blossom visualizer: petals pile up in drifts that glow with the spectrum and jump on the beat | [@niteover](https://github.com/niteover) | Wasm |
| [cliamp-plugin-wormhole](https://github.com/konstantindenerz/cliamp-plugin-wormhole) | Wireframe tunnel visualizer in Braille dots: flies with the music and reacts to kick, snare and hi-hat | [@konstantindenerz](https://github.com/konstantindenerz) | Wasm |
| [cliamp-plugin-hack-the-gibson](https://github.com/konstantindenerz/cliamp-plugin-hack-the-gibson) | Flight through a city of glass towers in Braille dots: pulses on the beat and reacts to kick, snare and hi-hat, with switchable themes | [@konstantindenerz](https://github.com/konstantindenerz) | Wasm |
| [cliamp-plugin-wiim](https://github.com/espentrydal/cliamp-plugin-wiim) | Plays Qobuz on a WiiM streamer from cliamp's browser, queue and keys, with WiiM playlists, Most played and the last queue | [@espentrydal](https://github.com/espentrydal) | Wasm |
| [cliamp-plugin-jellyfish](https://github.com/konstantindenerz/cliamp-plugin-jellyfish) | Glowing jellyfish in Braille dots that swims to the beat and lights up on kick, snare and hi-hat, with switchable themes | [@konstantindenerz](https://github.com/konstantindenerz) | Wasm |
| [cliamp-plugin-zvuk](https://github.com/grold/cliamp-plugin-zvuk) | Zvuk (Сбер Звук) music provider with playlists, liked tracks, For You mixes, Сила Звука wave, catalog browsing and lyrics | [@grold](https://github.com/grold) | Wasm |
| [cliamp-plugin-v8400](https://github.com/AlexZeitler/cliamp-plugin-v8400) | Perspective level display in Braille dots, modeled on the LCD of the Grundig V 8400 amplifier | [@AlexZeitler](https://github.com/AlexZeitler) | Wasm |
| [cliamp-plugin-fm](https://github.com/jlynch80/cliamp-plugin-fm) | FM and NOAA weather radio from an RTL-SDR USB adapter, with a station scan and RDS song titles. Needs a helper program | [@jlynch80](https://github.com/jlynch80) | Wasm |
| [cliamp-plugin-hearthis](https://github.com/HearthisAt/cliamp-plugin-hearthis) | hearthis.at music provider with DJ mixes, tracks, podcasts, live streams, genres and search | [@HearthisAt](https://github.com/HearthisAt) | Wasm |
