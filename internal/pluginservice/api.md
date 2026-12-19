# Plugin host services

Create one `pluginservice.New(id, cfg, emit, permissions)` per installed plugin. `permissions` contains the approved permissions from the plugin manifest, including any `ipc:` grant patterns; `cfg[""]["allowed_ipc"]` is the separate user allowlist. Check permissions before `Call(ctx, method, params)`. Use the installed ID, not a guest-supplied name. Pass a JSON object for `params`. Use `{}` for no arguments. Errors return a Go error. Successful changes return `true` unless the table specifies another result.

| Method | Example parameters | Result |
| --- | --- | --- |
| `fs.cwd` | `{}` | Current directory |
| `fs.abs` | `{"path":"song.mp3"}` | Absolute path |
| `fs.exists` | `{"path":"song.mp3"}` | Boolean |
| `fs.listdir` | `{"path":"."}` | Sorted names |
| `fs.read` | `{"path":"notes.txt"}` | Text from a regular file, at most 1 MiB |
| `fs.write`, `fs.append` | `{"path":"/tmp/notes.txt","content":"text"}` | File size limit of 16 MiB |
| `fs.mkdir`, `fs.remove` | `{"path":"/tmp/example"}` | Create directories recursively or remove one entry |
| `http.get`, `http.post` | `{"url":"https://example.org","headers":{"Accept":"text/plain"},"json":{"n":1}}` | `{"status":200,"body":"text"}`. The host returns the first 1 MiB. |
| `http.request` | `{"method":"GET","binary":true,"url":"https://example.org/audio"}` | `status`, `headers` and `body`. `binary` selects base64. Methods: GET, HEAD, PUT, POST, PATCH, DELETE. |
| `notify` | `{"title":"Track","body":"Artist"}` | `notify-send` with a 2 second timeout |
| `store.set`, `credentials.set` | `{"key":"k","value":{"n":1}}` | Any JSON value |
| `store.get`, `credentials.get` | `{"key":"k"}` | Value or `null` |
| `store.delete`, `credentials.delete` | `{"key":"k"}` | Remove one key |
| `store.keys`, `credentials.keys` | `{}` | Sorted keys |
| `store.clear`, `credentials.clear` | `{}` | Remove all keys in that store |
| `exec.run` | `{"binary":"ffmpeg","args":["-version"],"cwd":"/tmp","timeout":10}` | `{"id":1}` |
| `exec.alive`, `exec.cancel` | `{"id":1}` | `true` if the process was active |
| `websocket.connect` | `{"url":"wss://example.org","headers":{}}` | `{"id":2}` |
| `websocket.send` | `{"id":2,"message":"text"}` | Send a text message |
| `websocket.close` | `{"id":2}` | Close the connection |

The filesystem write rules also apply to `cwd` and FFmpeg output paths. `fs.read` rejects credential files in the config directory.

Each plugin has separate 1 MiB stores for data and credentials. Data uses `plugins/<id>/store.json` in the data directory. Credentials use `plugin_<sha256-of-id>_credentials.json` in the config directory. The host replaces each file atomically with mode `0600`. The credentials file contains plain JSON, not encrypted data.

HTTP and WebSocket calls accept optional headers. For HTTP, use an optional `body` string or `json` value. Requests, handshakes and sends have a 5 second timeout. Both protocols check resolved addresses against `cfg[""]["allowed_private_addresses"]`. Only exact IP and port pairs permit private addresses.

Each plugin can open 4 sockets. Text messages have a 1 MiB limit.

`exec.run` accepts optional `args`, `cwd` and `timeout` in seconds. The default and maximum timeout is 1800 seconds. `cfg[""]["allowed_binaries"]` extends `yt-dlp` and `ffmpeg`. Each plugin can run 4 processes. Both streams share a 4 MiB output limit. A line that reaches the 1 MiB scanner limit stops events for that stream.

`emit` must accept concurrent calls and return promptly. Queue events without a synchronous call into the guest. Process events are `exec.stdout` and `exec.stderr` with `{"id":1,"line":"text"}`, then `exec.exit` with `{"id":1,"code":0}`. Code `-1` indicates cancellation or timeout. Code `-2` indicates a wait error. Socket events are `websocket.message` with `{"id":2,"message":"text"}` and `websocket.close` with `{"id":2}`.

The call context bounds synchronous work. Process and socket handles outlive the call. Call `Close()` at plugin shutdown to cancel work and wait for final events.
