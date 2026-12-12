package lock_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/lock"
)

func TestFileTryLock(t *testing.T) {
	l := lock.File{Path: filepath.Join(t.TempDir(), "run", "gpuzap.lock")}

	unlock, err := l.TryLock(t.Context(), "reset gpu/0")
	if err != nil {
		t.Fatalf("first TryLock: %v", err)
	}

	_, err = l.TryLock(t.Context(), "drain gpu/1")
	if !errors.Is(err, gpu.ErrBusy) {
		t.Fatalf("second TryLock error = %v, want ErrBusy", err)
	}
	if !strings.Contains(err.Error(), "reset gpu/0") {
		t.Errorf("busy error %q does not name the holder", err)
	}

	if err := unlock(); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	unlock, err = l.TryLock(t.Context(), "drain gpu/1")
	if err != nil {
		t.Fatalf("TryLock after unlock: %v", err)
	}
	_ = unlock()
}
