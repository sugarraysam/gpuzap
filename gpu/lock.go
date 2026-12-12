package gpu

import "context"

// Locker serializes gpuzap runs on one host, so two of them never cordon,
// drain or reset at the same time.
type Locker interface {
	// Lock waits until no other run holds the lock, or ctx is done.
	Lock(ctx context.Context) (unlock func() error, err error)
}
