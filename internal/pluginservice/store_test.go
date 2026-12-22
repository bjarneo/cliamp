package pluginservice

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func storeHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLIAMP_CONFIG_DIR", filepath.Join(home, "config"))
}

func TestStoreSetGetRoundTrip(t *testing.T) {
	storeHome(t)
	for _, prefix := range []string{"store.", "credentials."} {
		t.Run(prefix, func(t *testing.T) {
			s := testService(t, "test", nil, nil)
			values := args{
				"str": "hello", "flag": true, "num": json.Number("42"),
				"object": args{"a": json.Number("9007199254740993"), "b": []any{json.Number("2"), json.Number("3")}},
			}
			for key, value := range values {
				if call(t, s, prefix+"set", args{"key": key, "value": value}) != true {
					t.Fatalf("set failed for %s", key)
				}
			}
			other := testService(t, "other", nil, nil)
			reloaded := testService(t, "test", nil, nil)
			for key, value := range values {
				p := args{"key": key}
				for _, service := range []*Service{s, reloaded} {
					if got := call(t, service, prefix+"get", p); !reflect.DeepEqual(got, value) {
						t.Fatalf("key %s: got %#v, want %#v", key, got, value)
					}
				}
				if got := call(t, other, prefix+"get", p); got != nil {
					t.Fatalf("another plugin read key %s", key)
				}
			}
			if got := call(t, s, prefix+"keys", nil).([]string); !slices.Equal(got, []string{"flag", "num", "object", "str"}) {
				t.Fatalf("keys = %v", got)
			}
			call(t, s, prefix+"delete", args{"key": "flag"})
			if got := call(t, s, prefix+"keys", nil).([]string); !slices.Equal(got, []string{"num", "object", "str"}) {
				t.Fatalf("after delete: %v", got)
			}
			call(t, s, prefix+"clear", nil)
			if got := call(t, s, prefix+"keys", nil).([]string); got == nil || len(got) != 0 {
				t.Fatalf("after clear: %#v", got)
			}
		})
	}
}

func TestStoreRejectsValuesThatJSONCannotHold(t *testing.T) {
	storeHome(t)
	s := testService(t, "test", nil, nil)
	for _, value := range []string{"NaN", "Infinity", "-Infinity", `{"avg":NaN}`} {
		if _, err := s.Call(t.Context(), "store.set", json.RawMessage(`{"key":"bad","value":`+value+`}`)); err == nil {
			t.Errorf("store accepted %s", value)
		}
	}
	call(t, s, "store.set", args{"key": "good", "value": "x"})
	other := testService(t, "test", nil, nil)
	if got := call(t, other, "store.get", args{"key": "good"}); got != "x" {
		t.Fatalf("persisted value = %v", got)
	}
	if got := call(t, other, "store.get", args{"key": "bad"}); got != nil {
		t.Fatalf("bad value = %v", got)
	}
}

func TestStoreSizeCapAndRollback(t *testing.T) {
	storeHome(t)
	s := testService(t, "rollback", nil, nil)
	call(t, s, "store.set", args{"key": "a", "value": "initial"})
	for _, key := range []string{"a", "newkey"} {
		err := callError(t, s, "store.set", args{"key": key, "value": strings.Repeat("x", maxStoreBytes+1)})
		if !strings.Contains(err, "limit") {
			t.Fatal(err)
		}
	}
	if got := call(t, s, "store.get", args{"key": "newkey"}); got != nil {
		t.Fatal("failed insert changed the store")
	}
	if got := call(t, s, "store.get", args{"key": "a"}); got != "initial" {
		t.Fatal("failed update changed the store")
	}
	// A directory in place of the store file makes the final rename fail.
	if err := os.Remove(s.store.path); err != nil {
		t.Fatal(err)
	}
	mustMkdirAll(t, filepath.Join(s.store.path, "keep"))
	for _, op := range []string{"set", "delete", "clear"} {
		callError(t, s, "store."+op, args{"key": "a", "value": "changed"})
		if got := call(t, s, "store.get", args{"key": "a"}); got != "initial" {
			t.Fatalf("after failed %s: got %v", op, got)
		}
	}
}

