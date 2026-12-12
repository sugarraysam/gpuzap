// Package example is the template for one GPU model of a vendor.
package example

import (
	"context"
	"errors"

	"github.com/sugarraysam/gpuzap/gpu"
)

var ErrNotImplemented = errors.New("example: not implemented")

var _ gpu.Device = Device{}

type Device struct {
	info gpu.DeviceInfo
}

func (d Device) Info() gpu.DeviceInfo { return d.info }

func (Device) Health(context.Context) error { return ErrNotImplemented }

func (Device) Reset(context.Context) error { return ErrNotImplemented }
