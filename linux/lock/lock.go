// Package lock serializes gpuzap runs on one host with flock(2) on a file. The
// kernel drops the lock once every process holding it has exited, however
// it exits.
package lock

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// DefaultPath stays after the last run: removed, a run waiting on it and a
// new one would lock two different files.
const DefaultPath = "/run/gpuzap/lock"

type Locker struct {
	Path string
}

// Lock waits for the lock. The processes the run starts while holding it
// inherit it, so an nvidia-smi still resetting after gpuzap is killed keeps
// the next run waiting until the reset ends.
func (l Locker) Lock(ctx context.Context) (func() error, error) {
	path := cmp.Or(l.Path, DefaultPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if err := wait(ctx, f); err != nil {
		return nil, errors.Join(fmt.Errorf("wait for another gpuzap run to release %s: %w", path, err), f.Close())
	}
	if _, err := unix.FcntlInt(f.Fd(), unix.F_SETFD, 0); err != nil {
		return nil, errors.Join(fmt.Errorf("let the run's children inherit %s: %w", path, err), f.Close())
	}
	return f.Close, nil
}

func wait(ctx context.Context, f *os.File) error {
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}