// `cliamp setup` and a second cliamp write the file of a store while the plugin
// runs. A change of the plugin must keep their values.
func TestStoreKeepsOtherWriters(t *testing.T) {
	storeHome(t)
	setup := func(password string) {
		if err := SetCredentialFields("test", map[string]string{"password": password}); err != nil {
			t.Fatal(err)
		}
	}
	setup("old")
	s := testService(t, "test", nil, nil)
	call(t, s, "credentials.set", args{"key": "token", "value": "token-1"})
	call(t, s, "credentials.set", args{"key": "code", "value": "used"})
	for i, change := range []struct {
		op   string
		p    args
		want args
	}{
		{"set", args{"key": "token", "value": "token-2"}, args{"token": "token-2", "code": "used"}},
		{"delete", args{"key": "code"}, args{"token": "token-2", "code": nil}},
	} {
		password := fmt.Sprintf("new-%d", i)
		setup(password)
		call(t, s, "credentials."+change.op, change.p)
		change.want["password"] = password
		for key, want := range change.want {
			for name, service := range map[string]*Service{"plugin": s, "next start": testService(t, "test", nil, nil)} {
				if got := call(t, service, "credentials.get", args{"key": key}); got != want {
					t.Errorf("after %s: %s has %s = %v, want %v", change.op, name, key, got, want)
				}
			}
		}
	}
	if !loadWriteRules().allows(filepath.Join(filepath.Dir(s.credentials.path), "notes.txt")) {
		t.Fatal("the config directory is not writable")
	}
	entries, err := os.ReadDir(filepath.Dir(s.credentials.path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if path := filepath.Join(filepath.Dir(s.credentials.path), e.Name()); loadWriteRules().allows(path) {
			t.Errorf("a plugin can write %s", e.Name())
		}
	}
}

// 2 processes can add a value at the same time.
func TestStoreConcurrentWriters(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no file lock")
	}
	storeHome(t)
	var wg sync.WaitGroup
	for i := range 8 {
		s := testService(t, "test", nil, nil)
		wg.Go(func() {
			for j := range 8 {
				params, _ := json.Marshal(args{"key": fmt.Sprint(i, "-", j), "value": true})
				if _, err := s.Call(t.Context(), "store.set", params); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if keys := call(t, testService(t, "test", nil, nil), "store.keys", nil).([]string); len(keys) != 64 {
		t.Fatalf("%d of 64 values left", len(keys))
	}
}

func TestCredentialScope(t *testing.T) {
	storeHome(t)
	s := testService(t, "test", nil, nil)
	p := args{"key": "example", "value": "sample"}
	call(t, s, "credentials.set", p)
	if got := call(t, s, "store.get", p); got != nil {
		t.Fatalf("store exposes a credential: %v", got)
	}
	path := s.credentials.path
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("credential file mode = %v", info.Mode())
	}
	other := testService(t, "Test", nil, nil)
	if got := call(t, other, "credentials.get", p); got != nil {
		t.Fatal("credential scope ignores case")
	}
	paths := []string{path}
	for name, link := range map[string]func(string, string) error{"link": os.Link, "symlink": os.Symlink} {
		alias := filepath.Join(t.TempDir(), name)
		if link(path, alias) == nil {
			paths = append(paths, alias)
		}
	}
	for _, name := range paths {
		for _, method := range []string{"fs.read", "fs.write", "fs.append", "fs.remove"} {
			callError(t, other, method, args{"path": name, "content": "changed"})
		}
	}
	for _, id := range []string{"", ".", "..", "../test", `..\test`, "/tmp/test", "test:other"} {
		invalid := testService(t, id, nil, nil)
		callError(t, invalid, "store.set", p)
		callError(t, invalid, "credentials.set", p)
	}
}
