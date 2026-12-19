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
		want   Code
	}{
		{name: "no error", want: OK},
		{name: "lock timeout", failed: drain.PhaseLock, err: fmt.Errorf("wait: %w", context.DeadlineExceeded), want: ErrorLocked},
		{name: "lock interrupted", failed: drain.PhaseLock, err: context.Canceled, want: ErrorGeneric},
		{name: "cordon failed", failed: drain.PhaseCordon, err: failed, want: ErrorRefused},
		{name: "drain blocked", failed: drain.PhaseDrain, err: &drain.BlockedError{Holders: []string{"gpu3 held by pid 1"}}, want: ErrorRefused},
		{name: "drain timed out", failed: drain.PhaseDrain, err: failed, want: ErrorRefused},
		{name: "not drained", err: fmt.Errorf("cannot reset: %w", drain.ErrNotDrained), want: ErrorRefused},
		{name: "dry run blocked", err: &drain.BlockedError{}, want: ErrorRefused},
		{name: "part of a reset group", err: fmt.Errorf("cannot reset: %w", drain.ErrPartialResetGroup), want: ErrorRefused},
		{name: "unknown model", err: fmt.Errorf("cannot reset: %w", errors.ErrUnsupported), want: ErrorRefused},
		{name: "reset failed", failed: drain.PhaseReset, err: failed, want: ErrorReset},
		{name: "unhealthy after reset", failed: drain.PhaseHealth, err: failed, want: ErrorReset},
		{name: "after-reset command failed", failed: drain.PhaseAfterReset, err: failed, want: ErrorAfterReset},
		{name: "uncordon failed", failed: drain.PhaseUncordon, err: failed, want: ErrorUncordon},
		{name: "usage", failed: drain.PhaseReset, err: usage(failed), want: ErrorUsage},
		{name: "anything else", err: failed, want: ErrorGeneric},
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

func TestCodeString(t *testing.T) {
	tests := []struct {
		code Code
		want string
	}{
		{code: OK, want: "OK"},
		{code: ErrorRefused, want: "ErrorRefused"},
		{code: ErrorAfterReset, want: "ErrorAfterReset"},
		{code: ErrorLocked, want: "ErrorLocked"},
		{code: 42, want: "Code(42)"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			require.Equal(t, tt.want, tt.code.String())
		})
	}
}
