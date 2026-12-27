package main

// commands_player.go holds the commands that control the running cliamp
// over IPC: playback, settings, the queue, the library and cliamp remote.
// Positions in the queue are 1-based here, as the TUI shows them. The
// protocol uses 0-based indexes.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	cli "github.com/urfave/cli/v3"

	"github.com/bjarneo/cliamp/cmd"
	"github.com/bjarneo/cliamp/internal/bidi"
	"github.com/bjarneo/cliamp/internal/termtext"
	"github.com/bjarneo/cliamp/ipc"
	"github.com/bjarneo/cliamp/player"
	"github.com/bjarneo/cliamp/theme"
	"github.com/bjarneo/cliamp/ui"
)

// jsonFlag is the --json flag of the commands that print data.
func jsonFlag() cli.Flag {
	return &cli.BoolFlag{Name: "json", Usage: "print JSON"}
}

func pageFlags() []cli.Flag {
	return []cli.Flag{
		&cli.IntFlag{Name: "offset", Usage: "skip this many entries"},
		&cli.IntFlag{Name: "limit", Usage: "print at most this many entries (0 = all)"},
		jsonFlag(),
	}
}

// pageArgs returns the --offset and --limit flags of a command.
func pageArgs(c *cli.Command) (offset, limit int, err error) {
	offset, limit = int(c.Int("offset")), int(c.Int("limit"))
	if offset < 0 || limit < 0 {
		return 0, 0, usageErrorf("--offset and --limit must be 0 or more")
	}
	return offset, limit, nil
}

// needArgs returns a usage error when c has fewer than n arguments.
func needArgs(c *cli.Command, n int) error {
	if c.Args().Len() < n {
		return usageErrorf("usage: %s %s", c.FullName(), c.ArgsUsage)
	}
	return nil
}

// checkArgs returns a usage error when c has fewer than least or more than
// most arguments.
func checkArgs(c *cli.Command, least, most int) error {
	if c.Args().Len() > most {
		return usageErrorf("%s: unexpected argument %q\nRun %s --help for usage", c.FullName(), c.Args().Get(most), c.FullName())
	}
	return needArgs(c, least)
}

func simpleCommand(name, usage, method string) *cli.Command {
	return &cli.Command{
		Name:  name,
		Usage: usage,
		Action: func(ctx context.Context, c *cli.Command) error {
			return callIPC(ctx, method, nil, nil)
		},
	}
}

func playCommand() *cli.Command {
	return &cli.Command{
		Name:      "play",
		Usage:     "resume playback, or play files, folders and URLs",
		ArgsUsage: "[file | folder | URL ...]",
		Description: "Without arguments, resumes playback. With arguments, adds the tracks to\n" +
			"the queue of the running cliamp and plays the first one. The command\n" +
			"fails when that track does not start.\n\n" +
			"  cliamp play\n" +
			"  cliamp play ~/Music/album\n" +
			"  cliamp play https://example.com/stream.mp3",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() == 0 {
				return callIPC(ctx, "player.play", nil, nil)
			}
			return addToQueue(ctx, fileArgs(c), false, true, false)
		},
	}
}

// addToQueue adds args to the queue of the running cliamp. next puts them
// in the play-next order. play plays the first one now. asJSON prints the
// result of the call and does not wait for the start.
func addToQueue(ctx context.Context, args []string, next, play, asJSON bool) error {
	paths, err := queuePaths(args)
	if err != nil {
		return err
	}
	// A failed call can follow calls that added tracks. Print these too.
	result, first, err := addPaths(ctx, paths, next, play)
	if result.Added == 0 {
		return err
	}
	if asJSON {
		return errors.Join(printJSON(result), err)
	}
	fmt.Printf("Added %d %s.\n", result.Added, plural(result.Added, "track", "tracks"))
	if play && err == nil && len(result.Items) > 0 {
		return reportStart(ctx, first, trackName(result.Items[0]))
	}
	return err
}

// addPaths sends paths in order, in calls of at most ipc.MaxListItems paths.
// It returns the sum of the new tracks, with the index and the items of the
// first call that added some and the last state. first is the state after that
// first call, which starts the track when play is set. A call that finds no
// playable track is an error only when no other call finds one.
func addPaths(ctx context.Context, paths []string, next, play bool) (sum ipc.AddResult, first ipc.State, err error) {
	var noTracks error
	for batch := range slices.Chunk(paths, ipc.MaxListItems) {
		params := &ipc.Params{Paths: batch, Next: next, Play: play && sum.Added == 0}
		var result ipc.AddResult
		err := callIPC(ctx, "queue.add", params, &result)
		switch {
		case addedNothing(err):
			noTracks = err
		case err != nil:
			return sum, first, err
		case sum.Added == 0:
			sum, first = result, result.State
		default:
			sum.Added += result.Added
			sum.State = result.State
		}
	}
	if sum.Added > 0 {
		return sum, first, nil
	}
	return sum, first, noTracks
}

// addedNothing reports whether err says that queue.add found no playable
// track in its paths.
func addedNothing(err error) bool {
	var failure *ipc.Error
	if !errors.As(err, &failure) || len(failure.Data) == 0 {
		return false
	}
	var data struct {
		Added *int `json:"added"`
	}
	return json.Unmarshal(failure.Data, &data) == nil && data.Added != nil && *data.Added == 0
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func keymapCommand() *cli.Command {
	return &cli.Command{
		Name:  "keymap",
		Usage: "show the keys of the active screen",
		Description: "Shows the keys of the screen that owns the keyboard in the running cliamp,\n" +
			"as the Ctrl+K keymap lists them. --json prints the screen and the rows,\n" +
			"with the key names that a client can send. Headless mode has no keys.\n\n" +
			"  cliamp keymap\n" +
			"  cliamp keymap --json",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "json", Usage: "print the screen and the keys as JSON"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			var keymap ipc.Keymap
			if err := callIPC(ctx, "keymap.get", nil, &keymap); err != nil {
				return err
			}
			if c.Bool("json") {
				return printJSON(keymap)
			}
			fmt.Println(renderKeymap(keymap))
			return nil
		},
	}
}

