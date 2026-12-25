package main

// ipc_client.go holds the IPC client of the cliamp CLI. The player commands,
// cliamp open and cliamp remote talk to the running cliamp through it.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
	"github.com/urfave/cli/v3"

	"github.com/bjarneo/cliamp/cmd"
	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/internal/termtext"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/resolve"
)

const (
	// callTimeout bounds a call, so a script such as a status bar module
	// never hangs on a busy cliamp.
	callTimeout = 10 * time.Second
	// longCallTimeout bounds a method that resolves or loads a list. A
	// yt-dlp playlist can take minutes to resolve.
	longCallTimeout = 5 * time.Minute
	// pluginCallTimeout bounds plugin.call. The plugin host gives a command
	// 5 minutes.
	pluginCallTimeout = 6 * time.Minute
)

// The exit codes of the CLI. A script can tell a cliamp that does not run
// from a call that failed.
const (
	exitFailed     = 1
	exitUsage      = 2
	exitNotRunning = 3
)

// exitError gives an error an exit code of the CLI.
type exitError struct {
	err  error
	code int
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

// reportedError is an error that the command printed already. main sets
// its exit code and prints nothing more.
type reportedError struct {
	err error
}

func (e *reportedError) Error() string { return e.err.Error() }
func (e *reportedError) Unwrap() error { return e.err }

// usageErrorf returns an error with the exit code of a usage error.
func usageErrorf(format string, args ...any) error {
	return &exitError{err: fmt.Errorf(format, args...), code: exitUsage}
}

// exitCode returns the exit code of the CLI for err. The command library
// returns an ExitCoder for a usage error, such as a help topic that does not
// exist.
func exitCode(err error) int {
	var exit *exitError
	if errors.As(err, &exit) {
		return exit.code
	}
	// The error of a failed child process has an exit code too.
	if errors.As(err, new(*exec.ExitError)) {
		return exitFailed
	}
	var coder cli.ExitCoder
	if errors.As(err, &coder) || errors.As(err, new(*cmd.UsageError)) {
		return exitUsage
	}
	// A lookup of a name that no playlist can have only finds nothing.
	if errors.Is(err, playlist.ErrInvalidName) && !errors.Is(err, playlist.ErrNotFound) {
		return exitUsage
	}
	return exitFailed
}

// userIPCError renders ipc.ErrNotRunning as the wording users see, with its
// own exit code. The ipc package returns a bare sentinel, so all CLI copy
// stays in the command layer.
func userIPCError(err error) error {
	if errors.Is(err, ipc.ErrNotRunning) {
		return &exitError{err: fmt.Errorf("cliamp is not running (no socket at %s)", ipc.DefaultSocketPath()), code: exitNotRunning}
	}
	return err
}

// cliRegistry is the method catalog that the CLI uses for the time limits
// and the params check.
var cliRegistry = sync.OnceValue(ipc.DefaultRegistry)

// callTimeoutFor returns the time limit of a call to method.
func callTimeoutFor(method string) time.Duration {
	if method == "plugin.call" {
		return pluginCallTimeout
	}
	if m, ok := cliRegistry().Lookup(method); ok && m.Long {
		return longCallTimeout
	}
	return callTimeout
}

// dial connects to the running cliamp.
func dial(ctx context.Context) (*ipc.Client, error) {
	client, err := ipc.Dial(ctx, ipc.DefaultSocketPath())
	if err != nil {
		return nil, userIPCError(err)
	}
	return client, nil
}

// callIPC calls method in the running cliamp and decodes its result into
// result. A nil result drops the result. Params that break the schema of
// the method are a usage error, and then the call does not start. The call
// ends at its time limit. The connection then closes. On Linux and macOS,
// cliamp then cancels the work of the call.
func callIPC(ctx context.Context, method string, params *ipc.Params, result any) error {
	return callWithin(ctx, callTimeoutFor(method), method, params, result)
}

// callWithin is callIPC with the time limit timeout.
func callWithin(ctx context.Context, timeout time.Duration, method string, params *ipc.Params, result any) error {
	raw, err := checkParams(method, params)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, err := dial(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	return callError(method, timeout, client.Call(ctx, method, raw, result))
}

// checkParams encodes params and checks them against the schema of method.
// The check needs no running cliamp, so a value out of range is a usage
// error that no call sends.
func checkParams(method string, params *ipc.Params) (json.RawMessage, error) {
	var raw json.RawMessage
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		raw = data
	}
	if _, failure := cliRegistry().Check(method, raw); failure != nil {
		if failure.Code == ipc.CodeInvalidParams {
			return nil, &exitError{err: failure, code: exitUsage}
		}
		return nil, failure
	}
	return raw, nil
}

// callError returns the error that the CLI shows for a failed call.
func callError(method string, timeout time.Duration, err error) error {
	var failure *ipc.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s did not finish within %s", method, timeout)
	case errors.As(err, &failure):
		return failure
	case errors.Is(err, ipc.ErrClientClosed), errors.Is(err, io.EOF):
		return errors.New("cliamp closed the connection")
	}
	return userIPCError(err)
}

