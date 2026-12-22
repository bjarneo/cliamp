package pluginservice

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/bjarneo/cliamp/internal/appdir"
	"github.com/bjarneo/cliamp/internal/fileutil"
)

// maxStoreBytes caps the serialized JSON size of one plugin store.
const maxStoreBytes = 1 << 20 // 1 MiB

// Each plugin has two independent JSON files. Only the host selects the paths.
type pluginStore struct {
	mu   sync.Mutex
	path string
	data map[string]json.RawMessage
}

func validStoreID(id string) bool {
	return filepath.IsLocal(id) && id != "." && !strings.ContainsAny(id, "/\\:\x00")
}

func newPluginStore(id string) *pluginStore {
	s := &pluginStore{}
	if dir, err := appdir.DataDir(); err == nil && validStoreID(id) {
		s.path = filepath.Join(dir, "plugins", id, "store.json")
	}
	return s
}

func newCredentialStore(id string) *pluginStore {
	s := &pluginStore{}
	if dir, err := appdir.Dir(); err == nil && validStoreID(id) {
		// A fixed prefix and digest keep plugin IDs distinct from provider names
		// and from each other on case-insensitive filesystems.
		name := fmt.Sprintf("plugin_%x_credentials.json", sha256.Sum256([]byte(id)))
		s.path = filepath.Join(dir, name)
	}
	return s
}

// SavedFiles returns the credential file and the data file of a plugin. A path
// is empty when the file does not exist.
func SavedFiles(id string) (credentials, data string) {
	existing := func(s *pluginStore) string {
		if _, err := os.Stat(s.path); err != nil {
			return ""
		}
		return s.path
	}
	return existing(newCredentialStore(id)), existing(newPluginStore(id))
}

// CredentialFields reports which settings already have values. The setup
// form never needs the stored strings or the plugin's account data.
func CredentialFields(id string) (map[string]bool, error) {
	s := newCredentialStore(id)
	if err := s.load(); err != nil {
		return nil, err
	}
	fields := make(map[string]bool, len(s.data))
	for key, v := range s.data {
		fields[key] = len(v) > 0 && string(v) != `""` && string(v) != "null"
	}
	return fields, nil
}

// SetCredentialFields replaces all edited fields in one atomic write.
func SetCredentialFields(id string, fields map[string]string) error {
	if len(fields) == 0 {
		return nil
	}
	return newCredentialStore(id).update(func(values map[string]json.RawMessage) {
		for key, v := range fields {
			values[key], _ = json.Marshal(v)
		}
	})
}

func (s *pluginStore) load() (err error) {
	if s.data == nil {
		s.data, err = s.read()
	}
	return err
}

func (s *pluginStore) read() (map[string]json.RawMessage, error) {
	if s.path == "" {
		return nil, errors.New("plugin store unavailable")
	}
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string]json.RawMessage), nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("plugin store is not a regular file")
	}
	data, err := ReadRegular(s.path, maxStoreBytes)
	if err != nil {
		return nil, err
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil || values == nil {
		return nil, errors.New("invalid plugin store")
	}
	return values, nil
}

// update reads the file again, changes it and saves it under a lock, because
// `cliamp setup` or a second cliamp can write the file too. A failure leaves the
// file and the values in memory as they are.
func (s *pluginStore) update(change func(map[string]json.RawMessage)) error {
	if s.path == "" {
		return errors.New("plugin store unavailable")
	}
	dir, name := filepath.Split(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// The end of the name stays, so plugins cannot write the lock file of a
	// credential file either.
	unlock, err := fileutil.LockFile(filepath.Join(dir, ".lock-"+name))
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()
	values, err := s.read()
	if err != nil {
		return err
	}
	change(values)
	if err := s.save(values); err != nil {
		return err
	}
	s.data = values
	return nil
}

func (s *pluginStore) save(values map[string]json.RawMessage) error {
	data, err := json.Marshal(values)
	if err != nil {
		return err
	}
	if len(data) > maxStoreBytes {
		return fmt.Errorf("store exceeds %d byte limit", maxStoreBytes)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".tmp-*-"+filepath.Base(s.path))
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op once renamed; cleans up on any error path
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}

func (s *pluginStore) call(op string, params json.RawMessage) (any, error) {
	var p struct {
		Key   *string
		Value json.RawMessage
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}
	if p.Key == nil && op != "keys" && op != "clear" {
		return nil, errors.New("missing store key")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	switch op {
	case "get":
		data := s.data[*p.Key]
		if data == nil {
			return nil, nil
		}
		// Return a fresh value and preserve integer precision across the ABI.
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var value any
		err := dec.Decode(&value)
		return value, err
	case "keys":
		keys := make([]string, 0, len(s.data))
		for key := range s.data {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		return keys, nil
	case "set":
		if p.Value == nil {
			return nil, errors.New("missing store value")
		}
		return success(s.update(func(values map[string]json.RawMessage) { values[*p.Key] = p.Value }))
	case "delete":
		return success(s.update(func(values map[string]json.RawMessage) { delete(values, *p.Key) }))
	case "clear":
		return success(s.update(func(values map[string]json.RawMessage) { clear(values) }))
	}
	return nil, fmt.Errorf("unknown store method %q", op)
}