func statusCommand() *cli.Command {
	return &cli.Command{
		Name:  "status",
		Usage: "show the playback state",
		Description: "Shows the state of the running cliamp. --format prints one line with\n" +
			"the fields in braces. --watch prints the state again each time it\n" +
			"changes, and waits for cliamp when it does not run.\n\n" +
			"  cliamp status\n" +
			"  cliamp status --json\n" +
			"  cliamp status --format '{artist} - {title} [{position}/{duration}]'\n" +
			"  cliamp status --watch --format '{state}: {title}'\n\n" +
			"Fields: " + statusFieldNames + ".",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "json", Usage: "print the state as JSON"},
			&cli.StringFlag{Name: "format", Usage: "print one line with {field} placeholders"},
			&cli.BoolFlag{Name: "watch", Aliases: []string{"w"}, Usage: "print the state each time it changes"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			format, asJSON := c.String("format"), c.Bool("json")
			if c.IsSet("format") && asJSON {
				return usageErrorf("use --json or --format, not both")
			}
			if c.IsSet("format") {
				if _, err := expandStatus(format, statusFields(ipc.State{})); err != nil {
					return err
				}
			}
			render := func(state ipc.State) (string, error) {
				switch {
				case asJSON:
					return termtext.JSON(state, "")
				case c.IsSet("format"):
					return expandStatus(format, statusFields(state))
				}
				return clearScreen() + cmd.Display(os.Stdout, renderStatus(state)), nil
			}
			if c.Bool("watch") {
				offline := clearScreen() + "cliamp is not running"
				switch {
				case asJSON:
					offline = "null"
				case c.IsSet("format"):
					offline = ""
				}
				return watchStatus(ctx, !asJSON, render, offline)
			}
			state, err := getState(ctx)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(state)
			}
			if c.IsSet("format") {
				line, err := expandStatus(format, statusFields(state))
				if err != nil {
					return err
				}
				fmt.Println(line)
				return nil
			}
			fmt.Println(cmd.Display(os.Stdout, renderStatus(state)))
			return nil
		},
	}
}

func volumeCommand() *cli.Command {
	return &cli.Command{
		Name:      "volume",
		Usage:     "show or set the volume in dB",
		ArgsUsage: "[dB | up [dB] | down [dB]]",
		Description: "Without arguments, shows the volume. A number sets the volume to that\n" +
			"level in dB. A sign does not make the value relative: cliamp volume -3\n" +
			"sets the volume to -3 dB. up and down change the volume by 1 dB, or by\n" +
			"the given dB. Absolute values must be from -90 to +6 dB. The player\n" +
			"applies the configured volume_min after this check.\n\n" +
			"  cliamp volume -6\n" +
			"  cliamp volume up\n" +
			"  cliamp volume down 3",
		Action: func(ctx context.Context, c *cli.Command) error {
			args := c.Args().Slice()
			var state ipc.State
			var err error
			switch {
			case len(args) == 0:
				state, err = getState(ctx)
			case strings.EqualFold(args[0], "up"), strings.EqualFold(args[0], "down"):
				if err := checkArgs(c, 0, 2); err != nil {
					return err
				}
				step := 1.0
				if len(args) > 1 {
					if step, err = parseNumber(args[1], "volume step"); err != nil {
						return err
					}
				}
				if strings.EqualFold(args[0], "down") {
					step = -step
				}
				state, err = stateCall(ctx, "player.volume", &ipc.Params{Delta: &step})
			default:
				if err := checkArgs(c, 0, 1); err != nil {
					return err
				}
				db, perr := parseNumber(args[0], "volume")
				if perr != nil {
					return perr
				}
				state, err = stateCall(ctx, "player.volume", &ipc.Params{DB: &db})
			}
			if err != nil {
				return err
			}
			muted := ""
			if state.Settings.Muted {
				muted = " (muted)"
			}
			fmt.Printf("Volume: %.1f dB%s\n", decibels(state.Settings.Volume), muted)
			return nil
		},
	}
}

// switchCommand builds a command that sets an on and off setting, or flips
// it. It prints the new state.
func switchCommand(name, usage, label, method string, value func(ipc.State) bool) *cli.Command {
	return &cli.Command{
		Name:      name,
		Usage:     usage,
		ArgsUsage: "[on | off | toggle]",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			enabled, err := parseSwitch(c.Args().Slice())
			if err != nil {
				return err
			}
			state, err := stateCall(ctx, method, &ipc.Params{Enabled: enabled})
			if err != nil {
				return err
			}
			fmt.Printf("%s: %s\n", label, onOff(value(state)))
			return nil
		},
	}
}

func seekCommand() *cli.Command {
	return &cli.Command{
		Name:      "seek",
		Usage:     "seek in the track that plays",
		ArgsUsage: "<seconds> | --to <time>",
		Description: "A number of seconds seeks relative to the position: cliamp seek 10\n" +
			"moves 10 seconds forward and cliamp seek -10 moves 10 seconds back.\n" +
			"--to seeks to a time or to a percentage of the track.\n\n" +
			"  cliamp seek 30\n" +
			"  cliamp seek -15\n" +
			"  cliamp seek --to 1:30\n" +
			"  cliamp seek --to 50%",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "to", Usage: "seek to a time (90, 1:30 or 1:02:03) or a percentage (50%)"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			to := c.String("to")
			if c.IsSet("to") == (c.Args().Len() > 0) {
				return usageErrorf("usage: cliamp seek <seconds> | cliamp seek --to <time>")
			}
			var params ipc.Params
			switch {
			case strings.HasSuffix(to, "%"):
				percent, err := parseNumber(strings.TrimSuffix(to, "%"), "percentage")
				if err != nil {
					return err
				}
				params.Percent = &percent
			case to != "":
				position, err := parseClock(to)
				if err != nil {
					return err
				}
				params.Position = &position
			default:
				delta, err := parseNumber(c.Args().First(), "seek value")
				if err != nil {
					return err
				}
				params.Delta = &delta
			}
			state, err := stateCall(ctx, "player.seek", &params)
			if err != nil {
				return err
			}
			if state.Player.Duration > 0 {
				fmt.Printf("Position: %s / %s\n", clock(state.Player.Position), clock(state.Player.Duration))
			} else {
				fmt.Printf("Position: %s\n", clock(state.Player.Position))
			}
			return nil
		},
	}
}

func speedCommand() *cli.Command {
	return &cli.Command{
		Name:      "speed",
		Usage:     "show or set the playback speed",
		ArgsUsage: "[ratio | up | down]",
		Description: "Without arguments, shows the speed. A ratio from 0.25 to 2 sets the\n" +
			"speed. up and down change the speed by 0.25, as the ] and [ keys do.\n\n" +
			"  cliamp speed 1.5\n" +
			"  cliamp speed down",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			var state ipc.State
			var err error
			switch arg := strings.ToLower(c.Args().First()); arg {
			case "":
				state, err = getState(ctx)
			case "up", "down":
				delta := 0.25
				if arg == "down" {
					delta = -delta
				}
				state, err = stateCall(ctx, "player.speed", &ipc.Params{Delta: &delta})
			default:
				ratio, perr := parseNumber(arg, "speed")
				if perr != nil {
					return perr
				}
				state, err = stateCall(ctx, "player.speed", &ipc.Params{Ratio: &ratio})
			}
			if err != nil {
				return err
			}
			fmt.Printf("Speed: %.2fx\n", state.Settings.Speed)
			return nil
		},
	}
}

func repeatCommand() *cli.Command {
	return &cli.Command{
		Name:      "repeat",
		Usage:     "set or cycle the repeat mode",
		ArgsUsage: "[off | all | one | cycle]",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			var params ipc.Params
			switch mode := strings.ToLower(c.Args().First()); mode {
			case "", "cycle":
			case "off", "all", "one":
				params.Mode = mode
			default:
				return usageErrorf("use off, all, one or cycle, not %q", c.Args().First())
			}
			state, err := stateCall(ctx, "queue.repeat", &params)
			if err != nil {
				return err
			}
			fmt.Printf("Repeat: %s\n", state.Queue.Repeat)
			return nil
		},
	}
}