// getState returns the state of the running cliamp.
func getState(ctx context.Context) (ipc.State, error) {
	var state ipc.State
	err := callIPC(ctx, "state.get", nil, &state)
	return state, err
}

// startLimit bounds the wait for a track that loads. cliamp gives up on a
// stream that does not answer before that. startPoll is the time between two
// looks at the state.
var (
	startLimit = time.Minute
	startPoll  = 100 * time.Millisecond
)

// awaitStart waits until the track that loads in state plays, and returns the
// state then. The call that starts a track returns before the track opens, so
// only a later state tells whether it plays. When the track does not start,
// the error has the reason.
func awaitStart(ctx context.Context, call ipcCaller, state ipc.State) (ipc.State, error) {
	track, index := state.Track, state.Queue.Index
	if track == nil || !state.Player.Buffering {
		return state, nil
	}
	for end := time.Now().Add(startLimit); state.Player.Buffering && time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-time.After(startPoll):
		}
		state = ipc.State{}
		if err := call(ctx, "state.get", nil, &state); err != nil {
			return state, err
		}
	}
	switch now := state.Track; {
	case state.Player.State == "stopped" && state.Player.StreamError != "":
		return state, fmt.Errorf("%s did not start: %s", trackName(*track), state.Player.StreamError)
	case now != nil && now.Path != track.Path && state.Queue.Index != index:
		// The queue skipped the track. A station that has a new URL keeps
		// its index.
		return state, fmt.Errorf("%s did not start. %s plays instead", trackName(*track), trackName(*now))
	}
	return state, nil
}

// reportStart waits for the start of the track that loads in state, and
// prints that name plays.
func reportStart(ctx context.Context, state ipc.State, name string) error {
	state, err := awaitStart(ctx, callIPC, state)
	if err != nil {
		return err
	}
	verb := "Playing"
	if state.Player.Buffering {
		verb = "Loading"
	}
	cmd.Printf("%s: %s\n", verb, name)
	return nil
}

// stateCall calls a method whose result holds the new state, and returns the
// state.
func stateCall(ctx context.Context, method string, params *ipc.Params) (ipc.State, error) {
	var result ipc.StateResult
	err := callIPC(ctx, method, params, &result)
	return result.State, err
}

// printJSON prints v as indented JSON.
func printJSON(v any) error {
	return termtext.PrintJSON(os.Stdout, v)
}

// onOff names a switch state.
func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// parseSwitch parses the argument of a switch command: on, off or toggle.
// toggle and no argument give nil, which flips the switch.
func parseSwitch(args []string) (*bool, error) {
	if len(args) == 0 {
		return nil, nil
	}
	switch strings.ToLower(args[0]) {
	case "on":
		return new(true), nil
	case "off":
		return new(false), nil
	case "toggle":
		return nil, nil
	}
	return nil, usageErrorf("use on, off or toggle, not %q", args[0])
}

// parseNumber parses a finite number.
func parseNumber(arg, what string) (float64, error) {
	value, err := strconv.ParseFloat(arg, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, usageErrorf("invalid %s %q", what, arg)
	}
	return value, nil
}

