package pluginmgr

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/pluginservice"
	"github.com/bjarneo/cliamp/internal/plugintrust"
	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/charmbracelet/x/term"
)

// Setup only reads the manifest. Secret values go to the plugin's credential store.
func Setup(ctx context.Context, id string) error {
	if err := validateName(id); err != nil {
		return err
	}
	dir, err := appdir.PluginDir()
	if err != nil {
		return err
	}
	trust, err := plugintrust.Load(dir)
	if err != nil {
		return err
	}
	m, err := setupPlugin(dir, id, trust)
	if err != nil {
		return err
	}
	if len(m.Fields) == 0 {
		return errors.New("plugin declares no setup fields")
	}
	values := map[string]string{}
	for _, field := range m.Fields {
		fmt.Fprintf(output, "%s [%s]: ", printable(field.Label), field.Key)
		var value string
		if f, ok := input.(*os.File); ok && field.Secret && term.IsTerminal(f.Fd()) {
			b, err := term.ReadPassword(f.Fd())
			fmt.Fprintln(output)
			if err != nil {
				return err
			}
			value = string(b)
		} else {
			value, err = readLine()
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("the input ends before the field %s, so no field is saved. Give 1 line for each field", field.Key)
			}
			if err != nil {
				return err
			}
		}
		if value == "" {
			continue
		}
		values[field.Key] = value
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.Save(values)
}

// unavailable ends the error of a host call that the diagnostic host refuses.
const unavailable = "is unavailable in the test host"

// testHost answers the calls that need no user data. It keeps the files and the
// stored values in memory.
func testHost() wasm.Host {
	files, store := map[string]string{}, map[string]json.RawMessage{}
	return func(_ context.Context, method string, params json.RawMessage) (any, error) {
		fmt.Fprintf(output, "host: %s\n", printable(method))
		var a struct {
			Path, Content, Key string
			Value              json.RawMessage
		}
		if strings.HasPrefix(method, "fs.") || strings.HasPrefix(method, "store.") {
			if err := json.Unmarshal(params, &a); err != nil {
				return nil, err
			}
		}
		switch method {
		case "config", "player.get", "track.get", "queue.get":
			return map[string]any{}, nil
		case "queue.list", "vis.list":
			return []string{}, nil
		case "log", "ui.message", "publish", "timer.after", "timer.every", "timer.cancel":
		case "fs.exists":
			_, ok := files[a.Path]
			return ok, nil
		case "fs.read":
			text, ok := files[a.Path]
			if !ok {
				return nil, fmt.Errorf("open %s: %w", a.Path, fs.ErrNotExist)
			}
			return text, nil
		case "fs.write":
			files[a.Path] = a.Content
		case "fs.append":
			files[a.Path] += a.Content
		case "fs.remove":
			delete(files, a.Path)
		case "store.get":
			return store[a.Key], nil
		case "store.set":
			store[a.Key] = a.Value
		case "store.delete":
			delete(store, a.Key)
		case "store.clear":
			clear(store)
		case "store.keys":
			return append([]string{}, slices.Sorted(maps.Keys(store))...), nil
		default:
			return nil, fmt.Errorf("%s %s", method, unavailable)
		}
		return true, nil
	}
}

// Test instantiates the guest with a diagnostic host and no access to user data.
// It skips a callback that returns the error of a refused host call.
func Test(ctx context.Context, path string) error {
	data, err := pluginservice.ReadRegular(path, wasm.MaxFile)
	if err != nil {
		return err
	}
	i, err := wasm.Compile(data, nil, stem(path))
	if err != nil {
		return err
	}
	defer i.Close()
	if err := i.Start(ctx, testHost()); err != nil {
		return err
	}
	invoke := func(method string, arg any) error {
		start := time.Now()
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		result, err := i.Invoke(ctx, method, arg)
		if err != nil && strings.Contains(err.Error(), unavailable) {
			fmt.Fprintf(output, "%s: skipped: %s\n", method, printable(err.Error()))
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", method, err)
		}
		fmt.Fprintf(output, "%s: %s in %s\n", method, printable(string(result)), time.Since(start))
		return nil
	}
	if slices.Contains(i.Events, "app.start") {
		if err := invoke("app.start", struct{}{}); err != nil {
			return err
		}
	}
	for _, cmd := range []string{"ping", "test"} {
		if slices.Contains(i.Commands, cmd) {
			if err := invoke("command."+cmd, []string{}); err != nil {
				return err
			}
		}
	}
	if i.Visualizer {
		input := make([]byte, 16+4*max(10, i.Bands))
		binary.LittleEndian.PutUint32(input, 10)
		binary.LittleEndian.PutUint32(input[4:], 80)
		if err := invoke("vis.init", map[string]int{"rows": 10, "cols": 80}); err != nil {
			return err
		}
		start := time.Now()
		frameCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		buf, err := i.Render(frameCtx, input)
		if err != nil {
			return err
		}
		if len(buf) > 0 && buf[0] == 255 && len(buf) != 1+10*80*6 {
			return errors.New("invalid cell count")
		}
		fmt.Fprintf(output, "vis.render: %d bytes in %s\n", len(buf), time.Since(start))
		if err := invoke("vis.destroy", nil); err != nil {
			return err
		}
	}
	if slices.Contains(i.Events, "app.quit") {
		if err := invoke("app.quit", struct{}{}); err != nil {
			return err
		}
	}
	fmt.Fprintf(output, "%s: initialized ABI %d\n", i.ID, i.ABI)
	return nil
}

func projectRevision(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir && (d.Name() == "target" || strings.HasPrefix(d.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		switch filepath.Ext(path) {
		case ".rs", ".go", ".toml", ".mod", ".json":
		default:
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s:%d:%d\n", path, info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return string(h.Sum(nil)), err
}

func Develop(ctx context.Context, dir string) error {
	if dir == "" {
		dir = "."
	}
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	var previous string
	for {
		rev, err := projectRevision(dir)
		if err != nil {
			return err
		}
		if rev != previous {
			previous = rev
			path, err := Build(ctx, dir)
			if err == nil {
				err = Test(ctx, path)
			}
			if err != nil {
				fmt.Fprintln(output, err)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
