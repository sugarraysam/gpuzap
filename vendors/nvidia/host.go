// Package nvidia runs gpuzap on NVIDIA GPUs. It lists them from the driver's
// procfs files and resets them with nvidia-smi; see ASSUMPTIONS.md.
package nvidia

import (
	"context"
	"io/fs"
	"os"
	"slices"
	"strconv"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/nvidiadrm"
	"github.com/sugarraysam/gpuzap/linux"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/devices/blackwell"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/devices/hopper"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/devices/unknown"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/discover"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/smi"
)

// major is the character device major of /dev/nvidiaN (ASSUMPTIONS.md N3).
const major = 195

func New() linux.Host {
	d := devices{root: os.DirFS("/")}
	h := linux.NewHost(d, HolderPolicy())
	h.Modules = kernelHolders{root: d.root}
	return h
}

type devices struct {
	root fs.FS
	smi  smi.Tool
}

func (d devices) Devices(context.Context) ([]gpu.Device, error) {
	found, err := discover.List(d.root)
	if err != nil {
		return nil, err
	}
	out := make([]gpu.Device, 0, len(found))
	for _, g := range found {
		minor := strconv.FormatUint(uint64(g.Minor), 10)
		info := gpu.DeviceInfo{
			Name:       "gpu" + minor,
			Model:      g.Model,
			UUID:       g.UUID,
			PCIAddress: g.PCIAddress,
			File:       gpu.DeviceFile{Path: "/dev/nvidia" + minor, Major: major, Minor: g.Minor},
		}
		switch {
		case slices.Contains(hopper.PCIDevices, g.PCIDevice):
			out = append(out, hopper.New(info, d.smi))
		case slices.Contains(blackwell.PCIDevices, g.PCIDevice):
			out = append(out, blackwell.New(info, g.PCIDevice, d.smi))
		default:
			out = append(out, unknown.New(info, g, d.smi))
		}
	}
	return out, nil
}

// HolderPolicy follows NVIDIA's reset procedure: stop DCGM, and leave
// nvidia-persistenced and Fabric Manager running, on the host or in the GPU
// Operator's driver container (fakehost ASSUMPTIONS.md A3, A6, A7, A17).
// A drain may unload nvidia-drm (ASSUMPTIONS.md N9, N15).
func HolderPolicy() gpu.HolderPolicy {
	return gpu.HolderPolicy{
		StopUnits:     []string{"nvidia-dcgm.service"},
		KeepCommands:  []string{"nvidia-persistenced", "nv-fabricmanager"},
		UnloadModules: []string{nvidiadrm.Module},
	}
}