// parsePosition parses a 1-based position of the CLI and returns the 0-based
// index of the protocol.
func parsePosition(arg, what string) (int, error) {
	n, err := strconv.Atoi(arg)
	if err != nil || n < 1 {
		return 0, usageErrorf("invalid %s %q: give a number from 1", what, arg)
	}
	return n - 1, nil
}

// parseClock parses a time in seconds, m:ss or h:mm:ss.
func parseClock(arg string) (float64, error) {
	parts := strings.Split(arg, ":")
	if len(parts) > 3 {
		return 0, usageErrorf("invalid time %q: use seconds, m:ss or h:mm:ss", arg)
	}
	total := 0.0
	for i, part := range parts {
		value, err := strconv.ParseFloat(part, 64)
		if err != nil || value < 0 || math.IsNaN(value) || math.IsInf(value, 0) || (i > 0 && value >= 60) {
			return 0, usageErrorf("invalid time %q: use seconds, m:ss or h:mm:ss", arg)
		}
		total = total*60 + value
		if math.IsInf(total, 0) {
			return 0, usageErrorf("time %q is too large", arg)
		}
	}
	return total, nil
}

// clock formats seconds as m:ss, or h:mm:ss from one hour.
func clock(seconds float64) string {
	if seconds < 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		seconds = 0
	}
	total := int(seconds)
	if total >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", total/3600, total/60%60, total%60)
	}
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

// trackTitle returns the title of a track. A track without a title tag
// uses the base name of its path.
func trackTitle(t ipc.Track) string {
	if t.Title != "" {
		return t.Title
	}
	return filepath.Base(t.Path)
}

// trackName names a track as "Artist - Title", for a terminal.
func trackName(t ipc.Track) string {
	name := trackTitle(t)
	if t.Artist != "" {
		name = t.Artist + " - " + name
	}
	return termtext.Clean(name)
}

// queuePaths prepares the paths of cliamp play and cliamp queue add. A local
// path becomes absolute, because the running cliamp has its own working
// directory. A URL or another URI, such as spotify:track:..., goes as it is,
// but the name of a file can also start like a URI. A missing file is an error
// unless the path is a glob.
func queuePaths(args []string) ([]string, error) {
	paths := make([]string, 0, len(args))
	for _, arg := range args {
		_, missing := os.Stat(arg)
		if playlist.IsURL(arg) || missing != nil && resolve.URIScheme(arg) != "" {
			paths = append(paths, arg)
			continue
		}
		if missing != nil && !strings.ContainsAny(arg, "*?[") {
			return nil, usageErrorf("%w", missing)
		}
		abs, err := filepath.Abs(arg)
		if err != nil {
			return nil, err
		}
		if !utf8.ValidString(abs) {
			// JSON cannot hold these bytes. A file:// URL escapes them.
			abs = playlist.FileURL(abs)
		}
		paths = append(paths, abs)
	}
	return paths, nil
}

// table prints rows in aligned columns, with no spaces at the end of a
// line.
type table struct {
	buf  bytes.Buffer
	w    *tabwriter.Writer
	rows [][]string
}

func newTable() *table {
	t := &table{}
	t.w = tabwriter.NewWriter(&t.buf, 0, 0, 2, ' ', 0)
	return t
}

// row adds one row. Each cell ends at a tab, and row cleans its text.
func (t *table) row(cells ...string) {
	for i, cell := range cells {
		cells[i] = termtext.Clean(cell)
	}
	t.rows = append(t.rows, cells)
	fmt.Fprintln(t.w, strings.Join(cells, "\t"))
}

// print writes the table to stdout.
func (t *table) print() error {
	if err := t.w.Flush(); err != nil {
		return err
	}
	i := 0
	for line := range strings.Lines(t.buf.String()) {
		line = markCells(strings.TrimRight(line, " \n"), t.rows[i])
		if _, err := fmt.Println(cmd.Display(os.Stdout, line)); err != nil {
			return err
		}
		i++
	}
	return nil
}

