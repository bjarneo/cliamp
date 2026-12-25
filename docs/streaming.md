# Streaming

cliamp plays audio from URLs, M3U/PLS playlists, and podcast RSS feeds.

## HTTP Streams

Play audio directly from a URL:

```sh
cliamp https://example.com/song.mp3
cliamp http://radio-station.com/stream.m3u
cliamp local.mp3 https://example.com/remote.mp3   # mix local + remote
```

For a non-seekable HTTP stream, the UI shows `● Streaming` and a static seek bar. Seek keys have no effect.

With `ffmpeg` installed, cliamp stores a track that has a known size in a temporary file while it plays, so you can seek in it. A seek to a part that is not there yet waits up to 15 seconds for the download. If the download needs more time, the track continues at the old position.

One hour at 128 kbit/s needs about 58 MB. cliamp deletes the file when the track ends. After a crash, the next stored track deletes it. The file goes to `/var/tmp` on Linux, and to the temp directory of the system on macOS and Windows. To use another directory, set `TMPDIR` before you start cliamp:

```sh
TMPDIR=/mnt/big cliamp https://example.com/audiobook.mp3
```

When the disk is full, cliamp skips the track and names the directory.

## PLS Playlists

cliamp supports PLS playlist files and M3U files:

```sh
cliamp https://radio.cliamp.stream/lofi/stream.pls
```

## HLS Streams

cliamp supports HLS master and media playlists (`.m3u8`). Large broadcasters, such as Brazilian RBS/Wowza stations, use these playlists:

```sh
cliamp "https://example.com/live/playlist.m3u8"
```

cliamp passes the URL to ffmpeg. ffmpeg resolves relative chunklist and segment URIs and follows the live segment window. This requires `ffmpeg`, which AAC and Opus also require.

Live HLS uses timed metadata, not inline ICY. cliamp does not update the now-playing track title for HLS streams.

## Podcasts

Discover shows with `cliamp --provider podcast`: browse Apple's top 100 chart
and 19 categories, search shows with `/` then `Enter`, and subscribe with `f`.
No account or API key is needed. With `ffmpeg` installed, episodes served with
a finite `Content-Length` are seekable, and their length is measured from the
file rather than taken from the feed. See the
[Podcasts guide](podcasts.md) for controls, subscriptions, direct RSS search,
and chart-country configuration.

You can also play a podcast by passing its RSS feed URL:

```sh
cliamp https://example.com/podcast/feed.xml
```

cliamp loads the newest 300 playable episodes, newest first by publication
date, retaining episode titles, show names, durations, artwork, and episode
numbers when available.

### Xiaoyuzhou (小宇宙)

Play an individual [Xiaoyuzhou](https://www.xiaoyuzhoufm.com) episode by passing its URL:

```sh
cliamp https://www.xiaoyuzhoufm.com/episode/xxxx
```

## Radio Catalog

Press `R` in the player to browse more than 60,000 online radio stations in the [Radio Browser](https://www.radio-browser.info/) directory. Press `R` again to return to the previous source. Use `/` to search by name. Press `Enter` to load a station and `Space` to play it.

To cut the list down, browse by country (`N`), pin the countries you listen to
(`f`), or open **Browse genres & tags** in the radio pane and filter the full
tag index with `/`. See [radio.md](radio.md).

## Track Info

For live radio, cliamp shows the current track from inline ICY metadata (`StreamTitle`). This works for most stations and codecs, including MP3, AAC, and Opus.

iHeartRadio stations send a full cart record in `StreamTitle`, such as `Olivia Dean - text="So Easy" song_spot="M" ...`. cliamp shows only the artist and the title from it: `Olivia Dean - So Easy`.

Some broadcasters do not send inline metadata. They publish now-playing data through a separate API. cliamp reads these APIs automatically:

| Station | Source | Shown |
| --- | --- | --- |
| FIP (and FIP Jazz, Rock, Groove, Reggae, Electro, Metal, Monde, Nouveautes) | Radio France livemeta API | Artist - Title |
| NTS 1 / NTS 2 | NTS live API | Current show |

NTS is live DJ radio with no tag for each track. cliamp shows the show or host name, not a song.

## Load URL at Runtime

Press `u` during playback to load a stream or playlist URL without restarting. It supports the same URL types as CLI arguments: direct audio URLs, M3U/PLS playlists, RSS podcast feeds, and yt-dlp compatible links.

cliamp adds the tracks to the end of the queue. When nothing plays, the first of these tracks starts.

## Run Your Own Radio Station

Run an internet radio station with [cliamp-server](https://github.com/cliamp/cliamp-server). Point it to a directory of audio files to start broadcasting. It supports multiple stations, live metadata, and on-the-fly transcoding.

See [radio.md](radio.md) for the radio provider in full.

See [playlists.md](playlists.md) for M3U playlist details.
