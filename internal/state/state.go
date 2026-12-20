// Package state keeps what a drain stopped in one JSON file on tmpfs, so the
// last uncordon starts only that, whichever gpuzap run it is.
package state

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/google/renameio/v2"

	"github.com/sugarraysam/gpuzap/internal/schema"
)

// DefaultPath is on tmpfs, so a reboot, which starts every unit, pod and
// module anyway, forgets it.
const DefaultPath = "/run/gpuzap/state.json"

// mu serializes a run's goroutines; the host lock serializes runs.
var mu sync.Mutex

type File struct {
	// Path is empty for DefaultPath.
	Path string
}

func (f File) path() string { return cmp.Or(f.Path, DefaultPath) }

// Read returns the state, empty when there is no file.
func (f File) Read() (schema.State, error) {
	mu.Lock()
	defer mu.Unlock()
	return f.read()
}

// Update applies change to the state and writes it, or removes the file once
// the state is empty.
func (f File) Update(change func(*schema.State) error) error {
	mu.Lock()
	defer mu.Unlock()
	s, err := f.read()
	if err != nil {
		return err
	}
	if err := change(&s); err != nil {
		return err
	}
	if len(s.Units) == 0 && len(s.Pods) == 0 && len(s.Modules) == 0 {
		if err := os.Remove(f.path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path()), 0o750); err != nil {
		return err
	}
	return renameio.WriteFile(f.path(), append(data, '\n'), 0o600)
}

func (f File) read() (schema.State, error) {
	s := schema.State{Version: schema.StateVersion}
	data, err := os.ReadFile(f.path())
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return s, fmt.Errorf("%s: %w", f.path(), err)
	}
	if s.Version != schema.StateVersion {
		return s, fmt.Errorf("%s: version %d, this gpuzap knows %d", f.path(), s.Version, schema.StateVersion)
	}
	return s, nil
}
