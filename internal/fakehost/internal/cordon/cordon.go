// Package cordon stands in for linux/cordon: the cordoned set lives in the
// machine state instead of a pinned BPF map, and machine.State.Open enforces it.
package cordon

import (
	"context"
	"slices"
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

// Exempt does nothing: the emulated reset never opens the device file.
func (Cordoner) Exempt(context.Context) (func() error, error) {
	return func() error { return nil }, nil
}

// ExemptHolders exempts the holders' processes; the emulator has no cgroups
// and no leases.
func (c Cordoner) ExemptHolders(_ context.Context, holders []gpu.Holder, _ time.Duration) (func() error, error) {
	var pids []int
	for _, h := range holders {
		if h.PID > 0 && !slices.Contains(pids, h.PID) {
			pids = append(pids, h.PID)
		}
	}
	err := c.Store.Update(func(s *machine.State) error {
		s.Exempt = append(s.Exempt, pids...)
		return nil
	})
	release := func() error {
		return c.Store.Update(func(s *machine.State) error {
			s.Exempt = slices.DeleteFunc(s.Exempt, func(pid int) bool { return slices.Contains(pids, pid) })
			return nil
		})
	}
	return release, err
}
