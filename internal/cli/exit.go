package cli

import (
	"context"
	"errors"
	"strconv"

	"github.com/sugarraysam/gpuzap/drain"
)

// Code is the status gpuzap exits with: the CLI's contract with scripts, in
// README "Exit codes", which names each code as its constant does.
type Code int

const (
	OK              Code = 0
	ErrorGeneric    Code = 1
	ErrorUsage      Code = 2
	ErrorRefused    Code = 3
	ErrorReset      Code = 4
	ErrorUncordon   Code = 5
	ErrorAfterReset Code = 6
	ErrorLocked     Code = 7
)

var codeNames = map[Code]string{
	OK:              "OK",
	ErrorGeneric:    "ErrorGeneric",
	ErrorUsage:      "ErrorUsage",
	ErrorRefused:    "ErrorRefused",
	ErrorReset:      "ErrorReset",
	ErrorUncordon:   "ErrorUncordon",
	ErrorAfterReset: "ErrorAfterReset",
	ErrorLocked:     "ErrorLocked",
}

func (c Code) String() string {
	if name, ok := codeNames[c]; ok {
		return name
	}
	return "Code(" + strconv.Itoa(int(c)) + ")"
}

type exitError struct {
	code Code
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }

func (e *exitError) Unwrap() error { return e.err }

// ExitCode is the status gpuzap exits with after Execute returns err.
func ExitCode(err error) Code {
	if err == nil {
		return OK
	}
	if e, ok := errors.AsType[*exitError](err); ok {
		return e.code
	}
	return ErrorGeneric
}

func usage(err error) error {
	if err == nil {
		return nil
	}
	return &exitError{code: ErrorUsage, err: err}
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
	code := ErrorGeneric
	switch failed {
	case drain.PhaseLock:
		if errors.Is(err, context.DeadlineExceeded) {
			code = ErrorLocked
		}
	case drain.PhaseCordon, drain.PhaseDrain:
		code = ErrorRefused
	case drain.PhaseReset, drain.PhaseHealth:
		code = ErrorReset
	case drain.PhaseAfterReset:
		code = ErrorAfterReset
	case drain.PhaseUncordon:
		code = ErrorUncordon
	case "":
		if refused(err) {
			code = ErrorRefused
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