func eqCommand() *cli.Command {
	return &cli.Command{
		Name:      "eq",
		Usage:     "show or set the equalizer",
		ArgsUsage: "[preset | list] | --band <0-9> <dB> | --bands <10 values>",
		Description: "Without arguments, shows the preset and the gain of each band. list\n" +
			"shows the presets. A preset name selects the preset. --band sets the\n" +
			"gain of one band from -12 to +12 dB. Band 0 is the lowest frequency.\n" +
			"--bands sets all 10 bands from a list with commas.\n\n" +
			"  cliamp eq Rock\n" +
			"  cliamp eq --band 0 3\n" +
			"  cliamp eq --bands 4,3,2,0,0,0,0,1,2,3",
		Flags: []cli.Flag{
			&cli.IntFlag{Name: "band", Usage: "set the gain of the band with this index (0-9)"},
			&cli.StringFlag{Name: "bands", Usage: "set the gain of all 10 bands, with commas between the values"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			switch {
			case c.IsSet("band") && c.IsSet("bands"):
				return usageErrorf("use --band or --bands, not both")
			case c.IsSet("band"):
				band := int(c.Int("band"))
				if c.Args().Len() == 0 {
					return usageErrorf("usage: cliamp eq --band <0-9> <dB>")
				}
				gain, err := parseNumber(c.Args().First(), "dB value")
				if err != nil {
					return err
				}
				state, err := stateCall(ctx, "eq.band", &ipc.Params{Band: &band, Gain: &gain})
				if err != nil {
					return err
				}
				return printEQ(state.Settings.EQ)
			case c.IsSet("bands"):
				if err := checkArgs(c, 0, 0); err != nil {
					return err
				}
				parts := strings.Split(c.String("bands"), ",")
				bands := make([]float64, len(parts))
				for i, part := range parts {
					gain, err := parseNumber(strings.TrimSpace(part), "dB value")
					if err != nil {
						return err
					}
					bands[i] = gain
				}
				state, err := stateCall(ctx, "eq.set", &ipc.Params{Bands: bands})
				if err != nil {
					return err
				}
				return printEQ(state.Settings.EQ)
			}
			switch arg := c.Args().First(); {
			case arg == "":
				var info ipc.EQInfo
				if err := callIPC(ctx, "eq.get", nil, &info); err != nil {
					return err
				}
				return printEQBands(info.Preset, info.Bands, info.Frequencies)
			case strings.EqualFold(arg, "list"):
				var info ipc.EQInfo
				if err := callIPC(ctx, "eq.get", nil, &info); err != nil {
					return err
				}
				presets := make([]ipc.Choice, len(info.Presets))
				for i, preset := range info.Presets {
					presets[i] = ipc.Choice{Name: preset, Active: strings.EqualFold(preset, info.Preset)}
				}
				printChoices(presets)
				return nil
			default:
				state, err := stateCall(ctx, "eq.set", &ipc.Params{Preset: arg})
				if err != nil {
					return withHint(err, ipc.CodeNotFound, "Run cliamp eq list for the presets.")
				}
				cmd.Printf("EQ: %s\n", termtext.Clean(state.Settings.EQ.Preset))
				return nil
			}
		},
	}
}

// printEQ prints the preset and the gain of each band.
func printEQ(eq ipc.EQState) error {
	frequencies := player.EQFrequencies()
	return printEQBands(eq.Preset, eq.Bands, frequencies[:])
}

func printEQBands(preset string, bands, frequencies []float64) error {
	cmd.Printf("EQ: %s\n", termtext.Clean(preset))
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', tabwriter.AlignRight)
	for i, gain := range bands {
		freq := ""
		if i < len(frequencies) {
			freq = formatFrequency(frequencies[i])
		}
		fmt.Fprintf(w, "%d\t%s\t%+.1f dB\t\n", i, freq, decibels(gain))
	}
	return w.Flush()
}

func formatFrequency(hz float64) string {
	if hz >= 1000 {
		return strconv.FormatFloat(hz/1000, 'f', -1, 64) + " kHz"
	}
	return strconv.FormatFloat(hz, 'f', -1, 64) + " Hz"
}

// withHint adds a hint for the CLI to a protocol error with code.
func withHint(err error, code, hint string) error {
	var failure *ipc.Error
	if errors.As(err, &failure) && failure.Code == code {
		return fmt.Errorf("%w. %s", err, hint)
	}
	return err
}

func deviceCommand() *cli.Command {
	return &cli.Command{
		Name:      "device",
		Usage:     "show, list or switch the audio output device",
		ArgsUsage: "[name | list]",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			switch arg := c.Args().First(); {
			case arg == "":
				state, err := getState(ctx)
				if err != nil {
					return err
				}
				device := state.Settings.Device
				if device == "" {
					device = "default"
				}
				cmd.Printf("Audio device: %s\n", termtext.Clean(device))
				return nil
			case strings.EqualFold(arg, "list"):
				var list ipc.ChoiceList
				if err := callIPC(ctx, "device.list", nil, &list); err != nil {
					return err
				}
				printChoices(list.Items)
				return nil
			default:
				if _, err := stateCall(ctx, "device.set", &ipc.Params{Name: arg}); err != nil {
					return withHint(err, ipc.CodeNotFound, "Run cliamp device list for the devices.")
				}
				cmd.Printf("Audio device: %s\n", arg)
				return nil
			}
		},
	}
}

// printChoices prints a list and marks the active entry.
func printChoices(items []ipc.Choice) {
	for _, item := range items {
		marker := "  "
		if item.Active {
			marker = "* "
		}
		cmd.Printf("%s%s\n", marker, termtext.Clean(item.Name))
	}
}

func themeCommand() *cli.Command {
	return &cli.Command{
		Name:      "theme",
		Usage:     "show, list or set the UI theme",
		ArgsUsage: "[name | list]",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			switch arg := c.Args().First(); {
			case arg == "":
				state, err := getState(ctx)
				if err != nil {
					return err
				}
				name := theme.DefaultName
				if state.Settings.Theme != nil {
					name = state.Settings.Theme.Name
				}
				cmd.Printf("Theme: %s\n", termtext.Clean(name))
				return nil
			case strings.EqualFold(arg, "list"):
				var list ipc.ChoiceList
				err := callIPC(ctx, "theme.list", nil, &list)
				if err == nil {
					printChoices(list.Items)
					return nil
				}
				var failure *ipc.Error
				if exitCode(err) != exitNotRunning && !errors.As(err, &failure) {
					return err
				}
				// With no running cliamp, or in headless mode, the list
				// comes from the theme files. No log file is open, so the
				// skipped theme files go to stderr.
				themes, errs := theme.LoadAllWithErrors()
				for _, err := range errs {
					fmt.Fprintln(os.Stderr, termtext.CleanLines(err.Error()))
				}
				names := []ipc.Choice{{Name: theme.DefaultName}}
				for _, t := range themes {
					names = append(names, ipc.Choice{Name: t.Name})
				}
				printChoices(names)
				return nil
			default:
				state, err := stateCall(ctx, "theme.set", &ipc.Params{Name: arg})
				if err != nil {
					return withHint(err, ipc.CodeNotFound, "Run cliamp theme list for the themes.")
				}
				name := arg
				if state.Settings.Theme != nil {
					name = state.Settings.Theme.Name
				}
				cmd.Printf("Theme: %s\n", termtext.Clean(name))
				return nil
			}
		},
	}
}

