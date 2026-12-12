//go:build !linux

package holders

import (
	"context"
	"errors"

	"github.com/sugarraysam/gpuzap/gpu"
)

func (Finder) Holders(context.Context, []gpu.DeviceFile) ([]gpu.Holder, error) {
	return nil, errors.ErrUnsupported
}

type cache struct{}

func (Finder) Close() error { return nil }
