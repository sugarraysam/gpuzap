// Package amd will run gpuzap on real AMD GPUs. It already has the Linux host
// wiring; device discovery and reset are not written yet.
package amd

import (
	"context"
	"errors"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux"
)

var ErrNotImplemented = errors.New("amd: not implemented yet")

func New() linux.Host { return linux.NewHost(devices{}, HolderPolicy()) }

type devices struct{}

func (devices) Devices(context.Context) ([]gpu.Device, error) { return nil, ErrNotImplemented }

func (devices) Driver(context.Context) (gpu.DriverInfo, error) {
	return gpu.DriverInfo{Name: "amdgpu"}, ErrNotImplemented
}

func HolderPolicy() gpu.HolderPolicy { return gpu.HolderPolicy{} }