func visCommand() *cli.Command {
	return &cli.Command{
		Name:      "vis",
		Usage:     "show, list or set the visualizer",
		ArgsUsage: "[name | next | list]",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			var state ipc.State
			var err error
			switch arg := c.Args().First(); {
			case arg == "":
				state, err = getState(ctx)
			case strings.EqualFold(arg, "list"):
				items, running, err := visModes(ctx)
				if err != nil {
					return err
				}
				if !running {
					fmt.Fprintln(os.Stderr, "cliamp is not running: the list has no active mode")
				}
				printChoices(items)
				return nil
			case strings.EqualFold(arg, "next"):
				state, err = stateCall(ctx, "visualizer.next", nil)
			default:
				state, err = stateCall(ctx, "visualizer.set", &ipc.Params{Name: arg})
				err = withHint(err, ipc.CodeNotFound, "Run cliamp vis list for the modes.")
			}
			if err != nil {
				return err
			}
			fmt.Printf("Visualizer: %s\n", termtext.Clean(state.Settings.Visualizer))
			return nil
		},
	}
}

// visModes returns the modes that cliamp vis list prints. A running cliamp
// lists its plugin visualizers too and marks the active mode. With no
// running cliamp, or in headless mode, it lists the built-in modes.
func visModes(ctx context.Context) (items []ipc.Choice, running bool, err error) {
	var list ipc.ChoiceList
	err = callIPC(ctx, "visualizer.list", nil, &list)
	if err == nil {
		return list.Items, true, nil
	}
	var failure *ipc.Error
	running = exitCode(err) != exitNotRunning
	if running && (!errors.As(err, &failure) || failure.Code != ipc.CodeUnavailable) {
		return nil, true, err
	}
	for _, name := range ui.VisModeNames() {
		items = append(items, ipc.Choice{Name: name})
	}
	return items, running, nil
}

func visStreamCommand() *cli.Command {
	return &cli.Command{
		Name:  "visstream",
		Usage: "stream visualizer bands as NDJSON (one frame per line)",
		Flags: []cli.Flag{
			&cli.IntFlag{Name: "fps", Value: 30, Usage: "frames per second (1-60)"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			fps := min(max(c.Int("fps"), 1), 60)
			return userIPCError(ipc.StreamBands(ctx, ipc.DefaultSocketPath(), time.Second/time.Duration(fps), os.Stdout))
		},
	}
}

func sleepCommand() *cli.Command {
	return &cli.Command{
		Name:      "sleep",
		Usage:     "show or set the sleep timer",
		ArgsUsage: "[minutes | off]",
		Description: "Without arguments, shows the sleep timer. A number of minutes stops\n" +
			"playback after that time. off turns the timer off.\n\n" +
			"  cliamp sleep 30\n" +
			"  cliamp sleep off",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			var state ipc.State
			var err error
			switch arg := strings.ToLower(c.Args().First()); arg {
			case "":
				state, err = getState(ctx)
			case "off":
				state, err = stateCall(ctx, "sleep.set", &ipc.Params{Minutes: new(0)})
			default:
				minutes, perr := strconv.Atoi(arg)
				if perr != nil {
					return usageErrorf("invalid minutes %q", c.Args().First())
				}
				state, err = stateCall(ctx, "sleep.set", &ipc.Params{Minutes: &minutes})
			}
			if err != nil {
				return err
			}
			if until, err := time.Parse(time.RFC3339, state.Settings.SleepUntil); err == nil {
				fmt.Printf("Sleep: playback stops at %s\n", until.Local().Format("15:04"))
			} else {
				fmt.Println("Sleep: off")
			}
			return nil
		},
	}
}

func queueCommand() *cli.Command {
	return &cli.Command{
		Name:      "queue",
		Usage:     "list or edit the queue",
		ArgsUsage: "[file | folder | URL ...]",
		Description: "Without arguments, lists the queue and marks the track that plays.\n" +
			"With paths, adds them to the end of the queue. Positions start at 1.\n\n" +
			"  cliamp queue\n" +
			"  cliamp queue add --next ~/Music/song.flac\n" +
			"  cliamp queue move 7 2\n" +
			"  cliamp queue remove 3",
		Flags: pageFlags(),
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() > 0 {
				return addToQueue(ctx, fileArgs(c), false, false, c.Bool("json"))
			}
			return listQueue(ctx, c)
		},
		Commands: []*cli.Command{
			{
				Name:   "list",
				Usage:  "list the queue",
				Flags:  pageFlags(),
				Action: listQueue,
			},
			{
				Name:      "add",
				Usage:     "add files, folders and URLs to the queue",
				ArgsUsage: "<file | folder | URL> ...",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "next", Usage: "play the tracks after the track that plays"},
					&cli.BoolFlag{Name: "play", Usage: "play the first track now"},
					jsonFlag(),
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := needArgs(c, 1); err != nil {
						return err
					}
					return addToQueue(ctx, fileArgs(c), c.Bool("next"), c.Bool("play"), c.Bool("json"))
				},
			},
			{
				Name:      "play",
				Usage:     "play the track at a position",
				ArgsUsage: "<position>",
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 1, 1); err != nil {
						return err
					}
					index, err := parsePosition(c.Args().First(), "position")
					if err != nil {
						return err
					}
					state, err := stateCall(ctx, "queue.play", &ipc.Params{Index: &index})
					if err != nil {
						return positionError(err)
					}
					if state.Track != nil {
						return reportStart(ctx, state, trackName(*state.Track))
					}
					return nil
				},
			},
			queueEditCommand("remove", "remove the track at a position", "<position>", "queue.remove"),
			queueEditCommand("move", "move a track to a new position", "<from> <to>", "queue.move"),
			queueEditCommand("clear", "remove all tracks and stop playback", "", "queue.clear"),
			queueEditCommand("reverse", "reverse the order of the queue", "", "queue.reverse"),
		},
	}
}

// queueEditCommand builds a command that edits the queue or the play-next
// order. The usage names the positions that the command takes.
func queueEditCommand(name, usage, argsUsage, method string) *cli.Command {
	positions := strings.Fields(argsUsage)
	return &cli.Command{
		Name:      name,
		Usage:     usage,
		ArgsUsage: argsUsage,
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() != len(positions) {
				if argsUsage == "" {
					return usageErrorf("usage: %s", c.FullName())
				}
				return usageErrorf("usage: %s %s", c.FullName(), argsUsage)
			}
			var params ipc.Params
			for i, arg := range c.Args().Slice() {
				label := strings.Trim(positions[i], "<>")
				index, err := parsePosition(arg, label)
				if err != nil {
					return err
				}
				switch label {
				case "position":
					params.Index = &index
				case "from":
					params.From = &index
				case "to":
					params.To = &index
				}
			}
			_, err := stateCall(ctx, method, &params)
			return positionError(err)
		},
	}
}

