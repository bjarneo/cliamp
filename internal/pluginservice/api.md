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
| `http.get`, `http.post` | `{"url":"https://example.org","headers":{"Accept":"text/plain"},"json":{"n":1}}` | `{"status":200,"body":"text"}`. A body over the limit returns an error. |
| `http.request` | `{"method":"GET","binary":true,"url":"https://example.org/audio"}` | `status`, `headers` and `body`. `binary` selects base64. Methods: GET, HEAD, PUT, POST, PATCH, DELETE. |
| `http.get`, `http.request` with GET | `{"method":"GET","url":"https://api.example.org/items?cursor=next","browser_cookies":true,"binary":true,"reload":false}` | With existing `http` permission, use the configured browser's cookies for an HTTPS GET without a body. Same `status`, `body`, `headers` result; text by default, base64 with `binary:true`. |
| `notify` | `{"title":"Track","body":"Artist"}` | `notify-send` with a 2 second timeout. Without this program, as on macOS and Windows, the call returns an error. |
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
| `ipc.connect` | `{"path":"$XDG_RUNTIME_DIR/app.sock"}` | `{"id":3,"pid":1234}` |
| `ipc.read` | `{"id":3,"max_bytes":4096,"timeout_ms":100}` | `{"data":"base64","eof":false}` |
| `ipc.write` | `{"id":3,"data":"base64"}` | Write bytes |
| `ipc.close` | `{"id":3}` | Close the connection |

The filesystem write rules also apply to `cwd` and FFmpeg output paths. `fs.read` rejects credential files in the config directory.

Each plugin has separate 1 MiB stores for data and credentials. Data uses `plugins/<id>/store.json` in the data directory. Credentials use `plugin_<sha256-of-id>_credentials.json` in the config directory. The host replaces each file atomically with mode `0600`. It locks the file and reads it again before each change, so the values that `cliamp setup` or a second cliamp saved stay. The credentials file contains plain JSON, not encrypted data.

HTTP and WebSocket calls accept optional headers. For HTTP, use an optional `body` string or `json` value. An HTTP request has a 5 second timeout and a body limit of 1 MiB. With the `provider` permission, the timeout is 30 seconds and the body limit is 6 MB. A longer body returns an error. WebSocket handshakes and sends have a 5 second timeout. Both protocols check resolved addresses against `cfg[""]["allowed_private_addresses"]`. Only exact IP and port pairs permit private addresses. Both protocols connect directly and do not use the proxy variables.

Set `browser_cookies:true` on `http.get`, or on `http.request` with `method:"GET"`, to use host-held browser cookies. This uses only the existing `http` permission: there is no additional permission or origin allowlist. Browser-cookie requests require a valid HTTPS URL without userinfo or fragments and cannot have a `body` or `json` value. The existing DNS/IP guard still applies. The browser comes only from `cfg[id]["cookies_from"]`, captured at construction; browser selectors and credentials are not accepted from the guest. `binary` retains the ordinary HTTP convention: a text body by default, or bytes/base64 with `binary:true`. When `browser_cookies` is absent or false, ordinary HTTP behaviour is unchanged, including caller-supplied authentication and response headers.

Each plugin and normalized HTTPS origin has an isolated cookie client, separate from ordinary HTTP. Origins are cache keys, not authorization grants. Requests reuse it until `reload:true`, a cancellation, a failed request, an empty/expired cookie session, or a non-2xx response clears it. `ReleaseConnections` and `Close` clear all browser sessions; an export in flight cannot restore them. The usual time and body limits apply, including export time. Redirects are never followed. Caller-supplied `Cookie`, `Cookie2`, `Authorization`, `Proxy-Authorization` and `Host` headers are rejected case-insensitively. Reply headers omit `Set-Cookie`, `Set-Cookie2` and `Cookie` but preserve headers such as `Retry-After`. The host does not serialize its cookie jar into replies or populate the ordinary HTTP client. Origins control response bodies and unfiltered headers and may echo cookie values. URL, transport and export errors are sanitized without losing cancellation, timeout or oversized-body categories.

Each plugin can open 4 sockets. Text messages have a 1 MiB limit.

`ipc` grants a raw byte stream to a local Unix socket or Windows named pipe. The endpoint must match both an approved manifest `ipc:<pattern>` permission and `cfg[""]["allowed_ipc"]`. The allowlist uses the same syntax, with or without the `ipc:` prefix.

A pattern names one of these:
- A path under `$XDG_RUNTIME_DIR/`, `$TMPDIR/`, `$TMP/`, `$TEMP/` or `/tmp/`.
- A path under `\\.\pipe\`.
- A bare name. It matches a direct child of those Unix roots or a single-component named pipe.

Only the final segment may contain `*`.

The host resolves symlinks first. It rejects a resolved path outside the allowed roots, and both grants must match the resolved path. It rejects untrusted parent directories. It rejects TCP and the reserved paths and inodes of cliamp. Unix endpoints must be sockets that the current user owns. The host checks the peer user after it dials. Windows named pipes must belong to the current user.

Each plugin can open 8 IPC connections. Reads and writes are limited to 1 MiB. `ipc.read` defaults to 4096 bytes and 100 ms, and timeouts are at most 5000 ms. A read timeout returns empty data and `eof:false`. `ipc.write` needs at least 1 byte and closes the connection after a partial write. `ipc.connect` waits at most 5 s. `data` is standard base64 with padding. After `ipc.read` returns `eof:true`, the connection keeps its slot until `ipc.close`. A write that fails before the first byte keeps the connection. A write that fails after the first byte closes it. The guest implements all framing and protocol logic.

`exec.run` accepts optional `args`, `cwd` and `timeout` in seconds. The default and maximum timeout is 1800 seconds. `cfg[""]["allowed_binaries"]` extends `yt-dlp` and `ffmpeg`. Each plugin can run 4 processes. Both streams share a 4 MiB output limit. A line that reaches the 1 MiB scanner limit stops events for that stream.

`emit(ctx, name, data)` must accept concurrent calls. Queue events without a synchronous call into the guest. A process event must wait for space in the queue until `ctx` ends, because the guest needs each line and the exit. The process then waits too. A WebSocket event must not wait, because the reader of the socket answers the pings of the server. Process events are `exec.stdout` and `exec.stderr` with `{"id":1,"line":"text"}`, then `exec.exit` with `{"id":1,"code":0}`. Code `-1` indicates cancellation or timeout. Code `-2` indicates a wait error. Socket events are `websocket.message` with `{"id":2,"message":"text"}` and `websocket.close` with `{"id":2}`.

The call context bounds synchronous work. Process, WebSocket, Telegram and IPC handles outlive the call. When a guest instance ends, call `ReleaseConnections()`. It clears browser sessions and closes the WebSocket, Telegram and IPC connections, because the next instance does not know their IDs. Each WebSocket then sends `websocket.close`. Call `Close()` at plugin shutdown to cancel work and wait for final events.
