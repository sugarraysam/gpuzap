// Package containers stands in for linux/containers: it stops emulated
// containers instead of talking CRI to a container runtime.
package containers

import (
	"context"
	"time"

	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/machine"
)

type Runtime struct {
	Store machine.Store
}

func (r Runtime) StopContainer(ctx context.Context, id string, _ time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.Store.Update(func(s *machine.State) error { return s.StopContainer(id) })
}