// positionError words an index that is out of range as a 1-based position.
func positionError(err error) error {
	var failure *ipc.Error
	if !errors.As(err, &failure) || failure.Code != ipc.CodeInvalidParams || len(failure.Data) == 0 {
		return err
	}
	var data struct {
		Index  *int `json:"index"`
		Length *int `json:"length"`
	}
	if json.Unmarshal(failure.Data, &data) != nil || data.Index == nil || data.Length == nil {
		return err
	}
	return fmt.Errorf("position %d is out of range: the list has %d %s", *data.Index+1, *data.Length, plural(*data.Length, "entry", "entries"))
}

func listQueue(ctx context.Context, c *cli.Command) error {
	offset, limit, err := pageArgs(c)
	if err != nil {
		return err
	}
	all, err := fetchPages(ctx, "queue.list", ipc.Params{}, offset, limit, func(page *ipc.QueuePage) *ipc.Page[ipc.Track] { return &page.Page })
	if err != nil {
		return err
	}
	if c.Bool("json") {
		return printJSON(all)
	}
	if len(all.Items) == 0 {
		printNoTracks("queue", all.Total)
		return nil
	}
	return printTracks(all.Items, all.Index)
}

// printNoTracks prints why a listing has no rows: the list is empty, or the
// offset is past its end.
func printNoTracks(list string, total *int) {
	if total == nil || *total == 0 {
		fmt.Printf("The %s is empty.\n", list)
		return
	}
	fmt.Printf("The %s has only %d %s.\n", list, *total, plural(*total, "track", "tracks"))
}

func playNextCommand() *cli.Command {
	return &cli.Command{
		Name:  "playnext",
		Usage: "list or edit the play-next order",
		Description: "The play-next order holds the tracks that play after the track that\n" +
			"plays, before the rest of the queue. The q key of the TUI adds a track\n" +
			"to it. add takes a position in the queue. remove and move take\n" +
			"positions in the play-next order. Positions start at 1.\n\n" +
			"  cliamp playnext\n" +
			"  cliamp playnext add 12\n" +
			"  cliamp playnext move 3 1",
		Flags:  pageFlags(),
		Action: listPlayNext,
		Commands: []*cli.Command{
			{Name: "list", Usage: "list the play-next order", Flags: pageFlags(), Action: listPlayNext},
			queueEditCommand("add", "add the track at a queue position", "<position>", "playnext.add"),
			queueEditCommand("remove", "remove the entry at a position", "<position>", "playnext.remove"),
			queueEditCommand("move", "move an entry to a new position", "<from> <to>", "playnext.move"),
			queueEditCommand("clear", "remove all entries", "", "playnext.clear"),
		},
	}
}

func listPlayNext(ctx context.Context, c *cli.Command) error {
	offset, limit, err := pageArgs(c)
	if err != nil {
		return err
	}
	page, err := fetchPages(ctx, "playnext.list", ipc.Params{}, offset, limit, samePage[ipc.Track])
	if err != nil {
		return err
	}
	if c.Bool("json") {
		return printJSON(page)
	}
	if len(page.Items) == 0 {
		printNoTracks("play-next order", page.Total)
		return nil
	}
	w := newTable()
	for _, t := range page.Items {
		w.row(strconv.Itoa(t.PlayNext), trackName(t), fmt.Sprintf("queue %d", t.Index+1))
	}
	return w.print()
}

func loadCommand() *cli.Command {
	return &cli.Command{
		Name:      "load",
		Usage:     "replace the queue with a playlist or an album and play it",
		ArgsUsage: "<playlist>",
		Description: "Loads a playlist of a provider into the queue and plays it. Without\n" +
			"--provider, the playlist is a local playlist. --album loads an album\n" +
			"by its ID. Run cliamp provider playlists <provider> for the IDs.\n" +
			"A playlist with a stored position, such as an audiobook, continues\n" +
			"there. With --track, it starts with that track instead.\n\n" +
			"  cliamp load \"Road trip\"\n" +
			"  cliamp load --provider navidrome --album a1b2c3\n" +
			"  cliamp load --provider jellyfin --track 5 pl:xyz789",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "provider", Usage: "provider key (default: local)"},
			&cli.BoolFlag{Name: "album", Usage: "the argument is an album ID"},
			&cli.IntFlag{Name: "track", Usage: "start at this track of the list, from 1", HideDefault: true},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 1, 1); err != nil {
				return err
			}
			params := ipc.Params{Provider: c.String("provider")}
			if c.Bool("album") {
				params.Album = c.Args().First()
			} else {
				params.Playlist = c.Args().First()
			}
			if c.IsSet("track") {
				index, err := parsePosition(strconv.Itoa(int(c.Int("track"))), "track")
				if err != nil {
					return err
				}
				params.Index = &index
			}
			var result ipc.AddResult
			if err := callIPC(ctx, "queue.load", &params, &result); err != nil {
				return positionError(err)
			}
			fmt.Printf("Loaded %d %s.\n", result.Added, plural(result.Added, "track", "tracks"))
			if result.State.Track != nil {
				return reportStart(ctx, result.State, trackName(*result.State.Track))
			}
			return nil
		},
	}
}

func favoriteCommand() *cli.Command {
	return &cli.Command{
		Name:      "favorite",
		Aliases:   []string{"fav"},
		Usage:     "set or flip the ♥ favorite of the track that plays",
		ArgsUsage: "[on | off | toggle]",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 0, 1); err != nil {
				return err
			}
			enabled, err := parseSwitch(c.Args().Slice())
			if err != nil {
				return err
			}
			var result ipc.FavoriteResult
			if err := callIPC(ctx, "track.favorite", &ipc.Params{Enabled: enabled}, &result); err != nil {
				return err
			}
			fmt.Printf("Favorite: %s\n", onOff(result.Favorite))
			return nil
		},
	}
}

func rateCommand() *cli.Command {
	return &cli.Command{
		Name:      "rate",
		Usage:     "rate the track that plays from 0 to 5 stars",
		ArgsUsage: "<0-5>",
		Description: "Sends the rating to the provider of the track. 0 clears the rating.\n" +
			"The providers that rate tracks are Navidrome and the plugins that support ratings.",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 1, 1); err != nil {
				return err
			}
			rating, err := strconv.Atoi(c.Args().First())
			if err != nil {
				return usageErrorf("invalid rating %q: use 0 to 5", c.Args().First())
			}
			if err := callIPC(ctx, "track.rate", &ipc.Params{Rating: &rating}, nil); err != nil {
				return err
			}
			fmt.Printf("Rating: %d\n", rating)
			return nil
		},
	}
}

