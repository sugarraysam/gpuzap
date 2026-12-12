package lock_test

import (
	"context"
	"path/filepath"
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
