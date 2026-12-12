package pluginmgr

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bjarneo/cliamp/config"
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
	data, err := pluginservice.ReadRegular(filepath.Join(dir, id+".wasm"), wasm.MaxFile)
	if err != nil {
		return err
	}
	if err = plugintrust.VerifyBytes(trust, id, data); err != nil {
		return err
	}
	m, err := wasm.Inspect(data, id)
	if err != nil {
		return err
	}
	if m.ID != id || !slices.Equal(trust.Permissions[id], m.Permissions) {
		return errors.New("plugin approval does not match")
	}
	if len(m.Fields) == 0 {
		return errors.New("plugin declares no setup fields")
	}
	reader := bufio.NewReader(input)
	var kv []config.KeyValue
	secrets := map[string]string{}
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
			line, err := reader.ReadString('\n')
			if err != nil {
				return err
			}
			value = strings.TrimRight(line, "\r\n")
		}
		if value == "" {
			continue
		}
		if field.Secret {
			secrets[field.Key] = value
		} else {
			kv = append(kv, config.KeyValue{Key: field.Key, Value: strconv.Quote(value)})
		}
	}
	if len(secrets) > 0 {
		svc := pluginservice.New(id, nil, nil)
		defer svc.Close()
		for key, value := range secrets {
			params, _ := json.Marshal(map[string]string{"key": key, "value": value})
			if _, err := svc.Call(ctx, "credentials.set", params); err != nil {
				return err
			}
		}
	}
	if len(kv) > 0 {
		return config.SaveSection("plugins."+id, kv, nil)
	}
	return nil
}

// Test instantiates the guest with a diagnostic host and no access to user data.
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
	err = i.Start(ctx, func(_ context.Context, method string, params json.RawMessage) (any, error) {
		fmt.Fprintf(output, "host: %s\n", printable(method))
		switch method {
		case "config", "player.get", "track.get", "queue.get":
			return map[string]any{}, nil
		case "queue.list", "vis.list":
			return []string{}, nil
		case "log", "ui.message", "publish":
			return true, nil
		default:
			return nil, fmt.Errorf("%s is unavailable in the test host", method)
		}
	})
	if err != nil {
		return err
	}
	invoke := func(method string, arg any) error {
		start := time.Now()
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		result, err := i.Invoke(ctx, method, arg)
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
