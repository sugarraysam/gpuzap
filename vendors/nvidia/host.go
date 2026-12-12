// Package nvidia will run gpuzap on real NVIDIA GPUs. It already has the Linux host
// wiring; device discovery and reset are not written yet.
package nvidia

import (
	"context"
	"errors"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux"
)

var ErrNotImplemented = errors.New("nvidia: not implemented yet; use --vendor=fakenvidia")

func New() linux.Host { return linux.NewHost(devices{}, UnitPolicy()) }

type devices struct{}

func (devices) Devices(context.Context) ([]gpu.Device, error) { return nil, ErrNotImplemented }

// UnitPolicy follows NVIDIA's reset procedure: stop DCGM, and leave
// nvidia-persistenced and Fabric Manager running (fakenvidia ASSUMPTIONS.md A3, A6, A7).
func UnitPolicy() gpu.UnitPolicy {
	return gpu.UnitPolicy{
		Evict: []string{"nvidia-dcgm.service"},
		Keep:  []string{"nvidia-persistenced.service", "nvidia-fabricmanager.service"},
	}
}
