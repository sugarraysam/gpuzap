package gpu

import "context"

// UnitManager stops the systemd units a drain evicts and starts them again.
type UnitManager interface {
	StopUnit(ctx context.Context, name string) error
	// StartUnit starts the unit when it is installed and enabled, and does nothing otherwise.
	StartUnit(ctx context.Context, name string) error
}

// UnitPolicy names the systemd units a drain stops (Evict) and the vendor
// daemons that may keep a device open across a reset (Keep).
type UnitPolicy struct {
	Evict []string
	Keep  []string
}
