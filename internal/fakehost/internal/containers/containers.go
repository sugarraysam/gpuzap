// Package containers stands in for linux/containers: it stops emulated
// containers instead of talking CRI to a container runtime.
package containers

import (
	"context"
	"time"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/machine"
)

type Runtime struct {
	Store machine.Store
}

func (r Runtime) StopContainer(_ context.Context, id string, _ time.Duration) error {
	return r.Store.Update(func(s *machine.State) error {
		s.Evict(id)
		return s.StopContainer(id)
	})
}

func (r Runtime) RestartPods(context.Context) (pods []gpu.Pod, err error) {
	err = r.Store.Update(func(s *machine.State) error {
		pods = s.RestartEvicted()
		return nil
	})
	return pods, err
}
