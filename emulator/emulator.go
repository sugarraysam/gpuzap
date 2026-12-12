// Package emulator is a fake NVIDIA host. It implements every gpu interface
// against a JSON state file, so separate gpuzap invocations share one host.
// ASSUMPTIONS.md lists how the fake behaves and how sure we are that real
// hardware behaves the same way.
package emulator

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
	"github.com/sugarraysam/gpuzap/gpu"
)

type Emulator struct {
	store store
	now   func() time.Time
}

var (
	_ gpu.Vendor  = (*Emulator)(nil)
	_ gpu.Census  = (*Emulator)(nil)
	_ gpu.Gate    = (*Emulator)(nil)
	_ gpu.Evictor = (*Emulator)(nil)
)

// New returns an emulator backed by path. The host is created with DefaultProfile on first use.
func New(path string) *Emulator {
	return &Emulator{store: store{path: path}, now: time.Now}
}

func (e *Emulator) Path() string { return e.store.path }

// Host wires the emulator into every role of a gpu.Host, with lock for the operation lock.
func (e *Emulator) Host(lock gpu.Lock) gpu.Host {
	return gpu.Host{Vendor: e, Census: e, Gate: e, Evictor: e, Lock: lock}
}

func (e *Emulator) Name() string { return "emulator/nvidia" }

func (e *Emulator) GPUs(context.Context) ([]v1.GPU, error) {
	var out []v1.GPU
	err := e.store.view(func(s *state) error {
		for _, g := range s.GPUs {
			out = append(out, g.GPU)
		}
		return nil
	})
	return out, err
}

