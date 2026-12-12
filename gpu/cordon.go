package gpu

import "context"

// Cordoner stops new processes from opening a device file. Processes that
// already hold it keep it.
type Cordoner interface {
	Cordon(ctx context.Context, f DeviceFile) error
	Uncordon(ctx context.Context, f DeviceFile) error
	Cordoned(ctx context.Context, f DeviceFile) (bool, error)
	// Exempt lets the calling process, and every process it starts, open
	// cordoned devices until release is called, so a reset tool that opens
	// the device is not cordoned out.
	Exempt(ctx context.Context) (release func() error, err error)
}
