# Playlists

cliamp supports local **TOML playlists** that you manage in the TUI or CLI. It also loads **M3U/M3U8/PLS playlists** from files and URLs.

## Loading a Saved Playlist

Select the **Local** source to manage playlists. It shows the playlist manager
with its full add, remove, rename and edit actions. There is no separate
read-only Local list. `Esc` there opens the loaded playlist, and `Esc` from the
loaded playlist returns to the manager.

In the playlist manager (`p`):

- `Enter` opens a playlist. On its track screen, `Enter` plays the selected
  track, and `p` plays all tracks from the top. Both keys **replace** the loaded
  playlist, which clears the play-next queue.
- `A` **appends** instead. On the list screen it adds the whole playlist to the
  end of the loaded one. On a track screen it adds the marked tracks, or the
  highlighted one when nothing is marked. Playback and the play-next queue do
  not change.

`A` starts playback only when the playlist was empty to begin with.

`[Auto-save: Mix]` means a move or removal in playback also changes the saved playlist `Mix`. An append makes the playback list temporary. If you edit the same file in the manager or through a `playlist.*` IPC method, playback continues on a temporary copy. Open the saved playlist again to use its new order.

## Saving the Current List

Press `p` for the playlist, then `w` on the list screen to save
everything currently loaded. The picker offers your saved playlists plus a
**New playlist** row.

- `Enter` adds the tracks to the end of the chosen playlist, skipping any it
  already holds.
- `p` adds them to the start instead. A track already in the playlist moves to
  the front rather than being skipped.
- `/` filters the destinations by name. Press `Enter` to apply the filter. Press `Esc` to clear it. The new playlist row uses the filter text as its initial name.

From the main view, `w` writes only the highlighted track. In the playlist's
track screen, `Space` marks tracks and `w` copies the marked ones.

## M3U and PLS Playlists

Load local or remote `.m3u`, `.m3u8`, and `.pls` files:

```sh
cliamp ~/radio-stations.m3u
cliamp http://radio.example.com/streams.m3u
cliamp ~/music.m3u https://example.com/live.m3u   # mix local + remote
cliamp ~/radio.pls
```

### EXTINF Metadata

cliamp reads titles and durations from `#EXTINF` lines:

```m3u
#EXTM3U
#EXTINF:180,Radio Station 1
http://station-1.com/stream
#EXTINF:-1,Radio Station 2
http://station-2.com/stream/hd
```

Attributes between the duration and the title, as IPTV and radio lists write them, are skipped, and durations may have decimals:

```m3u
#EXTINF:-1 tvg-logo="https://example.com/logo.png" group-title="Jazz, Blues",Smooth FM
http://example.com/smooth
```

For a local file, the title, artist and album come from the tags of the file. When the tags name 2 or more artists, cliamp shows all of them, as in `Queen, David Bowie`. The title in the list names a file without a title tag. The same rule applies to `Title1=` in a PLS file.

Entries without `#EXTINF` also work. cliamp uses the file name or URL as the title when it finds no title tag. A file name such as `01 - Artist - Song.mp3` gives the track number, the artist and the title.

A URL without a positive length is a live stream. cliamp connects to it again when it ends. A URL that ends in an audio extension such as `.mp3` names a song, so the next track plays when it ends. cliamp still treats such a URL as a live stream when its server sends ICY headers, as radio servers do.

### Relative Paths

cliamp resolves paths in a local M3U file from the M3U file directory:

```m3u
#EXTINF:240,My Song
../Music/song.mp3
#EXTINF:-1,Live Stream
http://example.com/live
```

If `radio.m3u` is in `~/playlists/`, cliamp resolves `../Music/song.mp3` to `~/Music/song.mp3`.

A local PLS file works the same way: cliamp resolves relative `File1=` entries from the PLS file directory.

In a remote M3U or PLS file, an entry without a scheme names a file on the web server of the playlist. cliamp resolves `song.mp3` and `/music/song.mp3` against the playlist URL. A remote playlist cannot name a local file. cliamp drops Windows drive and network paths and schemes other than `http` and `https`.

Local imports keep SSH and provider URIs, such as `spotify:track:...`. A negative PLS length marks a live stream, unless the URL ends in an audio extension. Only entries with matching numbered mirror titles share one station.

### Entries That Point to a List

An entry can be the URL of another M3U or PLS file, as many station lists have it:

