//go:build linux

package e2e

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestUpgrade runs cliamp upgrade against a stand-in for GitHub. A release
// file that does not start must not replace the installed binary.
func TestUpgrade(t *testing.T) {
	const tag = "v9.9.9"
	asset := "cliamp-linux-" + runtime.GOARCH
	installed, err := os.ReadFile(cliampBin)
	if err != nil {
		t.Fatal(err)
	}
	var file []byte
	e := newEnv(t, standInForHTTPS(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Host + r.URL.Path {
		case "api.github.com/repos/bjarneo/cliamp/releases/latest":
			fmt.Fprintf(w, `{"tag_name":%q}`, tag)
		case "api.github.com/repos/bjarneo/cliamp/commits": // for a cliamp of go build
			fmt.Fprintf(w, `[{"commit":{"committer":{"date":%q}}}]`, time.Now().Add(time.Hour).Format(time.RFC3339))
		case "github.com/bjarneo/cliamp/releases/download/" + tag + "/checksums.txt":
			fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(file), asset)
		case "github.com/bjarneo/cliamp/releases/download/" + tag + "/" + asset:
			w.Write(file)
		default:
			http.NotFound(w, r)
		}
	}, "api.github.com", "github.com")...)
	bin := filepath.Join(e.root, "bin", "cliamp")
	if err := os.Mkdir(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, installed, 0o755); err != nil {
		t.Fatal(err)
	}

	e.writeConfig("[qobuz]\n") // cliamp 2 used this section
	for _, tc := range []struct {
		name    string
		file    []byte
		code    int
		want    string
		replace bool
	}{
		{"missing library", []byte("#!/bin/sh\necho 'version GLIBC_2.99 not found' >&2\nexit 1\n"), 1, "exit status 1\nversion GLIBC_2.99 not found\n", false},
		{"other processor", []byte("\x7fELF of another processor"), 1, "exec format error\n", false},
		// An ELF file runs with more bytes at its end.
		{"release that starts", append(slices.Clone(installed), "newer"...), 0, "Upgraded to " + tag + "\ncliamp 3 does not use these parts of your cliamp 2 setup:\n  Sections in config.toml: [qobuz]\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file = tc.file
			cmd := exec.Command(bin, "upgrade")
			cmd.Env = e.vars
			out, err := cmd.CombinedOutput()
			if code := cmd.ProcessState.ExitCode(); code != tc.code || !strings.Contains(string(out), tc.want) {
				t.Errorf("cliamp upgrade = %v, exit %d, want exit %d and %q in:\n%s", err, code, tc.code, tc.want, out)
			}
			want := installed
			if tc.replace {
				want = file
			}
			if got, err := os.ReadFile(bin); err != nil || !bytes.Equal(got, want) {
				t.Errorf("the installed binary has %d bytes, %v, want %d bytes", len(got), err, len(want))
			}
			if files, err := os.ReadDir(filepath.Dir(bin)); err != nil || len(files) != 1 {
				t.Errorf("files = %v, %v, want only the binary", files, err)
			}
			cmd = exec.Command(bin, "--version")
			cmd.Env = e.vars
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("the installed binary does not start: %v\n%s", err, out)
			}
		})
	}
}

// standInForHTTPS returns the variables that send the HTTPS requests of cliamp
// for hosts to handler. They name a proxy, and a certificate that only this
// test trusts.
func standInForHTTPS(t *testing.T, handler http.HandlerFunc, hosts ...string) []string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     hosts,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	roots := filepath.Join(t.TempDir(), "roots.pem")
	if err := os.WriteFile(roots, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}

	site := httptest.NewUnstartedServer(handler)
	site.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	site.StartTLS()
	t.Cleanup(site.Close)
	// The proxy connects each CONNECT request to the site.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up, err := net.Dial("tcp", site.Listener.Addr().String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer up.Close()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
		go func() {
			io.Copy(up, conn)
			up.Close()
		}()
		io.Copy(conn, up)
	}))
	t.Cleanup(proxy.Close)
	return []string{"SSL_CERT_FILE=" + roots, "HTTPS_PROXY=" + proxy.URL}
}
