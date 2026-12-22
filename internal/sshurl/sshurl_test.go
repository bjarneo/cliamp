package sshurl

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantHost string
		wantPort string
		wantPath string
		wantErr  bool
	}{
		{
			name:     "basic",
			input:    "ssh://myhost/path/to/music",
			wantHost: "myhost",
			wantPort: "",
			wantPath: "/path/to/music",
		},
		{
			name:     "with user",
			input:    "ssh://user@myhost/path/to/music",
			wantHost: "user@myhost",
			wantPort: "",
			wantPath: "/path/to/music",
		},
		{
			name:     "with port",
			input:    "ssh://myhost:2222/path/to/music",
			wantHost: "myhost",
			wantPort: "2222",
			wantPath: "/path/to/music",
		},
		{
			name:     "with user and port",
			input:    "ssh://user@myhost:2222/path/to/music",
			wantHost: "user@myhost",
			wantPort: "2222",
			wantPath: "/path/to/music",
		},
		{
			name:     "ipv6 host",
			input:    "ssh://[::1]:2222/path/to/music",
			wantHost: "::1",
			wantPort: "2222",
			wantPath: "/path/to/music",
		},
		{
			name:     "encoded path",
			input:    "ssh://myhost/my%20music/50%25%20%231.mp3",
			wantHost: "myhost",
			wantPath: "/my music/50% #1.mp3",
		},
		{
			name:     "path that is not encoded",
			input:    "ssh://myhost/my music/Who? #1.mp3",
			wantHost: "myhost",
			wantPath: "/my music/Who? #1.mp3",
		},
		{
			name:    "empty host",
			input:   "ssh:///path/to/music",
			wantErr: true,
		},
		{
			name:    "empty host with user",
			input:   "ssh://user@/path/to/music",
			wantErr: true,
		},
		{
			name:    "empty username",
			input:   "ssh://@myhost/path/to/music",
			wantErr: true,
		},
		{
			name:    "wrong scheme",
			input:   "http://myhost/path",
			wantErr: true,
		},
		{
			name:    "missing path",
			input:   "ssh://myhost",
			wantErr: true,
		},
		{
			name:    "host with ssh option injection is rejected",
			input:   "ssh://-oProxyCommand=command/path/to/music",
			wantErr: true,
		},
		{
			name:    "leading dash hostname after user is rejected",
			input:   "ssh://user@-myhost/path/to/music",
			wantErr: true,
		},
		{
			name:    "leading dash username is rejected",
			input:   "ssh://-user@myhost/path/to/music",
			wantErr: true,
		},
		{
			name:    "host containing equals is rejected",
			input:   "ssh://ho=st/path/to/music",
			wantErr: true,
		},
		{
			name:    "username with shell metachar is rejected",
			input:   "ssh://user%3Bid@myhost/path/to/music",
			wantErr: true,
		},
		{
			name:    "username with whitespace is rejected",
			input:   "ssh://a%20b@myhost/path/to/music",
			wantErr: true,
		},
		{
			name:    "username with control char is rejected",
			input:   "ssh://a%0Ab@myhost/path/to/music",
			wantErr: true,
		},
		{
			name:    "hostname with shell metachar is rejected",
			input:   "ssh://my$host/path/to/music",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := Parse(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if parsed.Host != tt.wantHost {
				t.Errorf("Host = %q, want %q", parsed.Host, tt.wantHost)
			}
			if parsed.Port != tt.wantPort {
				t.Errorf("Port = %q, want %q", parsed.Port, tt.wantPort)
			}
			if parsed.Path != tt.wantPath {
				t.Errorf("Path = %q, want %q", parsed.Path, tt.wantPath)
			}
		})
	}
}

func TestSSHArgs(t *testing.T) {
	tests := []struct {
		name   string
		parsed Parsed
		want   []string
	}{
		{
			name:   "no port",
			parsed: Parsed{Host: "myhost", Port: "", Path: "/music"},
			want:   []string{"-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=5", "--", "myhost"},
		},
		{
			name:   "with port",
			parsed: Parsed{Host: "user@myhost", Port: "2222", Path: "/music"},
			want:   []string{"-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=5", "-p", "2222", "--", "user@myhost"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.parsed.SSHArgs()
			if len(got) != len(tt.want) {
				t.Fatalf("SSHArgs() = %v (len %d), want %v (len %d)", got, len(got), tt.want, len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("SSHArgs()[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestLastMessage(t *testing.T) {
	tests := []struct{ name, stderr, want string }{
		{"nothing", "", ""},
		{"one line", "cat: /a.mp3: No such file or directory\n", "cat: /a.mp3: No such file or directory"},
		{"warnings first", "@@@ WARNING @@@\r\n\r\nHost key verification failed.\r\n", "Host key verification failed."},
		{"escape codes", "\x1b[31mPermission denied\x1b[0m (publickey).\n", "Permission denied (publickey)."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LastMessage(tt.stderr); got != tt.want {
				t.Errorf("LastMessage(%q) = %q, want %q", tt.stderr, got, tt.want)
			}
		})
	}
}

func TestWithoutPassword(t *testing.T) {
	tests := []struct{ url, want string }{
		{"ssh://me:secret@nas:2222/music/Who? #1.mp3", "ssh://me@nas:2222/music/Who? #1.mp3"},
		{"ssh://me:se:cr@et@[::1]/a.mp3", "ssh://me@[::1]/a.mp3"},
		{"http://me:secret@radio.example", "http://me@radio.example"},
		{"http://:secret@radio.example/live", "http://@radio.example/live"},
		{"ssh://me@nas/a.mp3", "ssh://me@nas/a.mp3"},
		{"ssh://nas:2222/music/a:b@c.mp3", "ssh://nas:2222/music/a:b@c.mp3"},
		{"https://radio.example:8000?mail=a:b@c.example", "https://radio.example:8000?mail=a:b@c.example"},
		{"ytsearch1:a:b@c", "ytsearch1:a:b@c"},
		{"/music/a:b@c.mp3", "/music/a:b@c.mp3"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := WithoutPassword(tt.url); got != tt.want {
			t.Errorf("WithoutPassword(%q) = %q, want %q", tt.url, got, tt.want)
		}
	}
}

// The error goes to the screen and to cliamp.log, so it must not hold the
// password.
func TestParseErrorHidesThePassword(t *testing.T) {
	for _, raw := range []string{
		"ssh://me:secret@-nas/a.mp3",
		"ssh://-me:secret@nas/a.mp3",
		"ssh://me:secret@nas",
		"ssh://me:secret@/a.mp3",
		"ssh://me:secret@nas:port/a.mp3",
	} {
		_, err := Parse(raw)
		if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "me@") {
			t.Errorf("Parse(%q) error = %v, want the address without the password", raw, err)
		}
	}
}
