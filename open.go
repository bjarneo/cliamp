package main

// open.go implements the cliamp:// protocol handler.
//
// `cliamp open <uri>` is what a desktop environment runs when someone clicks
// a cliamp:// link. It is the only entry point that acts on a string chosen
// by a web page, so it does two things carefully:
//
//   - Every URI goes through deeplink.Parse first, which validates the whole
//     grammar and returns a closed struct. Nothing from the URI is ever used
//     as an IPC method name.
//   - dispatch maps the parsed action onto a fixed set of methods written
//     out longhand below. Adding a reachable method requires editing this
//     file, which is the point.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/deeplink"
	"github.com/bjarneo/cliamp/ipc"
)

// deepLinkStartupTimeout bounds how long a cold start waits for its own IPC
// server to come up before giving up on the requested action. The player is
// already running by then, so exceeding it costs the action, not the session.
const deepLinkStartupTimeout = 15 * time.Second

func openCommand() *cli.Command {
	return &cli.Command{
		Name:      "open",
		Usage:     "handle a cliamp:// link",
		ArgsUsage: "<cliamp://...>",
		Description: "Plays or queues the target of a cliamp:// URI. Registered as the\n" +
			"system handler for the scheme by `cliamp protocol register`.\n\n" +
			"  cliamp open 'cliamp://play?url=https://example.com/stream.mp3'\n" +
			"  cliamp open 'cliamp://play?provider=navidrome&album=a1b2c3'\n" +
			"  cliamp open 'cliamp://queue?provider=ytmusic&q=aphex+twin'\n\n" +
			"When cliamp is already running the action is sent over IPC and the\n" +
			"command exits. Otherwise it starts the player in this terminal and\n" +
			"performs the action once it is up.",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() == 0 {
				return usageErrorf("usage: cliamp open 'cliamp://play?url=https://example.com/stream.mp3'")
			}
			if err := checkArgs(c, 1, 1); err != nil {
				return err
			}
			return holdWindow(openDeepLink(ctx, c.Args().First()))
		},
	}
}

// inOwnWindow reports whether the terminal window closes when cliamp ends.
// Tests replace it.
var inOwnWindow = leadsTerminal

// holdWindow writes the error of a link to the log. A clicked link runs in a
// window of its own, so holdWindow also prints the error there and keeps the
// window open until the user presses Enter.
func holdWindow(err error) error {
	if err == nil {
		return nil
	}
	if closeLog, _, logErr := initLogging(""); logErr == nil {
		applog.Error("cliamp:// link: %v", err)
		_ = closeLog()
	}
	if !inOwnWindow() {
		return err
	}
	printError(err)
	fmt.Fprint(os.Stderr, "Press Enter to close this window.")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	return &reportedError{err: err}
}

// openDeepLink parses uri and performs it, starting the player when nothing
// is listening on the IPC socket.
func openDeepLink(ctx context.Context, uri string) error {
	action, err := deeplink.Parse(uri)
	if err == nil {
		err = validateDeepLink(action)
	}
	if err != nil {
		return &exitError{err: err, code: exitUsage}
	}
	if ipcRunning() {
		return dispatchDeepLink(ctx, action, callIPC)
	}
	return coldStartDeepLink(action)
}

func validateDeepLink(action deeplink.Action) error {
	if action.Verb != deeplink.Play {
		switch action.Target {
		case deeplink.TargetAlbum:
			return errors.New("queueing a provider album is not supported; use cliamp://play")
		case deeplink.TargetPlaylist:
			return errors.New("queueing a provider playlist is not supported; use cliamp://play")
		}
	}
	return nil
}

// ipcRunning reports whether an instance listens on the socket. It probes
// the socket and does not infer the answer from a failed call, so a call
// error never starts a second player. A probe error counts as a running
// instance for the same reason.
func ipcRunning() bool {
	running, err := ipc.Listening(ipc.DefaultSocketPath())
	return running || err != nil
}

