package cmd

import (
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/charmbracelet/x/term"

	"github.com/bjarneo/cliamp/config"
	"github.com/bjarneo/cliamp/internal/bidi"
)

// terminalBidi reports whether cliamp must order right-to-left text for the
// terminal of this process. It reads the bidi key once.
var terminalBidi = sync.OnceValue(func() bool {
	cfg, _ := config.Load() // The command itself reports a bad file.
	return bidi.Enabled(bidi.Mode(cfg.Bidi), os.Getenv)
})

// isTerminal reports whether w is a terminal. Tests replace it.
var isTerminal = func(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(f.Fd())
}

// terminalWidth returns the columns of the terminal w, or 0 when it is unknown.
// Tests replace it.
var terminalWidth = func(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok {
		return 0
	}
	width, _, err := term.GetSize(f.Fd())
	if err != nil {
		return 0
	}
	return width
}

// Display returns text, the output of a command for w, as a terminal shows it.
// Right-to-left text goes to the order of the screen only there, with its long
// lines broken at the width of the terminal. A pipe or a file gets the text in
// logical order. Do not use it for JSON.
func Display(w io.Writer, text string) string {
	if !bidi.HasRTL(text) || !isTerminal(w) || !terminalBidi() {
		return bidi.Strip(text)
	}
	return bidi.Frame(bidi.Wrap(text, terminalWidth(w)))
}

// Printf prints a message of a command to stdout. A name among args keeps to its
// own place in the message.
func Printf(format string, args ...any) {
	fmt.Print(Display(os.Stdout, bidi.Sprintf(format, args...)))
}
