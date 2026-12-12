package emulator

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
	"github.com/sugarraysam/gpuzap/gpu"
)

type state struct {
	Profile   string        `json:"profile"`
	GPUs      []gpuState    `json:"gpus"`
	Units     []unit        `json:"units"`
	Procs     []proc        `json:"procs"`
	Cordons   []v1.Cordon   `json:"cordons"`
	Evictions []v1.Eviction `json:"evictions"`
	NextPID   int           `json:"nextPID"`
}

type gpuState struct {
	v1.GPU
	Settings   v1.Settings `json:"settings"`
	Resets     int         `json:"resets"`
	Generation int         `json:"generation"`
	Knobs      Knobs       `json:"knobs"`
}

// Knobs inject driver misbehaviour into the next reset.
type Knobs struct {
	ResetFails     bool `json:"resetFails,omitempty"`
	StickyFault    bool `json:"stickyFault,omitempty"`
	NewUUIDOnReset bool `json:"newUUIDOnReset,omitempty"`
}

type unit struct {
	Name   string   `json:"name"`
	Comm   string   `json:"comm"`
	Active bool     `json:"active"`
	GPUs   []v1.BDF `json:"gpus"`
	Shared bool     `json:"shared"`
}

type proc struct {
	PID    int        `json:"pid"`
	Comm   string     `json:"comm"`
	Unit   string     `json:"unit,omitempty"`
	Pod    *v1.PodRef `json:"pod,omitempty"`
	Kernel string     `json:"kernel,omitempty"`
	GPUs   []v1.BDF   `json:"gpus"`
	Shared bool       `json:"shared,omitempty"`
}

func newState(profileName string) (*state, error) {
	p, err := lookupProfile(profileName)
	if err != nil {
		return nil, err
	}
	s := &state{Profile: p.Name, NextPID: 1000}
	all := make([]v1.BDF, len(p.BDFs))
	for i := range p.BDFs {
		s.GPUs = append(s.GPUs, gpuState{GPU: p.gpu(i, 0), Settings: p.configuredSettings()})
		all[i] = p.BDFs[i]
	}
	s.Units = []unit{
		{Name: "nvidia-persistenced.service", Comm: "nvidia-persiste", GPUs: all, Shared: true},
		{Name: "nvidia-dcgm.service", Comm: "nv-hostengine", GPUs: all, Shared: true},
	}
	if p.FabricManager {
		s.Units = append(s.Units, unit{Name: "nvidia-fabricmanager.service", Comm: "nv-fabricmanage", Shared: true})
	}
	for _, u := range s.Units {
		if err := s.startUnit(u.Name); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *state) profile() Profile {
	p, _ := lookupProfile(s.Profile)
	return p
}

func (s *state) gpu(bdf v1.BDF) (*gpuState, error) {
	for i := range s.GPUs {
		if s.GPUs[i].BDF == bdf {
			return &s.GPUs[i], nil
		}
	}
	return nil, fmt.Errorf("emulator: no GPU at %s", bdf)
}

func (s *state) unit(name string) *unit {
	for i := range s.Units {
		if s.Units[i].Name == name {
			return &s.Units[i]
		}
	}
	return nil
}

func (s *state) cordoned(bdf v1.BDF) bool {
	return slices.ContainsFunc(s.Cordons, func(c v1.Cordon) bool { return c.GPU == bdf })
}

// open models open(2) through the gate: a cordoned GPU refuses new opens.
func (s *state) open(p proc) (proc, error) {
	if p.Kernel == "" {
		for _, bdf := range p.GPUs {
			if s.cordoned(bdf) {
				return proc{}, fmt.Errorf("open %s: %w", bdf, gpu.ErrCordoned)
			}
		}
	}
	if p.Kernel != "" {
		p.PID = 0
	} else {
		p.PID = s.NextPID
		s.NextPID++
	}
	s.Procs = append(s.Procs, p)
	return p, nil
}

func (s *state) startUnit(name string) error {
	u := s.unit(name)
	if u == nil {
		return fmt.Errorf("emulator: unit %s not found", name)
	}
	if u.Active {
		return nil
	}
	if _, err := s.open(proc{Comm: u.Comm, Unit: u.Name, GPUs: u.GPUs, Shared: u.Shared}); err != nil {
		return fmt.Errorf("start %s: %w", name, err)
	}
	u.Active = true
	return nil
}

func (s *state) stopUnit(name string) {
	if u := s.unit(name); u != nil {
		u.Active = false
	}
	s.Procs = slices.DeleteFunc(s.Procs, func(p proc) bool { return p.Unit == name })
}

func (s *state) charDevs(p proc) []v1.CharDev {
	var devs []v1.CharDev
	for _, bdf := range p.GPUs {
		if g, err := s.gpu(bdf); err == nil {
			devs = append(devs, g.CharDevs...)
		}
	}
	if p.Shared {
		devs = append(devs, s.profile().shared()...)
	}
	return devs
}

type store struct {
	path string
}

func (st store) view(fn func(*state) error) error {
	return st.locked(func() error {
		s, err := st.load()
		if err != nil {
			return err
		}
		return fn(s)
	})
}

func (st store) update(fn func(*state) error) error {
	return st.locked(func() error {
		s, err := st.load()
		if err != nil {
			return err
		}
		if err := fn(s); err != nil {
			return err
		}
		return st.save(s)
	})
}

func (st store) replace(s *state) error {
	return st.locked(func() error { return st.save(s) })
}

func (st store) locked(fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(st.path), 0o750); err != nil {
		return err
	}
	fh, err := os.OpenFile(st.path+".mu", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer fh.Close()
	if err := syscall.Flock(int(fh.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("flock %s.mu: %w", st.path, err)
	}
	return fn()
}

func (st store) load() (*state, error) {
	data, err := os.ReadFile(st.path)
	if errors.Is(err, fs.ErrNotExist) {
		return newState(DefaultProfile)
	}
	if err != nil {
		return nil, err
	}
	var s state
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("emulator state %s: %w", st.path, err)
	}
	return &s, nil
}

func (st store) save(s *state) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}
