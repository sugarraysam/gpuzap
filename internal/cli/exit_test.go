package cli

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/drain"
)

func TestClassify(t *testing.T) {
	failed := errors.New("failed")
	tests := []struct {
		name   string
		failed drain.Phase
		err    error
		want   int
	}{
		{name: "no error", want: 0},
		{name: "lock timeout", failed: drain.PhaseLock, err: fmt.Errorf("wait: %w", context.DeadlineExceeded), want: 7},
		{name: "lock interrupted", failed: drain.PhaseLock, err: context.Canceled, want: 1},
		{name: "cordon failed", failed: drain.PhaseCordon, err: failed, want: 3},
		{name: "drain blocked", failed: drain.PhaseDrain, err: &drain.BlockedError{Holders: []string{"gpu3 held by pid 1"}}, want: 3},
		{name: "drain timed out", failed: drain.PhaseDrain, err: failed, want: 3},
		{name: "not drained", err: fmt.Errorf("cannot reset: %w", drain.ErrNotDrained), want: 3},
		{name: "dry run blocked", err: &drain.BlockedError{}, want: 3},
		{name: "part of a reset group", err: fmt.Errorf("cannot reset: %w", drain.ErrPartialResetGroup), want: 3},
		{name: "unknown model", err: fmt.Errorf("cannot reset: %w", errors.ErrUnsupported), want: 3},
		{name: "reset failed", failed: drain.PhaseReset, err: failed, want: 4},
		{name: "unhealthy after reset", failed: drain.PhaseHealth, err: failed, want: 4},
		{name: "after-reset command failed", failed: drain.PhaseAfterReset, err: failed, want: 6},
		{name: "uncordon failed", failed: drain.PhaseUncordon, err: failed, want: 5},
		{name: "usage", failed: drain.PhaseReset, err: usage(failed), want: 2},
		{name: "anything else", err: failed, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := classify(tt.failed, tt.err)
			require.Equal(t, tt.want, ExitCode(err))
			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
			}
		})
	}
}