func saveCommand() *cli.Command {
	return &cli.Command{
		Name:  "save",
		Usage: "save the yt-dlp track that plays, such as YouTube, to the download folder",
		Action: func(ctx context.Context, c *cli.Command) error {
			var result ipc.SaveResult
			if err := callIPC(ctx, "track.save", nil, &result); err != nil {
				return err
			}
			cmd.Printf("Saved: %s\n", termtext.Clean(result.Path))
			return nil
		},
	}
}

func lyricsCommand() *cli.Command {
	return &cli.Command{
		Name:  "lyrics",
		Usage: "print the lyrics of the track that plays",
		Flags: []cli.Flag{jsonFlag()},
		Action: func(ctx context.Context, c *cli.Command) error {
			var lyrics ipc.Lyrics
			if err := callIPC(ctx, "lyrics.get", nil, &lyrics); err != nil {
				return err
			}
			if c.Bool("json") {
				return printJSON(lyrics)
			}
			for _, line := range lyrics.Lines {
				text := bidi.Field(termtext.Clean(line.Text))
				if lyrics.Synced {
					text = fmt.Sprintf("[%s] %s", clock(line.Start), text)
				}
				fmt.Println(cmd.Display(os.Stdout, text))
			}
			return nil
		},
	}
}

func quitCommand() *cli.Command {
	return simpleCommand("quit", "quit the running cliamp", "app.quit")
}

func providerCommand() *cli.Command {
	providerArg := func(c *cli.Command) ipc.Params {
		return ipc.Params{Provider: c.Args().First()}
	}
	return &cli.Command{
		Name:  "provider",
		Usage: "browse and search the providers of the running cliamp",
		Description: "Lists the playlists, artists and albums of a provider, and searches\n" +
			"it. Run cliamp provider list for the provider keys. To play a list,\n" +
			"run cliamp load --provider <key> <playlist>.\n\n" +
			"  cliamp provider playlists navidrome\n" +
			"  cliamp provider search spotify --play daft punk around the world\n" +
			"  cliamp provider albums navidrome --sort newest",
		Commands: []*cli.Command{
			{
				Name:  "list",
				Usage: "list the providers and what they support",
				Flags: []cli.Flag{jsonFlag()},
				Action: func(ctx context.Context, c *cli.Command) error {
					var page ipc.Page[ipc.Provider]
					if err := callIPC(ctx, "provider.list", nil, &page); err != nil {
						return err
					}
					if c.Bool("json") {
						return printJSON(page)
					}
					w := newTable()
					for _, p := range page.Items {
						w.row(p.Key, p.Name, providerFeatures(p))
					}
					return w.print()
				},
			},
			{
				Name:      "playlists",
				Usage:     "list the playlists of a provider",
				ArgsUsage: "<provider>",
				Flags:     pageFlags(),
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 1, 1); err != nil {
						return err
					}
					offset, limit, err := pageArgs(c)
					if err != nil {
						return err
					}
					var warnings []string
					page, err := fetchPages(ctx, "provider.playlists", providerArg(c), offset, limit, func(p *ipc.PlaylistPage) *ipc.Page[ipc.Playlist] {
						if p.Warning != "" && !slices.Contains(warnings, p.Warning) {
							warnings = append(warnings, p.Warning)
						}
						return &p.Page
					})
					if err != nil {
						return err
					}
					page.Warning = strings.Join(warnings, "\n")
					if c.Bool("json") {
						return printJSON(page)
					}
					if page.Warning != "" {
						fmt.Fprintln(os.Stderr, termtext.Clean(page.Warning))
					}
					w := newTable()
					for _, p := range page.Items {
						count := ""
						if p.TrackCount > 0 {
							count = fmt.Sprintf("%d %s", p.TrackCount, plural(p.TrackCount, "track", "tracks"))
						}
						w.row(p.ID, p.Name, count)
					}
					return w.print()
				},
			},
			{
				Name:      "refresh",
				Usage:     "read the library of a provider again after a change on the server",
				ArgsUsage: "<provider>",
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 1, 1); err != nil {
						return err
					}
					params := providerArg(c)
					var result ipc.RefreshResult
					if err := callIPC(ctx, "provider.refresh", &params, &result); err != nil {
						return err
					}
					fmt.Printf("Refreshed. The provider lists %d %s.\n", result.Total, plural(result.Total, "entry", "entries"))
					return nil
				},
			},
			providerTracksCommand("tracks", "list the tracks of a playlist", "<provider> <playlist>", "provider.tracks", "playlist"),
			providerTracksCommand("album", "list the tracks of an album", "<provider> <album>", "provider.album_tracks", "album"),
			providerSearchCommand(),
			{
				Name:      "artists",
				Usage:     "list the artists of a provider",
				ArgsUsage: "<provider>",
				Flags:     pageFlags(),
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 1, 1); err != nil {
						return err
					}
					offset, limit, err := pageArgs(c)
					if err != nil {
						return err
					}
					page, err := fetchPages(ctx, "provider.artists", providerArg(c), offset, limit, samePage[ipc.Artist])
					if err != nil {
						return err
					}
					if c.Bool("json") {
						return printJSON(page)
					}
					w := newTable()
					for _, a := range page.Items {
						albums := ""
						if a.AlbumCount > 0 {
							albums = fmt.Sprintf("%d %s", a.AlbumCount, plural(a.AlbumCount, "album", "albums"))
						}
						w.row(a.ID, a.Name, albums)
					}
					return w.print()
				},
			},
			{
				Name:      "albums",
				Usage:     "list the albums of a provider or of an artist",
				ArgsUsage: "<provider>",
				Flags: append(pageFlags(),
					&cli.StringFlag{Name: "artist", Usage: "list the albums of the artist with this ID"},
					&cli.StringFlag{Name: "sort", Usage: "sort order of the provider, such as newest"},
				),
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 1, 1); err != nil {
						return err
					}
					offset, limit, err := pageArgs(c)
					if err != nil {
						return err
					}
					params := providerArg(c)
					method := "provider.albums"
					if c.IsSet("artist") {
						if c.IsSet("sort") {
							return usageErrorf("use --artist or --sort, not both")
						}
						method = "provider.artist_albums"
						params.Artist = c.String("artist")
					} else if c.IsSet("sort") {
						params.Sort = c.String("sort")
					}
					if method == "provider.albums" && !c.IsSet("limit") {
						// A server library can hold thousands of albums, so
						// one page prints unless --limit asks for a size.
						limit = 100
					}
					page, err := fetchPages(ctx, method, params, offset, limit, samePage[ipc.Album])
					if err != nil {
						return err
					}
					if c.Bool("json") {
						return printJSON(page)
					}
					w := newTable()
					for _, a := range page.Items {
						year := ""
						if a.Year > 0 {
							year = strconv.Itoa(a.Year)
						}
						w.row(a.ID, a.Name, a.Artist, year)
					}
					if err := w.print(); err != nil {
						return err
					}
					if page.NextOffset != nil {
						fmt.Fprintf(os.Stderr, "More albums follow. Add --offset %d for the next page.\n", *page.NextOffset)
					}
					return nil
				},
			},
			{
				Name:      "favorite",
				Usage:     "flip the favorite mark of a playlist or a station",
				ArgsUsage: "<provider> <playlist>",
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 2, 2); err != nil {
						return err
					}
					params := providerArg(c)
					params.Playlist = c.Args().Get(1)
					var result ipc.FavoriteResult
					if err := callIPC(ctx, "provider.favorite", &params, &result); err != nil {
						return err
					}
					fmt.Printf("Favorite: %s\n", onOff(result.Favorite))
					return nil
				},
			},
			{
				Name:      "catalog",
				Usage:     "load the next page of a station catalog, such as the radio directory",
				ArgsUsage: "<provider>",
				Flags: []cli.Flag{
					&cli.IntFlag{Name: "offset", Usage: "the first entry of the page"},
					&cli.IntFlag{Name: "limit", Usage: "the size of the page (default 50)"},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 1, 1); err != nil {
						return err
					}
					offset, limit, err := pageArgs(c)
					if err != nil {
						return err
					}
					params := providerArg(c)
					params.Offset, params.Limit = offset, limit
					var result ipc.CatalogResult
					if err := callIPC(ctx, "provider.catalog", &params, &result); err != nil {
						return err
					}
					fmt.Printf("Loaded %d %s. The provider lists %d.\n", result.Added, plural(result.Added, "entry", "entries"), result.Total)
					return nil
				},
			},
		},
	}
}

