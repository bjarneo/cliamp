# Provider contract

Declare `"permissions":["provider"]` and `"provider":{"features":[]}`. Add `http` for service requests. Use `assets/streambox/` for the smallest searchable catalog.

`provider.playlists` returns an array of objects with `id`, `name` and optional `trackCount` or `section`. `provider.tracks` receives `id`. Return an array with `title`, `artist`, `album`, `duration` in seconds and a `path` or `id`.

Use `path` for a direct HTTP URL. For a short-lived URL, declare `resolve` and return an opaque `id` instead. The player saves `plugin://<id>/<escaped-track-id>`. `provider.resolve` receives `id` and `uri` at playback time. Return `url` and `buffered:true` for a finite file. Return `segments` for consecutive media segments.

For a custom transport, return `stream` and `size` in bytes. `provider.read` receives the handle, byte `offset` and `limit`. Return at most `limit` bytes as base64. Go encodes `[]byte` automatically. Release the handle on `provider.close`. Keep decoding in the player.

Declare only supported features. `search` receives `query` and `limit`. `artists` requires `artists`, `artist_albums` and `album_tracks`. `albums` requires `albums` and `album_tracks`. Prefix every method with `provider.`. For multiple views, supply `provider.views` with `id` and `name` per view. Check the `view` parameter.

Declare `auth` and return `auth_required` to request sign-in. `provider.authenticate` receives a code when `provider.code_prompt` is set. Use `browser` permission for a verification page. Keep account data in `credentials`. Set up a local fixture server and allow only its exact IP and port in `[plugins] allowed_private_addresses`.

Verify provider list, search, tracks, playback, saved track resolution and restart. Confirm that an undeclared operation has no UI control. Use `cliamp remote call provider.list --wait` or `cliamp remote call provider.tracks --params '{"provider":"streambox","playlist":"stations"}' --wait`.
