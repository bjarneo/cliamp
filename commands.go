package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	cli "github.com/urfave/cli/v3"

	"github.com/charmbracelet/x/term"

	"github.com/bjarneo/cliamp/applog"
	"github.com/bjarneo/cliamp/cmd"
	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/external/spotify"
	"github.com/bjarneo/cliamp/internal/termtext"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/playlist"
	"github.com/bjarneo/cliamp/pluginmgr"
	"github.com/bjarneo/cliamp/ui"
	"github.com/bjarneo/cliamp/ui/model"
	"github.com/bjarneo/cliamp/upgrade"
)

func buildApp() *cli.Command {
	rootFlags := []cli.Flag{
		&cli.BoolWithInverseFlag{Name: "auto-play", Usage: "start playback immediately", HideDefault: true},
		&cli.StringFlag{Name: "playlist", Usage: "load a local playlist. Add --auto-play to play it"},
		&cli.Float64Flag{Name: "vol", Usage: "startup volume in dB [volume_min, +6]", HideDefault: true},
		&cli.BoolWithInverseFlag{Name: "shuffle", Usage: "shuffle playback", HideDefault: true},
		&cli.StringFlag{Name: "repeat", Usage: "repeat mode: off, all, one"},
		&cli.BoolWithInverseFlag{Name: "mono", Usage: "use mono output", HideDefault: true},
		&cli.BoolWithInverseFlag{Name: "simplified", Usage: "show only the track, time and progress", HideDefault: true},
		&cli.BoolWithInverseFlag{Name: "help-bar", Usage: "show key hints. Press ? for the full keymap", Value: true, HideDefault: true},
		&cli.BoolWithInverseFlag{Name: "expanded", Usage: "expand the playlist at startup", HideDefault: true},
		&cli.StringFlag{Name: "provider", Usage: "default provider: " + providerFlagValues()},
		&cli.StringFlag{Name: "start-theme", Usage: "UI theme name"},
		&cli.StringFlag{Name: "visualizer", Usage: "visualizer mode"},
		// Retired: cliamp ignores this flag, so that old scripts still start.
		// Remove it in a later release.
		&cli.BoolFlag{Name: "visualizer-60fps", Hidden: true},
		&cli.StringFlag{Name: "eq-preset", Usage: "EQ preset name"},
		&cli.IntFlag{Name: "sample-rate", Usage: "output sample rate in Hz (0=auto)", HideDefault: true},
		&cli.IntFlag{Name: "buffer-ms", Usage: "speaker buffer in milliseconds (50-5000)", HideDefault: true},
		&cli.IntFlag{Name: "resample-quality", Usage: "resample quality factor (1-4)", HideDefault: true},
		&cli.IntFlag{Name: "bit-depth", Usage: "PCM bit depth: 16 or 32", HideDefault: true},
		&cli.StringFlag{Name: "audio-device", Usage: "audio output device (use 'list' to show)"},
		&cli.StringFlag{Name: "log-level", Usage: "log level: debug, info, warn, error"},
		&cli.BoolWithInverseFlag{Name: "expand-playlist", Usage: "load the full playlist for YouTube list= URLs", Value: true, HideDefault: true},
		&cli.BoolWithInverseFlag{Name: "low-power", Usage: "reduce redraws and disable the visualizer", HideDefault: true},
		&cli.BoolFlag{Name: "daemon", Aliases: []string{"d"}, Usage: "start the player without the terminal UI", HideDefault: true},
	}
	// The root flags set up the player that cliamp starts. The commands do
	// not use them, so the help of a command does not list them, and a
	// command refuses them. refusePlayerFlags covers a flag before the command.
	for _, flag := range rootFlags {
		switch flag := flag.(type) {
		case *cli.BoolWithInverseFlag:
			flag.Local = true
		case *cli.BoolFlag:
			flag.Local = true
		case *cli.StringFlag:
			flag.Local = true
		case *cli.IntFlag:
			flag.Local = true
		case *cli.Float64Flag:
			flag.Local = true
		}
	}

	app := &cli.Command{
		Name:  "cliamp",
		Usage: "retro terminal music player",
		UsageText: "cliamp [options] [file | folder | URL ...]\n" +
			"cliamp <command> [options] [arguments]",
		Description: "Run cliamp to browse music. Press o for files, ? for help or q to quit.\n" +
			"Use cliamp setup to choose a source, theme or music folder.\n\n" +
			"cliamp --auto-play ~/Music         Play a folder\n" +
			"cliamp --shuffle mix.m3u           Shuffle a playlist\n" +
			"cliamp search \"night drive\"        Search YouTube with yt-dlp\n" +
			"cliamp search-sc \"night drive\"     Search SoundCloud with yt-dlp\n" +
			"cliamp status                      Check playback from another terminal\n" +
			"cliamp play ~/Music/album          Play a folder in the running cliamp\n\n" +
			"For command help, run cliamp <command> --help.",
		Version:               buildVersion(),
		EnableShellCompletion: true,
		Flags:                 rootFlags,
		// Return every error to main, which prints it and picks the exit
		// code. The default handler exits at once, with the code that the
		// library chose.
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		Action: func(ctx context.Context, c *cli.Command) error {
			if strings.EqualFold(c.String("audio-device"), "list") {
				return listAudioDevices()
			}
			ov, err := overridesFromFlags(c)
			if err != nil {
				return err
			}
			args := fileArgs(c)
			if err := checkFirstWord(c, args); err != nil {
				return err
			}
			return run(ov, args, c.Bool("daemon"))
		},
		Commands: []*cli.Command{
			playCommand(),
			simpleCommand("pause", "pause playback", "player.pause"),
			simpleCommand("toggle", "play or pause", "player.toggle"),
			simpleCommand("stop", "stop playback", "player.stop"),
			simpleCommand("next", "play the next track", "player.next"),
			simpleCommand("prev", "play the previous track", "player.prev"),
			seekCommand(),
			statusCommand(),
			keymapCommand(),
			quitCommand(),
			queueCommand(),
			playNextCommand(),
			loadCommand(),
			volumeCommand(),
			switchCommand("mute", "mute or unmute the output", "Mute", "player.mute", func(s ipc.State) bool { return s.Settings.Muted }),
			speedCommand(),
			switchCommand("shuffle", "set or flip shuffle", "Shuffle", "queue.shuffle", func(s ipc.State) bool { return s.Queue.Shuffle }),
			repeatCommand(),
			switchCommand("mono", "set or flip mono output", "Mono", "player.mono", func(s ipc.State) bool { return s.Settings.Mono }),
			eqCommand(),
			deviceCommand(),
			themeCommand(),
			visCommand(),
			sleepCommand(),
			providerCommand(),
			favoriteCommand(),
			rateCommand(),
			saveCommand(),
			lyricsCommand(),
			playlistCommand(),
			historyCommand(),
			radioCommand(),
			setupCommand(),
			pluginsCommand(),
			upgradeCommand(),
			spotifyCommand(),
			remoteCommand(),
			visStreamCommand(),
			openCommand(),
			protocolCommand(),
		},
	}
	for _, c := range app.Commands {
		switch c.Name {
		case "play", "pause", "toggle", "stop", "next", "prev", "seek", "status", "quit":
			c.Category = "Playback"
		case "queue", "playnext", "load":
			c.Category = "Queue"
		case "volume", "mute", "speed", "shuffle", "repeat", "mono", "eq", "device", "theme", "vis", "sleep":
			c.Category = "Settings"
		case "provider", "favorite", "rate", "save", "lyrics", "playlist", "history", "radio":
			c.Category = "Library"
		case "setup", "plugins", "upgrade", "spotify":
			c.Category = "Setup"
		default:
			c.Category = "Integration"
		}
	}
	refuseUnusedArgs(app.Commands)
	refusePlayerFlags(app.Commands, rootFlags)
	configureHelp(app)
	return app
}

