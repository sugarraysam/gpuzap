// Package fakenvidia emulates an NVIDIA HGX host: GPUs, the processes that hold
// them, systemd units and cordons, all in one state file. Each behaviour it
// fakes is listed in ASSUMPTIONS.md with the source that backs it.
package fakenvidia

import (
	"context"
	"fmt"
	"slices"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/linux/lock"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/containers"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/cordon"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/devices/h100"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/holders"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/machine"
	"github.com/sugarraysam/gpuzap/vendors/fakenvidia/internal/units"
	"github.com/sugarraysam/gpuzap/vendors/nvidia"
)

const (
	ModelH100 = h100.Name

	Persistenced  = machine.Persistenced
	FabricManager = machine.FabricManager
	DCGM          = machine.DCGM
)

func Models() []string { return []string{ModelH100} }

var _ gpu.Host = Host{}

type Host struct {
	cordon.Cordoner
	holders.Finder
	units.Manager
	containers.Runtime
	lock.Locker

	store machine.Store
}

func New(statePath string) Host {
	store := machine.Store{Path: statePath}
	return Host{
		Cordoner: cordon.Cordoner{Store: store},
		Finder:   holders.Finder{Store: store},
		Manager:  units.Manager{Store: store},
		Runtime:  containers.Runtime{Store: store},
		Path:     statePath + ".run.lock",
		store:    store,
	}
}

func (h Host) UnitPolicy() gpu.UnitPolicy { return nvidia.UnitPolicy() }

func (h Host) Devices(context.Context) (devices []gpu.Device, err error) {
	err = h.store.View(func(s *machine.State) error {
		for _, g := range s.GPUs {
			switch s.Model {
			case h100.Name:
				devices = append(devices, h100.New(h.store, g))
			default:
				return fmt.Errorf("unknown model %q", s.Model)
			}
		}
		return nil
	})
	return devices, err
}

// Init replaces the emulated machine with count GPUs of model.
func (h Host) Init(model string, count int) error {
	if !slices.Contains(Models(), model) {
		return fmt.Errorf("unknown model %q, want one of %v", model, Models())
	}
	if count < 1 || count > 8 {
		return fmt.Errorf("an HGX baseboard has 1 to 8 GPUs, not %d", count)
	}
	return h.store.Save(machine.New(model, count))
}

// Process is an emulated process. Unit and Container are mutually exclusive.
type Process struct {
	Command   string
	Unit      string
	Container string
}

// Hold starts a process that keeps the given GPUs open.
func (h Host) Hold(p Process, gpus []gpu.Device) (pid int, err error) {
	proc := machine.Process{Command: p.Command, Unit: p.Unit, Container: p.Container}
	for _, d := range gpus {
		proc.Paths = append(proc.Paths, d.Info().File.Path)
	}
	err = h.store.Update(func(s *machine.State) error {
		pid, err = s.Open(proc)
		return err
	})
	return pid, err
}

func (h Host) Release(pid int) error {
	return h.store.Update(func(s *machine.State) error { return s.Kill(pid) })
}

// Fault is what Inject does to a GPU.
type Fault struct {
	Unhealthy bool // Health fails until the next reset.
	Broken    bool // Health fails, even after a reset.
	FailReset bool // The next reset returns an error.
}

func (h Host) Inject(d gpu.Device, f Fault) error {
	return h.store.Update(func(s *machine.State) error {
		for i := range s.GPUs {
			g := &s.GPUs[i]
			if g.Name() != d.Info().Name {
				continue
			}
			g.Unhealthy = g.Unhealthy || f.Unhealthy
			g.Broken = g.Broken || f.Broken
			g.FailNextReset = g.FailNextReset || f.FailReset
			return nil
		}
		return fmt.Errorf("no %s", d.Info().Name)
	})
}

// ResetCount is how many times the device has been reset.
func (h Host) ResetCount(d gpu.Device) (n int, err error) {
	err = h.store.View(func(s *machine.State) error {
		for _, g := range s.GPUs {
			if g.Name() == d.Info().Name {
				n = g.Resets
				return nil
			}
		}
		return fmt.Errorf("no %s", d.Info().Name)
	})
	return n, err
}

func (h Host) UnitActive(name string) (active bool, err error) {
	err = h.store.View(func(s *machine.State) error {
		active = s.UnitActive(name)
		return nil
	})
	return active, err
}