// markCells makes the right-to-left cells of a printed row fields. The columns
// are aligned before that, because tabwriter counts the marks as cells.
func markCells(line string, cells []string) string {
	if !bidi.HasRTL(line) {
		return line
	}
	var out strings.Builder
	for _, cell := range cells {
		cell = strings.TrimRight(cell, " ")
		before, after, ok := strings.Cut(line, cell)
		if !ok {
			break
		}
		out.WriteString(before + bidi.Field(cell))
		line = after
	}
	return out.String() + line
}

// printTracks prints numbered tracks. current marks the track that plays,
// or -1. A track in the play-next order shows its place there.
func printTracks(tracks []ipc.Track, current int) error {
	w := newTable()
	for _, t := range tracks {
		marker := " "
		if t.Index == current {
			marker = "*"
		}
		duration := ""
		if t.Duration > 0 {
			duration = clock(float64(t.Duration))
		}
		next := ""
		if t.PlayNext > 0 {
			next = fmt.Sprintf("next %d", t.PlayNext)
		}
		w.row(fmt.Sprintf("%s %d", marker, t.Index+1), trackName(t), duration, next)
	}
	return w.print()
}

// maxPageLimit is the largest page that the protocol serves. A listing of
// all pages asks for pages of this size, so it needs fewer calls.
const maxPageLimit = 500

// fetchPages calls a paged method from offset. A limit above 0 fetches one
// page of that size. Else it fetches every page. It returns the response of
// the last call, and the page of that response holds the items of all the
// pages. page returns the page of a response.
func fetchPages[R, T any](ctx context.Context, method string, params ipc.Params, offset, limit int, page func(*R) *ipc.Page[T]) (R, error) {
	params.Offset, params.Limit = offset, limit
	if limit <= 0 {
		params.Limit = maxPageLimit
	}
	items := []T{}
	var last R
	for {
		var response R
		if err := callIPC(ctx, method, &params, &response); err != nil {
			return last, err
		}
		if current, ok := any(&response).(*ipc.QueuePage); ok && len(items) > 0 {
			if current.Revision != any(&last).(*ipc.QueuePage).Revision {
				return last, errors.New("the queue changed between pages: run the command again")
			}
		}
		got := page(&response)
		if len(items) > 0 && reflect.DeepEqual(got.Items, page(&last).Items) {
			break // the provider ignores the offset and sends the same page again
		}
		items = append(items, got.Items...)
		last = response
		if limit > 0 || got.NextOffset == nil || len(got.Items) == 0 {
			break
		}
		params.Offset = *got.NextOffset
	}
	all := page(&last)
	all.Items, all.Offset = items, offset
	if limit <= 0 {
		all.NextOffset = nil
	}
	return last, nil
}

// samePage returns a page result as its own page, for fetchPages.
func samePage[T any](page *ipc.Page[T]) *ipc.Page[T] { return page }

// decibels returns the level that a command prints with 1 digit. A level that
// rounds to 0.0 loses its sign, so it does not print as -0.0.
func decibels(db float64) float64 {
	if math.Abs(db) < 0.05 {
		return 0
	}
	return db
}

// statusFields returns the fields of cliamp status --format.
func statusFields(state ipc.State) map[string]string {
	fields := map[string]string{
		"state":        state.Player.State,
		"position":     clock(state.Player.Position),
		"duration":     "",
		"volume":       strconv.FormatFloat(decibels(state.Settings.Volume), 'f', 1, 64),
		"muted":        onOff(state.Settings.Muted),
		"speed":        strconv.FormatFloat(state.Settings.Speed, 'f', 2, 64),
		"shuffle":      onOff(state.Queue.Shuffle),
		"repeat":       state.Queue.Repeat,
		"mono":         onOff(state.Settings.Mono),
		"eq":           state.Settings.EQ.Preset,
		"visualizer":   state.Settings.Visualizer,
		"index":        "",
		"length":       strconv.Itoa(state.Queue.Length),
		"title":        "",
		"artist":       "",
		"album":        "",
		"path":         "",
		"station":      "",
		"stream_title": "",
	}
	if state.Player.Duration > 0 {
		fields["duration"] = clock(state.Player.Duration)
	}
	if state.Queue.Index >= 0 && state.Queue.Length > 0 {
		fields["index"] = strconv.Itoa(state.Queue.Index + 1)
	}
	if t := state.Track; t != nil {
		fields["title"] = trackTitle(*t)
		fields["artist"] = t.Artist
		fields["album"] = t.Album
		fields["path"] = t.Path
		fields["station"] = t.Station
		fields["stream_title"] = t.StreamTitle
	}
	for name, value := range fields {
		fields[name] = termtext.Clean(value)
	}
	return fields
}