// providerFeatures names what a provider supports.
func providerFeatures(p ipc.Provider) string {
	var features []string
	for _, f := range []struct {
		on   bool
		name string
	}{
		{p.Search, "search"}, {p.Artists, "artists"}, {p.Albums, "albums"},
		{p.Catalog, "catalog"}, {p.Favorites, "favorites"}, {p.Writable, "writable"},
	} {
		if f.on {
			features = append(features, f.name)
		}
	}
	return strings.Join(features, ", ")
}

func providerTracksCommand(name, usage, argsUsage, method, key string) *cli.Command {
	return &cli.Command{
		Name:      name,
		Usage:     usage,
		ArgsUsage: argsUsage,
		Flags:     pageFlags(),
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := checkArgs(c, 2, 2); err != nil {
				return err
			}
			offset, limit, err := pageArgs(c)
			if err != nil {
				return err
			}
			params := ipc.Params{Provider: c.Args().First()}
			if key == "album" {
				params.Album = c.Args().Get(1)
			} else {
				params.Playlist = c.Args().Get(1)
			}
			page, err := fetchPages(ctx, method, params, offset, limit, samePage[ipc.Track])
			if err != nil {
				return err
			}
			if c.Bool("json") {
				return printJSON(page)
			}
			return printTracks(page.Items, -1)
		},
	}
}

func providerSearchCommand() *cli.Command {
	return &cli.Command{
		Name:      "search",
		Usage:     "search a provider",
		ArgsUsage: "<provider> <query ...>",
		Description: "Prints the matches. --play plays the first match now. --next plays it\n" +
			"after the track that plays. --add adds it to the end of the queue.",
		Flags: []cli.Flag{
			&cli.IntFlag{Name: "limit", Usage: "print at most this many matches, from 1 to 100. The default is 25.", HideDefault: true},
			&cli.IntFlag{Name: "offset", Usage: "skip this many matches"},
			&cli.BoolFlag{Name: "play", Usage: "play the first match now"},
			&cli.BoolFlag{Name: "next", Usage: "play the first match after the track that plays"},
			&cli.BoolFlag{Name: "add", Usage: "add the first match to the end of the queue"},
			jsonFlag(),
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := needArgs(c, 2); err != nil {
				return err
			}
			offset, limit, err := pageArgs(c)
			if err != nil {
				return err
			}
			if c.IsSet("limit") && (limit < 1 || limit > 100) {
				return usageErrorf("--limit must be from 1 to 100")
			}
			actions := 0
			for _, name := range []string{"play", "next", "add"} {
				if c.Bool(name) {
					actions++
				}
			}
			if actions > 1 {
				return usageErrorf("use one of --play, --next and --add")
			}
			provider, query := c.Args().First(), strings.Join(c.Args().Slice()[1:], " ")
			params := ipc.Params{Provider: provider, Query: query, Offset: offset, Limit: limit}
			if actions > 0 {
				params.Limit = 1
			}
			var page ipc.Page[ipc.Track]
			if err := callIPC(ctx, "provider.search", &params, &page); err != nil {
				return err
			}
			if actions == 0 {
				if c.Bool("json") {
					return printJSON(page)
				}
				if len(page.Items) == 0 {
					cmd.Printf("No match for %q.\n", query)
					return nil
				}
				return printTracks(page.Items, -1)
			}
			if len(page.Items) == 0 {
				return fmt.Errorf("%s has no match for %q", provider, query)
			}
			add := &ipc.Params{Tracks: page.Items[:1], Play: c.Bool("play"), Next: c.Bool("next")}
			var result ipc.AddResult
			if err := callIPC(ctx, "queue.add", add, &result); err != nil {
				return err
			}
			if c.Bool("json") {
				return printJSON(result)
			}
			verb := "Added"
			switch {
			case c.Bool("play"):
				return reportStart(ctx, result.State, trackName(page.Items[0]))
			case c.Bool("next"):
				verb = "Plays next"
			}
			cmd.Printf("%s: %s\n", verb, trackName(page.Items[0]))
			return nil
		},
	}
}

