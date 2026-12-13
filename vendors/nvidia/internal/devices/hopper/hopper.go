// Package hopper is an HGX Hopper GPU (H100, H200, H800 SXM). Hopper resets
// one GPU alone, with or without Fabric Manager (ASSUMPTIONS.md N5).
package hopper

import (
	"context"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/smi"
)

// PCIDevices are the PCI device ids this package covers, under vendor 10de.
var PCIDevices = []uint16{
	0x2324, // H800 SXM5
	0x2330, // H100 SXM5 80GB
	0x2335, // H200 SXM 141GB
	0x2337, // H100 SXM5 64GB
	0x2338, // H100 SXM5 96GB
	0x2339, // H100 SXM5 94GB
}

var _ gpu.Device = Device{}

type Device struct {
	info gpu.DeviceInfo
	smi  smi.Tool
}

func New(info gpu.DeviceInfo, tool smi.Tool) Device {
	info.ResetGroup = info.PCIAddress
	return Device{info: info, smi: tool}
}

func (d Device) Info() gpu.DeviceInfo { return d.info }

func (d Device) Health(ctx context.Context) error { return d.smi.Health(ctx, d.info) }

func (d Device) Reset(ctx context.Context) error { return d.smi.Reset(ctx, d.info) }
