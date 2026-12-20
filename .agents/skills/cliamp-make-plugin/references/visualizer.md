# Visualizer contract

Use `assets/meter/` as the Rust example. Set `visualizer` to `true`. The default input has 10 bands. Set `bands` to 64 or 128 for higher resolution. Use `plugin!(handle, draw)` in Rust or set `cliamp.Render` in a Go `init` function.

`vis.init` receives rows and columns. `vis.destroy` signals deselection. When a timeout replaces the reactor, cliamp calls `vis.init` again before the next frame for a selected visualizer. Layout panes render plugin visualizers without `vis.init`. The current frame also has its own dimensions. Resize from them and handle tiny dimensions. The SDK decodes rows, columns, frame number and normalized `f32` levels. Use elapsed time rather than an assumed frame rate when the effect depends on time.

Return UTF-8 text or a cell buffer. Start a cell buffer with `0xff`. Append exactly `rows * cols` cells in row order. Each cell is one little-endian `u32` code point and two ANSI palette bytes for foreground and background. To use the default foreground or background of the terminal, add `DEFAULT_FG` or `DEFAULT_BG` to the code point with `|`. In Go, use `cliamp.DefaultFG` and `cliamp.DefaultBG`. The host then ignores that palette byte. A theme with a background sets the default colors. cliamp 3.0.0 does not read these flags and draws `�`. A text frame keeps SGR escapes such as `\x1b[39m` and `\x1b[49m` in every version. Pick single-column characters. Keep drawing under 50 ms. Avoid network, file and process calls in the frame callback.

Use `audio.get` for peaks, stereo data, loudness and beat. The first result can be null. `theme.get` supplies the active theme. A plugin that adds a separate pane also needs `layout` permission. Declare `image` only for image operations.

Run `cliamp plugins test meter/meter.wasm` to exercise an 80 by 10 frame. Verify silence, one loud band, a resize and mode changes. Select the installed mode by display name with `cliamp --visualizer Meter`. Import-free Music ABI 1 modules use a different adapter and do not need a cliamp SDK wrapper.
