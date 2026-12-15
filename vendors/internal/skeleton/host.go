// Package skeleton is the template for a vendor in this module: copy it to
// vendors/<vendor>, keep host.go public, and put one package per GPU model
// under internal/devices/. A vendor outside this module follows
// linux.ExampleNewHost instead.
package skeleton

import (
	"context"
	"errors"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux"
)

var ErrNotImplemented = errors.New("skeleton: not implemented")

func New() linux.Host { return linux.NewHost(devices{}, HolderPolicy()) }

type devices struct{}

func (devices) Devices(context.Context) ([]gpu.Device, error) { return nil, ErrNotImplemented }

func (devices) Driver(context.Context) (gpu.DriverInfo, error) {
	return gpu.DriverInfo{}, ErrNotImplemented
}

func HolderPolicy() gpu.HolderPolicy { return gpu.HolderPolicy{} }
