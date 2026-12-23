package plugin

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/bjarneo/cliamp/internal/fileutil"
	"github.com/bjarneo/cliamp/internal/termtext"
)

const (
	// pluginLogName is the plugin log file in the config dir.
	pluginLogName = "plugins.log"
	// maxLogSize is the size above which the lines move to plugins.log.1.
	maxLogSize = 5 << 20
	// maxLogLine is how many bytes of a message the log keeps.
	maxLogLine = 4 << 10
)

// pluginLogger writes plugin log messages to ~/.config/cliamp/plugins.log.
type pluginLogger struct {
	mu     sync.Mutex
	path   string
	stuck  bool // the lines cannot move, and each try copies them
	closed bool
}

func newPluginLogger(path string) *pluginLogger {
	return &pluginLogger{path: path}
}

// log writes 1 line. The level and the message can come from a plugin, so they
// must not add a line in the name of another plugin. A user can delete the log
// while cliamp runs, so each line opens it again.
func (l *pluginLogger) log(plugin, level, format string, args ...any) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.path == "" {
		return
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()

	msg := level + ": " + fmt.Sprintf(format, args...)
	if len(msg) > maxLogLine {
		msg = strings.ToValidUTF8(msg[:maxLogLine], "") + "..."
	}
	write := func(plugin, msg string) {
		fmt.Fprintf(f, "%s [%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), plugin, msg)
	}
	write(plugin, termtext.Clean(msg))
	if l.stuck {
		return
	}
	if err := fileutil.RotateLog(l.path, maxLogSize); err != nil {
		l.stuck = true
		write("cliamp", "warn: move the old lines of "+pluginLogName+": "+err.Error())
	}
}

func (l *pluginLogger) close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
}
