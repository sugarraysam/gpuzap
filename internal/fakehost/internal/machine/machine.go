// Package machine is the state behind fakehost: its GPUs, the processes
// holding them, its systemd units and its cordons. State lives in one
// JSON file so that separate gpuzap commands see the same machine.
package machine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/renameio/v2"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakehost/internal/nvidia"
	"github.com/sugarraysam/gpuzap/internal/gate"
	"github.com/sugarraysam/gpuzap/internal/nvidiadrm"
)

type State struct {
	Model string
	// Driver and Kernel are the versions the host reports (ASSUMPTIONS.md A20).
	Driver       string `json:",omitempty"`
	Kernel       string `json:",omitempty"`
	GPUs         []GPU
	Processes    []Process
	CrashLooping []Process `json:",omitempty"`
	Units        []Unit
	Cordons      []Cordon
	Modules      []Module `json:",omitempty"`
	// Evicted are the pod containers gpuzap stopped.
	Evicted []Evicted `json:",omitempty"`
	// SelfExempt counts the gpuzap runs exempt from the cordon.
	SelfExempt int `json:",omitempty"`
	NextPID    int
}

// Evicted is a pod container gpuzap stopped, and the device files it held.
type Evicted struct {
	gpu.Pod
	Held []string `json:",omitempty"`
}

// Module is a kernel module, loaded or not.
type Module struct {
	Name   string
	Loaded bool
	Params map[string]string `json:",omitempty"`
	// UnloadedByGpuzap marks a module gpuzap unloaded and may load again.
	UnloadedByGpuzap bool `json:",omitempty"`
}

func (s *State) module(name string) *Module {
	for i := range s.Modules {
		if s.Modules[i].Name == name {
			return &s.Modules[i]
		}
	}
	s.Modules = append(s.Modules, Module{Name: name})
	return &s.Modules[len(s.Modules)-1]
}

// LoadModule loads a module the way an operator would, outside gpuzap.
func (s *State) LoadModule(name string, params map[string]string) {
	m := s.module(name)
	m.Loaded, m.Params, m.UnloadedByGpuzap = true, params, false
}

// UnloadModule unloads a module the way an operator would, outside gpuzap.
func (s *State) UnloadModule(name string) {
	m := s.module(name)
	m.Loaded, m.UnloadedByGpuzap = false, false
}

// UnloadModuleForGpuzap unloads a loaded module and marks it as unloaded by gpuzap.
func (s *State) UnloadModuleForGpuzap(name string) {
	if m := s.module(name); m.Loaded {
		m.Loaded, m.UnloadedByGpuzap = false, true
	}
}

// LoadModuleForGpuzap loads the module, with its old parameters, only if gpuzap unloaded it.
func (s *State) LoadModuleForGpuzap(name string) {
	if m := s.module(name); m.UnloadedByGpuzap {
		m.Loaded, m.UnloadedByGpuzap = true, false
	}
}

// DRMBlocks reports whether nvidia-drm holds every GPU in a way a reset
// counts (ASSUMPTIONS.md A21).
func (s *State) DRMBlocks() bool {
	var m Module
	if i := slices.IndexFunc(s.Modules, func(x Module) bool { return x.Name == nvidiadrm.Module }); i >= 0 {
		m = s.Modules[i]
	}
	v, _ := gate.Parse(s.Driver)
	return nvidiadrm.Blocks(m.Loaded, m.Params["modeset"] == "Y" || m.Params["modeset"] == "1", v)
}

// Cordon is a cordoned device file. A zero Lapses never lapses.
type Cordon struct {
	Path   string
	Lapses time.Time `json:",omitzero"`
}

type GPU struct {
	Index         int
	UUID          string
	PCIAddress    string
	Unhealthy     bool `json:",omitempty"`
	Broken        bool `json:",omitempty"`
	FailNextReset bool `json:",omitempty"`
	Resets        int
}

func (g GPU) Name() string { return "gpu" + strconv.Itoa(g.Index) }

func (g GPU) File() gpu.DeviceFile {
	return nvidia.File(g.Index)
}

type Process struct {
	PID       int
	Command   string
	Unit      string   `json:",omitempty"`
	Container string   `json:",omitempty"`
	Pod       *gpu.Pod `json:",omitempty"`
	Paths     []string
	// Allocated are the GPUs of a container that starts on those it can open
	// and skips the cordoned ones; nil for one that fails on them (A15, A22).
	Allocated []string `json:",omitempty"`
}