// refusePlayerFlags makes the commands return a usage error when one of the
// player flags stands before them. The setup wizard and the globe read the
// theme. A retired flag is hidden, and it has no effect on any command.
func refusePlayerFlags(commands []*cli.Command, playerFlags []cli.Flag) {
	for _, c := range commands {
		refusePlayerFlags(c.Commands, playerFlags)
		action := c.Action
		if action == nil {
			continue // the library shows the help
		}
		c.Action = func(ctx context.Context, c *cli.Command) error {
			readsTheme := c.Name == "setup" || c.Bool("globe")
			for _, flag := range playerFlags {
				name := flag.Names()[0]
				visible, ok := flag.(cli.VisibleFlag)
				if !flag.IsSet() || ok && !visible.IsVisible() || readsTheme && name == "start-theme" {
					continue
				}
				if f, ok := flag.(*cli.BoolWithInverseFlag); ok && f.Get() == false {
					name = "no-" + name
				}
				return usageErrorf("%s: --%s is an option of the player, not of this command\nRun %s --help for usage", c.FullName(), name, c.FullName())
			}
			return action(ctx, c)
		}
	}
}

// refuseUnusedArgs makes each command that names no argument in its help
// return a usage error when it gets one.
func refuseUnusedArgs(commands []*cli.Command) {
	for _, c := range commands {
		refuseUnusedArgs(c.Commands)
		action := c.Action
		if action == nil || c.ArgsUsage != "" {
			continue
		}
		c.Action = func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 0); err != nil {
				return err
			}
			return action(ctx, c)
		}
	}
}

func configureHelp(c *cli.Command) {
	c.OnUsageError = func(_ context.Context, cmd *cli.Command, err error, _ bool) error {
		if name, ok := strings.CutPrefix(err.Error(), "flag provided but not defined: -"); ok && len(name) > 1 {
			err = fmt.Errorf("unknown option --%s", name)
			// The library returns a nearest flag even for unrelated input.
			guess := cli.SuggestFlag(cmd.VisibleFlags(), name, false)
			if strings.HasPrefix(guess, "--"+name[:2]) && len(guess) <= len(name)+4 && len(guess) >= len(name) {
				err = fmt.Errorf("%w. Did you mean %s?", err, guess)
			}
		}
		return &exitError{err: fmt.Errorf("%s: %w\nRun %s --help for usage", cmd.FullName(), err, cmd.FullName()), code: exitUsage}
	}
	for _, sub := range c.Commands {
		configureHelp(sub)
	}
}

// fileArgs returns the arguments of a command that takes files. The library
// trims each argument, so a file name that starts with a space names no file.
// fileArgs puts the word of the command line back when that word names one. The
// arguments and the words have the same order, so " a.mp3" and "a.mp3" stay
// apart.
func fileArgs(c *cli.Command) []string {
	args, words := c.Args().Slice(), os.Args
	for i, arg := range args {
		n := slices.IndexFunc(words, func(word string) bool { return strings.TrimSpace(word) == arg })
		if n < 0 {
			continue
		}
		if word := words[n]; word != arg {
			if _, err := os.Lstat(word); err == nil {
				args[i] = word
			}
		}
		words = words[n+1:]
	}
	return args
}

// checkFirstWord refuses a first argument that can only be a mistyped command:
// a word without a dot, a path separator or a pattern that names no file. The
// player would report a failed scan, or a missing terminal in a script.
func checkFirstWord(root *cli.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	word := args[0]
	if word == "" || word == "search" || word == "search-sc" || strings.ContainsAny(word, `.:/\*?[`) {
		return nil
	}
	if _, err := os.Lstat(word); err == nil {
		return nil
	}
	err := fmt.Errorf("unknown command or file %q", word)
	commands := append(root.VisibleCommands(), &cli.Command{Name: "search"}, &cli.Command{Name: "search-sc"})
	if guess := cli.SuggestCommand(commands, word); isTypo(word, guess) {
		err = fmt.Errorf("%w. Did you mean cliamp %s?", err, guess)
	}
	return usageErrorf("cliamp: %w\nRun cliamp --help for usage", err)
}

// isTypo reports whether at most 1 letter of word and of command have no
// partner in the other name. The library returns a nearest command even for an
// unrelated word.
func isTypo(word, command string) bool {
	missing := 0
	for i := range len(word) {
		if j := strings.IndexByte(command, word[i]); j >= 0 {
			command = command[:j] + command[j+1:]
		} else {
			missing++
		}
	}
	return len(word) > 1 && missing <= 1 && len(command) <= 1
}

