// Command e2eplug is the test plugin of the e2e suite. The ping command
// returns its arguments. The toggle command pauses or resumes playback.
package main

import (
	"encoding/json"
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
		}
		return nil, nil
	}
}