type Unit struct {
	Name    string
	Command string
	Enabled bool
	Active  bool
	// StoppedByGpuzap marks a unit gpuzap stopped and may start again.
	StoppedByGpuzap bool `json:",omitempty"`
	// OpensGPUs is true for daemons that open every GPU they are allowed to.
	OpensGPUs bool
}

// New builds a machine with count GPUs of model and the NVIDIA daemons running.
func New(model string, count int) *State {
	s := &State{Model: model, NextPID: 1000}
	for i := range count {
		sum := sha256.Sum256([]byte(model + strconv.Itoa(i)))
		s.GPUs = append(s.GPUs, GPU{
			Index:      i,
			UUID:       fmt.Sprintf("GPU-%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16]),
			PCIAddress: fmt.Sprintf("0000:%02x:00.0", i+1),
		})
	}
	for _, d := range nvidia.Daemons() {
		s.Units = append(s.Units, Unit{Name: d.Unit, Command: d.Command, Enabled: true, OpensGPUs: d.OpensGPUs})
	}
	for _, u := range s.Units {
		_ = s.StartUnit(u.Name)
	}
	return s
}

func (s *State) GPU(index int) (*GPU, error) {
	if index < 0 || index >= len(s.GPUs) {
		return nil, fmt.Errorf("no gpu%d", index)
	}
	return &s.GPUs[index], nil
}

func (s *State) IsCordoned(path string) bool {
	return slices.ContainsFunc(s.Cordons, func(c Cordon) bool {
		return c.Path == path && (c.Lapses.IsZero() || time.Now().Before(c.Lapses))
	})
}

// Cordon cordons path, or renews its cordon, until lease from now; a zero
// lease never lapses.
func (s *State) Cordon(path string, lease time.Duration) {
	s.Uncordon(path)
	c := Cordon{Path: path}
	if lease > 0 {
		c.Lapses = time.Now().Add(lease)
	}
	s.Cordons = append(s.Cordons, c)
}

func (s *State) Uncordon(path string) {
	s.Cordons = slices.DeleteFunc(s.Cordons, func(c Cordon) bool { return c.Path == path })
}

// Open starts a process holding paths, refusing cordoned ones as the kernel would.
func (s *State) Open(p Process) (int, error) {
	for _, path := range p.Paths {
		if s.IsCordoned(path) {
			return 0, fmt.Errorf("open %s: %w", path, syscall.EBUSY)
		}
	}
	p.PID = s.NextPID
	s.NextPID++
	s.Processes = append(s.Processes, p)
	return p.PID, nil
}

func (s *State) Kill(pid int) error {
	n := len(s.Processes)
	s.Processes = slices.DeleteFunc(s.Processes, func(p Process) bool { return p.PID == pid })
	if len(s.Processes) == n {
		return fmt.Errorf("no process %d", pid)
	}
	return nil
}

// StopContainer kills a container; the emulated kubelet restarts a pod's
// container (ASSUMPTIONS.md A13-A15).
func (s *State) StopContainer(id string) error {
	var stopped []Process
	s.Processes = slices.DeleteFunc(s.Processes, func(p Process) bool {
		if p.Container == id {
			stopped = append(stopped, p)
			return true
		}
		return false
	})
	if len(stopped) == 0 {
		return fmt.Errorf("no running container %s", id)
	}
	if stopped[0].Pod == nil {
		return nil
	}
	restarted := restartedID(id)
	for i := range stopped {
		stopped[i].Container = restarted
	}
	s.restart(stopped)
	return nil
}

func restartedID(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])
}

// restart starts a container, or parks it in back-off if it opens a cordoned GPU.
func (s *State) restart(container []Process) {
	if slices.ContainsFunc(container, func(p Process) bool { return p.Allocated == nil && slices.ContainsFunc(p.Paths, s.IsCordoned) }) {
		s.CrashLooping = append(s.CrashLooping, container...)
		return
	}
	for _, p := range container {
		if p.Allocated != nil {
			p.Paths = slices.DeleteFunc(slices.Clone(p.Allocated), s.IsCordoned)
		}
		_, _ = s.Open(p)
	}
}

