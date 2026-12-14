// Package containers stands in for linux/containers: it stops emulated
// containers instead of talking CRI to a container runtime.
package containers

import (
	"context"
	"time"

	"github.com/sugarraysam/gpuzap/internal/fakenvidia/internal/machine"
)

type Runtime struct {
	Store machine.Store
}

func (r Runtime) StopContainer(_ context.Context, id string, _ time.Duration) error {
	return r.Store.Update(func(s *machine.State) error { return s.StopContainer(id) })
}
