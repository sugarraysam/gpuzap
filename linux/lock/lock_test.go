package lock_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/linux/lock"
)

func TestLock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		held    bool
		wantErr error
	}{
		{name: "free", held: false},
		{name: "held by another run", held: true, wantErr: context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l := lock.Locker{Path: filepath.Join(t.TempDir(), "run", "lock")}
			if tt.held {
				unlock, err := l.Lock(t.Context())
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, unlock()) })
			}
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			unlock, err := l.Lock(ctx)
			require.ErrorIs(t, err, tt.wantErr)
			if err == nil {
				require.NoError(t, unlock())
			}
		})
	}
}

func TestUnlockLetsTheNextRunIn(t *testing.T) {
	t.Parallel()
	l := lock.Locker{Path: filepath.Join(t.TempDir(), "lock")}
	unlock, err := l.Lock(t.Context())
	require.NoError(t, err)
	got := make(chan error, 1)
	go func() {
		next, err := l.Lock(t.Context())
		if err == nil {
			err = next()
		}
		got <- err
	}()
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, unlock())
	require.NoError(t, <-got)
}

// TestAChildKeepsTheLock runs a gpuzap stand-in that takes the lock, starts a
// child and dies without unlocking, the way kill -9 leaves an nvidia-smi
// mid-reset.
func TestAChildKeepsTheLock(t *testing.T) {
	if os.Getenv("GPUZAP_LOCK_CHILD") != "" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	if path := os.Getenv("GPUZAP_LOCK_PARENT"); path != "" {
		_, err := lock.Locker{Path: path}.Lock(t.Context())
		require.NoError(t, err)
		child := exec.Command(os.Args[0], "-test.run=^TestAChildKeepsTheLock$")
		child.Env = append(os.Environ(), "GPUZAP_LOCK_CHILD=1")
		require.NoError(t, child.Start())
		fmt.Println(child.Process.Pid)
		os.Exit(0)
	}
	t.Parallel()
	path := filepath.Join(t.TempDir(), "lock")
	parent := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAChildKeepsTheLock$")
	parent.Env = append(os.Environ(), "GPUZAP_LOCK_PARENT="+path)
	out, err := parent.Output()
	require.NoError(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0]))
	require.NoError(t, err)
	child, err := os.FindProcess(pid)
	require.NoError(t, err)
	t.Cleanup(func() { _ = child.Kill() })

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, err = lock.Locker{Path: path}.Lock(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded, "the child holds the lock its parent took")

	require.NoError(t, child.Kill())
	require.Eventually(t, func() bool {
		unlock, err := lock.Locker{Path: path}.Lock(t.Context())
		return err == nil && unlock() == nil
	}, 5*time.Second, 50*time.Millisecond, "the lock goes with the child")
}