func listAudioDevices() error {
	devices, err := player.ListAudioDevices("")
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		fmt.Println("No audio output devices found.")
	} else {
		for _, d := range devices {
			marker := "  "
			if d.Active {
				marker = "* "
			}
			fmt.Printf("%s%-50s %s\n", marker, termtext.Clean(d.Description), termtext.Clean(d.Name))
		}
	}
	return nil
}

func overridesFromFlags(c *cli.Command) (config.Overrides, error) {
	var ov config.Overrides
	if c.IsSet("vol") {
		v := c.Float64("vol")
		// The config applies volume_min to a lower value later.
		if math.IsNaN(v) || v < -90 || v > 6 {
			return ov, usageErrorf("--vol must be from -90 to +6 dB (got %v)", v)
		}
		ov.Volume = &v
	}
	if c.IsSet("shuffle") {
		v := c.Bool("shuffle")
		ov.Shuffle = &v
	}
	if c.IsSet("repeat") {
		v := strings.ToLower(c.String("repeat"))
		switch v {
		case "off", "all", "one":
			ov.Repeat = &v
		default:
			return ov, usageErrorf("--repeat must be off, all, or one (got %q)", v)
		}
	}
	if c.IsSet("mono") {
		v := c.Bool("mono")
		ov.Mono = &v
	}
	if c.IsSet("auto-play") {
		v := c.Bool("auto-play")
		ov.Play = &v
	}
	if c.IsSet("simplified") {
		v := c.Bool("simplified")
		ov.Simplified = &v
	}
	if c.IsSet("help-bar") {
		v := !c.Bool("help-bar")
		ov.HideHelpBar = &v
	}
	if c.IsSet("expanded") {
		v := c.Bool("expanded")
		ov.Expanded = &v
	}
	if c.IsSet("provider") {
		v, err := parseProviderKey(c.String("provider"))
		if err != nil {
			return ov, err
		}
		ov.Provider = &v
	}
	if c.IsSet("start-theme") {
		v := c.String("start-theme")
		ov.Theme = &v
	}
	if c.IsSet("visualizer") {
		v := c.String("visualizer")
		ov.Visualizer = &v
	}
	if c.IsSet("eq-preset") {
		v := c.String("eq-preset")
		presets := model.EQPresetNames()
		if v != "" && !slices.ContainsFunc(presets, func(name string) bool { return strings.EqualFold(name, v) }) {
			return ov, usageErrorf("--eq-preset must be %s (got %q)", strings.Join(presets, ", "), v)
		}
		ov.EQPreset = &v
	}
	if c.IsSet("sample-rate") {
		v := int(c.Int("sample-rate"))
		if !slices.Contains([]int{0, 22050, 44100, 48000, 96000, 192000}, v) {
			return ov, usageErrorf("--sample-rate must be 0, 22050, 44100, 48000, 96000 or 192000 (got %d)", v)
		}
		ov.SampleRate = &v
	}
	if c.IsSet("buffer-ms") {
		v := int(c.Int("buffer-ms"))
		if v < 50 || v > 5000 {
			return ov, usageErrorf("--buffer-ms must be from 50 to 5000 (got %d)", v)
		}
		ov.BufferMs = &v
	}
	if c.IsSet("resample-quality") {
		v := int(c.Int("resample-quality"))
		if v < 1 || v > 4 {
			return ov, usageErrorf("--resample-quality must be from 1 to 4 (got %d)", v)
		}
		ov.ResampleQuality = &v
	}
	if c.IsSet("bit-depth") {
		v := int(c.Int("bit-depth"))
		if v != 16 && v != 32 {
			return ov, usageErrorf("--bit-depth must be 16 or 32 (got %d)", v)
		}
		ov.BitDepth = &v
	}
	if c.IsSet("audio-device") {
		v := c.String("audio-device")
		ov.AudioDevice = &v
	}
	if c.IsSet("playlist") {
		v := c.String("playlist")
		ov.Playlist = &v
	}
	if c.IsSet("log-level") {
		v := c.String("log-level")
		if _, err := applog.ParseLevel(v); err != nil {
			return ov, usageErrorf("--log-level: %w", err)
		}
		ov.LogLevel = &v
	}
	if c.IsSet("low-power") {
		v := c.Bool("low-power")
		ov.LowPower = &v
	}
	if c.IsSet("expand-playlist") {
		v := c.Bool("expand-playlist")
		ov.ExpandPlaylist = &v
	}
	return ov, nil
}

// checkVisualizer returns a usage error when the --visualizer value v names no
// built-in mode and none of the plugin modes.
func checkVisualizer(v string, plugins []string) error {
	_, builtin := ui.StringToVisModeExact(v)
	if v == "" || builtin || slices.ContainsFunc(plugins, func(name string) bool { return strings.EqualFold(name, v) }) {
		return nil
	}
	return usageErrorf("--visualizer: no visualizer named %q. Run cliamp vis list for the visualizers", v)
}

func upgradeCommand() *cli.Command {
	return &cli.Command{
		Name:  "upgrade",
		Usage: "upgrade cliamp to the latest stable release",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "prerelease", Usage: "upgrade to the newest release, prereleases included"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			return upgrade.Run(buildVersion(), c.Bool("prerelease"))
		},
	}
}

func pluginTool(name, args, usage string) *cli.Command {
	return &cli.Command{Name: name, Usage: usage, ArgsUsage: args, Action: func(ctx context.Context, c *cli.Command) error {
		if c.Args().Len() != 1 {
			return usageErrorf("usage: cliamp plugins %s %s", name, args)
		}
		return pluginmgr.Manage(name, c.Args().First())
	}}
}

