// Package lock serializes gpuzap operations on one host with flock(2).
package lock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/sugarraysam/gpuzap/gpu"
)

// File is a gpu.Lock backed by an flock on Path. The kernel drops the lock when
// the holder exits, so a crashed run never wedges the host.
type File struct {
	Path string
}

var _ gpu.Lock = File{}

func (f File) TryLock(_ context.Context, owner string) (func() error, error) {
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o750); err != nil {
		return nil, err
	}
	fh, err := os.OpenFile(f.Path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(fh.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		holder := readHolder(fh)
		_ = fh.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w (held by %s)", gpu.ErrBusy, holder)
		}
		return nil, fmt.Errorf("flock %s: %w", f.Path, err)
	}
	if err := writeHolder(fh, owner); err != nil {
		_ = fh.Close()
		return nil, err
	}
	return func() error {
		_ = fh.Truncate(0)
		return fh.Close()
	}, nil
}

func writeHolder(fh *os.File, owner string) error {
	if err := fh.Truncate(0); err != nil {
		return err
	}
	_, err := fh.WriteAt([]byte(owner+" pid "+strconv.Itoa(os.Getpid())+"\n"), 0)
	return err
}

func readHolder(fh *os.File) string {
	buf := make([]byte, 256)
	n, _ := fh.ReadAt(buf, 0)
	if s := strings.TrimSpace(string(buf[:n])); s != "" {
		return s
	}
	return "unknown"
}