// statusFieldNames lists the fields of cliamp status --format for its help.
const statusFieldNames = "state, title, artist, album, path, station, stream_title, position, duration, " +
	"index, length, volume, muted, speed, shuffle, repeat, mono, eq, visualizer"

// expandStatus replaces each {name} in format with the field of that name.
// Text in braces that is not a field name is an error.
func expandStatus(format string, fields map[string]string) (string, error) {
	var out strings.Builder
	for {
		start := strings.IndexByte(format, '{')
		if start < 0 {
			break
		}
		end := strings.IndexByte(format[start:], '}')
		if end < 0 {
			break
		}
		name := format[start+1 : start+end]
		value, ok := fields[name]
		if !ok {
			return "", usageErrorf("--format has the unknown field {%s}. Use these fields: %s", name, statusFieldNames)
		}
		out.WriteString(format[:start])
		out.WriteString(value)
		format = format[start+end+1:]
	}
	out.WriteString(format)
	return out.String(), nil
}

// renderStatus returns the text of cliamp status, for cmd.Display.
func renderStatus(state ipc.State) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 1, ' ', 0)
	line := func(label, value string) {
		if value != "" {
			fmt.Fprintf(w, "%s:\t%s\n", label, bidi.Field(termtext.Clean(value)))
		}
	}
	line("State", state.Player.State)
	if t := state.Track; t != nil {
		line("Track", trackTitle(*t))
		line("Artist", t.Artist)
		line("Album", t.Album)
		line("Station", t.Station)
		line("Now", t.StreamTitle)
	}
	switch {
	case state.Player.Duration > 0:
		line("Position", clock(state.Player.Position)+" / "+clock(state.Player.Duration))
	case state.Track != nil:
		line("Position", clock(state.Player.Position))
	}
	if state.Queue.Length > 0 {
		queue := strconv.Itoa(state.Queue.Length) + " tracks"
		if state.Queue.Index >= 0 {
			queue = fmt.Sprintf("%d of %d", state.Queue.Index+1, state.Queue.Length)
		}
		if state.Queue.PlayNext > 0 {
			queue += fmt.Sprintf(", %d to play next", state.Queue.PlayNext)
		}
		line("Queue", queue)
	}
	line("Source", state.Queue.Source)
	volume := strconv.FormatFloat(decibels(state.Settings.Volume), 'f', 1, 64) + " dB"
	if state.Settings.Muted {
		volume += " (muted)"
	}
	line("Volume", volume)
	line("Speed", strconv.FormatFloat(state.Settings.Speed, 'f', 2, 64)+"x")
	line("Shuffle", onOff(state.Queue.Shuffle))
	line("Repeat", state.Queue.Repeat)
	line("Mono", onOff(state.Settings.Mono))
	line("EQ", state.Settings.EQ.Preset)
	if until, err := time.Parse(time.RFC3339, state.Settings.SleepUntil); err == nil {
		line("Sleep", "stops at "+until.Local().Format("15:04"))
	}
	if state.Player.StreamError != "" {
		line("Error", state.Player.StreamError)
	}
	_ = w.Flush()
	return strings.TrimRight(b.String(), "\n")
}

// renderKeymap returns the text of cliamp keymap: the screen, then the rows
// of each section under a title.
func renderKeymap(keymap ipc.Keymap) string {
	var b strings.Builder
	screen := termtext.Clean(keymap.Screen.Label)
	fmt.Fprintf(&b, "Screen: %s\n", screen)
	titles := []struct{ section, title string }{
		{"current", "Current: " + screen},
		{"main", "Player and library"},
		{"plugins", "Plugins"},
	}
	for _, t := range titles {
		w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
		started := false
		for _, row := range keymap.Items {
			if row.Section != t.section {
				continue
			}
			if !started {
				fmt.Fprintf(&b, "\n%s\n", t.title)
				started = true
			}
			fmt.Fprintf(w, "  %s\t%s\n", termtext.Clean(row.Label), termtext.Clean(row.Action))
		}
		_ = w.Flush()
	}
	return strings.TrimRight(b.String(), "\n")
}

