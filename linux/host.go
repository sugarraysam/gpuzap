// Package linux builds a gpu.Host from the Linux building blocks in its
// subpackages. A vendor only brings its devices, its driver and its unit policy.
package linux

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux/containers"
	"github.com/sugarraysam/gpuzap/linux/cordon"
	"github.com/sugarraysam/gpuzap/linux/holders"
	"github.com/sugarraysam/gpuzap/linux/lock"
	"github.com/sugarraysam/gpuzap/linux/modules"
	"github.com/sugarraysam/gpuzap/linux/units"
)

var _ gpu.Host = Host{}

type Host struct {
	gpu.DeviceLister
	cordon.Cordoner
	holders.Finder
	units.Manager
	modules.Unloader
	lock.Locker
	// Containers is nil on a host without Kubernetes.
	Containers containers.Runtime
	Evicted    containers.Evicted
	Policy     gpu.HolderPolicy
	// Kernel is the running kernel's release, as uname -r prints it.
	Kernel string
	Driver gpu.DriverReader
	// Modules finds what holds devices besides the processes that open them:
	// kernel modules, and processes holding them through another device
	// file. Nil when the vendor knows of none.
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

// Holders finds the processes holding files, what the vendor knows holds
// them besides, and the pod of each holder in a container.
func (h Host) Holders(ctx context.Context, files []gpu.DeviceFile) ([]gpu.Holder, error) {
	found, err := h.Finder.Holders(ctx, files)
	if err != nil {
		return nil, err
	}
	if h.Modules != nil {
		more, err := h.Modules.Holders(ctx, files)
		if err != nil {
			return nil, err
		}
		found = append(found, more...)
	}
	return found, containers.Resolve(ctx, h.Containers, found)
}

func (h Host) StopContainer(ctx context.Context, id string, grace time.Duration) error {
	if h.Containers == nil {
		return errors.New("no Kubernetes container runtime on this host")
	}
	return h.evicted().Stop(ctx, h.Containers, id, grace)
}

func (h Host) RestartPods(ctx context.Context) ([]gpu.Pod, error) {
	if h.Containers == nil {
		return nil, nil
	}
	return h.evicted().Restart(ctx, h.Containers)
}

func (h Host) evicted() containers.Evicted {
	e := h.Evicted
	if e.Held == nil {
		e.Held = h.heldBy
	}
	return e
}

func (h Host) heldBy(ctx context.Context, container string) ([]string, error) {
	devices, err := h.Devices(ctx)
	if err != nil {
		return nil, err
	}
	files := make([]gpu.DeviceFile, len(devices))
	for i, d := range devices {
		files[i] = d.Info().File
	}
	found, err := h.Finder.Holders(ctx, files)
	if err != nil {
		return nil, err
	}
	var held []string
	for _, f := range found {
		same := f.Container != "" && (strings.HasPrefix(container, f.Container) || strings.HasPrefix(f.Container, container))
		if same && !slices.Contains(held, f.Path) {
			held = append(held, f.Path)
		}
	}
	return held, nil
}
