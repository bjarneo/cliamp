package wasm

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

type Host func(context.Context, string, json.RawMessage) (any, error)

// Instance has a single caller. The caller owns the event queue and deadlines.
type Instance struct {
	Manifest
	runtime  wazero.Runtime
	compiled wazero.CompiledModule
	module   api.Module
	host     Host
	ctx      context.Context // of the running call
	reply    []byte
	waited   time.Duration
	music    musicState
}

func Inspect(data []byte, id string) (Manifest, error) {
	i, err := compile(data, wazero.NewRuntimeConfigInterpreter(), id)
	if err != nil {
		return Manifest{}, err
	}
	defer i.Close()
	return i.Manifest, nil
}

// Compile only links host definitions. Start runs after approval and registration checks.
func Compile(data []byte, cache wazero.CompilationCache, id string) (*Instance, error) {
	config := wazero.NewRuntimeConfig()
	if cache != nil {
		config = config.WithCompilationCache(cache)
	}
	return compile(data, config, id)
}

// compileWorkers returns how many goroutines compile a module. One core stays
// free for the audio. More than 4 goroutines save little time and need more
// memory.
func compileWorkers() int { return min(4, max(1, runtime.GOMAXPROCS(0)-1)) }

func compile(data []byte, config wazero.RuntimeConfig, id string) (*Instance, error) {
	if len(data) > MaxFile {
		return nil, errors.New("plugin exceeds 64 MiB")
	}
	ctx := context.Background()
	pages := uint32(1024)
	if len(data) > 8<<20 {
		pages = 4096
	}
	r := wazero.NewRuntimeWithConfig(ctx, config.WithMemoryLimitPages(pages).WithCloseOnContextDone(true))
	i := &Instance{runtime: r}
	ok := false
	defer func() {
		if !ok {
			i.Close()
		}
	}()
	sections, _ := cliampSections(data) // the compiler reports a broken module
	c, err := r.CompileModule(experimental.WithCompilationWorkers(ctx, compileWorkers()), withoutSections(data, sections))
	if err != nil {
		return nil, fmt.Errorf("compile wasm: %w", err)
	}
	i.compiled = c
	i.Manifest, err = readManifest(c, sections, id)
	if err != nil {
		return nil, err
	}
	if len(data) > 8<<20 && i.Provider == nil {
		return nil, errors.New("non-provider plugin exceeds 8 MiB")
	}
	if i.Music {
		ok = true
		return i, nil
	}
	if _, err = wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		return nil, err
	}
	_, err = r.NewHostModuleBuilder("cliamp").NewFunctionBuilder().WithFunc(i.call).Export("call").NewFunctionBuilder().WithFunc(i.read).Export("read").Instantiate(ctx)
	if err != nil {
		return nil, err
	}
	for _, fn := range c.ImportedFunctions() {
		mod, name, _ := fn.Import()
		source := r.Module(mod)
		if source == nil {
			return nil, fmt.Errorf("unknown import module %q", mod)
		}
		def := source.ExportedFunctionDefinitions()[name]
		if def == nil || !slices.Equal(def.ParamTypes(), fn.ParamTypes()) || !slices.Equal(def.ResultTypes(), fn.ResultTypes()) {
			return nil, fmt.Errorf("unsupported import %q.%q", mod, name)
		}
	}
	ok = true
	return i, nil
}

func (i *Instance) Start(ctx context.Context, host Host) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// WASI has no preopened directories, environment, arguments or terminal.
	cfg := wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize").WithRandSource(rand.Reader).WithSysNanotime().WithSysWalltime().WithNanosleep(i.sleep)
	i.host = nil
	i.ctx = ctx
	i.waited = 0
	if i.Music {
		cfg = cfg.WithStartFunctions()
	}
	mod, err := i.runtime.InstantiateModule(ctx, i.compiled, cfg)
	if err != nil {
		return fmt.Errorf("initialize plugin: %w", err)
	}
	i.module = mod
	if i.Music {
		return i.startMusic(ctx)
	}
	i.host = host
	return nil
}

func (i *Instance) Close() { i.runtime.Close(context.Background()) }

func (i *Instance) Closed() bool { return i.module == nil || i.module.IsClosed() }

// Waited returns how long the last call of the guest waited for the host. The
// guest computed in the rest of the time.
func (i *Instance) Waited() time.Duration { return i.waited }

