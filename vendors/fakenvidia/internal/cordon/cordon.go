// Package cordon stands in for linux/cordon: the cordoned set lives in the
// machine state instead of a pinned BPF map, and machine.State.Open enforces it.
package cordon

import (
	"context"
	"slices"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/machine"
)

type Cordoner struct {
	Store machine.Store
}

func (c Cordoner) Cordon(_ context.Context, f gpu.DeviceFile) error {
	return c.Store.Update(func(s *machine.State) error {
		if !s.IsCordoned(f.Path) {
			s.Cordoned = append(s.Cordoned, f.Path)
		}
		return nil
	})
}

func (c Cordoner) Uncordon(_ context.Context, f gpu.DeviceFile) error {
	return c.Store.Update(func(s *machine.State) error {
		s.Cordoned = slices.DeleteFunc(s.Cordoned, func(p string) bool { return p == f.Path })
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

// Exempt does nothing: the emulated reset never opens the device file.
func (Cordoner) Exempt(context.Context) (func() error, error) {
	return func() error { return nil }, nil
}
