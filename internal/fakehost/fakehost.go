// Package fakehost fakes a whole gpu.Host in userspace: the GPUs, the
// processes that hold them, systemd units, containers and cordons, all in one
// state file. It fakes no driver or kernel; its one host today is NVIDIA HGX.
// ASSUMPTIONS.md lists each behaviour it fakes with the source that backs it.
package fakehost

import (
	"cmp"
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
	"github.com/sugarraysam/gpuzap/internal/gate"
	"github.com/sugarraysam/gpuzap/internal/nvidiadrm"
	"github.com/sugarraysam/gpuzap/linux/lock"
	nvidiavendor "github.com/sugarraysam/gpuzap/vendors/nvidia"
)

const (
	ModelH100 = h100.Name

	DefaultDriver = "580.159.03"
	DefaultKernel = "6.12.94"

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

// Config is the machine Init emulates. Empty versions take the defaults.
type Config struct {
	Model  string
	GPUs   int
	Driver string
	Kernel string
}

// Init replaces the emulated machine.
func (h Host) Init(c Config) error {
	if !slices.Contains(Models(), c.Model) {
		return fmt.Errorf("unknown model %q, want one of %v", c.Model, Models())
	}
	if c.GPUs < 1 || c.GPUs > 8 {
		return fmt.Errorf("an HGX baseboard has 1 to 8 GPUs, not %d", c.GPUs)
	}
	s := machine.New(c.Model, c.GPUs)
	s.Driver, s.Kernel = cmp.Or(c.Driver, DefaultDriver), cmp.Or(c.Kernel, DefaultKernel)
	for _, v := range []string{s.Driver, s.Kernel} {
		if _, err := gate.Parse(v); err != nil {
			return err
		}
	}
	return h.store.Save(s)
}

func (h Host) Inspect(context.Context) (info gpu.HostInfo, err error) {
	err = h.store.View(func(s *machine.State) error {
		v, err := gate.Parse(cmp.Or(s.Driver, DefaultDriver))
		if err != nil {
			return err
		}
		info = gpu.HostInfo{
			Kernel: cmp.Or(s.Kernel, DefaultKernel),
			Driver: gpu.DriverInfo{Name: "nvidia", Version: v.String(), Gates: gate.Statuses(v, nvidiadrm.ResetAware)},
		}
		return nil
	})
	return info, err
}

// Process is an emulated process. Unit and Container are mutually exclusive;
// a Pod process gets a made-up Container when it has none.
type Process struct {
	Command   string
	Unit      string
	Container string
	Pod       *gpu.Pod
	// SkipsCordoned makes a pod's container, when the kubelet restarts it,
	// start on the GPUs it can open instead of failing on a cordoned one.
	SkipsCordoned bool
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
	if p.SkipsCordoned {
		proc.Allocated = proc.Paths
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

// SetModule loads or unloads a kernel module the way an operator would,
// outside gpuzap. Params apply to a load.
func (h Host) SetModule(name string, loaded bool, params map[string]string) error {
	return h.store.Update(func(s *machine.State) error {
		if loaded {
			s.LoadModule(name, params)
		} else {
			s.UnloadModule(name)
		}
		return nil
	})
}

// ModuleLoaded reports whether the module is loaded.
func (h Host) ModuleLoaded(name string) (loaded bool, err error) {
	err = h.store.View(func(s *machine.State) error {
		for _, m := range s.Modules {
			if m.Name == name {
				loaded = m.Loaded
			}
		}
		return nil
	})
	return loaded, err
}
