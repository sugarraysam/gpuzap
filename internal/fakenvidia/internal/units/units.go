// Package units stands in for linux/units: it starts and stops the
// emulated daemons instead of talking to systemd, and starts only those it
// stopped.
package units

import (
	"context"

	"github.com/sugarraysam/gpuzap/internal/fakenvidia/internal/machine"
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