func (s *State) Evict(id string) {
	i := slices.IndexFunc(s.Processes, func(p Process) bool { return p.Container == id && p.Pod != nil })
	if i < 0 {
		return
	}
	pod := *s.Processes[i].Pod
	if !slices.ContainsFunc(s.Evicted, func(e Evicted) bool { return e.UID == pod.UID && e.Container == pod.Container }) {
		s.Evicted = append(s.Evicted, Evicted{Pod: pod, Held: s.heldBy(id)})
	}
}

func (s *State) heldBy(container string) []string {
	var held []string
	for _, p := range s.Processes {
		if p.Container != container {
			continue
		}
		for _, path := range p.Paths {
			if !slices.Contains(held, path) {
				held = append(held, path)
			}
		}
	}
	return held
}

// RestartEvicted stops the running container of each pod gpuzap evicted, so
// the emulated kubelet starts it again, and forgets them all. A container
// holding again every file it held is left running (ASSUMPTIONS.md A25).
func (s *State) RestartEvicted() []gpu.Pod {
	var restarted []gpu.Pod
	for _, e := range s.Evicted {
		pod := e.Pod
		i := slices.IndexFunc(s.Processes, func(p Process) bool {
			return p.Pod != nil && p.Pod.UID == pod.UID && p.Pod.Container == pod.Container
		})
		switch {
		case i >= 0 && !pod.Waiting && len(e.Held) > 0 && holdsAll(s.heldBy(s.Processes[i].Container), e.Held):
			pod.Reopened = true
			restarted = append(restarted, pod)
		case i >= 0 && !pod.Waiting:
			if s.StopContainer(s.Processes[i].Container) == nil {
				restarted = append(restarted, pod)
			}
		case pod.Waiting:
			restarted = append(restarted, pod)
		}
	}
	s.Evicted = nil
	return restarted
}

func holdsAll(now, held []string) bool {
	for _, f := range held {
		if !slices.Contains(now, f) {
			return false
		}
	}
	return true
}

// Persist has nvidia-persistenced open the GPU, as nvidia-smi -pm 1 asks it
// to (ASSUMPTIONS.md A22).
func (s *State) Persist(index int) error {
	path := s.GPUs[index].File().Path
	if s.IsCordoned(path) {
		return fmt.Errorf("open %s: %w", path, syscall.EBUSY)
	}
	running := false
	for i := range s.Processes {
		if p := &s.Processes[i]; p.Command == nvidia.ResetTolerates {
			running = true
			if !slices.Contains(p.Paths, path) {
				p.Paths = append(p.Paths, path)
			}
		}
	}
	if !running {
		return fmt.Errorf("%s is not running: %w", nvidia.ResetTolerates, errors.ErrUnsupported)
	}
	return nil
}

// RestartCrashLooping runs at uncordon, where a real kubelet waits out its
// back-off (A15): an evicted pod it restarts is marked Waiting, since gpuzap
// found no container of it to restart.
func (s *State) RestartCrashLooping() {
	waiting := s.CrashLooping
	s.CrashLooping = nil
	for i, e := range s.Evicted {
		if slices.ContainsFunc(waiting, func(p Process) bool { return p.Pod.UID == e.UID && p.Pod.Container == e.Container }) {
			s.Evicted[i].Waiting = true
		}
	}
	byContainer := map[string][]Process{}
	var order []string
	for _, p := range waiting {
		if byContainer[p.Container] == nil {
			order = append(order, p.Container)
		}
		byContainer[p.Container] = append(byContainer[p.Container], p)
	}
	for _, id := range order {
		s.restart(byContainer[id])
	}
}

func (s *State) unit(name string) *Unit {
	for i := range s.Units {
		if s.Units[i].Name == name {
			return &s.Units[i]
		}
	}
	return nil
}

func (s *State) UnitActive(name string) bool {
	u := s.unit(name)
	return u != nil && u.Active
}

func (s *State) StopUnit(name string) error {
	u := s.unit(name)
	if u == nil {
		return fmt.Errorf("unit %s not found", name)
	}
	u.Active = false
	s.Processes = slices.DeleteFunc(s.Processes, func(p Process) bool { return p.Unit == name })
	return nil
}

// StopUnitForGpuzap stops a running unit and marks it as stopped by gpuzap.
func (s *State) StopUnitForGpuzap(name string) error {
	u := s.unit(name)
	if u == nil || !u.Active {
		return nil
	}
	u.StoppedByGpuzap = true
	return s.StopUnit(name)
}

