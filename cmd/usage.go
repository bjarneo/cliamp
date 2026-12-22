package cmd

import "fmt"

// UsageError is the error for an argument or an option value that a command
// does not take. The CLI gives it the exit code of a usage error.
type UsageError struct {
	msg string
}

func (e *UsageError) Error() string { return e.msg }

func usageErrorf(format string, args ...any) error {
	return &UsageError{msg: fmt.Sprintf(format, args...)}
}
