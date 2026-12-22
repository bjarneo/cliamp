// Package sshurl parses ssh:// URLs into components for use with the ssh binary.
package sshurl

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"unicode"

	"github.com/bjarneo/cliamp/internal/termtext"
)

// Parsed holds the components of an ssh:// URL.
type Parsed struct {
	Host string // hostname or user@hostname
	Port string // port number, or "" for default
	Path string // absolute remote path (starts with /)
}

// SSHArgs returns the ssh command arguments for connecting to this host.
// If a port is specified, -p is included.
func (p Parsed) SSHArgs() []string {
	args := []string{"-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=5"}
	if p.Port != "" {
		args = append(args, "-p", p.Port)
	}
	args = append(args, "--", p.Host)
	return args
}

// An ssh:// URL has no query and no fragment, so a bare ? or # is part of the
// file name.
var nameMarks = strings.NewReplacer("?", "%3F", "#", "%23")

// Parse parses an ssh:// URL into host, port, and path components.
// Accepts formats like ssh://host/path, ssh://user@host/path, ssh://host:2222/path.
func Parse(raw string) (Parsed, error) {
	u, err := url.Parse(nameMarks.Replace(raw))
	raw = WithoutPassword(raw) // for the errors
	if err != nil {
		// The error of url.Parse repeats the URL.
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return Parsed{}, fmt.Errorf("invalid ssh URL %q: %w", raw, err)
	}
	if u.Scheme != "ssh" {
		return Parsed{}, fmt.Errorf("expected ssh:// scheme, got %q", u.Scheme)
	}
	if u.Path == "" {
		return Parsed{}, fmt.Errorf("ssh URL missing path: %s", raw)
	}

	hostname := u.Hostname()
	if hostname == "" {
		return Parsed{}, fmt.Errorf("invalid ssh URL %q: missing host", raw)
	}
	if !validSSHComponent(hostname) {
		return Parsed{}, fmt.Errorf("invalid ssh URL %q: host %q contains disallowed characters", raw, hostname)
	}

	host := hostname
	if u.User != nil {
		username := u.User.Username()
		if username == "" || !validSSHComponent(username) {
			return Parsed{}, fmt.Errorf("invalid ssh URL %q: username %q contains disallowed characters", raw, username)
		}
		host = username + "@" + hostname
	}

	port := u.Port()
	// net/url splits host:port correctly; verify with SplitHostPort for edge cases.
	if port == "" && u.Host != host {
		if _, p, err := net.SplitHostPort(u.Host); err == nil {
			port = p
		}
	}

	return Parsed{
		Host: host,
		Port: port,
		Path: u.Path,
	}, nil
}

// WithoutPassword returns rawURL without the password of its user. It accepts
// each scheme and leaves the rest of the text as it is, so an error or a log
// line can name the address.
func WithoutPassword(rawURL string) string {
	scheme, rest, ok := strings.Cut(rawURL, "://")
	if !ok {
		return rawURL
	}
	address := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		address = rest[:end]
	}
	at := strings.LastIndexByte(address, '@')
	if at < 0 {
		return rawURL
	}
	user, _, ok := strings.Cut(address[:at], ":")
	if !ok {
		return rawURL
	}
	return scheme + "://" + user + rest[at:]
}

// LastMessage returns the last line that ssh or its remote command wrote to
// stderr. This line gives the reason of a failure, and the lines before it are
// warnings and banners.
func LastMessage(stderr string) string {
	stderr = strings.TrimSpace(stderr)
	return termtext.Clean(stderr[strings.LastIndexByte(stderr, '\n')+1:])
}

// validSSHComponent rejects leading dashes, whitespace, control characters,
// equals signs, and shell metacharacters in SSH usernames and hostnames.
func validSSHComponent(s string) bool {
	if s == "" || strings.HasPrefix(s, "-") {
		return false
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
		switch r {
		case '=', '/', '@', '\\', ';', '&', '|', '`', '$', '(', ')', '<', '>', '\'', '"', '!', '*', '?', '[', ']', '{', '}', '~', '#', '%':
			return false
		}
	}
	return true
}