// eachPlugin runs one plugin command for each argument. A failure does not
// stop the next argument. With more than 1 argument, each error names its own.
func eachPlugin(args []string, run func(string) error) error {
	var errs []error
	for _, arg := range args {
		if err := run(arg); err != nil {
			if len(args) > 1 {
				err = fmt.Errorf("%s: %w", arg, err)
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func pluginsCommand() *cli.Command {
	pluginmgr.ReservedProviders = reservedProviders()
	return &cli.Command{
		Name:  "plugins",
		Usage: "manage Wasm plugins",
		Commands: []*cli.Command{
			pluginTool("check", "<id-or-file>", "validate a Wasm file without execution"),
			pluginTool("info", "<id>", "show the embedded manifest"),
			pluginTool("permissions", "<id>", "list declared permissions"),
			pluginTool("enable", "<id>", "enable a plugin at the next start"),
			pluginTool("disable", "<id>", "disable a plugin at the next start"),
			pluginTool("logs", "<id>", "show recent plugin log lines"),
			{Name: "reload", Usage: "reload approved code for active plugins", ArgsUsage: "[id]", Action: func(ctx context.Context, c *cli.Command) error {
				if err := checkArgs(c, 0, 1); err != nil {
					return err
				}
				return callIPC(ctx, "plugin.reload", &ipc.Params{Plugin: c.Args().First()}, nil)
			}},
			{Name: "dev", Usage: "rebuild and test a project on source changes", ArgsUsage: "[directory]", Action: func(ctx context.Context, c *cli.Command) error {
				if err := checkArgs(c, 0, 1); err != nil {
					return err
				}
				return pluginmgr.Develop(ctx, c.Args().First())
			}},
			{Name: "test", Usage: "test a module with isolated host calls", ArgsUsage: "<file.wasm>", Action: func(ctx context.Context, c *cli.Command) error {
				if err := checkArgs(c, 1, 1); err != nil {
					return err
				}
				return pluginmgr.Test(ctx, c.Args().First())
			}},
			{Name: "setup", Usage: "configure an installed plugin", ArgsUsage: "<id>", Action: func(ctx context.Context, c *cli.Command) error {
				if c.Args().Len() != 1 {
					return usageErrorf("usage: cliamp plugins setup <id>")
				}
				if term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) {
					return launchSetup(c, "plugins."+c.Args().First())
				}
				return pluginmgr.Setup(ctx, c.Args().First())
			}},
			{Name: "update", Usage: "update a plugin from its install source", ArgsUsage: "<id> | --all", Flags: []cli.Flag{&cli.BoolFlag{Name: "all", Usage: "update each installed plugin"}, &cli.BoolFlag{Name: "check", Usage: "name the new versions and install nothing"}, &cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "approve plugin trust without prompting"}}, Action: func(ctx context.Context, c *cli.Command) error {
				check := c.Bool("check")
				all := c.Bool("all") || check && c.Args().Len() == 0
				if all && c.Args().Len() != 0 || !all && c.Args().Len() != 1 {
					return usageErrorf("specify an ID or --all")
				}
				if check {
					return pluginmgr.CheckUpdates(c.Args().First(), all)
				}
				return pluginmgr.Update(c.Args().First(), all, c.Bool("yes"))
			}},
			{Name: "new", Usage: "create a Rust or Go plugin project", ArgsUsage: "<id>", Flags: []cli.Flag{&cli.StringFlag{Name: "lang", Value: "rust", Usage: "language of the project: rust or go"}}, Action: func(ctx context.Context, c *cli.Command) error {
				if err := checkArgs(c, 1, 1); err != nil {
					return err
				}
				lang := c.String("lang")
				if lang != "rust" && lang != "go" {
					return usageErrorf("--lang must be rust or go (got %q)", lang)
				}
				return pluginmgr.Scaffold(c.Args().First(), lang)
			}},
			{Name: "build", Usage: "build and package a plugin directory", ArgsUsage: "[directory]", Action: func(ctx context.Context, c *cli.Command) error {
				if err := checkArgs(c, 0, 1); err != nil {
					return err
				}
				_, err := pluginmgr.Build(ctx, c.Args().First())
				return err
			}},
			{Name: "package", Usage: "attach plugin.json to an existing module", ArgsUsage: "<module> [manifest]", Action: func(ctx context.Context, c *cli.Command) error {
				if err := checkArgs(c, 1, 2); err != nil {
					return err
				}
				manifest := c.Args().Get(1)
				if manifest == "" {
					manifest = "plugin.json"
				}
				_, err := pluginmgr.Package(c.Args().First(), manifest)
				return err
			}},
			{
				Name:  "list",
				Usage: "list installed plugins",
				Action: func(ctx context.Context, c *cli.Command) error {
					return pluginmgr.List()
				},
			},
			{
				Name:        "install",
				Usage:       "install a plugin",
				Description: pluginmgr.InstallNotice,
				ArgsUsage:   "<source> ...",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "approve plugin trust without prompting"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return usageErrorf("usage: cliamp plugins install <source>")
					}
					return eachPlugin(c.Args().Slice(), func(source string) error { return pluginmgr.Install(source, c.Bool("yes")) })
				},
			},
			{
				Name:      "trust",
				Usage:     "approve the current contents of an installed plugin",
				ArgsUsage: "<name> ...",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "approve plugin trust without prompting"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return usageErrorf("usage: cliamp plugins trust <name>")
					}
					return eachPlugin(c.Args().Slice(), func(name string) error { return pluginmgr.Trust(name, c.Bool("yes")) })
				},
			},
			{
				Name:      "remove",
				Usage:     "remove a plugin",
				ArgsUsage: "<name> ...",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return usageErrorf("usage: cliamp plugins remove <name>")
					}
					return eachPlugin(c.Args().Slice(), pluginmgr.Remove)
				},
			},
			{
				Name:      "call",
				Usage:     "invoke a plugin command in the running cliamp",
				ArgsUsage: "<plugin> <command> [args...]",
				Action: func(ctx context.Context, c *cli.Command) error {
					args := c.Args().Slice()
					if len(args) < 2 {
						return usageErrorf("usage: cliamp plugins call <plugin> <command> [args...]")
					}
					var result ipc.PluginOutput
					params := &ipc.Params{Plugin: args[0], Command: args[1], Args: args[2:]}
					if err := callIPC(ctx, "plugin.call", params, &result); err != nil {
						return err
					}
					if result.Output != "" {
						fmt.Println(result.Output)
					}
					return nil
				},
			},
			{
				Name:  "commands",
				Usage: "list plugin commands registered in the running cliamp",
				Action: func(ctx context.Context, c *cli.Command) error {
					var page ipc.Page[ipc.PluginCommand]
					if err := callIPC(ctx, "plugin.list", nil, &page); err != nil {
						return err
					}
					if len(page.Items) == 0 {
						fmt.Println("No plugin commands registered.")
						return nil
					}
					for _, item := range page.Items {
						fmt.Println(item.Plugin + " " + item.Command)
					}
					return nil
				},
			},
		},
	}
}

