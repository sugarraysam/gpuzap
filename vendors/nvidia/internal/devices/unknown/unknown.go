// Package unknown is an NVIDIA GPU no model package covers. gpuzap can list,
// cordon and drain it, but does not know which GPUs a reset takes down with
// it, so it leaves ResetGroup empty and refuses to reset it.
package unknown

import (
	"context"
	"errors"
	"fmt"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/discover"
	"github.com/sugarraysam/gpuzap/vendors/nvidia/internal/smi"
)

var _ gpu.Device = Device{}

type Device struct {
	info      gpu.DeviceInfo
	pciDevice uint16
	smi       smi.Tool
}

func New(info gpu.DeviceInfo, g discover.GPU, tool smi.Tool) Device {
	info.ResetGroup = ""
	return Device{info: info, pciDevice: g.PCIDevice, smi: tool}
}

func (d Device) Info() gpu.DeviceInfo { return d.info }

func (d Device) Health(ctx context.Context) error { return d.smi.Health(ctx, d.info.UUID, d.info.UUID) }

func (d Device) Reset(context.Context) error {
	return fmt.Errorf("reset %s (10de:%04x): no reset support for this model yet: %w", d.info.Name, d.pciDevice, errors.ErrUnsupported)
}
