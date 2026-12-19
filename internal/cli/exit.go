package cli

import (
	"context"
	"errors"

	"github.com/sugarraysam/gpuzap/drain"
)

// Exit codes: the CLI's contract with scripts, in README "Exit codes".
const (
	exitFailed   = 1
	exitUsage    = 2
	exitStopped  = 3
	exitReset    = 4
	exitUncordon = 5
	// exitAfterReset: the GPUs reset, and stay cordoned.
	exitAfterReset = 6
	exitLocked     = 7
)

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }

func (e *exitError) Unwrap() error { return e.err }

// ExitCode is the status gpuzap exits with after Execute returns err.
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	if e, ok := errors.AsType[*exitError](err); ok {
		return e.code
	}
	return exitFailed
}

func usage(err error) error {
	if err == nil {
		return nil
	}
	return &exitError{code: exitUsage, err: err}
}

// classify gives a run's error the code of the last phase that failed: a
// drain that fails and then reopens the GPUs ends on its uncordon.
func classify(failed drain.Phase, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*exitError](err); ok {
		return err
	}
	code := exitFailed
	switch failed {
	case drain.PhaseLock:
		if errors.Is(err, context.DeadlineExceeded) {
			code = exitLocked
		}
	case drain.PhaseCordon, drain.PhaseDrain:
		code = exitStopped
	case drain.PhaseReset, drain.PhaseHealth:
		code = exitReset
	case drain.PhaseAfterReset:
		code = exitAfterReset
	case drain.PhaseUncordon:
		code = exitUncordon
	case "":
		if refused(err) {
			code = exitStopped
		}
	}
	return &exitError{code: code, err: err}
}

func refused(err error) bool {
	_, blocked := errors.AsType[*drain.BlockedError](err)
	return blocked ||
		errors.Is(err, drain.ErrNotDrained) ||
		errors.Is(err, drain.ErrPartialResetGroup) ||
		errors.Is(err, errors.ErrUnsupported)
}