// StartUnitForGpuzap starts the unit only if gpuzap stopped it.
func (s *State) StartUnitForGpuzap(name string) error {
	u := s.unit(name)
	if u == nil || !u.StoppedByGpuzap {
		return nil
	}
	u.StoppedByGpuzap = false
	return s.StartUnit(name)
}

// StartUnit starts an enabled unit. A daemon that opens GPUs skips the
// cordoned ones instead of failing.
func (s *State) StartUnit(name string) error {
	u := s.unit(name)
	if u == nil || !u.Enabled || u.Active {
		return nil
	}
	u.Active = true
	if !u.OpensGPUs {
		return nil
	}
	p := Process{Command: u.Command, Unit: u.Name}
	for _, g := range s.GPUs {
		if path := g.File().Path; !s.IsCordoned(path) {
			p.Paths = append(p.Paths, path)
		}
	}
	_, err := s.Open(p)
	return err
}

// Reset resets the GPUs at indices together, the way nvidia-smi -r does.
func (s *State) Reset(indices ...int) error {
	for _, i := range indices {
		g, err := s.GPU(i)
		if err != nil {
			return err
		}
		if s.DRMBlocks() {
			return fmt.Errorf("%s: In use by another client", g.Name())
		}
		for _, p := range s.Processes {
			if p.Command != nvidia.ResetTolerates && slices.Contains(p.Paths, g.File().Path) {
				return fmt.Errorf("%s is currently being used by pid %d (%s)", g.Name(), p.PID, p.Command)
			}
		}
	}
	for _, i := range indices {
		if g := &s.GPUs[i]; g.FailNextReset {
			g.FailNextReset = false
			return fmt.Errorf("%s: GPU reset failed", g.Name())
		}
	}
	for _, i := range indices {
		g := &s.GPUs[i]
		g.Resets++
		g.Unhealthy = false
		if path := g.File().Path; s.IsCordoned(path) {
			s.dropTolerated(path)
		}
	}
	return nil
}

// dropTolerated takes path from the holder a reset tolerates: it closes the
// GPU for the reset and cannot reopen it through the cordon (ASSUMPTIONS.md A19).
func (s *State) dropTolerated(path string) {
	for i := range s.Processes {
		if p := &s.Processes[i]; p.Command == nvidia.ResetTolerates {
			p.Paths = slices.DeleteFunc(p.Paths, func(q string) bool { return q == path })
		}
	}
}

func (s *State) Health(index int) error {
	g, err := s.GPU(index)
	if err != nil {
		return err
	}
	if g.Unhealthy || g.Broken {
		return errors.New("emulated fault")
	}
	// The health query opens the GPU (ASSUMPTIONS.md A23).
	if s.IsCordoned(g.File().Path) && s.SelfExempt == 0 {
		return errors.New("no devices were found: the GPU is cordoned")
	}
	return nil
}

// Store loads and saves State under a file lock.
type Store struct {
	Path string
}

var ErrNotInitialized = errors.New("emulator not initialized: run gpuzap emulator init")

func (s Store) View(fn func(*State) error) error {
	return s.locked(false, false, fn)
}

func (s Store) Update(fn func(*State) error) error {
	return s.locked(true, false, fn)
}

// Save replaces the whole machine, creating the file if needed.
func (s Store) Save(st *State) error {
	return s.locked(true, true, func(cur *State) error {
		*cur = *st
		return nil
	})
}

func (s Store) locked(write, create bool, fn func(*State) error) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o750); err != nil {
		return err
	}
	lock := flock.New(s.Path + ".lock")
	if err := lock.Lock(); err != nil {
		return err
	}
	defer lock.Unlock() //nolint:errcheck // released on close anyway

	st := &State{}
	data, err := os.ReadFile(s.Path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, st); err != nil {
			return fmt.Errorf("read %s: %w", s.Path, err)
		}
	case errors.Is(err, os.ErrNotExist):
		st = nil
	default:
		return err
	}
	if st == nil {
		if !create {
			return ErrNotInitialized
		}
		st = &State{}
	}
	if err := fn(st); err != nil {
		return err
	}
	if !write {
		return nil
	}
	data, err = json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return renameio.WriteFile(s.Path, append(data, '\n'), 0o644)
}