func protocolCommand() *cli.Command {
	return &cli.Command{
		Name:  "protocol",
		Usage: "register cliamp:// links with the desktop",
		Description: "Makes cliamp the handler for cliamp:// links, so clicking one plays\n" +
			"or queues its target. install.sh already registers the scheme; use\n" +
			"these commands after a source build, to point the scheme at a\n" +
			"different binary, or to remove the registration.",
		Commands: []*cli.Command{
			{
				Name:  "register",
				Usage: "make cliamp the handler for cliamp:// links",
				Action: func(ctx context.Context, c *cli.Command) error {
					return cmd.ProtocolRegister(os.Stdout)
				},
			},
			{
				Name:  "unregister",
				Usage: "remove the cliamp:// handler registration",
				Action: func(ctx context.Context, c *cli.Command) error {
					return cmd.ProtocolUnregister(os.Stdout)
				},
			},
			{
				Name:  "status",
				Usage: "report whether cliamp:// is registered",
				Action: func(ctx context.Context, c *cli.Command) error {
					return cmd.ProtocolStatus(os.Stdout)
				},
			},
		},
	}
}

// radioCommand is an easter egg: the "who's listening" globe from
// cliamp.stream, in the terminal. The website's stats card shows the command
// as a prompt; it is left out of the help listing so that stays the only hint.
func radioCommand() *cli.Command {
	return &cli.Command{
		Name:   "radio",
		Usage:  "who is listening to the cliamp radio channels",
		Hidden: true,
		Description: "Shows live listener statistics for the cliamp radio channels from\n" +
			"radio.cliamp.stream: listeners now on the live streams and the channel\n" +
			"playlists, by country and by channel, plus the all-time totals of the\n" +
			"live streams. --globe draws them on a spinning globe, like the one on\n" +
			"cliamp.stream.",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "stats", Usage: "print live listener statistics"},
			&cli.BoolFlag{Name: "globe", Usage: "show the statistics on an animated globe (implies --stats)"},
			&cli.BoolFlag{Name: "json", Usage: "print the raw statistics document of the live streams (implies --stats)"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			switch {
			case c.Bool("globe") && c.Bool("json"):
				return usageErrorf("--globe and --json cannot be combined")
			case c.Bool("globe"):
				if err := checkTerminal(false, os.Stdout); err != nil {
					return err
				}
				return cmd.RadioGlobe(ctx, c.Root().String("start-theme"))
			case c.Bool("stats") || c.Bool("json"):
				return cmd.RadioStats(ctx, os.Stdout, c.Bool("json"))
			default:
				return cli.ShowSubcommandHelp(c)
			}
		},
	}
}

func setupCommand() *cli.Command {
	return &cli.Command{
		Name:      "setup",
		Usage:     "configure appearance, folders, tools, providers and plugins",
		ArgsUsage: "[target]",
		Description: "Choose a theme, visualizer, startup provider and folders. Check ffmpeg and yt-dlp.\n" +
			"Configure native services and installed plugins. Run cliamp setup plugins to find\n" +
			"installed plugins, or cliamp setup <id> to open a form. The alias cliamp plugins setup <id>\n" +
			"also accepts input from a pipe. Other targets include appearance, startup and tools.\n",

		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			return launchSetup(c, c.Args().First())
		},
	}
}

func launchSetup(c *cli.Command, target string) error {
	if err := checkTerminal(false, os.Stdout); err != nil {
		return err
	}
	return cmd.SetupWithPlayer(target, c.Root().String("start-theme"), func(source string) error {
		var overrides config.Overrides
		if source != "" {
			overrides.Provider = &source
		}
		return run(overrides, nil, false)
	})
}

func spotifyCommand() *cli.Command {
	return &cli.Command{
		Name:  "spotify",
		Usage: "manage Spotify integration",
		Commands: []*cli.Command{
			{
				Name:  "reset",
				Usage: "clear stored Spotify credentials and force re-authentication",
				Action: func(ctx context.Context, c *cli.Command) error {
					path, err := spotify.CredsPath()
					if err != nil {
						return fmt.Errorf("locate credentials: %w", err)
					}
					removed, err := spotify.DeleteCreds()
					if err != nil {
						return fmt.Errorf("remove credentials: %w", err)
					}
					if !removed {
						fmt.Println("No stored Spotify credentials to remove.")
						return nil
					}
					fmt.Printf("Removed %s\n", path)
					fmt.Println("Restart cliamp and select Spotify to sign in again.")
					return nil
				},
			},
			spotifySoloistCommand(),
		},
	}
}

func spotifySoloistCommand() *cli.Command {
	return &cli.Command{
		Name:  "soloist",
		Usage: "install, update, pair, and inspect Spotify Soloist",
		Commands: []*cli.Command{
			{
				Name:    "install",
				Aliases: []string{"update"},
				Usage:   "download and install the official Spotify Soloist binary",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "install without prompting"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					return runSpotifySoloistInstall(ctx, c.Bool("yes"))
				},
			},
			{
				Name:  "pair",
				Usage: "pair Spotify Soloist through Spotify Connect",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "install Soloist automatically if missing"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					return runSpotifySoloistPair(ctx, c.Bool("yes"))
				},
			},
			{
				Name:  "status",
				Usage: "print sanitized Spotify Soloist diagnostics",
				Action: func(ctx context.Context, c *cli.Command) error {
					return runSpotifySoloistStatus(ctx)
				},
			},
			{
				// cliamp starts this command itself for the macOS audio capture.
				// main gives its path to spotify.SetSoloistTapCommand.
				Name:            "tap",
				ArgsUsage:       "<check | request | pid>",
				Hidden:          true,
				SkipFlagParsing: true,
				Action: func(ctx context.Context, c *cli.Command) error {
					return spotify.RunSoloistTap(c.Args().Slice())
				},
			},
		},
	}
}

