// Package lock serializes gpuzap runs on one host with flock(2) on a file. The
// kernel drops the lock when its holder exits, however it exits.
package lock

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

// DefaultPath stays after the last run: removed, a run waiting on it and a
// new one would lock two different files.
const DefaultPath = "/run/gpuzap/lock"

type Locker struct {
	Path string
}

func (l Locker) Lock(ctx context.Context) (func() error, error) {
	path := cmp.Or(l.Path, DefaultPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	f := flock.New(path)
	if _, err := f.TryLockContext(ctx, 100*time.Millisecond); err != nil {
		return nil, fmt.Errorf("wait for another gpuzap run to release %s: %w", path, err)
	}
	return f.Unlock, nil
}