```m3u
#EXTINF:-1,Jazz FM
https://jazz.example.com/listen.pls
```

The queue shows 1 row for the station. When the row starts, cliamp plays the first stream of that file. This also works in a TOML playlist.

### Edge Cases Handled

- UTF-8 BOM (common in Windows-created files)
- UTF-16 files with a BOM
- Titles and local names in the Windows-1252 code page, as older Windows players write them
- `\r\n` line endings
- Missing `#EXTM3U` header
- Mixed local and remote entries in the same file
- `file://` entries, as VLC writes them, in local M3U files
- Relative entries with percent codes, such as `My%20Song.mp3`, or with backslashes, such as `Album\song.mp3`, in local files. A file with that exact name comes first.
- Other `#` directives (silently skipped)

---

## Local TOML Playlists

Create and manage playlists as `.toml` files in `~/.config/cliamp/playlists/`. The folder follows the [config directory](configuration.md#config-directory) order.

### File Format

Each playlist has one `.toml` file. cliamp reads the `.toml` extension without regard to case. The file name without its extension is the playlist name:

```text
~/.config/cliamp/playlists/
├── radio-stations.toml   → playlist "radio-stations"
├── music.toml            → playlist "music"
└── gym.toml              → playlist "gym"
```

Use one file for each collection. You can use files that you create and files that the CLI creates. cliamp keeps empty playlists on disk so they remain visible in the TUI and CLI.

cliamp can read tracks from an incomplete file. It refuses to rewrite a file with malformed sections, unsupported fields or missing paths. To find the problem, run `cliamp playlist doctor`. Use one line per field. A save rewrites the file in the format below and removes comments.

```toml
# ~/.config/cliamp/playlists/radio-stations.toml

[[track]]
path = "http://station-1.com/stream"
title = "Radio Station 1"
realtime = true

[[track]]
path = "http://station-2.com/stream/hd"
title = "Radio Station 2"
artist = "Radio Network"

[[track]]
path = "/home/user/Music/song.mp3"
title = "My Song"
artist = "My Artist"
```

Each `[[track]]` section supports these keys:

| Key | Required | Description |
|-----|----------|-------------|
| `path` | Yes | File path or HTTP URL |
| `title` | Yes | Title to display |
| `artist` | No | Artist name |
| `album` | No | Album name |
| `genre` | No | Genre name |
| `year` | No | Release year |
| `track_number` | No | Track number |
| `disc_number` | No | Disc number of an album with 2 or more discs. A track without this key is on disc 1. |
| `duration_secs` | No | Duration in seconds |
| `user_rating` | No | Numeric rating from the provider |
| `stream` | No | Treat a provider URI, such as `qobuz://track/42`, as a network stream. cliamp writes it for provider tracks. HTTP and HTTPS paths are always streams. |
| `realtime` | No | Treat an HTTP URL as live radio. Reconnect after pause or disconnect. |
| `restricted` | No | Mark a track that its provider may refuse to play, such as an exclusive Mixcloud show. cliamp shows an `[E]` suffix and still tries to play it. |
| `feed` | No | Treat the URL as an RSS or podcast feed. cliamp resolves it before playback. |
| `provider_meta.<key>` | No | Provider data, such as `provider_meta.navidrome.id` or `provider_meta.podcast.guid`. cliamp uses it to scrobble, to sync favorites, and to recognize stations and podcast episodes. The `<key>` holds only letters, digits, `.`, `_` and `-`. cliamp does not save a key with other characters. |
| `embedded_lyrics` | No | Lyrics from local file tags |
| `album_art_url` | No | Album art URL: a cached file URL for embedded art, or the cover URL of a provider track. The media controls show it. |
| `bookmark` | No | Legacy bookmark flag. cliamp reads it one time and copies the track into favorites. See [Favorites](#favorites). |

cliamp treats HTTP/HTTPS paths as streams. Set `realtime = true` for live radio.
cliamp keeps this flag when it saves the playlist.

cliamp saves `disc_number` when you add a file with a disc tag. Versions 3.0 and
3.1 can play a playlist with this key, but they cannot change it.

`favorites.toml` and `history.toml` use the same track keys, except
`embedded_lyrics` and `bookmark`. Older versions saved a
podcast episode with `podcast_feed` and `podcast_guid`. cliamp still reads
these keys and writes `provider_meta` keys on the next save. Older versions
also marked an exclusive Mixcloud show with
`provider_meta.mixcloud.exclusive = "true"`. cliamp reads it as
`restricted = true` and writes `restricted` on the next save.

### Directory Sources (`[[dir]]`)

Instead of listing each file, reference a directory in a playlist. cliamp scans
the directory for audio files each time it loads the playlist. New files appear
automatically. Removed files no longer appear:

```toml
# ~/.config/cliamp/playlists/music.toml

[[dir]]
path = "~/Music"

[[track]]
path = "https://radio.example.com/stream"
title = "My Radio"
```

Each `[[dir]]` section supports these keys:

| Key | Required | Description |
|-----|----------|-------------|
| `path` | Yes | Directory path. cliamp expands `~` and environment variables. A dollar sign in the name of an existing directory stays, as in `A$AP Rocky`. |
| `recursive` | No | Also scan subdirectories (default `true`) |

cliamp returns directory tracks in document order and sorts each directory by
path. The order ignores case and reads digits as numbers, so `Track 2.mp3` comes
before `Track 10.mp3`. An explicit `[[track]]` with the same path overrides a
directory scan. Use this to save custom metadata for a file. A favorite needs no
explicit entry, because favorites.toml stores it. Unreadable or missing
directories add no tracks. Files and subdirectories whose name starts with `.`
are skipped, so sidecars such as macOS `._` AppleDouble files never become
tracks.

Use `--dir` to create or extend these playlists on the CLI:

```sh
cliamp playlist create "Music" --dir ~/Music
cliamp playlist add "Music" --dir ~/Downloads/live
cliamp playlist dirs "Music"               # list referenced directories
```

Do not combine `--dir` with `--ssh`. The CLI and TUI refuse to remove a
directory track because the directory source owns it. Delete the file from the
directory or edit the `[[dir]]` section instead.

### Adding Files and Directories

A playlist file can contain any number of `[[track]]` and `[[dir]]` sections.
Mix them as needed. This `mix.toml` has two directory sources, two absolute file
paths, and a stream URL:

```toml
# ~/.config/cliamp/playlists/mix.toml

[[dir]]
path = "~/Music"

[[track]]
path = "/home/user/Downloads/live-set.mp3"
title = "Live Set"

[[dir]]
path = "~/Downloads/podcasts"
recursive = false

[[track]]
path = "https://radio.example.com/stream"
title = "My Radio"
```

You can also use many files. Each `.toml` file in the `playlists/` folder is a
separate playlist:

```toml
# ~/.config/cliamp/playlists/gym.toml

[[dir]]
path = "~/Music/gym"

[[track]]
path = "/home/user/Documents/warmup.mp3"
title = "Warmup"
```

```toml
# ~/.config/cliamp/playlists/chill.toml

[[track]]
path = "/home/user/Downloads/chill-lofi.mp3"
title = "Lofi"
```

Build the same playlists on the command line without editing files. Positional
paths become `[[track]]` entries. `--dir` stores a directory reference that
cliamp scans on every load:

```sh
cliamp playlist create "mix" ~/Downloads/live-set.mp3 --dir ~/Music --dir ~/Downloads/podcasts
cliamp playlist create "gym" ~/Documents/warmup.mp3 --dir ~/Music/gym
cliamp playlist create "chill" ~/Downloads/chill-lofi.mp3
```

Add more files and directories to an existing playlist:

```sh
cliamp playlist add "mix" another-track.mp3 --dir ~/Downloads/live
```

`recursive = false` has no CLI flag. Set it in the playlist `[[dir]]` section.

### Podcast / RSS Feed Playlists

Save podcast RSS feed URLs in a playlist. Set `feed = true` to mark a track as a
feed. When you play it, cliamp resolves the feed into individual episodes. It
does not stream the feed directly.

```toml
# ~/.config/cliamp/playlists/podcasts.toml

[[track]]
path = "https://feeds.simplecast.com/54nAGcIl"
title = "The Daily"
feed = true

[[track]]
path = "https://lexfridman.com/feed/podcast/"
title = "Lex Fridman Podcast"
feed = true
```

Each `[[track]]` with `feed = true` supports these keys:

| Key | Required | Description |
|-----|----------|-------------|
| `path` | Yes | RSS feed URL |
| `title` | Yes | Display name for the feed |
| `feed` | Yes | Must be `true` to enable feed resolution |

When you select a feed entry, cliamp fetches the RSS feed. It extracts episodes
with audio enclosures and loads them into the playlist. It keeps episode titles
and durations from `<itunes:duration>`. The track that plays goes on until the
first episode starts. When that track ends first, the queue waits for the feed.

cliamp also detects URLs with `.xml` or `.rss` extensions as feeds. You do not
need `feed = true` for these URLs. cliamp does not support Atom feeds.

### Browsing and Loading Playlists

Run `cliamp` without arguments to open the provider browser of your default provider. The default provider, `cliamp`, lists the cliamp radio channels. See [radio.md](radio.md#cliamp-radio).

To browse local playlists, press `L`. Use `Up`/`Down` or `j`/`k` to navigate.
Press `Enter` to open a playlist. Press `Esc` to return to the now-playing
playlist without loading it again.

The provider pane shows one source at a time. To browse another source, press
its key, such as `J` for Jellyfin, or select it with `SRC` in Settings.

You can start with CLI files and browse playlists later:

```sh
cliamp --auto-play song.mp3        # starts playing, L opens the local playlists
```

### Managing Playlists

The **Local** source opens the playlist in place. Press `p` in any
other view to open it as an overlay:

1. **Browse**: View all playlists and their track counts.
2. **Filter**: Press `/` to filter the list as you type. This works on the playlists and tracks screens. `Esc` clears the filter.
3. **Open**: Press `Enter` or `→` to view playlist tracks.
4. **Create playlist**: Press `a`, enter a name, and press `Enter`. The file browser opens at `~` for the new playlist. Use `Space` to select folders or files. Folders become live `[[dir]]` sources. Press `Enter` to confirm or `Esc` to finish.
5. **Rename playlist**: Press `r` on the list screen.
6. **Delete playlist**: Press `x`, then `y` to confirm.
7. **Mark tracks**: Open a playlist. Press `Space` to mark a track and advance, or unmark it and stay on the row. Press `a` to mark or unmark all visible tracks.
8. **Move tracks**: Press `Shift+Up` or `Shift+Down`. The keys `[` and `]` also work. cliamp saves the playlist immediately. Directory tracks keep their positions during a move, sort or reversal.
9. **Sort tracks**: Press `s` to cycle `track`, `title`, `artist`, `album`, `artist+album`, and `path`.
10. **Remove tracks**: Press `x` to remove marked tracks, or the selected track when none are marked.
11. **Undo manager edits**: Press `Ctrl+Z` or `u` after a delete, removal, move or sort. In `Favorites`, press it after `f` to bring the track back. Sorts in a row count as one edit, so the undo returns to the order before the first sort. Undo keeps later additions and new track details, such as a duration, while the file still starts with the edited tracks. It refuses to overwrite conflicting edits or a new playlist with the same name.
12. **Write tracks elsewhere**: Press `w` to copy marked or selected tracks to another playlist. cliamp skips duplicate paths.
13. **Add files**: Press `o` inside a playlist to browse and add files to it.
14. **Play this**: Press `Enter` in the track list to start at the selected track. The rest of the playlist follows.
15. **Play all**: Press `p` to start from the top, regardless of cursor position. The playlist replaces the queue. When the old queue was not a saved playlist, `Ctrl+Z` brings it back.
16. **New playlist**: Select "+ New Playlist...", enter a name, and press `Enter`. The file browser opens so you can add tracks immediately. If a `/` filter is active, cliamp fills the new playlist name with the filter text.

Tracks with an `album` field are grouped by album with separator headers in the
playlist and the main player view. Album grouping is hidden while a
filter is active.

The playlist list marks the loaded playlist with `●`. The track list marks directory tracks with `D` and missing files with `!`. The header shows the number of marked tracks and the last sort key. The sort key disappears when you undo the sort, or when you move or add a track.

cliamp creates `~/.config/cliamp/playlists/` on first use. Removing the last
track leaves an empty playlist file. Use `x` in the playlist list or `cliamp
playlist delete` to delete the playlist.

### Writing to Playlists

Press `w` on a track in the main playlist to open the local playlist picker.
Select an existing playlist or `+ New Playlist...`. cliamp skips and reports
exact duplicate paths.

In the file browser, use `Space` to select files. Use `a` to select all visible
audio files. A selection can hold files and folders from more than one folder.
Press `w` to write the selection to a saved playlist. The loaded playlist does
not change.

### Command Line Management

Manage local TOML playlists without opening the TUI:

```sh
cliamp playlist list
cliamp playlist create "Name"                    # create an empty playlist
cliamp playlist create "Name" file1 dir/ ...     # create from files/folders
cliamp playlist create "Name" --dir ~/Music      # reference a directory dynamically
cliamp playlist add "Name" file1 dir/ ...        # append, skipping duplicate paths
cliamp playlist add "Name" --dir ~/Music         # add another directory source
cliamp playlist dirs "Name"                      # list directory sources
cliamp playlist rename "Old" "New"
cliamp playlist copy "Music" "Live"
cliamp playlist copy "Music" "Static" --snapshot
cliamp playlist dedupe "Name"
cliamp playlist sort "Name" --by artist+album
cliamp playlist doctor                           # report missing local files in all playlists
cliamp playlist doctor "Name" --fix              # prune missing local files
cliamp playlist export "Name" --format m3u -o mix.m3u
cliamp playlist import mix.pls --name "Imported"
cliamp playlist show "Name" --json
cliamp playlist remove "Name" --index 3
cliamp playlist favorite "Name" --index 3       # toggle the favorite of a track
cliamp playlist favorites                        # list all favorite tracks
cliamp playlist enrich "Name"                    # backfill duration/album metadata
cliamp playlist delete "Name"
```

Use `track`, `title`, `artist`, `album`, `artist+album`, or `path` as sort keys. The keys `track`, `artist`, `album` and `artist+album` keep the discs of an album apart when the playlist holds their `disc_number`. An older playlist does not hold it. Create the playlist again to add it.

`cliamp playlist copy "Music" "Live"` copies the playlist file, including comments and directory sources. To save only the current tracks, run `cliamp playlist copy "Music" "Static" --snapshot`. You can move or remove each track in the snapshot. The command copies no audio files. Both commands require a new destination name. Use `--snapshot` for Favorites or Recently Played.

The CLI saves absolute paths for local files and relative directory arguments. A directory reference such as `~/Music` can still follow your home directory.

`cliamp playlist doctor` reports unavailable directories and unresolved relative paths. `cliamp playlist doctor --fix` removes only missing files with absolute paths from saved playlists. It keeps favorites and directory sources. To remove a favorite, run `cliamp playlist favorite Favorites --index N`.

When the folder of a file is missing or empty, `--fix` keeps the track and names it as unavailable. The folders of a disconnected drive look like this. It also keeps a symlink to a missing file. To remove such a track, run `cliamp playlist remove "Name" --index N`.

A new playlist name cannot contain `/`, `\`, `:`, `<`, `>`, `"`, `|`, `?` or `*`,
because not every system allows them in a file name. cliamp can still read and
write existing playlist files with older Unix-only names.

A new name also cannot contain a control character, such as a tab, or be a name
that Windows reserves, such as `CON`, `NUL` or `COM1`.

### Creating Playlists Manually

Create the directory, then add a `.toml` file:

```sh
mkdir -p ~/.config/cliamp/playlists
```

```toml
# ~/.config/cliamp/playlists/road-trip.toml

[[track]]
path = "/home/user/Music/song.mp3"
title = "Great Song"
artist = "Good Artist"

[[track]]
path = "https://radio.example.com/stream"
title = "My Radio"
```

### Controls

**Playlist browser (provider view):**

| Key | Action |
|-----|--------|
| `Up` `Down` / `j` `k` | Navigate playlists |
| `Enter` | Load the selected playlist |
| `Tab` | Return to playback controls, starting at Source when visible ([navigation](keybindings.md#navigation)) |
| `Esc` `b` | Open browser (from playlist view) |

**Playlist (`p` key):**

| Key | Action |
|-----|--------|
| `p` / `Esc` | Open or close the playlist. `Esc` on the tracks screen goes back. |
| `Up` `Down` / `j` `k` | Navigate |
| `/` | Filter playlists or tracks; `Esc` clears |
| `Enter` / `→` | List screen: open a playlist. Tracks screen: play the **selected** track. |
| `p` | Play all tracks from the top (tracks screen) |
| `a` | List: create a playlist. After naming it, the file browser opens at `~`. Use `Space` to select folders or files and `Esc` to finish. Tracks: mark or unmark all visible tracks. |
| `r` | Rename the highlighted playlist (list screen; `Favorites` and `Recently Played` cannot be renamed) |
| `Space` | Mark/unmark track and advance (tracks screen) |
| `s` | Cycle supported sort keys (tracks screen) |
| `w` | Write marked or selected tracks to another playlist. On the list screen, write the loaded playlist. |
| `o` | Add files to the open playlist (tracks screen) |
| `D` | List: open the file browser to add `[[dir]]` sources to the selected playlist. Tracks: open the directory-sources screen for the open playlist. |
| `[` `]` | Move track up/down and save (tracks screen) |
| `d` | Open the audio device picker. |
| `x` | Delete a playlist after confirmation. `Favorites` and `Recently Played` cannot be deleted. In tracks, remove marked tracks or the selected track if none are marked. |
| `u` | Undo the last playlist edit |
| `←` / `Backspace` | Go back from tracks screen to list |

The playlist list shows the number of `[[dir]]` sources. It displays the last known track count while cliamp scans those directories in the background. Press `Esc` to cancel an open or append request before it changes the view or playback.

**Directory sources screen (tracks screen, `D`):**

| Key | Action |
|-----|--------|
| `Up` `Down` / `j` `k` | Navigate directory sources |
| `a` | Open the file browser to add a directory as a `[[dir]]` source |
| `d` | Open the audio device picker. |
| `x` then `y` | Remove the selected source. Confirm with `y`; any other key cancels. |
| `r` | Toggle `recursive` on the selected source. cliamp scans it again immediately. |
| `u` / `Ctrl+Z` | Undo the last playlist edit |
| `←` / `Backspace` / `Esc` | Back to the tracks screen |

In the file browser, press `D` to add selected directories as live `[[dir]]`
sources instead of expanding them into explicit tracks. If none are selected,
cliamp adds the selected directory or the directory that you are browsing. This
browser mode starts with `a` above, `o` from the tracks screen, or `D` from the
list screen. cliamp skips and reports directories that are already referenced.

## Favorites

Press `f` on a track to toggle its favorite state. The key works in the
queue, the playlist, a provider browser track list, and
search results. cliamp collects favorite tracks in the virtual **"Favorites"**
playlist. This playlist always appears at the top of the playlist list, even
when empty and regardless of the source playlist.

Favorites apply across playlists. A track that you favorite in "gym" appears in
"Favorites", and the reverse is also true. `~/.config/cliamp/favorites.toml`
stores the "Favorites" playlist. Like "Recently Played", it is a virtual
playlist that you cannot rename, delete, or change in the playlist. Use
`f` again to remove a favorite.

cliamp does not write `favorites.toml` while the file holds a damaged section
or an entry without a path. The other entries still show. The error after `f`
names the line. Correct the line to use `f` again.

Favorite tracks show a small red `♥` marker in the track list. The marker
column is always reserved, so a toggle does not move the titles.

`f` follows the marker: a track without a marker becomes a favorite, and a track
with a marker leaves the favorites. Another cliamp process can change the
favorites too, for example `cliamp playlist favorite`. When it already made the
same change, `f` does not reverse it. A running cliamp shows the changes of
another process after its own next change of a favorite, or after a restart.

When the track comes from Spotify, Navidrome, or Yandex Music, cliamp also saves
the favorite on that service. Spotify adds the track to Liked Songs. Navidrome
stars the song. Yandex Music adds the track to Liked Tracks. The local file
stays the source of truth. If the service call fails, the local favorite stays
and the status bar shows a warning with the provider name. See
[spotify.md](spotify.md), [navidrome.md](navidrome.md), and
[yandex.md](yandex.md).

On a radio station, `f` toggles the station favorite. On a podcast show, `f`
subscribes or unsubscribes. In the country browser, `f` pins a country.

### Bookmarks became favorites

Older versions had a separate per-playlist bookmark on `f` with a `★` marker,
and the favorite was on `n`. Now `f` is the only favorite key, and `n` has no
action.

The first time cliamp starts after the update, it copies each bookmarked track
into favorites. It does this one time. It writes the favorites first, then
creates `~/.config/cliamp/bookmarks_migrated`. Delete that file to copy the
bookmarks again. cliamp does not rewrite your playlist files. Files that
contain `bookmark = true` still load.

`cliamp playlist bookmark` and `cliamp playlist bookmarks` still work. They
are aliases of `cliamp playlist favorite` and `cliamp playlist favorites`.
These CLI commands change only the local favorites. They do not call Spotify,
Navidrome, or Yandex Music:

```sh
cliamp playlist favorite "gym" --index 3
cliamp playlist bookmarks
```