// stdinIsTerminal reports whether a user can answer a question. Tests replace
// it.
var stdinIsTerminal = func() bool { return term.IsTerminal(os.Stdin.Fd()) }

func confirmPrompt(in io.Reader, out io.Writer, prompt string) bool {
	fmt.Fprint(out, prompt)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && len(line) == 0 {
		fmt.Fprintln(out)
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		return true
	default:
		return false
	}
}

func runSpotifySoloistInstall(ctx context.Context, assumeYes bool) error {
	cfg, err := cmd.LoadConfig()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	return installSoloist(ctx, cfg, assumeYes)
}

func installSoloist(ctx context.Context, cfg config.Config, assumeYes bool) error {
	if path := cfg.Spotify.SoloistPath; !spotify.SoloistUpdatable(path) {
		return fmt.Errorf("cliamp runs the Soloist build that soloist_path names: %s\n%s", path, spotify.SoloistUpdateAdvice(path))
	}
	rawURL, err := spotify.SoloistDownloadURL()
	if err != nil {
		return err
	}
	destPath, err := spotify.SoloistManagedBinaryPath()
	if err != nil {
		return err
	}
	if !assumeYes {
		if !stdinIsTerminal() {
			return fmt.Errorf("non-interactive terminal: pass --yes to install Spotify Soloist")
		}
		fmt.Fprintf(os.Stderr, "Spotify Soloist binary will be downloaded from:\n  %s\n", rawURL)
		fmt.Fprintf(os.Stderr, "Install destination:\n  %s\n", destPath)
		fmt.Fprintf(os.Stderr, "By installing Soloist you accept the Spotify Terms of Use (%s).\n", spotify.SoloistTermsURL)
		fmt.Fprintf(os.Stderr, "Builds expire 90 days after release; run 'cliamp spotify soloist update' to refresh.\n\n")
		if !confirmPrompt(os.Stdin, os.Stderr, "Download and install Spotify Soloist now? [Y/n] ") {
			return errors.New("install cancelled")
		}
	}

	fmt.Fprintln(os.Stderr, "Downloading Spotify Soloist...")
	dlCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	installed, err := spotify.DownloadSoloist(dlCtx, nil)
	if err != nil {
		return err
	}
	fmt.Printf("Installed Spotify Soloist at %s\n", installed)
	if info, vErr := spotify.CheckSoloistVersion(ctx, installed); vErr == nil && info.Raw != "" {
		fmt.Printf("Version: %s\n", info.Raw)
		if !info.ExpiresAt.IsZero() {
			fmt.Printf("Expires: %s (%d %s remaining)\n", info.ExpiresAt.Format("2006-01-02"), info.DaysLeft, plural(info.DaysLeft, "day", "days"))
		}
	}
	return nil
}

func runSpotifySoloistPair(ctx context.Context, assumeYes bool) error {
	cfg, err := cmd.LoadConfig()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	opts := spotify.SoloistOptions{
		APIKey:      cfg.Spotify.SoloistAPIKey,
		BinaryPath:  cfg.Spotify.SoloistPath,
		DeviceName:  cfg.Spotify.SoloistDevice,
		Quality:     cfg.Spotify.SoloistQuality,
		Capture:     cfg.Spotify.SoloistCapture,
		AudioDevice: cfg.AudioDevice,
	}
	if key, _ := spotify.ResolveSoloistAPIKey(opts.APIKey); key == "" {
		return fmt.Errorf("%w\nGenerate a key at %s and run 'cliamp setup spotify'", spotify.ErrSoloistNoAPIKey, spotify.SoloistDashboardURL)
	}
	if _, err := spotify.ResolveSoloistBinary(opts.BinaryPath); errors.Is(err, spotify.ErrSoloistNotInstalled) {
		if assumeYes || stdinIsTerminal() {
			if err := installSoloist(ctx, cfg, assumeYes); err != nil {
				return err
			}
		} else {
			return err
		}
	} else if err != nil {
		return err
	}

	device := strings.TrimSpace(opts.DeviceName)
	if device == "" {
		device = spotify.SoloistDefaultDeviceName
	}
	fmt.Fprintf(os.Stderr, "Starting Spotify Soloist pairing for device %q...\n", device)
	fmt.Fprintf(os.Stderr, "Open Spotify on your phone or computer on this network and select %q in the device picker.\n", device)
	fmt.Fprintln(os.Stderr, "Press Ctrl+C to cancel.")

	pairCtx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	if err := spotify.PairSoloist(pairCtx, opts); err != nil {
		return err
	}
	fmt.Println("Paired Spotify Soloist successfully.")
	return nil
}

func runSpotifySoloistStatus(ctx context.Context) error {
	cfg, err := cmd.LoadConfig()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	opts := spotify.SoloistOptions{
		APIKey:      cfg.Spotify.SoloistAPIKey,
		BinaryPath:  cfg.Spotify.SoloistPath,
		DeviceName:  cfg.Spotify.SoloistDevice,
		Quality:     cfg.Spotify.SoloistQuality,
		Capture:     cfg.Spotify.SoloistCapture,
		AudioDevice: cfg.AudioDevice,
	}
	st := spotify.SoloistStatus(ctx, opts)

	backend := "librespot"
	if cfg.Spotify.UsesSoloist() {
		backend = "soloist"
	}
	fmt.Printf("Backend:  %s\n", backend)
	fmt.Printf("Platform: supported=%v\n", st.SupportedPlatform)
	if st.BinaryPath != "" {
		fmt.Printf("Binary:   %s\n", st.BinaryPath)
		if st.BuildInfo.Raw != "" {
			fmt.Printf("Version:  %s\n", st.BuildInfo.Raw)
		}
		if st.BuildInfo.Expired {
			fmt.Printf("Lifetime: EXPIRED. %s\n", spotify.SoloistUpdateAdvice(opts.BinaryPath))
		} else if st.BinaryErr != nil {
			fmt.Printf("Version:  unknown (%s)\n", termtext.Clean(st.BinaryErr.Error()))
		} else if !st.BuildInfo.ExpiresAt.IsZero() {
			fmt.Printf("Lifetime: expires %s (%d %s remaining)\n", st.BuildInfo.ExpiresAt.Format("2006-01-02"), st.BuildInfo.DaysLeft, plural(st.BuildInfo.DaysLeft, "day", "days"))
		}
	} else {
		fmt.Printf("Binary:   not installed (%v)\n", st.BinaryErr)
	}
	switch st.APIKeySource {
	case "config":
		fmt.Println("API key:  configured in config.toml")
	case "SOLOIST_API_KEY":
		fmt.Println("API key:  from SOLOIST_API_KEY environment variable")
	default:
		fmt.Println("API key:  missing")
	}
	if st.Paired {
		fmt.Printf("Pairing:  paired (%s)\n", st.DataDir)
	} else {
		fmt.Printf("Pairing:  not paired (%s)\n", st.DataDir)
	}
	fmt.Printf("Device:   %s\n", st.DeviceName)
	fmt.Printf("Quality:  %s (requested)\n", st.Quality)
	switch st.AudioMode {
	case "pipewire-capture":
		fmt.Println("Audio:    PipeWire PCM capture (EQ and visualizer active)")
	case "coreaudio-tap":
		fmt.Println("Audio:    Core Audio tap capture (EQ and visualizer active)")
	default:
		fmt.Println("Audio:    direct OS output")
		if st.AudioHint != "" {
			fmt.Printf("          %s\n", st.AudioHint)
		}
	}
	return nil
}

