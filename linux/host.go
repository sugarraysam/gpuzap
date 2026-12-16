// Package linux builds a gpu.Host from the Linux building blocks in its
// subpackages. A vendor only brings its devices, its driver and its unit policy.
package linux

import (
	"context"
	"errors"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux/containers"
	"github.com/sugarraysam/gpuzap/linux/cordon"
	"github.com/sugarraysam/gpuzap/linux/holders"
	"github.com/sugarraysam/gpuzap/linux/lock"
	"github.com/sugarraysam/gpuzap/linux/units"
)

var _ gpu.Host = Host{}

type Host struct {
	gpu.DeviceLister
	cordon.Cordoner
	holders.Finder
	units.Manager
	lock.Locker
	// Containers is nil on a host without Kubernetes.
	Containers containers.Runtime
	Policy     gpu.HolderPolicy
	// Kernel is the running kernel's release, as uname -r prints it.
	Kernel string
	Driver gpu.DriverReader
	// Modules finds the kernel modules holding devices; nil when the vendor knows none.
	Modules gpu.HolderFinder
}

// Vendor is what a GPU vendor brings to a Host: its devices and its driver.
type Vendor interface {
	gpu.DeviceLister
	gpu.DriverReader
}

func NewHost(vendor Vendor, policy gpu.HolderPolicy) Host {
	return Host{
		DeviceLister: vendor, Driver: vendor, Finder: holders.NewFinder(), Containers: containers.Detect(), Policy: policy,
		Kernel: kernelRelease(),
	}
}

func (h Host) Inspect(ctx context.Context) (gpu.HostInfo, error) {
	info := gpu.HostInfo{Kernel: h.Kernel}
	if h.Driver == nil {
		return info, errors.New("no vendor driver")
	}
	var err error
	info.Driver, err = h.Driver.Driver(ctx)
	return info, err
}

func (h Host) HolderPolicy() gpu.HolderPolicy { return h.Policy }

// Holders finds the processes holding files, the pod of each one in a
// container, and the kernel modules holding them.
func (h Host) Holders(ctx context.Context, files []gpu.DeviceFile) ([]gpu.Holder, error) {
	found, err := h.Finder.Holders(ctx, files)
	if err != nil {
		return nil, err
	}
	if err := containers.Resolve(ctx, h.Containers, found); err != nil {
		return nil, err
	}
	if h.Modules == nil {
		return found, nil
	}
	modules, err := h.Modules.Holders(ctx, files)
	return append(found, modules...), err
}

func (h Host) StopContainer(ctx context.Context, id string, grace time.Duration) error {
	if h.Containers == nil {
		return errors.New("no Kubernetes container runtime on this host")
	}
	return h.Containers.StopContainer(ctx, id, grace)
}
