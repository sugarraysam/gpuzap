// Package fakehost fakes a whole gpu.Host in userspace: the GPUs, the
// processes that hold them, systemd units, containers and cordons, all in one
// state file. It fakes no driver or kernel; its one host today is NVIDIA HGX.
// ASSUMPTIONS.md lists each behaviour it fakes with the source that backs it.
package fakehost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/containers"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/cordon"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/holders"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/machine"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/nvidia"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/nvidia/h100"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/units"
	"github.com/sugarraysam/gpuzap/linux/lock"
	nvidiavendor "github.com/sugarraysam/gpuzap/vendors/nvidia"
)

const (
	ModelH100 = h100.Name

	Persistenced  = nvidia.Persistenced
	FabricManager = nvidia.FabricManager
	DCGM          = nvidia.DCGM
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

func (h Host) HolderPolicy() gpu.HolderPolicy { return nvidiavendor.HolderPolicy() }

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

// Process is an emulated process. Unit and Container are mutually exclusive;
// a Pod process gets a made-up Container when it has none.
type Process struct {
	Command   string
	Unit      string
	Container string
	Pod       *gpu.Pod
}

// Hold starts a process that keeps the given GPUs open.
func (h Host) Hold(p Process, gpus []gpu.Device) (pid int, err error) {
	if p.Pod != nil && p.Container == "" {
		sum := sha256.Sum256([]byte(p.Pod.Namespace + "/" + p.Pod.Name + "/" + p.Pod.Container))
		p.Container = hex.EncodeToString(sum[:])
	}
	proc := machine.Process{Command: p.Command, Unit: p.Unit, Container: p.Container, Pod: p.Pod}
	for _, d := range gpus {
		proc.Paths = append(proc.Paths, d.Info().File.Path)
	}
	err = h.store.Update(func(s *machine.State) error {
		pid, err = s.Open(proc)
		return err
	})
	return pid, err
}

// CrashLooping lists, as namespace/pod/container, the containers in back-off.
func (h Host) CrashLooping() (names []string, err error) {
	err = h.store.View(func(s *machine.State) error {
		for _, p := range s.CrashLooping {
			name := p.Pod.Namespace + "/" + p.Pod.Name + "/" + p.Pod.Container
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		return nil
	})
	return names, err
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

// SetUnit starts or stops a unit the way an operator would, outside gpuzap.
func (h Host) SetUnit(name string, active bool) error {
	return h.store.Update(func(s *machine.State) error {
		if active {
			return s.StartUnit(name)
		}
		return s.StopUnit(name)
	})
}

func (h Host) UnitActive(name string) (active bool, err error) {
	err = h.store.View(func(s *machine.State) error {
		active = s.UnitActive(name)
		return nil
	})
	return active, err
}
