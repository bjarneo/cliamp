// Package cliamp provides the ABI 1 guest functions for Go WASI reactors.
package cliamp

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"unsafe"
)

// Set Handle and optional Render in init. The host serializes callbacks.
var (
	Handle        func(method string, params json.RawMessage) (any, error)
	Render        func(Frame) []byte
	input, output []byte
)

//go:wasmimport cliamp call
func call(ptr *byte, n uint32) uint32

//go:wasmimport cliamp read
func read(ptr *byte, n uint32) uint32

// Call invokes a host service. Pass nil for result to discard the value.
func Call(method string, params, result any) error {
	if params == nil {
		params = struct{}{}
	}
	data, err := json.Marshal(map[string]any{"method": method, "params": params})
	if err != nil {
		return err
	}
	n := call(&data[0], uint32(len(data)))
	if n == 0 || n > 8<<20 {
		return errors.New("invalid host response size")
	}
	buf := make([]byte, n)
	if read(&buf[0], n) != n {
		return errors.New("cannot read host result")
	}
	var reply struct {
		Result json.RawMessage
		Error  string
	}
	if err := json.Unmarshal(buf, &reply); err != nil {
		return err
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(reply.Result, result)
}

//go:wasmexport cliamp_alloc
func alloc(size uint32) uint32 {
	if cap(input) < int(size) {
		input = make([]byte, size)
	}
	input = input[:size]
	return uint32(uintptr(unsafe.Pointer(unsafe.SliceData(input))))
}

func send(data []byte) uint64 {
	output = data
	return uint64(uintptr(unsafe.Pointer(unsafe.SliceData(output))))<<32 | uint64(len(data))
}

//go:wasmexport cliamp_handle
func handle(size uint32) uint64 {
	var req struct {
		Method string
		Params json.RawMessage
	}
	err := json.Unmarshal(input[:size], &req)
	var result any
	if err == nil && Handle != nil {
		result, err = Handle(req.Method, req.Params)
	}
	var data []byte
	if err == nil {
		data, err = json.Marshal(map[string]any{"result": result})
	}
	if err != nil {
		data, _ = json.Marshal(map[string]string{"error": err.Error()})
	}
	return send(data)
}

type Frame struct {
	Rows, Cols int
	Number     uint64
	Bands      []float32
}

// DefaultFG and DefaultBG select the default foreground and background of the
// terminal for a cell. Add one to the code point with |. The host then ignores
// that color byte. A theme with a background sets the default colors.
const (
	DefaultFG uint32 = 1 << 24
	DefaultBG uint32 = 1 << 25
)

//go:wasmexport cliamp_render
func render(size uint32) uint64 {
	if Render == nil || size < 16 {
		return 0
	}
	le := binary.LittleEndian
	f := Frame{Rows: int(le.Uint32(input)), Cols: int(le.Uint32(input[4:])), Number: le.Uint64(input[8:]), Bands: make([]float32, (size-16)/4)}
	for n := range f.Bands {
		f.Bands[n] = math.Float32frombits(le.Uint32(input[16+n*4:]))
	}
	return send(Render(f))
}