type request struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type response struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// call and read split execution from the result copy. A guest can allocate the
// exact buffer after a call without repeating a non-idempotent operation.
func (i *Instance) call(ctx context.Context, mod api.Module, ptr, size uint32) uint32 {
	i.reply = nil
	if size > MaxMessage || ctx.Err() != nil {
		return 0
	}
	buf, ok := mod.Memory().Read(ptr, size)
	if !ok {
		return 0
	}
	var req request
	err := json.Unmarshal(buf, &req)
	if err == nil && i.host == nil {
		err = errors.New("host unavailable during initialization")
	}
	if err == nil {
		if len(req.Params) == 0 {
			req.Params = json.RawMessage(`{}`)
		}
		var value any
		start := time.Now()
		value, err = i.host(ctx, req.Method, req.Params)
		i.waited += time.Since(start)
		if err == nil {
			i.reply, err = json.Marshal(map[string]any{"result": value})
		}
	}
	if err != nil {
		i.reply, _ = json.Marshal(response{Error: err.Error()})
	}
	if len(i.reply) > MaxMessage {
		i.reply = []byte(`{"error":"host response too large"}`)
	}
	return uint32(len(i.reply))
}

// sleep pauses a guest that waits for a timer, such as time.Sleep in Go. Without
// it, wazero returns at once, and the Go scheduler asks again until the time is
// over. The end of the call ends the wait.
func (i *Instance) sleep(ns int64) {
	if ns == math.MaxInt64 {
		return // the guest polls files without a timer, and they are ready
	}
	start := time.Now()
	timer := time.NewTimer(time.Duration(ns))
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-i.ctx.Done():
	}
	i.waited += time.Since(start)
}

func (i *Instance) read(_ context.Context, mod api.Module, ptr, size uint32) uint32 {
	if int(size) != len(i.reply) || !mod.Memory().Write(ptr, i.reply) {
		return 0
	}
	i.reply = nil
	return size
}

func (i *Instance) Invoke(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if i.Music {
		return json.RawMessage("null"), nil
	}
	data, err := json.Marshal(map[string]any{"method": method, "params": params})
	if err != nil {
		return nil, err
	}
	out, err := i.exchange(ctx, "cliamp_handle", data)
	if err != nil {
		return nil, err
	}
	var reply response
	if err = json.Unmarshal(out, &reply); err != nil {
		return nil, fmt.Errorf("decode %s response: %w", method, err)
	}
	if reply.Error != "" {
		return nil, errors.New(reply.Error)
	}
	if reply.Result == nil {
		return nil, errors.New("plugin returned no result")
	}
	return reply.Result, nil
}

func (i *Instance) Render(ctx context.Context, data []byte) ([]byte, error) {
	if i.Music {
		return i.RenderMusic(ctx, data, MusicInput{})
	}
	return i.exchange(ctx, "cliamp_render", data)
}

// run calls an export of the guest. A trap, such as a panic of a Rust plugin,
// can leave locks and half of a change in the memory of the guest. Close the
// instance then, so the next Start gives it a new memory.
func (i *Instance) run(ctx context.Context, name string, params ...uint64) ([]uint64, error) {
	i.ctx = ctx
	out, err := i.module.ExportedFunction(name).Call(ctx, params...)
	if err != nil {
		_ = i.module.Close(context.Background())
	}
	return out, err
}

func (i *Instance) exchange(ctx context.Context, name string, data []byte) ([]byte, error) {
	defer func() { i.reply = nil }()
	i.waited = 0
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if i.module == nil || i.module.IsClosed() {
		return nil, errors.New("plugin is closed")
	}
	if len(data) > MaxMessage {
		return nil, errors.New("request too large")
	}
	if i.module.ExportedFunction(name) == nil {
		return nil, fmt.Errorf("missing %s", name)
	}
	size := uint64(len(data))
	ptr, err := i.run(ctx, "cliamp_alloc", size)
	if err != nil {
		return nil, fmt.Errorf("allocate input: %w", err)
	}
	if !i.module.Memory().Write(uint32(ptr[0]), data) {
		return nil, errors.New("invalid plugin input pointer")
	}
	res, err := i.run(ctx, name, size)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	p, n := uint32(res[0]>>32), uint32(res[0])
	buf, ok := i.module.Memory().Read(p, n)
	if !ok || n > MaxMessage {
		return nil, errors.New("invalid plugin output range")
	}
	return bytes.Clone(buf), nil
}
