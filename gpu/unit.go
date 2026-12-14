package gpu

import "context"

// UnitManager stops the systemd units a drain evicts and starts them again.
// It starts only what it stopped, so a unit an operator stopped stays stopped.
type UnitManager interface {
	// StopUnit stops the unit if it runs, and records that gpuzap stopped it.
	StopUnit(ctx context.Context, name string) error
	// StartUnit starts the unit only if gpuzap stopped it, then forgets it.
	StartUnit(ctx context.Context, name string) error
}
