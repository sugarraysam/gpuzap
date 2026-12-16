// Package gpu declares what gpuzap needs from a host: its devices, the
// processes holding them, a way to cordon a device, and ways to stop systemd
// units and Kubernetes containers. Vendors implement Host; package drain works on any Host.
package gpu

import "context"

// Device is one GPU, the way a Node is one machine in Kubernetes.
type Device interface {
	// Info is what the device is. It does no I/O and cannot fail.
	Info() DeviceInfo
	// Health asks the driver whether the device works now: nil, or why not.
	Health(ctx context.Context) error
	// Reset resets the device and every other device in its reset group.
	Reset(ctx context.Context) error
}

type DeviceInfo struct {
	Name       string
	Model      string
	UUID       string
	PCIAddress string
	// ResetGroup is shared by every device that goes down when one of them
	// is reset. Empty means the vendor does not know, and gpuzap will not
	// reset the device.
	ResetGroup string
	File       DeviceFile
}

// DeviceFile is the character device processes open to use a GPU, such as /dev/nvidia0.
type DeviceFile struct {
	Path  string
	Major uint32
	Minor uint32
}

type DeviceLister interface {
	Devices(ctx context.Context) ([]Device, error)
}

// Reattacher is a Device whose vendor daemons that hold every device, such as
// nvidia-persistenced, can be asked to open it again once it is uncordoned,
// without a restart that would touch every device. Reattach returns an error
// wrapping errors.ErrUnsupported when no such daemon runs.
type Reattacher interface {
	Reattach(ctx context.Context) error
}
