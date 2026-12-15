package gpu

import (
	"context"
	"time"
)

// Cordoner stops new processes from opening a device file. Processes that
// already hold it keep it.
type Cordoner interface {
	// Cordon cordons f until Uncordon. With a lease above zero the cordon
	// lapses after lease unless Cordon is called again, so a cordon whose
	// owner died fails open.
	Cordon(ctx context.Context, f DeviceFile, lease time.Duration) error
	Uncordon(ctx context.Context, f DeviceFile) error
	// Cordoned is false once a lease has lapsed.
	Cordoned(ctx context.Context, f DeviceFile) (bool, error)
	// Exempt lets the calling process, and every process it starts, open
	// cordoned devices until release is called, so a reset tool that opens
	// the device is not cordoned out.
	Exempt(ctx context.Context) (release func() error, err error)
	// ExemptHolders lets the holders, and whatever runs beside them in their
	// unit or container, open cordoned devices until release, so a daemon a
	// reset closes the device for can open it again. The exemption lapses
	// after lease unless the caller is alive to renew it.
	ExemptHolders(ctx context.Context, holders []Holder, lease time.Duration) (release func() error, err error)
}
