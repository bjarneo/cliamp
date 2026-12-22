package plugin

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bjarneo/cliamp/internal/wasm"
	"github.com/bjarneo/cliamp/internal/wasmtest"
)

func TestProviderFirstUseChecksOriginalApproval(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLIAMP_CONFIG_DIR", dir)
	dir = filepath.Join(dir, "plugins")
	md := wasm.Manifest{ID: "ondemand", Provider: &wasm.Provider{}, Permissions: []string{"provider"}, Commands: []string{"ping"}}
	wasmtest.Install(t, dir, md)
	m, err := New(nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if len(m.Providers()) != 1 || m.plugins[0].instance != nil {
		t.Fatal("discovery should register the provider without starting it")
	}
	if err := os.WriteFile(filepath.Join(dir, "ondemand.wasm"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.EmitCommand(t.Context(), md.ID, "ping", nil); err == nil || !strings.Contains(err.Error(), "changed since approval") {
		t.Fatalf("changed file at first use: %v", err)
	}
}

// The callback server closes after the sign-in. The browser gets the complete
// page first. A lost page is rare, so the test signs in many times.
func TestAuthorizationSendsPage(t *testing.T) {
	params := json.RawMessage(`{"url":"https://example.org/authorize"}`)
	for range 500 {
		page := make(chan string, 1)
		_, err := authorize(t.Context(), params, func(target string) error {
			u, err := url.Parse(target)
			if err != nil {
				return err
			}
			q := u.Query()
			go func() {
				resp, err := http.Get(q.Get("redirect_uri") + "?code=test&state=" + q.Get("state"))
				if err != nil {
					page <- err.Error()
					return
				}
				defer resp.Body.Close()
				body, err := io.ReadAll(resp.Body)
				if err != nil {
					page <- err.Error()
					return
				}
				page <- string(body)
			}()
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := <-page; got != "Return to cliamp.\n" {
			t.Fatalf("page after the sign-in = %q", got)
		}
	}
}

func TestAuthorizationRedirect(t *testing.T) {
	params := json.RawMessage(`{"url":"https://example.org/authorize?scope=music"}`)
	var redirect string
	got, err := authorize(t.Context(), params, func(target string) error {
		u, err := url.Parse(target)
		if err != nil {
			return err
		}
		q := u.Query()
		redirect = q.Get("redirect_uri")
		if q.Get("scope") != "music" || q.Get("state") == "" || !strings.HasPrefix(redirect, "http://127.0.0.1:") {
			t.Fatal("missing redirect or state")
		}
		for _, tc := range []struct {
			state string
			want  int
		}{{"other", 404}, {q.Get("state"), 200}} {
			resp, err := http.Get(redirect + "?code=test&state=" + tc.state)
			if err != nil {
				return err
			}
			resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("callback status %d", resp.StatusCode)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	v := got.(url.Values)
	if v.Get("code") != "test" || v.Get("redirect_uri") != redirect {
		t.Fatal("wrong authorization result")
	}
}
