// Command e2eplug is the test plugin of the e2e suite. The ping command
// returns its arguments. The toggle command pauses or resumes playback. The
// call command calls a host method, such as ipc.player.volume or
// ipc.connect, with params as JSON and returns the result as JSON.
package main

import (
	"encoding/json"
	"errors"
	"strings"

	cliamp "github.com/bjarneo/cliamp/sdk/go"
)

func main() {}

func init() {
	cliamp.Handle = func(method string, params json.RawMessage) (any, error) {
		switch method {
		case "command.ping":
			var args []string
			if err := json.Unmarshal(params, &args); err != nil {
				return nil, err
			}
			return "pong " + strings.Join(args, " "), nil
		case "command.toggle":
			return "toggled", cliamp.Call("player.play_pause", nil, nil)
		case "command.call":
			var args []string
			if err := json.Unmarshal(params, &args); err != nil {
				return nil, err
			}
			if len(args) != 2 {
				return nil, errors.New("usage: call <method> <params as JSON>")
			}
			var result json.RawMessage
			if err := cliamp.Call(args[0], json.RawMessage(args[1]), &result); err != nil {
				return nil, err
			}
			return string(result), nil
		}
		return nil, nil
	}
}
