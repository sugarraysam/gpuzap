// Package cordon stands in for linux/cordon: the cordoned set lives in the
// machine state instead of a pinned BPF map, and machine.State.Open enforces it.
package cordon

import (
	"context"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/machine"
)

type Cordoner struct {
	Store machine.Store
}

func (c Cordoner) Cordon(_ context.Context, f gpu.DeviceFile, lease time.Duration) error {
	return c.Store.Update(func(s *machine.State) error {
		s.Cordon(f.Path, lease)
		return nil
	})
}

func (c Cordoner) Uncordon(_ context.Context, f gpu.DeviceFile) error {
	return c.Store.Update(func(s *machine.State) error {
		s.Uncordon(f.Path)
		s.RestartCrashLooping()
		return nil
	})
}

func (c Cordoner) Cordoned(_ context.Context, f gpu.DeviceFile) (ok bool, err error) {
	err = c.Store.View(func(s *machine.State) error {
		ok = s.IsCordoned(f.Path)
		return nil
	})
	return ok, err
}

func (c Cordoner) Exempt(context.Context) (func() error, error) {
	err := c.Store.Update(func(s *machine.State) error {
		s.SelfExempt++
		return nil
	})
	release := func() error {
		return c.Store.Update(func(s *machine.State) error {
			s.SelfExempt = max(s.SelfExempt-1, 0)
			return nil
		})
	}
	return release, err
}
