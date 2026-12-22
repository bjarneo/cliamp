package httpclient

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestSanitizeURLError(t *testing.T) {
	cause := errors.New("connection refused")
	plain := errors.New("plain error")
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"query", &url.Error{Op: "Get", URL: "https://music.example.com/rest/stream?id=1&t=secret", Err: cause}, `Get "https://music.example.com/rest/stream": connection refused`},
		{"password", &url.Error{Op: "Get", URL: "https://user:secret@music.example.com/a.mp3", Err: cause}, `Get "https://user:xxxxx@music.example.com/a.mp3": connection refused`},
		{"invalid URL", &url.Error{Op: "parse", URL: "http://[::1/stream?t=secret", Err: cause}, "connection refused"},
		{"other error", plain, "plain error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeURLError(tt.err)
			if got.Error() != tt.want {
				t.Errorf("SanitizeURLError() = %q, want %q", got, tt.want)
			}
			if strings.Contains(got.Error(), "secret") {
				t.Errorf("SanitizeURLError() = %q holds the login", got)
			}
		})
	}

	err := SanitizeURLError(&url.Error{Op: "Get", URL: "https://music.example.com/?t=secret", Err: context.DeadlineExceeded})
	var ue *url.Error
	if !errors.As(err, &ue) || !ue.Timeout() || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("SanitizeURLError() = %#v, want a *url.Error that reports the timeout", err)
	}
	if SanitizeURLError(nil) != nil {
		t.Error("SanitizeURLError(nil) is not nil")
	}
}