func remoteCommand() *cli.Command {
	return &cli.Command{
		Name:  "remote",
		Usage: "call the IPC protocol of the running cliamp",
		Description: "Sends raw protocol calls, for scripts and for tests. Parameters come\n" +
			"from key=value arguments or from a JSON object. A value that is valid\n" +
			"JSON keeps its type. Any other value is a string.\n\n" +
			"  cliamp remote methods\n" +
			"  cliamp remote call player.volume db=-6\n" +
			"  cliamp remote call queue.add --params '{\"paths\":[\"/music/a.flac\"],\"play\":true}'\n" +
			"  cliamp remote events state job",
		Commands: []*cli.Command{
			{
				Name:      "call",
				Usage:     "call a method and print its result as JSON",
				ArgsUsage: "<method> [key=value ...]",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "params", Usage: "parameters as a JSON object"},
					&cli.StringFlag{Name: "params-file", Usage: "read the parameters from a file, or - for stdin"},
					&cli.BoolFlag{Name: "params-stdin", Usage: "read the parameters from stdin"},
					&cli.BoolFlag{Name: "async", Usage: "start the call as a job and print the job"},
					&cli.DurationFlag{Name: "timeout", Usage: "time limit of the call, for example 10s or 2m"},
				},
				Action: remoteCall,
			},
			{
				Name:  "state",
				Usage: "print the state as JSON",
				Action: func(ctx context.Context, c *cli.Command) error {
					return remotePrint(ctx, "state.get", nil)
				},
			},
			{
				Name:  "capabilities",
				Usage: "print the protocol version, the methods and the topics as JSON",
				Action: func(ctx context.Context, c *cli.Command) error {
					return remotePrint(ctx, "capabilities", nil)
				},
			},
			{
				Name:      "methods",
				Usage:     "list the methods and their parameters",
				ArgsUsage: "[prefix]",
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 0, 1); err != nil {
						return err
					}
					var caps ipc.Capabilities
					if err := callIPC(ctx, "capabilities", nil, &caps); err != nil {
						return err
					}
					w := newTable()
					for _, m := range caps.Methods {
						if !strings.HasPrefix(m.Name, c.Args().First()) {
							continue
						}
						w.row(m.Name, methodParams(m), m.Description)
					}
					return w.print()
				},
			},
			{
				Name:      "job",
				Usage:     "print a job",
				ArgsUsage: "<job-id>",
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 1, 1); err != nil {
						return err
					}
					return remotePrint(ctx, "job.get", &ipc.Params{ID: c.Args().First()})
				},
			},
			{
				Name:  "jobs",
				Usage: "list the jobs, newest first",
				Action: func(ctx context.Context, c *cli.Command) error {
					return remotePrint(ctx, "job.list", nil)
				},
			},
			{
				Name:      "wait",
				Usage:     "wait until a job ends and print it",
				ArgsUsage: "<job-id>",
				Flags: []cli.Flag{
					&cli.DurationFlag{Name: "timeout", Usage: "time limit of the wait", Value: 30 * time.Second},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 1, 1); err != nil {
						return err
					}
					timeout := c.Duration("timeout")
					if timeout <= 0 || timeout > 10*time.Minute {
						return usageErrorf("--timeout must be more than 0 and at most 10m")
					}
					// The call waits up to timeout on the server, so its own
					// time limit is longer.
					var result ipc.JobResult
					params := &ipc.Params{ID: c.Args().First(), Timeout: new(timeout.Seconds())}
					if err := callWithin(ctx, timeout+callTimeout, "job.wait", params, &result); err != nil {
						return err
					}
					if err := printJSON(result); err != nil {
						return err
					}
					if !result.Job.State.Done() {
						return fmt.Errorf("job %s is still %s", result.Job.ID, result.Job.State)
					}
					return jobError(result.Job)
				},
			},
			{
				Name:      "cancel",
				Usage:     "cancel a job",
				ArgsUsage: "<job-id>",
				Action: func(ctx context.Context, c *cli.Command) error {
					if err := checkArgs(c, 1, 1); err != nil {
						return err
					}
					return remotePrint(ctx, "job.cancel", &ipc.Params{ID: c.Args().First()})
				},
			},
			{
				Name:      "events",
				Usage:     "print events as NDJSON until interrupted",
				ArgsUsage: "[topic ...]",
				Description: "Prints one event per line. Without topics, prints the state topic.\n" +
					"The topics are state, player, queue, settings and job, and plugin.\n" +
					"<id>.<event> for the events of a plugin.",
				Action: remoteEvents,
			},
		},
	}
}

// methodParams summarizes the parameters of a method: name:type, with a ?
// for an optional parameter.
func methodParams(m ipc.Method) string {
	parts := make([]string, 0, len(m.Params))
	for _, p := range m.Params {
		part := p.Name + ":" + string(p.Type)
		if !p.Required && !slices.Contains(m.OneOf, p.Name) {
			part += "?"
		}
		parts = append(parts, part)
	}
	summary := strings.Join(parts, " ")
	if len(m.OneOf) > 0 {
		summary += " (one of " + strings.Join(m.OneOf, ", ") + ")"
	}
	return summary
}

// remotePrint calls method and prints its result as JSON.
func remotePrint(ctx context.Context, method string, params *ipc.Params) error {
	var result json.RawMessage
	if err := callIPC(ctx, method, params, &result); err != nil {
		return err
	}
	return printJSON(result)
}

// jobError returns the error of a job that did not succeed.
func jobError(job ipc.Job) error {
	switch {
	case job.State == ipc.JobSucceeded:
		return nil
	case job.Error != nil:
		return job.Error
	}
	return fmt.Errorf("job %s %s", job.ID, job.State)
}

func remoteCall(ctx context.Context, c *cli.Command) error {
	if err := needArgs(c, 1); err != nil {
		return err
	}
	method := c.Args().First()
	pairs := c.Args().Slice()[1:]
	if len(pairs) > 0 && (c.IsSet("params") || c.IsSet("params-file") || c.Bool("params-stdin")) {
		return usageErrorf("use key=value arguments or a params flag, not both")
	}
	params, err := readRemoteCallParams(c)
	if err != nil {
		return usageErrorf("%v", err)
	}
	if len(pairs) > 0 {
		if params, err = paramsFromPairs(pairs); err != nil {
			return err
		}
	}
	timeout := callTimeoutFor(method)
	if c.IsSet("timeout") {
		if timeout = c.Duration("timeout"); timeout <= 0 {
			return usageErrorf("--timeout must be positive")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, err := dial(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	response, err := client.Do(ctx, method, params, c.Bool("async"))
	if err != nil {
		return callError(method, timeout, err)
	}
	if !response.OK {
		if response.Error == nil {
			return errors.New("the call failed with no error")
		}
		text, err := termtext.JSON(response.Error, "")
		if err != nil {
			return response.Error
		}
		fmt.Fprintln(os.Stderr, text)
		return &reportedError{err: response.Error}
	}
	return printJSON(response.Result)
}

// paramsFromPairs builds a JSON object from key=value arguments. A value
// that is valid JSON keeps its type. Any other value is a string.
func paramsFromPairs(pairs []string) (json.RawMessage, error) {
	params := map[string]json.RawMessage{}
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return nil, usageErrorf("invalid parameter %q: use key=value", pair)
		}
		if _, dup := params[key]; dup {
			return nil, usageErrorf("parameter %q appears more than once", key)
		}
		raw := json.RawMessage(value)
		if !json.Valid(raw) {
			quoted, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			raw = quoted
		}
		params[key] = raw
	}
	return json.Marshal(params)
}

func remoteEvents(ctx context.Context, c *cli.Command) error {
	topics := c.Args().Slice()
	if len(topics) == 0 {
		topics = []string{ipc.TopicState}
	}
	ctx, stop := whileRead(ctx)
	defer stop()
	client, err := dial(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	if _, err := client.Subscribe(ctx, topics...); err != nil {
		return callError("events.subscribe", callTimeout, err)
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case event, ok := <-client.Events():
			if !ok {
				if ctx.Err() != nil {
					return nil
				}
				return callError("events.subscribe", callTimeout, client.Err())
			}
			text, err := termtext.JSON(event, "")
			if err != nil {
				return err
			}
			if _, err := fmt.Println(text); err != nil {
				return err
			}
			if event.Event == ipc.TopicOverflow {
				// The server ended the subscription because this client
				// read too slowly. A new subscription replays the
				// retained events, so the stream goes on.
				if _, err := client.Subscribe(ctx, topics...); err != nil {
					return callError("events.subscribe", callTimeout, err)
				}
			}
		}
	}
}
