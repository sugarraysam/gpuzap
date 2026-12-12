// Package gpu defines what gpuzap needs from a host, independent of the GPU vendor.
package gpu

import (
	"context"
	"errors"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
)

var (
	ErrNotFound          = errors.New("gpu not found")
	ErrBusy              = errors.New("another gpuzap operation is running")
	ErrCordoned          = errors.New("gpu is cordoned")
	ErrDomainUnsupported = errors.New("reset domain not supported")
)

// Vendor discovers GPUs and performs the vendor-specific parts of a reset.
type Vendor interface {
	Name() string
	GPUs(ctx context.Context) ([]v1.GPU, error)
	// Domains widens the requested GPUs to everything a reset takes down with them.
	Domains(ctx context.Context, gpus []v1.GPU) ([]v1.Domain, error)
	Snapshot(ctx context.Context, gpu v1.GPU) (v1.Settings, error)
	Apply(ctx context.Context, gpu v1.GPU, s v1.Settings) error
	// Reset is the irreversible step.
	Reset(ctx context.Context, d v1.Domain) error
	// IsVendorHolder reports holders the vendor needs running across a reset (persistenced, fabric manager).
	IsVendorHolder(h v1.Holder) bool
}

// Census lists who holds any of the given character devices.
type Census interface {
	Holders(ctx context.Context, devs []v1.CharDev) ([]v1.Holder, error)
}

// Gate is the cordon: a cordoned GPU refuses new opens; existing holders keep theirs.
type Gate interface {
	Cordon(ctx context.Context, gpu v1.BDF, reason string) error
	Uncordon(ctx context.Context, gpu v1.BDF) error
	Cordons(ctx context.Context) ([]v1.Cordon, error)
}

// Evictor stops holders and durably remembers them so Restore can bring them back.
type Evictor interface {
	Evict(ctx context.Context, h v1.Holder, gpus []v1.BDF) error
	// Restore restarts what was evicted from any of gpus and returns what it restarted.
	Restore(ctx context.Context, gpus []v1.BDF) ([]v1.Eviction, error)
	Evictions(ctx context.Context) ([]v1.Eviction, error)
}

// Lock serializes gpuzap operations on a host. TryLock fails with ErrBusy instead of waiting.
type Lock interface {
	TryLock(ctx context.Context, owner string) (unlock func() error, err error)
}

// Host bundles one machine's implementations.
type Host struct {
	Vendor  Vendor
	Census  Census
	Gate    Gate
	Evictor Evictor
	Lock    Lock
}
