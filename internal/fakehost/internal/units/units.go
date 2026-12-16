// Package units stands in for linux/units and linux/modules: it starts and
// stops the emulated daemons and kernel modules, and starts or loads only
// those it stopped or unloaded.
package units

import (
	"context"

	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/machine"
)

type Manager struct {
	Store machine.Store
}

func (m Manager) StopUnit(_ context.Context, name string) error {
	return m.Store.Update(func(s *machine.State) error { return s.StopUnitForGpuzap(name) })
}

func (m Manager) StartUnit(_ context.Context, name string) error {
	return m.Store.Update(func(s *machine.State) error { return s.StartUnitForGpuzap(name) })
}

func (m Manager) UnloadModule(_ context.Context, name string) error {
	return m.Store.Update(func(s *machine.State) error {
		s.UnloadModuleForGpuzap(name)
		return nil
	})
}

func (m Manager) LoadModule(_ context.Context, name string) error {
	return m.Store.Update(func(s *machine.State) error {
		s.LoadModuleForGpuzap(name)
		return nil
	})
}
