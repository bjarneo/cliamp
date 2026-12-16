# Plugin host services

Create one `pluginservice.New(id, cfg, emit, permissions)` per installed plugin with the approved manifest permissions. Check permissions before `Call(ctx, method, params)`. Use the installed ID, not a guest-supplied name. Pass a JSON object for `params`. Use `{}` for no arguments. Errors return a Go error. Successful changes return `true` unless the table specifies another result.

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
| `ipc.connect` | `{"path":"$XDG_RUNTIME_DIR/discord-ipc-0"}` | `{"id":3,"pid":1234}`. `path` must match an `ipc:<pattern>` permission. |
| `ipc.read` | `{"id":3,"max_bytes":4096,"timeout_ms":100}` | `{"data":"base64","eof":false}`. A timeout returns empty data and `eof:false`; EOF returns `eof:true`. |
| `ipc.write` | `{"id":3,"data":"base64"}` | Write all bytes. At most 1 MiB. |
| `ipc.close` | `{"id":3}` | Close the connection |

The filesystem write rules also apply to `cwd` and FFmpeg output paths. `fs.read` rejects credential files in the config directory.

Each plugin has separate 1 MiB stores for data and credentials. Data uses `plugins/<id>/store.json` in the data directory. Credentials use `plugin_<sha256-of-id>_credentials.json` in the config directory. The host replaces each file atomically with mode `0600`. The credentials file contains plain JSON, not encrypted data.

HTTP and WebSocket calls accept optional headers. For HTTP, use an optional `body` string or `json` value. Requests, handshakes and sends have a 5 second timeout. Both protocols check resolved addresses against `cfg[""]["allowed_private_addresses"]`. Only exact IP and port pairs permit private addresses.

Each plugin can open 4 sockets. Text messages have a 1 MiB limit.

`ipc` grants a raw byte stream to a local Unix socket or Windows named pipe. Patterns are `ipc:<pattern>` under `$XDG_RUNTIME_DIR/`, `$TMPDIR/`, `$TMP/`, `$TEMP/`, `/tmp/`, a direct child of one of those roots, or `\\.\pipe\`, with `*` only in the final segment. A bare pattern matches direct children of any allowed Unix root, and on Windows also single-component named pipes (case-insensitively). The host resolves symlinks and rejects escapes, other absolute paths, TCP endpoints, and cliamp's own `cliamp.sock` and `.pid` and `.lock` files by path and by inode, including hard links to them. Unix endpoints must be sockets owned by the current user or root inside a trusted directory chain; non-Linux Unix checks the chain up to the filesystem root. On Linux, connecting requires `openat2` and `/proc/self/fd` and binds the dial to the validated socket inode instead of falling back to an unbound path. Each plugin can open 8 IPC connections. `ipc.read` defaults to 4096 bytes and 100 ms; both reads and writes are limited to 1 MiB and a 5000 ms timeout. Operations honor call cancellation and the call deadline. The `pid` in the connect result is cliamp's process ID. `Close()` closes all IPC connections; the plugin owns all framing and protocol logic.

`exec.run` accepts optional `args`, `cwd` and `timeout` in seconds. The default and maximum timeout is 1800 seconds. `cfg[""]["allowed_binaries"]` extends `yt-dlp` and `ffmpeg`. Each plugin can run 4 processes. Both streams share a 4 MiB output limit. A line that reaches the 1 MiB scanner limit stops events for that stream.

`emit` must accept concurrent calls and return promptly. Queue events without a synchronous call into the guest. Process events are `exec.stdout` and `exec.stderr` with `{"id":1,"line":"text"}`, then `exec.exit` with `{"id":1,"code":0}`. Code `-1` indicates cancellation or timeout. Code `-2` indicates a wait error. Socket events are `websocket.message` with `{"id":2,"message":"text"}` and `websocket.close` with `{"id":2}`.

The call context bounds synchronous work. Process, WebSocket and IPC handles outlive the call, except that `Close()` closes IPC connections. Call `Close()` at plugin shutdown to cancel work and wait for final events.
