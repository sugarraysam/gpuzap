// Package cordon stands in for linux/cordon: the cordoned set lives in the
// machine state instead of a pinned BPF map, and machine.State.Open enforces it.
package cordon

import (
	"context"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/machine"
)

type Cordoner struct {
	Store machine.Store
}

func (c Cordoner) Cordon(ctx context.Context, f gpu.DeviceFile, lease time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.Store.Update(func(s *machine.State) error {
		s.Cordon(f.Path, lease)
		return nil
	})
}

func (c Cordoner) Uncordon(ctx context.Context, f gpu.DeviceFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.Store.Update(func(s *machine.State) error {
		s.Uncordon(f.Path)
		s.RestartCrashLooping()
		return nil
	})
}

func (c Cordoner) Cordoned(ctx context.Context, f gpu.DeviceFile) (ok bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	err = c.Store.View(func(s *machine.State) error {
		ok = s.IsCordoned(f.Path)
		return nil
	})
	return ok, err
}

// Exempt does nothing: the emulated reset never opens the device file.
func (Cordoner) Exempt(context.Context) (func() error, error) {
	return func() error { return nil }, nil
}