// knowServers lets a command that reads the saved tracks recognize the old
// stream URLs of the configured servers, as the player does. When the config
// does not load, these URLs stay as they are. A completion reads no tracks, and
// zsh shows its stderr in the prompt, so it does not load the config.
func knowServers(ctx context.Context, _ *cli.Command) (context.Context, error) {
	if slices.Contains(os.Args, "--generate-shell-completion") {
		return ctx, nil
	}
	if cfg, err := cmd.LoadConfig(); err == nil {
		playlist.SetStreamOwner(streamOwner(cfg, newNavidrome(cfg.Navidrome)))
	}
	return ctx, nil
}

func playlistCommand() *cli.Command {
	return &cli.Command{
		Name:   "playlist",
		Usage:  "manage local playlists",
		Before: knowServers,
		Commands: []*cli.Command{
			{
				Name:  "list",
				Usage: "list playlists with track counts",
				Action: func(ctx context.Context, c *cli.Command) error {
					return cmd.PlaylistList()
				},
			},
			{
				Name:      "create",
				Usage:     "create a new playlist, optionally from files/directories or directory sources",
				ArgsUsage: "\"Name\" [file|dir ...]",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "ssh", Usage: "SSH host for remote directory walking"},
					&cli.StringSliceFlag{Name: "dir", Usage: "reference a directory as a [[dir]] source (repeatable)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return usageErrorf("playlist name is required")
					}
					name := c.Args().First()
					paths := fileArgs(c)[1:]
					return cmd.PlaylistCreate(name, paths, c.String("ssh"), c.StringSlice("dir"))
				},
			},
			{
				Name:      "copy",
				Usage:     "copy a local playlist to a new name",
				ArgsUsage: "\"Source\" \"New\" [--snapshot]",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "snapshot", Usage: "save the current tracks without live directory sources"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 2 {
						return usageErrorf("usage: cliamp playlist copy \"Source\" \"New\" [--snapshot]")
					}
					args := c.Args().Slice()
					return cmd.PlaylistCopy(args[0], args[1], c.Bool("snapshot"))
				},
			},
			{
				Name:      "rename",
				Usage:     "rename a playlist",
				ArgsUsage: "\"Old\" \"New\"",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 2 {
						return usageErrorf("usage: cliamp playlist rename \"Old\" \"New\"")
					}
					args := c.Args().Slice()
					return cmd.PlaylistRename(args[0], args[1])
				},
			},
			{
				Name:      "add",
				Usage:     "append tracks or directory sources to an existing playlist",
				ArgsUsage: "\"Name\" [file|dir ...]",
				Flags: []cli.Flag{
					&cli.StringSliceFlag{Name: "dir", Usage: "add a directory as a [[dir]] source (repeatable)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() == 0 {
						return usageErrorf("usage: cliamp playlist add \"Name\" file1 [file2 ...] [--dir dir]")
					}
					name := c.Args().First()
					paths := fileArgs(c)[1:]
					return cmd.PlaylistAdd(name, paths, c.StringSlice("dir"))
				},
			},
			{
				Name:      "dirs",
				Usage:     "list directory sources referenced by a playlist",
				ArgsUsage: "\"Name\"",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return usageErrorf("usage: cliamp playlist dirs \"Name\"")
					}
					return cmd.PlaylistDirs(c.Args().First())
				},
			},
			{
				Name:      "show",
				Usage:     "display tracks in a playlist",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "json", Usage: "machine-readable JSON output"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return usageErrorf("usage: cliamp playlist show \"Name\" [--json]")
					}
					return cmd.PlaylistShow(c.Args().First(), c.Bool("json"))
				},
			},
			{
				Name:      "remove",
				Usage:     "remove a track by index",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.IntFlag{Name: "index", Usage: "track index (1-based)", Required: true},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return usageErrorf("usage: cliamp playlist remove \"Name\" --index N")
					}
					return cmd.PlaylistRemove(c.Args().First(), int(c.Int("index")))
				},
			},
			{
				Name:      "delete",
				Usage:     "delete an entire playlist",
				ArgsUsage: "\"Name\"",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return usageErrorf("usage: cliamp playlist delete \"Name\"")
					}
					return cmd.PlaylistDelete(c.Args().First())
				},
			},
			{
				Name:      "dedupe",
				Usage:     "remove duplicate tracks by exact path",
				ArgsUsage: "\"Name\"",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return usageErrorf("usage: cliamp playlist dedupe \"Name\"")
					}
					return cmd.PlaylistDedupe(c.Args().First())
				},
			},
			{
				Name:      "sort",
				Usage:     "sort a playlist in place",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "by", Usage: "sort key: track, title, artist, album, artist+album, path", Value: "title"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return usageErrorf("usage: cliamp playlist sort \"Name\" --by album")
					}
					return cmd.PlaylistSort(c.Args().First(), c.String("by"))
				},
			},
			{
				Name:      "doctor",
				Usage:     "report missing local files in playlists",
				ArgsUsage: "[Name]",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "fix", Usage: "prune missing local files, but not from a missing or empty folder"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 0, 1); err != nil {
						return err
					}
					return cmd.PlaylistDoctor(c.Args().First(), c.Bool("fix"))
				},
			},
			{
				Name:      "export",
				Usage:     "export a playlist as M3U or PLS",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "format", Usage: "format: m3u or pls", Value: "m3u"},
					&cli.StringFlag{Name: "output", Aliases: []string{"o"}, Usage: "output file (default stdout)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return usageErrorf("usage: cliamp playlist export \"Name\" [--format m3u|pls] [-o file]")
					}
					return cmd.PlaylistExport(c.Args().First(), c.String("format"), c.String("output"))
				},
			},
			{
				Name:      "import",
				Usage:     "import a local M3U or PLS file",
				ArgsUsage: "file.m3u",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "name", Usage: "playlist name (default: file basename)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return usageErrorf("usage: cliamp playlist import file.m3u [--name Name]")
					}
					return cmd.PlaylistImport(fileArgs(c)[0], c.String("name"))
				},
			},
			{
				Name:      "favorite",
				Aliases:   []string{"bookmark"},
				Usage:     "toggle the favorite of a track by index",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.IntFlag{Name: "index", Usage: "track index (1-based)", Required: true},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return usageErrorf("usage: cliamp playlist favorite \"Name\" --index N")
					}
					return cmd.PlaylistFavorite(c.Args().First(), int(c.Int("index")))
				},
			},
			{
				Name:    "favorites",
				Aliases: []string{"bookmarks"},
				Usage:   "list all favorite tracks",
				Action: func(ctx context.Context, c *cli.Command) error {
					return cmd.PlaylistFavorites()
				},
			},
			{
				Name:      "enrich",
				Usage:     "probe duration and album metadata for SSH tracks",
				ArgsUsage: "\"Name\"",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "source", Usage: "source: metadata, path", Value: "path"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 1 {
						return usageErrorf("usage: cliamp playlist enrich \"Name\" --source metadata")
					}
					return cmd.PlaylistEnrich(c.Args().First(), c.String("source"))
				},
			},
		},
	}
}

