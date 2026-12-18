// Package blackwell is an HGX Blackwell GPU (B200, B300 SXM6). Its NVSwitches sit
// behind a bridge, not on the host's PCIe, and it resets one GPU alone (ASSUMPTIONS.md N19, N20).
package blackwell

import (
	"context"
	"maps"
	"slices"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/smi"
)

// PCIDevices are the PCI device ids this package covers, under vendor 10de.
var PCIDevices = slices.Sorted(maps.Keys(models))

// models names each device for a driver whose procfs Model reads Unknown (ASSUMPTIONS.md N19).
var models = map[uint16]string{
	0x2901: "NVIDIA B200",
	0x3182: "NVIDIA B300 SXM6",
}

var _ gpu.Device = Device{}

type Device struct {
	info gpu.DeviceInfo
	smi  smi.Tool
}

func New(info gpu.DeviceInfo, pciDevice uint16, tool smi.Tool) Device {
	info.ResetGroup = info.PCIAddress
	if info.Model == "" || info.Model == "Unknown" {
		info.Model = models[pciDevice]
	}
	return Device{info: info, smi: tool}
}

func (d Device) Info() gpu.DeviceInfo { return d.info }

func (d Device) Health(ctx context.Context) error { return d.smi.Health(ctx, d.info) }

func (d Device) Reset(ctx context.Context) error { return d.smi.Reset(ctx, d.info) }

func (d Device) Reattach(ctx context.Context) error { return d.smi.Persist(ctx, d.info) }
