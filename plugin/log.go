package plugin

import (
	"fmt"
	"os"

	"sync"
	"time"
)

// pluginLogName is the plugin log file in the config dir.
const pluginLogName = "plugins.log"

// pluginLogger writes plugin log messages to ~/.config/cliamp/plugins.log.
type pluginLogger struct {
	mu     sync.Mutex
	path   string
	f      *os.File
	closed bool
}

func newPluginLogger(path string) *pluginLogger {
	return &pluginLogger{path: path}
}

func (l *pluginLogger) log(plugin, level, format string, args ...any) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}

	if l.f == nil {
		if l.path == "" {
			return
		}
		f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		l.f = f
	}

	msg := fmt.Sprintf(format, args...)
	ts := time.Now().Format("2006-01-02 15:04:05")
	fmt.Fprintf(l.f, "%s [%s] %s: %s\n", ts, plugin, level, msg)
}

func (l *pluginLogger) close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}
