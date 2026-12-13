// Package blackwell is an HGX Blackwell GPU (B200, B300 SXM). Like Hopper,
// it resets one GPU alone on bare metal (ASSUMPTIONS.md N8).
package blackwell

import (
	"context"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/smi"
)

// PCIDevices are the PCI device ids this package covers, under vendor 10de.
var PCIDevices = []uint16{
	0x2901, // B200
	0x2909, // HGX B200 168GB
	0x3182, // B300 SXM6 AC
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
