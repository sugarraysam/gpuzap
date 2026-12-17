// Package blackwell is an HGX Blackwell GPU (B300 SXM6). Its NVSwitches sit
// behind a bridge, not on the host's PCIe, and it resets one GPU alone (ASSUMPTIONS.md N19).
package blackwell

import (
	"context"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/smi"
)

// PCIDevices are the PCI device ids this package covers, under vendor 10de.
var PCIDevices = []uint16{
	0x3182, // B300 SXM6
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

func (d Device) Reattach(ctx context.Context) error { return d.smi.Persist(ctx, d.info) }
