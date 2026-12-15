// Package kind is each kind of GPU holder a drain knows, and how the drain
// moves it out of the way. kind.go declares the interface; each kind is its
// own file.
package kind

import (
	"context"

	"github.com/sugarraysam/gpuzap/gpu"
)

// Kind is one kind of GPU holder. Each kind keeps its own record of what it
// changed, so the next undrain undoes an interrupted run.
type Kind interface {
	// Classify says what a drain does with holder; ok is false when holder
	// is not of this kind.
	Classify(holder gpu.Holder) (a Action, ok bool)
	// Drain takes the holders it evicts off the GPUs.
	Drain(ctx context.Context, holders []Holder, dryRun bool) error
	// Undrain undoes Drain once the devices are uncordoned.
	Undrain(ctx context.Context) error
	// DuringReset prepares the holders that stay through a reset, and
	// returns what puts them back.
	DuringReset(ctx context.Context, holders []Holder) (undo func(context.Context) error, err error)
}

// Holder is a GPU holder, its kind and what a drain does with it. Kind is
// nil for a holder no kind knows, which blocks the drain.
type Holder struct {
	gpu.Holder
	Kind   Kind
	Action Action
}

// Action is what a drain does with a holder; drain.Action has the same values.
type Action string

const (
	Keep  Action = "keep"
	Evict Action = "evict"
	Block Action = "block"
)