// coldStartDeepLink runs the player in this process and performs the action
// once its IPC server is accepting connections.
//
// Dispatching to our own socket rather than translating the action into
// startup arguments keeps one code path for every target. Provider albums and
// playlists have no command-line spelling at all, so the alternative would be
// a second, less capable implementation reachable only on a cold start.
func coldStartDeepLink(action deeplink.Action) error {
	// Failures go to applog rather than stderr: the TUI owns the terminal by
	// the time this runs, and writing to stderr would scribble over it.
	// UserError both records the failure and surfaces it in the footer.
	go func() {
		if !waitForIPC(deepLinkStartupTimeout) {
			applog.UserError("cliamp:// %s timed out waiting for the player to start", action.Verb)
			return
		}
		if err := dispatchDeepLink(context.Background(), action, callIPC); err != nil {
			applog.UserError("cliamp:// %s failed: %v", action.Verb, err)
		}
	}()
	return run(config.Overrides{NoWelcome: true}, nil, false)
}

// waitForIPC polls until the socket accepts a request or timeout elapses.
func waitForIPC(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ipcRunning() {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// ipcCaller calls one method and decodes its result into result. callIPC is
// the production caller. Tests pass a recorder.
type ipcCaller func(ctx context.Context, method string, params *ipc.Params, result any) error

// dispatchDeepLink maps a validated action onto IPC methods. The method
// names are literals here and never come from the URI.
func dispatchDeepLink(ctx context.Context, action deeplink.Action, call ipcCaller) error {
	play := action.Verb == deeplink.Play

	switch action.Target {
	case deeplink.TargetURL:
		// queue.add resolves the URL as the command line does. deeplink.Parse
		// admits only http and https, and the resolver drops non-http entries
		// from remote playlists. So a link cannot reach anything typing a URL
		// could not.
		return addDeepLinkTracks(ctx, call, ipc.Params{Paths: []string{action.URL}}, play)

	case deeplink.TargetAlbum:
		if !play {
			return errors.New("queueing a provider album is not supported; use cliamp://play")
		}
		return playDeepLink(ctx, call, "queue.load", ipc.Params{Provider: action.Provider, Album: action.Album})

	case deeplink.TargetPlaylist:
		if !play {
			return errors.New("queueing a provider playlist is not supported; use cliamp://play")
		}
		return playDeepLink(ctx, call, "queue.load", ipc.Params{Provider: action.Provider, Playlist: action.Playlist})

	case deeplink.TargetSearch:
		return dispatchDeepLinkSearch(ctx, action, play, call)
	}
	return fmt.Errorf("unsupported cliamp:// target")
}

// playDeepLink sends a call that starts a track, and waits until the track
// plays. A track that does not start is an error.
func playDeepLink(ctx context.Context, call ipcCaller, method string, params ipc.Params) error {
	var result ipc.AddResult
	if err := call(ctx, method, &params, &result); err != nil {
		return err
	}
	_, err := awaitStart(ctx, call, result.State)
	return err
}

// A queue link uses the idle check of the a key in search results. The
// Model checks after it resolves the link, when it adds the tracks.
func addDeepLinkTracks(ctx context.Context, call ipcCaller, params ipc.Params, play bool) error {
	if play {
		params.Play = true
		return playDeepLink(ctx, call, "queue.add", params)
	}
	params.Next, params.PlayIfStopped = true, true
	return call(ctx, "queue.add", &params, nil)
}

// dispatchDeepLinkSearch plays or queues a provider's top match for the query.
//
// The track handed to queue.add comes from the provider's own search
// response, not from the URI. Providers are services the user configured and
// authenticated against, so their results carry the same trust as browsing
// them in the TUI; only the query text originates with the link, and it is
// used solely as a search term.
func dispatchDeepLinkSearch(ctx context.Context, action deeplink.Action, play bool, call ipcCaller) error {
	var page ipc.Page[ipc.Track]
	err := call(ctx, "provider.search", &ipc.Params{Provider: action.Provider, Query: action.Query, Limit: 1}, &page)
	if err != nil {
		return err
	}
	if len(page.Items) == 0 {
		return fmt.Errorf("%s has no match for %q", action.Provider, action.Query)
	}
	// A track in queue.add goes straight to playback, bypassing resolve, so
	// the allowlist is applied here instead. The radio directory is public and
	// its entries are filtered at ingest; this keeps the guarantee even for a
	// provider added later that forwards a URL it did not construct.
	if path := page.Items[0].Path; !deeplink.AllowsTrackPath(path) {
		return fmt.Errorf("%s returned a result a cliamp:// link may not play: %q", action.Provider, path)
	}
	return addDeepLinkTracks(ctx, call, ipc.Params{Tracks: page.Items[:1]}, play)
}
