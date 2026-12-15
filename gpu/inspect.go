package gpu

import "context"

// HostInfo is the software a host runs.
type HostInfo struct {
	Kernel string
	Driver DriverInfo
}

// DriverInfo is the GPU driver a host runs, and the gates that decide how
// gpuzap treats it.
type DriverInfo struct {
	// Name is the driver's kernel module, such as nvidia or amdgpu.
	Name    string
	Version string
	Gates   []Gate
}

// Gate is a behaviour of the kernel or the driver from version Since on.
type Gate struct {
	Name   string
	Since  string
	Source string
	// Applies is true when the host runs Since or later.
	Applies bool
}

// DriverReader is what every vendor knows of its driver.
type DriverReader interface {
	// Driver reads the loaded driver. With none loaded it returns what it
	// found and an error.
	Driver(ctx context.Context) (DriverInfo, error)
}

type Inspector interface {
	// Inspect reads what the host runs. With no driver loaded it returns
	// what it found and an error.
	Inspect(ctx context.Context) (HostInfo, error)
}
