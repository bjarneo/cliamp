# Lyrics

Press `y` to show lyrics for the current track. For a local file, cliamp first uses lyrics embedded in file tags. If the file has no embedded lyrics, cliamp reads an `.lrc` file next to it with the same name, such as `song.lrc` for `song.mp3`. If there is none either, cliamp fetches lyrics from LRCLIB and NetEase Cloud Music. That search needs the artist and title tags, so a file without them gets only its embedded lyrics or its `.lrc` file.

For Spotify tracks, cliamp asks Spotify directly for synced lyrics first (requires being signed in to the Spotify provider); if that fails it falls back to the same lookup as every other source.

`cliamp lyrics` and the `lyrics.get` method use the same order, and the same artist and title as the overlay. For a radio stream, that is the current song from the stream title.

When LRCLIB or NetEase fails and no step finds lyrics, cliamp shows the error, for example a network error, instead of "No lyrics found".

## Search on LRCLIB and NetEase

cliamp shows a result only when it has the title and the artist of the track. Case, accents and punctuation do not count. Additions such as `(Official Video)`, `feat. Rihanna` or ` - Remastered 2011` do not count either.

The words of an artist can have another order, so `Cash, Johnny` is equal to `Johnny Cash`. A part of the names is enough, so `Hall & Oates` is equal to `Daryl Hall & John Oates`.

A title can be in 2 scripts, such as `밤편지 (Through the Night)`. Each of the 2 parts is then equal to the title. An artist can also have a name in 2 scripts, such as `Кино` and `Kino`. For a title that is not in Latin letters, cliamp then also accepts a result whose length is within 3 seconds of the track.

Synced lyrics come before plain lyrics. After that, the result with the nearest length comes first. When LRCLIB lists the track as instrumental, cliamp does not show the lyrics of another version.

## Modes

- **Synced lyrics**: For any track whose playback position maps to song time, lyrics scroll automatically and highlight the active line during playback. That covers local files and provider tracks such as Navidrome, Spotify, and Qobuz, plus YouTube/yt-dlp tracks with a known duration. If the highlight is consistently early or late (some Spotify and Musixmatch tracks are offset from the audio master), nudge the timing with `[`/`]` while the lyrics overlay shows timestamped lines; the offset is saved to `lyrics_offset_ms` in your config and applies to all synced sources.
- **Scroll mode**: For plain lyrics without timestamps, live radio (ICY), and YouTube Live, use `j`/`k` or the arrow keys to scroll manually. Live streams use this mode even with timestamped lyrics and station metadata, because their playback position is not relative to the song.

In a terminal with fewer than 31 rows, the lyrics take the rows of the visualizer. The visualizer returns when you close them.

The playback keys work while the lyrics overlay is open. `Space` pauses, `>` and `<` change the track, `Left` and `Right` seek, and `+` and `-` change the volume. These are the keys of the full-screen visualizer.

cliamp keeps timestamps in embedded LRC lyrics and in `.lrc` files. It shows plain-text lyrics from either in scroll mode.

An `[offset:250]` tag in LRC lyrics shows all lines 250 ms sooner, and `[offset:-250]` shows them 250 ms later. cliamp does not show the time tags of single words, such as `<00:12.60>`.

## Streams

cliamp updates lyrics when ICY metadata changes, for example when an internet radio station changes tracks.

A remote song without an artist tag, such as an M3U playlist entry titled "Artist - Song", is looked up as that artist and song. Live streams keep their title as it is, since it usually names the station.

## YouTube and SoundCloud

The artist of these tracks is often only the uploader. cliamp reads titles such as "Artist - Song (Official Video)" as that artist and song. It also reads titles with the song in quotes, such as "Artist 'Song' Official MV" and "Artist「Song」".

In the tags of other tracks, the text after a dash is an addition to the title. For "Hurt - Live" by Johnny Cash, cliamp searches "Hurt" by Johnny Cash. When a search for a title such as "Toto - Africa" finds nothing, cliamp also searches "Africa" by Toto. A file that was saved from YouTube can have the uploader as its artist.
