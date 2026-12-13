// Package units stands in for linux/units: it starts and stops the
// emulated daemons instead of talking to systemd.
package units

import (
	"context"

	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/machine"
)

type Manager struct {
	Store machine.Store
}

func (m Manager) StopUnit(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.Store.Update(func(s *machine.State) error { return s.StopUnit(name) })
}

func (m Manager) StartUnit(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.Store.Update(func(s *machine.State) error { return s.StartUnit(name) })
}
