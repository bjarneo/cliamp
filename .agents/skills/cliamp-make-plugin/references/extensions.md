# Hooks and other extensions

Use `assets/track-note/` for a hook with a test command. Event track objects use lower-case keys, including `album_art_url`. Provider callback inputs that carry `playlist.Track` use exported Go field names, including `ProviderMeta`.

| Intent | Contract |
|---|---|
| Read playback | `player.get`, `track.get`, `queue.get`, `queue.list` |
| Control playback | `control` permission. Queue edits use zero-based indices. Observe `queue.change` for the result. |
| Add a shortcut | `keymap` permission. Use a `keys` object such as `{"alt+h":"Show details"}`. Receive `key` with `key`. |
| Show a message | `ui.message` with `text` and optional `seconds`. No permission needed. |
| Open a screen | `ui` permission. Call `ui.screen` with `title`, `rows`, `columns`, `actions` and a unique `token`. Receive `ui.result` with `action`, `index`, `values` and `token`. Treat an empty action as cancel. |
| Publish to IPC | Call `publish` with `topic`, `payload` and optional `retain`. The host adds `plugin.<id>.`. |
| Save data | `store.get` and `store.set` with a string `key`. Supply a JSON `value` for a write. |
| Schedule an event | `timer.after` or `timer.every` with string `id` and numeric `seconds`. Handle `timer` and cancel with `timer.cancel`. |

Use `extensions` for services outside a provider. `lyrics` returns plain text or LRC. `artwork` returns a cover URL. `metadata` returns display fields. `resolver` needs `provider` permission and handles `provider.resolve` without adding a provider pane. `playlist` receives `playlist.export` with `tracks` and `args`. Add `control` to import track arrays with `playlist.import`.

Return promptly. Hooks have a five-second limit and share one worker with keys and commands. A command that calls its own provider can block that worker. Use the same guest function directly instead. Interactive calls can fail in headless mode.
