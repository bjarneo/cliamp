package main

import (
	"encoding/json"
	"fmt"

	cliamp "github.com/bjarneo/cliamp/sdk/go"
)

func main() {}
func init() {
	cliamp.Handle = handle
	cliamp.Render = func(f cliamp.Frame) []byte { return fmt.Appendf(nil, "%dx%d:%.1f", f.Cols, f.Rows, f.Bands[0]) }
}

func handle(method string, params json.RawMessage) (any, error) {
	switch method {
	case "command.run", "spin":
		for {
		}
	case "command.ping":
		return "pong", nil
	case "command.say":
		var args []string
		if err := json.Unmarshal(params, &args); err != nil {
			return nil, err
		}
		return "said " + args[0], nil
	case "trap":
		panic("test trap")
	}
	var value json.RawMessage
	err := cliamp.Call(method, params, &value)
	return value, err
}
