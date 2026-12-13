package gpu

import "context"

// UnitManager stops the systemd units a drain evicts and starts them again.
type UnitManager interface {
	StopUnit(ctx context.Context, name string) error
	// StartUnit starts the unit when it is installed and enabled, and does nothing otherwise.
	StartUnit(ctx context.Context, name string) error
}
