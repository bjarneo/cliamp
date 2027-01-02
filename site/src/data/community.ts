// The community plugins of the /community-plugins/ page. docs/community-plugins.md
// lists the same plugins in the same order, and a Go test compares the two.
// `format` sets the badge: cliamp 3 loads wasm, does not load lua, and herdr
// plugins run in the herdr multiplexer.
export interface CommunityPlugin {
  name: string;
  url: string;
  desc: string;
  author: string;
  format: 'wasm' | 'lua' | 'herdr';
}

export const community: CommunityPlugin[] = [
  {
    name: 'cliamp-lastfm',
    url: 'https://github.com/tetsuo76/cliamp-lastfm',
    desc: 'Last.fm scrobbling',
    author: 'tetsuo76',
    format: 'lua',
  },
  {
    name: 'cliamp-plugin-scrobbler',
    url: 'https://github.com/demoded/cliamp-plugin-scrobbler',
    desc: 'Last.fm, ListenBrainz and Libre.fm scrobbling with configurable metadata rules',
    author: 'demoded',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-led-burst',
    url: 'https://github.com/AlexZeitler/cliamp-plugin-led-burst',
    desc: 'Stereo LED matrix visualizer',
    author: 'AlexZeitler',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-block-burst',
    url: 'https://github.com/AlexZeitler/cliamp-plugin-block-burst',
    desc: 'Stereo LED block matrix visualizer',
    author: 'AlexZeitler',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-vu-meter',
    url: 'https://github.com/AlexZeitler/cliamp-plugin-vu-meter',
    desc: 'Analog multi VU meter style visualizer',
    author: 'AlexZeitler',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-nightrider',
    url: 'https://github.com/HANCORE-linux/cliamp-plugin-nightrider',
    desc: 'Nightrider visualizer',
    author: 'HANCORE-linux',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-tubeamp',
    url: 'https://github.com/8bit64k/cliamp-plugin-tubeamp',
    desc: 'Vacuum-tube amplifier visualizer',
    author: '8bit64k',
    format: 'lua',
  },
  {
    name: 'cliamp-plugin-nova',
    url: 'https://github.com/8bit64k/cliamp-plugin-nova',
    desc: 'Concentric-ring spectrum visualizer',
    author: '8bit64k',
    format: 'lua',
  },
  {
    name: 'cliamp-plugin-mandelbrot',
    url: 'https://github.com/mikkel-bergmann/cliamp-plugin-mandelbrot',
    desc: 'Zooming psychedelic Mandelbrot set visualizer with braille rendering and bass reactivity',
    author: 'mikkel-bergmann',
    format: 'lua',
  },
  {
    name: 'cliamp-plugin-gpodder-sync',
    url: 'https://github.com/sollymay/cliamp-plugin-gpodder-sync',
    desc: 'gpodder.net subscription, progress, and download sync (cliamp 2.5 Lua + 3.0 WASM)',
    author: 'sollymay',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-discord-rpc',
    url: 'https://github.com/fazaimron27/cliamp-plugin-discord-rpc',
    desc: 'Discord Rich Presence',
    author: 'fazaimron27',
    format: 'wasm',
  },
  {
    name: 'herdr-cliamp',
    url: 'https://github.com/coryshaw1/herdr-cliamp',
    desc: 'Floating cliamp for the herdr multiplexer, with now-playing and transport key bindings',
    author: 'coryshaw1',
    format: 'herdr',
  },
  {
    name: 'cliamp-plugin-autoplay',
    url: 'https://github.com/gaurabxkc/cliamp-plugin-autoplay',
    desc: 'Endless similar-track playback: Last.fm similarity, played from Spotify',
    author: 'gaurabxkc',
    format: 'lua',
  },
  {
    name: 'cliamp-plugin-pomodoro',
    url: 'https://github.com/gaurabxkc/cliamp-plugin-pomodoro',
    desc: 'Focus timer that pauses playback during breaks, with a countdown clock visualizer',
    author: 'gaurabxkc',
    format: 'lua',
  },
  {
    name: 'cliamp-plugin-save-song',
    url: 'https://github.com/dorobica/cliamp-plugin-save-song',
    desc: 'One key saves the playing song, including live radio titles, to a dated list you can search and replay',
    author: 'dorobica',
    format: 'lua',
  },
  {
    name: 'cliamp-plugin-mac-notify',
    url: 'https://github.com/dbarrerap/cliamp-plugin-mac-notify',
    desc: 'macOS Now Playing notifications with local cover art and YouTube thumbnails',
    author: 'dbarrerap',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-hanami',
    url: 'https://github.com/niteover/cliamp-plugin-hanami',
    desc: 'Pixel cherry blossom visualizer: petals pile up in drifts and jump on the beat',
    author: 'niteover',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-wormhole',
    url: 'https://github.com/konstantindenerz/cliamp-plugin-wormhole',
    desc: 'Wireframe tunnel visualizer in Braille dots that reacts to kick, snare and hi-hat',
    author: 'konstantindenerz',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-hack-the-gibson',
    url: 'https://github.com/konstantindenerz/cliamp-plugin-hack-the-gibson',
    desc: 'Flight through a city of glass towers in Braille dots that pulses on the beat',
    author: 'konstantindenerz',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-wiim',
    url: 'https://github.com/espentrydal/cliamp-plugin-wiim',
    desc: 'Plays Qobuz on a WiiM streamer from the cliamp browser, queue and keys',
    author: 'espentrydal',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-jellyfish',
    url: 'https://github.com/konstantindenerz/cliamp-plugin-jellyfish',
    desc: 'Glowing jellyfish in Braille dots that swims to the beat',
    author: 'konstantindenerz',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-zvuk',
    url: 'https://github.com/grold/cliamp-plugin-zvuk',
    desc: 'Zvuk music provider with playlists, liked tracks, For You mixes, Сила Звука wave, catalog browsing and lyrics',
    author: 'grold',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-v8400',
    url: 'https://github.com/AlexZeitler/cliamp-plugin-v8400',
    desc: 'Perspective level display modeled on the Grundig V 8400 amplifier',
    author: 'AlexZeitler',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-fm',
    url: 'https://github.com/jlynch80/cliamp-plugin-fm',
    desc: 'FM and NOAA weather radio from an RTL-SDR USB adapter, with a station scan and RDS song titles. Needs a helper program',
    author: 'jlynch80',
    format: 'wasm',
  },
  {
    name: 'cliamp-plugin-hearthis',
    url: 'https://github.com/HearthisAt/cliamp-plugin-hearthis',
    desc: 'hearthis.at music provider with DJ mixes, tracks, podcasts, live streams, genres and search',
    author: 'HearthisAt',
    format: 'wasm',
  },
];

const forges: Record<string, string> = { 'github.com': '', 'gitlab.com': 'gitlab:', 'codeberg.org': 'codeberg:' };

// installCommand returns the cliamp command that installs a Wasm plugin from
// its repository. It returns undefined for the other formats, and for a
// repository outside GitHub, GitLab and Codeberg.
export function installCommand({ url, format }: CommunityPlugin) {
  const { host, pathname } = new URL(url);
  if (format === 'wasm' && host in forges) return `cliamp plugins install ${forges[host]}${pathname.replace(/^\/|\/$/g, '')}`;
}
