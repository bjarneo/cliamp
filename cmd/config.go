package cmd

import (
	"fmt"
	"os"

	"github.com/bjarneo/cliamp/config"
)

// LoadConfig loads config.toml for a command. It names a line that cliamp does
// not use on stderr, so the output of the command stays clean.
func LoadConfig() (config.Config, error) {
	cfg, err := config.Load()
	if notice := cfg.IgnoredNotice(); notice != "" {
		fmt.Fprintf(os.Stderr, "warning: %s\n", notice)
	}
	return cfg, err
}
