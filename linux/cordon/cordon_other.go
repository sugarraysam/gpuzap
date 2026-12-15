//go:build !linux

package cordon

import (
	"context"
	"errors"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
)

func (Cordoner) Cordon(context.Context, gpu.DeviceFile, time.Duration) error {
	return errors.ErrUnsupported
}

func (Cordoner) Uncordon(context.Context, gpu.DeviceFile) error { return errors.ErrUnsupported }

func (Cordoner) Cordoned(context.Context, gpu.DeviceFile) (bool, error) {
	return false, errors.ErrUnsupported
}

func (Cordoner) Exempt(context.Context) (func() error, error) { return nil, errors.ErrUnsupported }

func (Cordoner) ExemptHolders(context.Context, []gpu.Holder, time.Duration) (func() error, error) {
	return nil, errors.ErrUnsupported
}
