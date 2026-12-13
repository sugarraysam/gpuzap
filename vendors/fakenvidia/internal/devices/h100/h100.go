// Package h100 emulates an H100 SXM5 on an HGX baseboard. Hopper resets one
// GPU at a time, with or without Fabric Manager (ASSUMPTIONS.md A5).
package h100

import (
	"context"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/machine"
)

const (
	Name        = "h100"
	Model       = "H100 SXM5 80GB"
	PCIDeviceID = "10de:2330"
)

type Device struct {
	store machine.Store
	gpu   machine.GPU
}

func New(store machine.Store, g machine.GPU) Device {
	return Device{store: store, gpu: g}
}

func (d Device) Info() gpu.DeviceInfo {
	return gpu.DeviceInfo{
		Name:       d.gpu.Name(),
		Model:      Model,
		UUID:       d.gpu.UUID,
		PCIAddress: d.gpu.PCIAddress,
		ResetGroup: d.gpu.PCIAddress,
		File:       d.gpu.File(),
	}
}

func (d Device) Health(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.store.View(func(s *machine.State) error { return s.Health(d.gpu.Index) })
}

func (d Device) Reset(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.store.Update(func(s *machine.State) error { return s.Reset(d.gpu.Index) })
}
