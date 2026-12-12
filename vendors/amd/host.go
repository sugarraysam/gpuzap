// Package amd will run gpuzap on real AMD GPUs. It already has the Linux host
// wiring; device discovery and reset are not written yet.
package amd

import (
	"context"
	"errors"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux"
)

var ErrNotImplemented = errors.New("amd: not implemented yet; use --vendor=fakenvidia")

func New() linux.Host { return linux.NewHost(devices{}, HolderPolicy()) }

type devices struct{}

func (devices) Devices(context.Context) ([]gpu.Device, error) { return nil, ErrNotImplemented }

func HolderPolicy() gpu.HolderPolicy { return gpu.HolderPolicy{} }