func (e *Emulator) Domains(_ context.Context, gpus []v1.GPU) ([]v1.Domain, error) {
	var p Profile
	var all []v1.BDF
	err := e.store.view(func(s *state) error {
		p = s.profile()
		for _, g := range s.GPUs {
			all = append(all, g.BDF)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	switch p.domain {
	case unsupported:
		return nil, fmt.Errorf("%w: %s", gpu.ErrDomainUnsupported, p.domainReason)
	case baseboard:
		return []v1.Domain{{ID: "baseboard", GPUs: all, Reason: p.domainReason}}, nil
	default:
		out := make([]v1.Domain, len(gpus))
		for i, g := range gpus {
			out[i] = v1.Domain{ID: string(g.BDF), GPUs: []v1.BDF{g.BDF}, Reason: p.domainReason}
		}
		return out, nil
	}
}

func (e *Emulator) Snapshot(_ context.Context, g v1.GPU) (v1.Settings, error) {
	var out v1.Settings
	err := e.store.view(func(s *state) error {
		gs, err := s.gpu(g.BDF)
		if err != nil {
			return err
		}
		out = maps.Clone(gs.Settings)
		return nil
	})
	return out, err
}

func (e *Emulator) Apply(_ context.Context, g v1.GPU, settings v1.Settings) error {
	return e.store.update(func(s *state) error {
		gs, err := s.gpu(g.BDF)
		if err != nil {
			return err
		}
		for k := range settings {
			if _, ok := gs.Settings[k]; !ok {
				return fmt.Errorf("emulator: %s has no setting %q", g.Name(), k)
			}
		}
		maps.Copy(gs.Settings, settings)
		return nil
	})
}

// Reset behaves like `nvidia-smi --gpu-reset`: it refuses while anything but a
// vendor daemon holds a GPU in the domain, and wipes settings when it succeeds.
func (e *Emulator) Reset(_ context.Context, d v1.Domain) error {
	return e.store.update(func(s *state) error {
		for _, bdf := range d.GPUs {
			gs, err := s.gpu(bdf)
			if err != nil {
				return err
			}
			if gs.Knobs.ResetFails {
				return fmt.Errorf("GPU %s: unable to reset this GPU: unknown error", bdf)
			}
			for _, p := range s.Procs {
				if slices.Contains(p.GPUs, bdf) && !isVendorUnit(p.Unit) {
					return fmt.Errorf("GPU %s is in use by another client (pid %d %s)", bdf, p.PID, p.Comm)
				}
			}
		}
		prof := s.profile()
		for _, bdf := range d.GPUs {
			gs, _ := s.gpu(bdf)
			gs.Resets++
			gs.Settings = prof.defaultSettings()
			if gs.Knobs.NewUUIDOnReset {
				gs.Generation++
				gs.UUID = fakeUUID(prof.Name, gs.Index, gs.Generation)
			}
			if !gs.Knobs.StickyFault {
				gs.Faults = nil
			}
			gs.Knobs = Knobs{StickyFault: gs.Knobs.StickyFault}
		}
		return nil
	})
}

var vendorUnits = []string{"nvidia-persistenced.service", "nvidia-fabricmanager.service", "nvidia-imex.service"}

func isVendorUnit(name string) bool { return slices.Contains(vendorUnits, name) }

func (e *Emulator) IsVendorHolder(h v1.Holder) bool { return isVendorUnit(h.Unit) }

func (e *Emulator) Holders(_ context.Context, devs []v1.CharDev) ([]v1.Holder, error) {
	var out []v1.Holder
	err := e.store.view(func(s *state) error {
		for _, p := range s.Procs {
			held := s.charDevs(p)
			if !slices.ContainsFunc(held, func(c v1.CharDev) bool {
				return slices.ContainsFunc(devs, c.Same)
			}) {
				continue
			}
			out = append(out, v1.Holder{PID: p.PID, Comm: p.Comm, Unit: p.Unit, Pod: p.Pod, Kernel: p.Kernel, CharDevs: held})
		}
		return nil
	})
	return out, err
}

func (e *Emulator) Cordon(_ context.Context, bdf v1.BDF, reason string) error {
	return e.store.update(func(s *state) error {
		if _, err := s.gpu(bdf); err != nil {
			return err
		}
		if !s.cordoned(bdf) {
			s.Cordons = append(s.Cordons, v1.Cordon{GPU: bdf, Reason: reason, Since: e.now().UTC()})
		}
		return nil
	})
}

func (e *Emulator) Uncordon(_ context.Context, bdf v1.BDF) error {
	return e.store.update(func(s *state) error {
		s.Cordons = slices.DeleteFunc(s.Cordons, func(c v1.Cordon) bool { return c.GPU == bdf })
		return nil
	})
}

func (e *Emulator) Cordons(context.Context) ([]v1.Cordon, error) {
	var out []v1.Cordon
	err := e.store.view(func(s *state) error {
		out = slices.Clone(s.Cordons)
		return nil
	})
	return out, err
}

func (e *Emulator) Evict(_ context.Context, h v1.Holder, gpus []v1.BDF) error {
	if h.Unit == "" {
		return fmt.Errorf("emulator: cannot evict %s: only systemd units can be evicted", h.Owner())
	}
	return e.store.update(func(s *state) error {
		if s.unit(h.Unit) == nil {
			return fmt.Errorf("emulator: unit %s not found", h.Unit)
		}
		s.stopUnit(h.Unit)
		for i := range s.Evictions {
			if s.Evictions[i].Unit == h.Unit {
				s.Evictions[i].GPUs = union(s.Evictions[i].GPUs, gpus)
				return nil
			}
		}
		s.Evictions = append(s.Evictions, v1.Eviction{Unit: h.Unit, GPUs: slices.Clone(gpus), At: e.now().UTC()})
		return nil
	})
}

func (e *Emulator) Restore(_ context.Context, gpus []v1.BDF) ([]v1.Eviction, error) {
	var restored []v1.Eviction
	var errs []error
	err := e.store.update(func(s *state) error {
		s.Evictions = slices.DeleteFunc(s.Evictions, func(ev v1.Eviction) bool {
			if !slices.ContainsFunc(ev.GPUs, func(b v1.BDF) bool { return slices.Contains(gpus, b) }) {
				return false
			}
			if err := s.startUnit(ev.Unit); err != nil {
				errs = append(errs, err)
				return false
			}
			restored = append(restored, ev)
			return true
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return restored, errors.Join(errs...)
}

func (e *Emulator) Evictions(context.Context) ([]v1.Eviction, error) {
	var out []v1.Eviction
	err := e.store.view(func(s *state) error {
		out = slices.Clone(s.Evictions)
		return nil
	})
	return out, err
}

// Init replaces the host with a fresh one of the given profile.
func (e *Emulator) Init(profile string) error {
	s, err := newState(profile)
	if err != nil {
		return err
	}
	return e.store.replace(s)
}

// Hold is a request to open GPUs, as a process, a pod, a systemd unit or a kernel module would.
type Hold struct {
	GPUs   []v1.BDF
	Comm   string
	Unit   string
	Pod    *v1.PodRef
	Kernel string
	Shared bool
}

// Hold opens the GPUs and returns the holder's PID (0 for a kernel holder).
// It fails with gpu.ErrCordoned if any GPU is cordoned, as the gate would.
func (e *Emulator) Hold(h Hold) (int, error) {
	var pid int
	err := e.store.update(func(s *state) error {
		for _, bdf := range h.GPUs {
			if _, err := s.gpu(bdf); err != nil {
				return err
			}
		}
		if h.Unit != "" {
			if s.unit(h.Unit) != nil {
				return fmt.Errorf("emulator: unit %s already exists", h.Unit)
			}
			s.Units = append(s.Units, unit{Name: h.Unit, Comm: h.Comm, GPUs: h.GPUs, Shared: h.Shared})
			if err := s.startUnit(h.Unit); err != nil {
				s.Units = s.Units[:len(s.Units)-1]
				return err
			}
			pid = s.Procs[len(s.Procs)-1].PID
			return nil
		}
		p, err := s.open(proc{Comm: h.Comm, Pod: h.Pod, Kernel: h.Kernel, GPUs: h.GPUs, Shared: h.Shared})
		pid = p.PID
		return err
	})
	return pid, err
}

// Release closes holders: a PID, or a kernel module name. Releasing a unit's process stops the unit.
func (e *Emulator) Release(who string) error {
	return e.store.update(func(s *state) error {
		n := len(s.Procs)
		for _, p := range s.Procs {
			if p.Unit != "" && strconv.Itoa(p.PID) == who {
				s.stopUnit(p.Unit)
				return nil
			}
		}
		s.Procs = slices.DeleteFunc(s.Procs, func(p proc) bool {
			return (p.Kernel == "" && strconv.Itoa(p.PID) == who) || (p.Kernel != "" && p.Kernel == who)
		})
		if len(s.Procs) == n {
			return fmt.Errorf("emulator: no holder %q", who)
		}
		return nil
	})
}

// Fault marks a GPU unhealthy (e.g. an Xid) and arms knobs for its next reset.
func (e *Emulator) Fault(bdf v1.BDF, fault string, k Knobs) error {
	return e.store.update(func(s *state) error {
		gs, err := s.gpu(bdf)
		if err != nil {
			return err
		}
		if fault != "" {
			gs.Faults = append(gs.Faults, fault)
		}
		gs.Knobs = k
		return nil
	})
}

// Heal clears a GPU's faults and knobs.
func (e *Emulator) Heal(bdf v1.BDF) error {
	return e.store.update(func(s *state) error {
		gs, err := s.gpu(bdf)
		if err != nil {
			return err
		}
		gs.Faults, gs.Knobs = nil, Knobs{}
		return nil
	})
}

// Resets returns how many times each GPU was reset.
func (e *Emulator) Resets() (map[v1.BDF]int, error) {
	out := map[v1.BDF]int{}
	err := e.store.view(func(s *state) error {
		for _, g := range s.GPUs {
			out[g.BDF] = g.Resets
		}
		return nil
	})
	return out, err
}

// Dump returns the raw state file, creating the default host if there is none yet.
func (e *Emulator) Dump() ([]byte, error) {
	if err := e.store.update(func(*state) error { return nil }); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(e.store.path)
	return data, err
}

func union(a, b []v1.BDF) []v1.BDF {
	out := slices.Clone(a)
	for _, x := range b {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(x, y v1.BDF) int { return strings.Compare(string(x), string(y)) })
	return out
}