func historyCommand() *cli.Command {
	return &cli.Command{
		Name:  "history",
		Usage: "show recently played tracks",
		Description: "Lists recently played tracks. A track is recorded when it starts to play.\n" +
			"Browse the same data inside the TUI under Local → \"Recently Played\".",
		Flags: []cli.Flag{
			&cli.IntFlag{Name: "limit", Usage: "max entries to show (0 = all)", Value: 50},
			&cli.BoolFlag{Name: "json", Usage: "machine-readable JSON output"},
		},
		Before: knowServers,
		Action: func(ctx context.Context, c *cli.Command) error {
			return cmd.HistoryShow(int(c.Int("limit")), c.Bool("json"))
		},
		Commands: []*cli.Command{
			{
				Name:  "clear",
				Usage: "delete the history file",
				Action: func(ctx context.Context, c *cli.Command) error {
					return cmd.HistoryClear()
				},
			},
		},
	}
}

// maxRemoteParamsSize limits the byte size of parameters passed via file or stdin to 1 MiB.
const maxRemoteParamsSize = 1 << 20

var remoteStdin io.Reader = os.Stdin

func readRemoteCallParams(c *cli.Command) (json.RawMessage, error) {
	return readRemoteCallParamsFrom(c, remoteStdin)
}

func readRemoteCallParamsFrom(c *cli.Command, stdin io.Reader) (json.RawMessage, error) {
	hasParams := c.IsSet("params")
	hasFile := c.IsSet("params-file")
	hasStdin := c.Bool("params-stdin")

	count := 0
	if hasParams {
		count++
	}
	if hasFile {
		count++
	}
	if hasStdin {
		count++
	}
	if count > 1 {
		return nil, errors.New("--params, --params-file, and --params-stdin are mutually exclusive")
	}

	var data []byte
	if hasStdin || (hasFile && c.String("params-file") == "-") {
		if f, ok := stdin.(*os.File); ok && term.IsTerminal(f.Fd()) {
			return nil, errors.New("cannot read parameters from terminal stdin; pipe data or use --params")
		}
		var err error
		data, err = io.ReadAll(io.LimitReader(stdin, maxRemoteParamsSize+1))
		if err != nil {
			return nil, fmt.Errorf("reading parameters from stdin: %w", err)
		}
		if len(data) > maxRemoteParamsSize {
			return nil, fmt.Errorf("parameters exceed maximum allowed size of %d bytes", maxRemoteParamsSize)
		}
		if len(bytes.TrimSpace(data)) == 0 {
			return nil, errors.New("parameters input is empty")
		}
	} else if hasFile {
		filePath := strings.TrimSpace(c.String("params-file"))
		if filePath == "" {
			return nil, errors.New("--params-file requires a path, or - for stdin")
		}
		f, err := os.Open(filePath)
		if err != nil {
			return nil, fmt.Errorf("opening parameters file: %w", err)
		}
		defer f.Close()

		data, err = io.ReadAll(io.LimitReader(f, maxRemoteParamsSize+1))
		if err != nil {
			return nil, fmt.Errorf("reading parameters file: %w", err)
		}
		if len(data) > maxRemoteParamsSize {
			return nil, fmt.Errorf("parameters exceed maximum allowed size of %d bytes", maxRemoteParamsSize)
		}
		if len(bytes.TrimSpace(data)) == 0 {
			return nil, errors.New("parameters file is empty")
		}
	} else if hasParams {
		data = []byte(c.String("params"))
		if len(data) > maxRemoteParamsSize {
			return nil, fmt.Errorf("parameters exceed maximum allowed size of %d bytes", maxRemoteParamsSize)
		}
	} else {
		data = []byte("{}")
	}

	data = bytes.TrimSpace(data)
	if !json.Valid(data) {
		if hasFile || hasStdin {
			return nil, errors.New("parameters must be valid JSON")
		}
		return nil, errors.New("--params must be a JSON object")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, errors.New("parameters must be a JSON object")
	}
	if obj == nil {
		return nil, errors.New("parameters must be a JSON object")
	}
	return json.RawMessage(data), nil
}
