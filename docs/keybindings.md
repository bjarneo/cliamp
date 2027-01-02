# Keybindings

Press `?` in the player, a list or the full-screen visualizer to open the keymap.
Use `Ctrl+K` inside a text field or a confirmation prompt. A text field accepts `?` as text.
The keymap shows the active screen's commands first. At a confirmation prompt, it shows only the available answers.
Press `Ctrl+K` again to return to the same screen.

To run a command, select it and press `Enter`. The command acts as if you
pressed its key on the screen that opened the keymap. Press `/` to filter the
list first. The keymap cannot run key pairs such as `Left` `Right`, the `N`
then `j` seek, or a player command while another screen is open. For these
entries, a status message tells you which key to press, or that the command
does not work on this screen.

Scripts read the same list with `cliamp keymap`. The `screen` field of
`cliamp status --json` names the screen that owns the keyboard. See
[Screens](remote-control.md#screens).

## Non-Latin keyboard layouts

The keys also work from a layout that does not type Latin letters, such as
Russian, Greek, Arabic or Hebrew, in a terminal with the full
[Kitty keyboard protocol](https://sw.kovidgoyal.net/kitty/keyboard-protocol/)
(for example kitty, foot or Ghostty). A key that types a non-Latin character
runs the command of the key in the same place on a US layout: `й` is `q`,
`Ctrl+л` is `Ctrl+K`, and `Shift+؟` is `?`. Search and filter fields still get
the characters of your layout. Other terminals send keys as before.

Keys that type ASCII characters or Latin letters keep their meaning, so
AZERTY, QWERTZ and Dvorak work as before. On a Russian layout, `?` is
`Shift+7`, where that layout types it.

## Playback

| Key | Action |
|---|---|
| `Space` | Play / Pause. A track that still loads then starts paused. |
| `s` | Stop |
| `>` `.` | Next track |
| `<` `,` | Previous track. After the first 3 seconds of a track, restart that track. |
| `Left` `Right` | Seek -/+5s |
| `Shift+Left` `Shift+Right` | Seek -/+30s (configurable) |
| `N` then `j` | Seek to N * 10% of the track (for example, `7j` jumps to 70%, `0j` to the start) |
| `+` `-` | Volume up/down |
| `\` | Mute or restore the previous volume. A volume change also unmutes the player. |
| `Alt+T` | Cycle the clock between elapsed and total, elapsed and remaining, or remaining and total. |
| `Alt+L` | Toggle remaining playlist time and gapless status. |
| `Z` | Set the sleep timer. Each press selects 15, 30, 45, 60, 90 minutes, then off. |
| `]` `[` | Change speed by 0.25x |
| `m` | Toggle mono and save the choice in `config.toml` |
| `Ctrl+J` | Jump to time |

These keys also work in the provider pane, except the `N` then `j` seek. The
Local source shows the playlist manager there, which has its own keys.

## Navigation

| Key | Action |
|---|---|
| `Tab` | Cycle visible controls: Playlist / Source / Volume / EQ / Shuffle / Repeat / Sort / Speed / Playlist |
| `Shift+Tab` | Cycle the same controls in reverse |
| `j` `k` / `Up` `Down` | Move playlist cursor (wraps); see focused settings below for control actions |
| `PageUp` `PageDown` / `Ctrl+U` `Ctrl+D` | Move one page in the playlist, queue, file browser, provider lists, pickers or search results |
| `Home` `End` / `g` `G` | Go to the first or last item in a list |
| `Shift+Up` `Shift+Down` | Move track up/down in playlist/queue. Turn off shuffle to move a playlist track. |
| `Ctrl+O` | Reverse the playlist order, for example to play the newest added tracks first. The playing track keeps playing. A loaded local playlist saves the new order. Tracks from its directory source keep their scan order. Turn off shuffle first, and wait until a provider playlist has finished loading. |
| `h` `l` | Adjust the focused setting (EQ: select band) |
| `Enter` | Play selected track |
| `Alt+N` | Move the playlist cursor to the track that plays. Playback continues. |
| `Alt+R` | Restore the last list and track for the active source in this session. |
| `/` | Filter the playlist (navigate results with `↑` `↓` / `Ctrl+N` `Ctrl+P`; `Ctrl+U` clears the query; `Tab` toggles the queue for the selected result) |
| `Ctrl+X` | Expand/collapse playlist |
| `Ctrl+Z` | Undo the last removal from the playlist or the last play-next queue edit. It also brings the queue back that `Enter` on a list, or a playlist of the manager, replaced. A saved playlist does not come back, because you can load it again. A station or a podcast that `f` removed from the list of its source returns to its old place. The undo still works after a track change, or after a change of shuffle or repeat. In the playlist manager, undo the last manager edit. While the EQ has the focus, bring back the Custom curve that a changed preset replaced. |
| `o` | Open file browser |
| `b` `Esc` | Back to provider. From a focused setting, back to the playlist. |

In full and compact playback layouts, the first `Tab` from the playlist focuses
Source (`SRC`); `Shift+Tab` starts at Speed when it is visible. Source is skipped
when only one provider is available. Closing Settings skips EQ and Speed. A
short sidebar can omit Sort, or Shuffle and Repeat together, removing those Tab stops.
Metadata is read-only and never a separate Tab stop.

The provider pane remembers the selected playlist for each provider. When you leave an album or artist, the browser restores the parent selection and filter.
While a playlist loads, press `Enter` on another playlist to load that one instead. To stop the load and keep the current playlist, press `Esc`.
The heavy segment of a long list's header shows the cursor position. In the playlist header, the number before the slash is the position of the current track. Filter results underline matched characters.

In a window without the Settings sidebar, the playlist header shows a badge for shuffle and for repeat while they are on.

Use `Alt+R` in the player or provider pane to return to a source you played earlier.
If the playlist has tracks, press `Enter` to replace it or `Esc` to cancel.
Seekable tracks resume at the saved position when possible. The status line then shows the position, for example `Resumed at 02:43`. A provider's own resume position takes priority. Live radio reconnects to the live stream.

In the minimal (`40x10`) and simplified layouts, `Tab` and `Shift+Tab` keep
playback focus on the playlist, even though simplified mode hides the list.
`Esc` still opens the separate provider-list view. In the minimal layout, the
hint bar then shows the provider keys. Below `40x10`, only a resize message is
shown.

### Focused Settings

| Control | Keys |
|---|---|
| Source | `Left` `Right` / `h` `l` choose a provider; `Enter` opens it |
| Volume | `Right` `Up` / `l` `k` raise volume by 1 dB; `Left` `Down` / `h` `j` lower it |
| EQ | `Left` `Right` / `h` `l` select a band; `Up` `Down` / `k` `j` adjust its gain; `e` cycles presets |
| Shuffle | `Enter`, any arrow key, or `h` `j` `k` `l` toggles shuffle |
| Repeat | `Enter`, `Right` `Up` / `l` `k` cycle forward (Off / All / One); `Left` `Down` / `h` `j` cycle backward |
| Sort | `Enter`, `Right` `Up` / `l` `k` cycle forward (Original / Title / Artist / Album); `Left` `Down` / `h` `j` cycle backward. Reorders the queue; sort a saved playlist with `s` in the playlist manager |
| Speed | `Right` `Up` / `l` `k` / `]` increase by 0.25x; `Left` `Down` / `h` `j` / `[` decrease by 0.25x |

Press `Esc`, `Backspace` or `b` to go from a setting back to the playlist.

`Space` `s` `>` `<` `+` `-` `]` `[` `m` `z` `r` `e` `t` and `v` keep their action while a control has the focus.

## Text Input

Playlist search, native-provider search, URL, playlist-name, keymap, and jump
fields support these editor keys:

| Key | Action |
|---|---|
| `Left` `Right` | Move the cursor one character |
| `Home` `End` / `Ctrl+A` `Ctrl+E` | Move to the start or end of the field |
| `Backspace` `Delete` | Delete before/at cursor |
| `Ctrl+W` | Delete previous word |
| `Ctrl+U` | Clear text before cursor |

The Metadata shortcut is inactive while a text input is active.

### Search and filter modes

`/` filters the list on the screen. The list keeps all its rows until you
type. `Ctrl+F` searches the active provider. In Radio and Podcasts, `/` sends
the query to the provider when you press `Enter`.

In the keymap, file browser, provider browser, playlist manager and pickers, `Enter` applies the filter.
Press `/` to edit it again. Press `Esc` to clear it before you leave the list.
In the playback playlist, `Enter` plays the selected track. If no track matches, the field stays open.
In a provider list, `Enter` opens the selected playlist.

While a search or filter input is open, its line starts with a badge that
names the mode and the source, such as `[Filter: Playlist]`, `[Filter: Files]`,
`[Search: Spotify]` or `[Search: Radio]`. The line ends with `Esc Exit`. Press
`Esc` to leave the input. On a narrow panel, the hint bar still shows `Esc`.

If the active provider has no `Ctrl+F` search, `Ctrl+F` searches YouTube. The
overlay shows `[Search: YouTube]` and names the provider that has no search.

After a Radio or Podcasts search, the provider header shows `Search results`
and the hint bar shows `Esc Clear search`. Press `Esc` to go back to the full
list.

## EQ and Appearance

| Key | Action |
|---|---|
| `e` | Cycle EQ preset, including the saved Custom curve |
| `Alt+E` | Cycle to the previous EQ preset, including the saved Custom curve |
| `t` | Choose theme |
| `v` | Cycle visualizer and save the choice in `config.toml` |
| `Ctrl+V` | Pick visualizer from a list (live preview) |
| `V` | Full screen visualizer. Inside it, `v` cycles modes and saves the choice, `<`/`>` change track, `+`/`-` change volume, and `t` hides the episode name, leaving only the bracketed source. `f` toggles a pure mode that draws only the visualizer, edge to edge: no track line, time, seek bar or frame padding. Useful on a dedicated screen or CRT. `q` or `Esc` exits back to the player; `Ctrl+C` quits. |
| `Ctrl+H` | Toggle album headers for the session. The start value comes from `album_headers` |
| `Ctrl+G` | Toggle the key-binding hint bar (remembered in `hide_help_bar`) |
| `Ctrl+B` | Open/close the settings pane (remembered in `hide_settings_pane`) |

The EQ graph shows all ten bands from 70 Hz to 16 kHz when the settings pane has room.
With EQ in focus, the selected band shows its exact frequency and gain, even if the graph does not fit.

Theme and visualizer pickers support `/` filtering. While you browse, arrow
keys preview the selected option. `Enter` keeps it. `Esc` or `q` restores the option
active when the picker opened. While you type a filter, `Enter` applies it
and `Esc` cancels it.

## Features

| Key | Action |
|---|---|
| `f` | Toggle the favorite ♥ on the selected track. Favorites appear in the "Favorites" virtual playlist, and cliamp also saves them on Spotify, Navidrome, and Yandex Music. For directory radio stations outside saved local playlists, toggle Radio Favorites from the browser or playback playlist, including country and genre results. In the country browser, pin the selected country or region. On a podcast show, subscribe or unsubscribe. |
| `*` then `0`-`5` | Set the selected Navidrome track's rating. `0` clears it. The playing track shows `★N`, and Linux MPRIS reports the normalized rating. |
| `Ctrl+F` | Search with the active provider (Podcasts, Spotify, Navidrome, Jellyfin, Emby, Plex, Local), an installed Wasm search provider or YouTube. Available in playlist and provider-browser views. The search line names the source. See [Search and filter modes](#search-and-filter-modes). |
| `u` | Load URL (stream/playlist) |
| `Ctrl+R` | Start a failed load again: a URL, a feed, files or a provider playlist. The key works in the playlist while the message line shows `Ctrl+R to retry`. |
| `d` | Open the audio device picker |
| `y` | Show or close lyrics |
| `r` | Retry lyrics lookup while lyrics are open |
| `[` / `]` | Adjust synced-lyrics timing offset (−/+250 ms) while lyrics show timestamped lines |
| `Space`, `>` / `.`, `<` / `,` | Pause or resume, next track, previous track while lyrics are open |
| `←` / `→`, `Shift+←` / `Shift+→`, `+` / `-` | Seek, seek by the large step, change the volume while lyrics are open |
| `i` | From the playlist, open full info for the highlighted item, including Path (`Up`/`Down` or `j`/`k` scroll; `i`/`Esc`/`q` closes) |
| `Ctrl+I` | Toggle Metadata below Settings for the highlighted playlist item (remembered in `show_metadata`; requires a terminal that distinguishes Ctrl+I from Tab) |
| `Ctrl+S` | Save track to `[downloads].directory` (default `~/Music/cliamp`) |
| `w` | Save the highlighted track to a local playlist. To save the complete loaded list, press `p` and then `w`. |
| `N` | Open the active provider browser. In the radio pane, open the country browser. |
| `L` | Open Local provider |
| `R` | Toggle the Radio provider: open the station directory from another source, or return to the previous source while Radio is active. While cliamp radio is active, the hint bar shows it as `R Radio directory`; while Radio is active, as `R Previous source`. |
| `O` (`Shift+O`) | Open Podcasts provider |
| `S` | Open Spotify provider |
| `P` | Open Plex provider |
| `J` | Open Jellyfin provider |
| `E` | Open Emby provider |
| `Y` | Open YouTube (All). Press `Y` again to open YouTube, then YouTube Music |
| `C` | Open SoundCloud provider |
| `X` | Open Mixcloud provider |
| `M` | Open NetEase provider |
| `Q` | Open Qobuz provider |
| `T` | Open Tidal provider |
| `I` | Open iBroadcast provider |
| `K` | Open Bandcamp provider |
| `U` | Open Telegram provider |
| `B` | Open Audiobookshelf provider |

Metadata belongs to the main playback view, not provider browsers, and follows
the highlighted playlist row even when another item is playing. Enabling it
without a usable Settings sidebar opens the full info overlay instead; the
preference remains saved for a wider layout. See
[Metadata](configuration.md#metadata) for fields and layout behavior.

## Playlist and Queue

The `▸` marker follows the cursor. The `▶` marker stays on the track that plays.
When you pause, `⏸` replaces `▶`. A track can show both the cursor and the playback marker.
`Q1`, `Q2` and the other queue positions show the play order in the playlist and its filter results.

| Key | Action |
|---|---|
| `a` | Toggle the queue (play next) |
| `A` | Queue manager |
| `c` | In the queue manager: clear the queue. For two or more tracks, press `c` again to confirm. `Esc` cancels and returns to the queue. |
| `d` | In the queue manager: open the audio device picker |
| `x` | In the queue manager: remove the highlighted track |
| `F` | Subscribed shows overlay (any provider that keeps subscriptions) |
| `x` | Remove the highlighted track from the current playlist. If the track plays, playback stops. |
| `p` | Playlist |
| `r` | Cycle repeat mode (Off / All / One). One replays the track when it ends. `>` `.` still move on to the next track |
| `z` | Toggle shuffle |

While shuffle is on, the playlist lists tracks in play order. The tracks that
played before the current track are above it. The tracks that play next are
below it. When you play a new track from a search or a browser, cliamp puts it
directly after the current track. Each row keeps its original track number. The
album headers stay hidden until you turn off shuffle. When you turn off
shuffle, the playlist returns to the original order and the cursor stays on the
same track.

### Inside the subscribed shows overlay

`F` lists the shows you subscribed to, without touching the network. Unlike
`Enter` in the provider list, every action here appends, so the playlist and
the play-next queue stay.

| Key | Action |
|---|---|
| `↑` `↓` / `j` `k` | Move cursor (wraps) |
| `/` | Filter by show title or author; `Enter` applies, `Esc` clears |
| `Enter` | Append the show's episodes and play the first appended |
| `a` | Append the show's episodes, leaving playback alone |
| `q` | Append the show's episodes and queue them newest first |
| `l` | Append only the newest episode and add it to the end of the queue |
| `L` | Append the newest episode of every subscribed show |
| `Esc` `F` | Close |

`L` fetches feeds concurrently and keeps subscription order. Shows whose feed
fails are counted in the overlay's error line rather than dropped silently.
### Inside the save-to-playlist picker

Reached with `w`. The list shows your saved playlists plus a **New playlist**
row at the end.

| Key | Action |
|---|---|
| `Enter` | Add the tracks to the end of the selected playlist, or create a new one |
| `p` | Add the tracks to the start of the selected playlist instead |
| `/` | Filter destinations by name. Press `Enter` to apply the filter or `Esc` to clear it. |
| `Esc` `q` | Cancel |

`Enter` skips tracks the playlist already holds. `p` moves them to the front
instead, since putting a track first is an ordering request rather than a
duplicate. Tracks the playlist only holds through a `[[dir]]` source cannot be
reordered, so `p` leaves them alone and reports them as skipped.

### Inside the playlist

| Key | Action |
|---|---|
| `↑` `↓` / `j` `k` | Move cursor |
| `/` | Filter (incremental); `Esc` clears |
| `Enter` / `→` | List screen: open the selected playlist. Tracks screen: replace the loaded playlist with this one and play the **selected** track. |
| `p` | Tracks screen: play all from the top |
| `w` | List: save the loaded playlist with the playlist picker. Tracks: copy marked or selected tracks to another playlist. |
| `Space` | Tracks: mark/unmark highlighted track (advances on mark, stays on unmark) |
| `Shift+Up` `Shift+Down` / `[` `]` | Tracks: move the highlighted track and save the playlist |
| `f` | Tracks: toggle the favorite ♥ on the highlighted track. In "Favorites", an unfavorite removes the row, and `Ctrl+Z` brings it back. |
| `s` | Tracks: sort and save, cycling `track`, `title`, `artist`, `album`, `artist+album`, `path` |
| `o` | Tracks: open file browser to add files to this playlist |
| `D` | List: open the file browser to add `[[dir]]` sources to the selected playlist. Tracks: open the directory-sources screen. |
| `a` | List: create a playlist. After naming it, the file browser opens at `~`. Use `Enter` to enter a directory, `Space` to select folders or files, `Enter` to confirm, or `Esc` to finish. Tracks: mark or unmark all visible tracks. |
| `r` | List: rename the playlist (`Favorites` and `Recently Played` cannot be renamed) |
| `d` | Open the audio device picker |
| `x` | List: delete playlist (confirms; `Favorites` and `Recently Played` cannot be deleted). Tracks: remove marked tracks, or highlighted track when none are marked |
| `A` | List: append the selected playlist to the current one, keeping what is loaded. Tracks: append the marked tracks, or the highlighted one. |
| `Ctrl+Z` / `u` | Undo the last manager edit. Sorts in a row count as one edit. |
| `←` `Backspace` `h` `q` | Tracks screen: go back to the list |
| `Esc` `q` | Close the playlist or go back |

Shift-letter keys switch providers. Playlist-manager track actions use lowercase
or punctuation keys. `A` and `D` are the exceptions. `A` appends tracks to the
current playlist. `D` opens the directory-sources screen. While a delete prompt
waits for an answer, `y` or `Y` confirms and any other key cancels. The
Shift-letter keys do not switch providers then.

#### Directory sources screen (`D` from the tracks screen)

| Key | Action |
|---|---|
| `↑` `↓` / `j` `k` | Navigate directory sources |
| `a` | Open the file browser to add a directory as a `[[dir]]` source |
| `d` | Open the audio device picker |
| `x` then `y` | Remove the selected source. `y` confirms; any other key cancels. |
| `r` | Toggle `recursive` on the highlighted source |
| `Ctrl+Z` / `u` | Undo the last manager edit |
| `←` `Backspace` `h` `Esc` | Back to the tracks screen |

## File browser

| Key | Action |
|---|---|
| `↑` `↓` / `j` `k` | Move cursor |
| `←` `→` / `h` `l` / `Enter` | Go back; open a directory or file |
| `/` | Filter files |
| `Space` | Select or unselect file/directory |
| `a` | Select/unselect all visible audio files |
| `R` | Replace the playlist with the selected files. It asks first when the playlist holds tracks. |
| `w` | Write selected files to a local playlist |
| `D` | Add selected folders as live `[[dir]]` sources to the target playlist. If none are selected, add the selected folder or the open directory. The browser stays open. |
| `Enter` | With a selection, add the selected files and folders |
| `~` `.` | Jump to home / current working directory |
| `Alt+C` to `Alt+Z` | On Windows, change to that drive |
| `Esc` `q` `o` | Close file browser |

`Enter` adds the file or the selected files to the end of the playlist. When
nothing plays, the first added track starts.

A selection can hold files and folders from more than one folder. It stays when
you open another folder. cliamp clears it when you open the file browser again.

The browser lists the folders first and then the files, each by name. The order
ignores letter case and reads digits as numbers, so `track 2` comes before
`track 10`. Marked files and folders join the queue or the playlist in the same
order.

A folder on a slow disk shows `Loading folder…` until its files arrive. `h` opens
the parent folder and `Esc` closes the browser at any time.

When the browser adds to a playlist, selected folders become `[[dir]]` sources.
Selected audio files become explicit tracks. This mode starts when you open the
browser with `D` from the manager list, with `o` from the tracks screen, or
after you create a playlist with `a`. In this mode, the hint bar shows
`Esc Done`, because cliamp adds the selection before it closes the browser.

## Provider browser (`N` key)

Press `N` to open a provider. These providers share the browser keys below:
Navidrome, Lyrion, Plex, Jellyfin, Emby, Audiobookshelf, Spotify, Qobuz,
Tidal, iBroadcast, Bandcamp, Mixcloud, Podcasts, and YouTube Music. Artist and album
screens exist only where the provider implements them: Navidrome, Lyrion,
Jellyfin, Emby, Audiobookshelf, Qobuz, Tidal, iBroadcast, Bandcamp, and Mixcloud. Podcasts
reuses those screens for categories and shows. Plex reuses them for album
collections and their albums. Spotify and YouTube Music have no artist or album
screens. Their playlists appear in the provider pane, as do the playlists and
albums of Plex, Jellyfin and Emby and the saved albums of Spotify. `N` shows a menu of the browse
modes first. A provider with 1 mode, such as Radio, Podcasts or Plex, opens its
list at once.

| Key | Action |
|---|---|
| `↑` `↓` / `j` `k` | Move cursor (wraps from top to bottom) |
| `←` `→` / `h` `l` | Go back; open the selected item |
| `/` | Filter the visible list, including Radio's complete genre/tag index. In the Mixcloud Genres list, `Enter` searches the complete server-side genre/tag catalog. |
| `f` | On a track, toggle its favorite ♥. In the Mixcloud Genres list, favorite or unfavorite the selected genre. The Mixcloud plugin saves the favorite genres. On a podcast show, subscribe or unsubscribe. |
| `l` | Provider list, on a podcast show row only: append its newest episode and add it to the end of the queue, without replacing the playlist. Elsewhere in the browser `l` opens the selected item. |
| `a` | Append all visible tracks to the playlist. Provider list, on a podcast show row only: append every episode without replacing the playlist. |
| `Enter` | Open the selected artist or album. A Radio tag loads up to 200 matching stations; a selected track plays and queues the rest of the visible list. |
| `R` | Replace the playlist with all visible tracks and start from the top. It asks first when the playlist holds tracks. |
| `q` | Queue the highlighted track to play next |
| `s` | Cycle album sort (album list only) |
| `S` `P` `J` `E` `B` `Y` `C` `X` `M` `Q` `T` `K` `U` `I` `L` `R` `O` | Switch to that provider without opening the main pane. `R` toggles between Radio and the source you came from. `Y` opens the next YouTube provider, as in the main view. On the track screen, `R` replaces the playlist instead. |
| `N` | In Jellyfin (unless `start_view = "playlists"`), and in Navidrome with `start_view`, reopen the browse-mode chooser. Elsewhere, switch to Navidrome. |
| `Esc` `b` | Go back one level; close the browser |

While you type in the `/` filter, the Shift+letter switches and `N` do not
work. These keys add their letter to the filter.

The Mixcloud browser menu has **By Show**, **By Creator**, **By Creator / Show**,
and **Genres**. Genre favorites add Latest/Popular rows to the provider pane and
show-sort menu. They do not change the Mixcloud website account. The header
shows a source path such as `Navidrome / Miles Davis / Kind of Blue / Tracks`.
This keeps the current provider and open location visible. Track rows show
right-aligned durations when the provider provides them.

For Mixcloud, `Enter` on a show, on a creator collection or on a genre opens its
tracks in the browser. The main playlist stays. To replace it with these tracks,
press `R`.

For Podcasts, **Browse Categories** opens **Genre**, then **Show**. `Enter` on a
show replaces the main playlist with its episodes without starting playback.
Then `Enter` plays an episode and `a` toggles its play-next queue entry.

## Provider playlist list

The playlists pane appears when the focus is on a provider, such as Spotify,
Navidrome, Podcasts, or Local:

| Key | Action |
|---|---|
| `↑` `↓` / `j` `k` | Move cursor (wraps) |
| `Ctrl+U` `Ctrl+D` | Scroll by page |
| `Enter` | Load the tracks of the selected playlist |
| `o` | Open the file browser |
| `u` | Load a URL |
| `/` | Filter the playlist list. In Podcasts, type a show name or publisher RSS URL, then `Enter` to search; typing alone sends no search requests. |
| `f` | In Podcasts, subscribe or unsubscribe from the selected show |
| `Ctrl+F` | Run the provider online or server search (Spotify, Navidrome, NetEase, and others). |
| `Ctrl+R` | Refresh the provider: reload the open podcast show in place, or return to the playlist list. For Mixcloud, also clear the cached `/me/` identity. |
| `p` | Open the playlist as an overlay (the Local source shows it directly; create, rename, delete, add dirs/tracks) |
| `S` `P` `J` `E` `B` `Y` `C` `X` `M` `Q` `T` `K` `U` `I` `L` `R` `O` | Switch to that provider; `R` toggles between Radio and the source you came from |
| `N` | Open the browser of the provider on screen |
| `Ctrl+P` | In Telegram, pick the chats, groups and bots that show up in the list. `Space` marks a row, `a` marks all rows and `n` marks none. `Enter` saves the choice, and `Esc` cancels it. |
| `Space` `s` `>` `<` `←` `→` `+` `-` `]` `[` `m` `z` `r` `e` `t` `v` | The same action as in the player. A message shows the new value of a setting. In the Local source, the keys of the playlist manager apply instead. |
| `Tab` | Leave the provider pane and focus Source, or the first visible playback control |
| `Shift+Tab` | Leave the provider pane and focus the last visible playback control (Speed, or Repeat with Settings closed) |
| `Esc` `b` | Back to the playlist pane; in Podcasts, clear show search first |

Playlist rows show `Name · N tracks · 1h 23m` when the provider returns track
counts and total duration. A saved playlist has a total duration when the length
of each track is known. The header shows `Provider / Playlists`. The loaded
playlist has a `●` marker. Spotify groups playlists under section headers (`── library ──`, `── your playlists ──`, `── followed playlists ──`). Jellyfin and Emby group their rows under `── Playlists ──` and `── Albums ──`. For configured accounts, Mixcloud shows Your Mixcloud first: Favorites and uploads. It then
shows Browse shortcuts, public collections, Discover charts, and a
Latest/Popular pair for each locally favorited genre under Music Styles. Leaving
a provider-pane Browse shortcut returns to the provider pane.

Podcasts lists subscriptions and Apple's top shows. `/` searches up to 100 shows;
`Enter` on a show replaces the playlist without playing. `Ctrl+R` reloads a show
opened from this list or the category browser; reopen `Ctrl+F` shows to fetch
those feeds again. See [podcasts.md](podcasts.md) for startup and country settings.

## Search results overlays

Use these keys when `Ctrl+F` opens provider search or the YouTube search and the
results list is open:

| Key | Action |
|---|---|
| `↑` `↓` / `j` `k` / `Ctrl+N` `Ctrl+P` | Move cursor (single item) |
| `PageUp` `PageDown` / `Ctrl+U` `Ctrl+D` | Scroll results by page |
| `Enter` | Play the selected track now |
| `a` | Append the selected track to the playlist (the results close unless `keep_search_open = true`) |
| `q` | Queue the selected track to play next (the results close unless `keep_search_open = true`). For 10 seconds after they close, the first `q` in the player does not quit cliamp. It asks you to press `q` again. |
| `R` | (Provider search only) Replace the playlist with the selected track or album and play it |
| `f` | Toggle the favorite ♥ on the selected track. On a podcast show, subscribe or unsubscribe. |
| `w` `p` | (Provider search only) Save the selected track to a playlist of the provider. Local, Navidrome and Spotify can do this, and an installed provider can if it accepts new tracks. |
| `Esc` `Backspace` | Back to the search input |

Podcasts returns show collections (up to 20), not episodes. `Enter` appends the
feed's episodes and starts the first; `a` appends them and starts the first if
the playlist was empty or nothing is playing. `q` appends and queues the
episodes newest first after any already queued tracks, starting queued
playback if nothing is playing.

On an album result, `Enter` appends the album's tracks to the playlist and
starts the first one, so the playlist you built up stays. `R` replaces the
playlist with the album instead. When the playlist is not empty, `R` asks first:
`Enter` confirms and `Esc` cancels, because the replace cannot be undone.

## Fuzzy search

Local search boxes use fuzzy matching. Every word of the query must match, in
any order. The characters of a query word must appear in order but do not need
to be next to each other, and the match enters each word of the name at its
first letter. Results are ranked by relevance, with the best match first. For
example, `skr` and `saku` both find a track named "Sakura", `lst` finds "Love
Story", and `mtlc rld` finds "Metallica - Reload". A query word that appears
inside a word, such as `allica`, also matches, ranked lower. Chinese, Japanese
and Korean names have no spaces, so each of their characters starts a word:
`天使テーゼ` finds "残酷な天使のテーゼ".

Case and accents do not matter. `beyonce` finds "Beyoncé", `mo` finds "MØ" and
`strasse` finds "Straße". When you type an accent, the names that have it come
first.

Start the query with `^` or `'` to match one literal phrase instead, spaces
included. Case and accents do not matter here either. `^queens of the stone age`
finds the names that start with that phrase, and `'stone age` the names that
contain it anywhere.

This applies to:

- `/` playlist search
- `/` file browser filter
- `/` provider playlist list filter, such as `metallica reload` for the
  album "Metallica — Reload"
- `/` provider browser filter, such as `floyd wall` for the album "The Wall"
  by Pink Floyd
- `/` subscribed shows filter, which matches the title or the author
- `Ctrl+F` when the active provider is Local (your saved playlists)

The other `/` filters, such as those of the playlist manager and the theme
picker, show each name that contains the query. They ignore case and accents too.

Other `Ctrl+F` providers, including Spotify, Navidrome, Jellyfin, Emby, Plex and Podcasts, send the query to their
search API. Their services control matching rules.

`Ctrl+F` on iBroadcast searches the downloaded library. A track matches when
its title, artist, album, or genre contains every word of the query. See
[ibroadcast.md](ibroadcast.md#usage).

## General

| Key | Action |
|---|---|
| `?` / `Ctrl+K` | Show keymap. `Enter` runs the selected command. `Esc` or `q` closes it. |
| `q` / `Ctrl+C` | Quit |

cliamp also quits as the `q` key does when it gets `SIGINT`, `SIGTERM` or `SIGHUP`. It then saves the resume position to `resume.json` in the config directory. The terminal sends `SIGHUP` when you close its window.