// advanceClock moves the position of a state that plays forward by the time
// since at, so a watched status shows a live clock between events.
func advanceClock(state ipc.State, at, now time.Time) ipc.State {
	if state.Player.State != "playing" || state.Player.Buffering {
		return state
	}
	// An older cliamp sends only the setting.
	speed := cmp.Or(state.Player.Speed, state.Settings.Speed, 1)
	state.Player.Position += now.Sub(at).Seconds() * speed
	if state.Player.Duration > 0 && state.Player.Position > state.Player.Duration {
		state.Player.Position = state.Player.Duration
	}
	return state
}

// watchRetry is the wait between two tries to reach cliamp in watch mode.
var watchRetry = 2 * time.Second

// whileRead returns a context that also ends when the reader of stdout goes
// away. A command that prints only changes would else run on until the next one.
func whileRead(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	out := os.Stdout
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for !readerGone(out) {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
		cancel()
	}()
	return ctx, cancel
}

// watchStatus prints the status each time it changes, until ctx ends or the
// reader of stdout goes away. When live is set, a clock that moves prints each
// second while a track plays. When cliamp is not running, it prints offline and
// tries again.
func watchStatus(ctx context.Context, live bool, render func(ipc.State) (string, error), offline string) error {
	ctx, stop := whileRead(ctx)
	defer stop()
	last := ""
	first := true
	emit := func(text string) {
		if text == last && !first {
			return
		}
		first = false
		last = text
		fmt.Println(text)
	}
	for {
		err := watchOnce(ctx, live, render, emit)
		if ctx.Err() != nil {
			return nil
		}
		// A cliamp that quits or that has too many connections is unavailable
		// only for a time.
		var failure *ipc.Error
		var exit *exitError
		if errors.As(err, &failure) && failure.Code != ipc.CodeUnavailable || errors.As(err, &exit) && exit.code == exitUsage {
			return err
		}
		emit(offline)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(watchRetry):
		}
	}
}

func watchOnce(ctx context.Context, live bool, render func(ipc.State) (string, error), emit func(string)) error {
	client, err := dial(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	if _, err := client.Subscribe(ctx, ipc.TopicState); err != nil {
		return callError("events.subscribe", callTimeout, err)
	}
	var state ipc.State
	var at time.Time
	have := false
	show := func(now time.Time) error {
		text, err := render(advanceClock(state, at, now))
		if err != nil {
			return err
		}
		emit(text)
		return nil
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if live && have {
				if err := show(time.Now()); err != nil {
					return err
				}
			}
		case event, ok := <-client.Events():
			if !ok {
				return client.Err()
			}
			switch event.Event {
			case ipc.TopicOverflow:
				// The server ended the subscription. A new one starts with
				// the current state.
				if _, err := client.Subscribe(ctx, ipc.TopicState); err != nil {
					return callError("events.subscribe", callTimeout, err)
				}
			case ipc.TopicState:
				var snapshot ipc.State
				if err := json.Unmarshal(event.Data, &snapshot); err != nil {
					return fmt.Errorf("decode the state: %w", err)
				}
				state = snapshot
				now := time.Now()
				at, have = now, true
				// Retained events keep the clock sample from publication.
				if live && event.Time > 0 && event.Time < now.UnixMilli() {
					at = time.UnixMilli(event.Time)
				}
				if err := show(now); err != nil {
					return err
				}
			}
		}
	}
}

// clearScreen returns the escape code that clears a terminal before each
// status of a watch. Output to a pipe gets no code.
func clearScreen() string {
	if term.IsTerminal(os.Stdout.Fd()) {
		return "\033[H\033[2J"
	}
	return ""
}
