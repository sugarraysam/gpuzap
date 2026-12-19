package drain_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakehost"
)

type emulator struct {
	t    *testing.T
	host fakehost.Host
	view gpu.Host
	out  *bytes.Buffer
}

// oneGroup puts every emulated GPU in one reset group, the way an XGMI hive
// resets together. The fake still resets only the device Reset is called on.
type oneGroup struct{ fakehost.Host }

const lockNotice = `level=INFO msg="waiting for another gpuzap run to release the host lock"` + "\n"

// testLogger writes records without their time, so tests can compare them.
func testLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}))
}

func (h oneGroup) Devices(ctx context.Context) ([]gpu.Device, error) {
	all, err := h.Host.Devices(ctx)
	for i, d := range all {
		all[i] = grouped{d}
	}
	return all, err
}

type grouped struct{ gpu.Device }

func (g grouped) Info() gpu.DeviceInfo {
	info := g.Device.Info()
	info.ResetGroup = "hive"
	return info
}

func newEmulator(t *testing.T) *emulator {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	host := fakehost.New(path)
	e := &emulator{t: t, host: host, view: host, out: &bytes.Buffer{}}
	require.NoError(t, e.host.Init(fakehost.Config{Model: fakehost.ModelH100, GPUs: 8}))
	return e
}

func (e *emulator) helper() drain.Helper {
	return drain.Helper{Host: e.view, Log: testLogger(e.out), Timeout: time.Second, PollInterval: time.Millisecond}
}

func (e *emulator) gpus(names ...string) []gpu.Device {
	e.t.Helper()
	all, err := e.view.Devices(e.t.Context())
	require.NoError(e.t, err)
	picked, err := drain.Select(all, names)
	require.NoError(e.t, err)
	return picked
}

func (e *emulator) cordoned() []string {
	e.t.Helper()
	var paths []string
	for _, d := range e.gpus("all") {
		ok, err := e.host.Cordoned(e.t.Context(), d.Info().File)
		require.NoError(e.t, err)
		if ok {
			paths = append(paths, d.Info().File.Path)
		}
	}
	return paths
}

func (e *emulator) dcgmActive() bool {
	e.t.Helper()
	active, err := e.host.UnitActive(fakehost.DCGM)
	require.NoError(e.t, err)
	return active
}

func (e *emulator) workload(name string) {
	e.t.Helper()
	_, err := e.host.Hold(fakehost.Process{Command: "python", Container: "0123456789abcdef"}, e.gpus(name))
	require.NoError(e.t, err)
}

func (e *emulator) resets() []int {
	e.t.Helper()
	var out []int
	for _, d := range e.gpus("all") {
		n, err := e.host.ResetCount(d)
		require.NoError(e.t, err)
		out = append(out, n)
	}
	return out
}

func TestReset(t *testing.T) {
	drained := func(names ...string) func(e *emulator) {
		return func(e *emulator) { require.NoError(e.t, e.helper().Drain(e.t.Context(), e.gpus(names...), false)) }
	}
	tests := []struct {
		name         string
		oneGroup     bool
		setup        func(e *emulator)
		reset        []string
		dryRun       bool
		wantErr      string
		wantResets   []int
		wantCordoned []string
		wantOut      string
	}{
		{
			name:         "a drained GPU resets and stays cordoned",
			setup:        drained("gpu3"),
			reset:        []string{"gpu3"},
			wantResets:   []int{0, 0, 0, 1, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
			wantOut:      "level=INFO msg=reset gpus=[gpu3]\n",
		},
		{
			name:       "a GPU that is not cordoned refuses",
			reset:      []string{"gpu3"},
			wantErr:    "gpu3 is not cordoned",
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name: "a cordoned GPU still held refuses",
			setup: func(e *emulator) {
				e.workload("gpu3")
				require.NoError(e.t, e.helper().Cordon(e.t.Context(), e.gpus("gpu3")))
			},
			reset:        []string{"gpu3"},
			wantErr:      "cannot reset: gpu3 held by pid 1001 (nv-hostengine) in unit nvidia-dcgm.service; gpu3 held by pid 1002 (python) in container 0123456789ab: drain it first",
			wantResets:   []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name:         "part of a reset group refuses before changing anything",
			oneGroup:     true,
			setup:        drained("gpu3"),
			reset:        []string{"gpu3"},
			wantErr:      "cannot reset gpu3 without gpu0, gpu1, gpu2, gpu4, gpu5, gpu6, gpu7: they reset together",
			wantResets:   []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name:       "dry run of part of a reset group refuses too",
			oneGroup:   true,
			reset:      []string{"gpu3"},
			dryRun:     true,
			wantErr:    "name every GPU of the reset group, or all",
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name:         "a whole reset group resets once",
			oneGroup:     true,
			setup:        drained("all"),
			reset:        []string{"all"},
			wantResets:   []int{1, 0, 0, 0, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia0", "/dev/nvidia1", "/dev/nvidia2", "/dev/nvidia3", "/dev/nvidia4", "/dev/nvidia5", "/dev/nvidia6", "/dev/nvidia7"},
		},
		{
			name: "a failed reset says so",
			setup: func(e *emulator) {
				require.NoError(e.t, e.host.Inject(e.gpus("gpu3")[0], fakehost.Fault{FailReset: true}))
				drained("gpu3")(e)
			},
			reset:        []string{"gpu3"},
			wantErr:      "reset gpu3: gpu3: GPU reset failed",
			wantResets:   []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name: "a GPU still unhealthy after the reset says so",
			setup: func(e *emulator) {
				require.NoError(e.t, e.host.Inject(e.gpus("gpu3")[0], fakehost.Fault{Broken: true}))
				drained("gpu3")(e)
			},
			reset:        []string{"gpu3"},
			wantErr:      "gpu3 unhealthy after reset: emulated fault",
			wantResets:   []int{0, 0, 0, 1, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name: "a reset clears an unhealthy GPU",
			setup: func(e *emulator) {
				require.NoError(e.t, e.host.Inject(e.gpus("gpu3")[0], fakehost.Fault{Unhealthy: true}))
				drained("gpu3")(e)
			},
			reset:        []string{"gpu3"},
			wantResets:   []int{0, 0, 0, 1, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name:         "dry run changes nothing",
			setup:        drained("gpu3"),
			reset:        []string{"gpu3"},
			dryRun:       true,
			wantResets:   []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
			wantOut:      `level=INFO msg="would reset" gpus=[gpu3] dry_run=true` + "\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			if tt.oneGroup {
				e.view = oneGroup{e.host}
			}
			if tt.setup != nil {
				tt.setup(e)
			}
			e.out.Reset()

			err := e.helper().Reset(t.Context(), e.gpus(tt.reset...), drain.ResetOptions{DryRun: tt.dryRun})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantResets, e.resets())
			require.ElementsMatch(t, tt.wantCordoned, e.cordoned())
			if tt.wantOut != "" {
				require.Equal(t, tt.wantOut, e.out.String())
			}
		})
	}
}

func TestResetWithDrain(t *testing.T) {
	cordoned := func(names ...string) func(e *emulator) {
		return func(e *emulator) { require.NoError(e.t, e.helper().Cordon(e.t.Context(), e.gpus(names...))) }
	}
	blocked := func(e *emulator) { e.workload("gpu3") }
	hookFailed := errors.New("hook failed")
	all := []drain.Phase{drain.PhaseLock, drain.PhaseCordon, drain.PhaseDrain, drain.PhaseReset, drain.PhaseHealth, drain.PhaseAfterReset, drain.PhaseUncordon}
	tests := []struct {
		name         string
		oneGroup     bool
		setup        func(e *emulator)
		reset        []string
		dryRun       bool
		afterErr     error
		wantErr      string
		wantResets   []int
		wantCordoned []string
		wantDCGM     bool
		wantPhases   []drain.Phase
		wantHookSaw  []string
	}{
		{
			name:        "drains, resets, runs the hook still cordoned, and reopens",
			reset:       []string{"gpu3"},
			wantResets:  []int{0, 0, 0, 1, 0, 0, 0, 0},
			wantDCGM:    true,
			wantPhases:  all,
			wantHookSaw: []string{"/dev/nvidia3"},
		},
		{
			name:        "reopens a GPU cordoned before the run once it reset",
			setup:       cordoned("gpu2"),
			reset:       []string{"gpu2", "gpu3"},
			wantResets:  []int{0, 0, 1, 1, 0, 0, 0, 0},
			wantDCGM:    true,
			wantPhases:  all,
			wantHookSaw: []string{"/dev/nvidia2", "/dev/nvidia3"},
		},
		{
			name:       "a refused drain reopens the GPU and resets nothing",
			setup:      blocked,
			reset:      []string{"gpu3"},
			wantErr:    "cannot drain: gpu3 held by pid 1002 (python) in container 0123456789ab",
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantDCGM:   true,
			wantPhases: []drain.Phase{drain.PhaseLock, drain.PhaseCordon, drain.PhaseDrain, drain.PhaseUncordon},
		},
		{
			name: "a refused drain leaves cordoned a GPU cordoned before the run",
			setup: func(e *emulator) {
				blocked(e)
				cordoned("gpu2")(e)
			},
			reset:        []string{"gpu2", "gpu3"},
			wantErr:      "cannot drain: gpu3 held by pid 1002 (python)",
			wantResets:   []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia2"},
			wantDCGM:     true,
			wantPhases:   []drain.Phase{drain.PhaseLock, drain.PhaseCordon, drain.PhaseDrain, drain.PhaseUncordon},
		},
		{
			name:       "part of a reset group refuses before cordoning",
			oneGroup:   true,
			reset:      []string{"gpu3"},
			wantErr:    "name every GPU of the reset group, or all",
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantDCGM:   true,
			wantPhases: []drain.Phase{drain.PhaseLock},
		},
		{
			name: "a failed reset leaves the GPU cordoned",
			setup: func(e *emulator) {
				require.NoError(e.t, e.host.Inject(e.gpus("gpu3")[0], fakehost.Fault{FailReset: true}))
			},
			reset:        []string{"gpu3"},
			wantErr:      "reset gpu3: gpu3: GPU reset failed",
			wantResets:   []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
			wantPhases:   []drain.Phase{drain.PhaseLock, drain.PhaseCordon, drain.PhaseDrain, drain.PhaseReset},
		},
		{
			name: "a GPU unhealthy after the reset stays cordoned",
			setup: func(e *emulator) {
				require.NoError(e.t, e.host.Inject(e.gpus("gpu3")[0], fakehost.Fault{Broken: true}))
			},
			reset:        []string{"gpu3"},
			wantErr:      "gpu3 unhealthy after reset: emulated fault",
			wantResets:   []int{0, 0, 0, 1, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
			wantPhases:   []drain.Phase{drain.PhaseLock, drain.PhaseCordon, drain.PhaseDrain, drain.PhaseReset, drain.PhaseHealth},
		},
		{
			name:         "a failed hook leaves the GPU cordoned",
			reset:        []string{"gpu3"},
			afterErr:     hookFailed,
			wantErr:      "hook failed",
			wantResets:   []int{0, 0, 0, 1, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
			wantPhases:   all[:6],
			wantHookSaw:  []string{"/dev/nvidia3"},
		},
		{
			name:       "dry run changes nothing",
			reset:      []string{"gpu3"},
			dryRun:     true,
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantDCGM:   true,
		},
		{
			name:       "dry run says what would refuse",
			setup:      blocked,
			reset:      []string{"gpu3"},
			dryRun:     true,
			wantErr:    "cannot drain: gpu3 held by pid 1002 (python)",
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantDCGM:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			if tt.oneGroup {
				e.view = oneGroup{e.host}
			}
			if tt.setup != nil {
				tt.setup(e)
			}
			var phases []drain.Phase
			h := e.helper()
			h.Observer = drain.PhaseFunc(func(ctx context.Context, p drain.Phase, _ []gpu.Device) (context.Context, func(error)) {
				phases = append(phases, p)
				return ctx, func(error) {}
			})
			var hookSaw []string
			err := h.Reset(t.Context(), e.gpus(tt.reset...), drain.ResetOptions{
				DryRun: tt.dryRun,
				Drain:  true,
				AfterReset: func(context.Context, []gpu.Device) error {
					hookSaw = e.cordoned()
					return tt.afterErr
				},
			})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			if tt.afterErr != nil {
				require.ErrorIs(t, err, tt.afterErr)
			}
			require.Equal(t, tt.wantResets, e.resets())
			require.ElementsMatch(t, tt.wantCordoned, e.cordoned())
			require.Equal(t, tt.wantDCGM, e.dcgmActive())
			require.Equal(t, tt.wantPhases, phases)
			require.Equal(t, tt.wantHookSaw, hookSaw)
		})
	}
}

func TestResetRunsTheHookAfterAPlainReset(t *testing.T) {
	tests := []struct {
		name         string
		afterErr     error
		wantCordoned []string
	}{
		{name: "the GPU stays cordoned", wantCordoned: []string{"/dev/nvidia3"}},
		{name: "a failed hook says so", afterErr: errors.New("hook failed"), wantCordoned: []string{"/dev/nvidia3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			require.NoError(t, e.helper().Drain(t.Context(), e.gpus("gpu3"), false))
			var saw []string
			err := e.helper().Reset(t.Context(), e.gpus("gpu3"), drain.ResetOptions{AfterReset: func(_ context.Context, devices []gpu.Device) error {
				for _, d := range devices {
					saw = append(saw, d.Info().Name)
				}
				return tt.afterErr
			}})
			require.ErrorIs(t, err, tt.afterErr)
			require.Equal(t, []string{"gpu3"}, saw)
			require.Equal(t, []int{0, 0, 0, 1, 0, 0, 0, 0}, e.resets())
			require.ElementsMatch(t, tt.wantCordoned, e.cordoned())
		})
	}
}

func TestDrainThenUncordon(t *testing.T) {
	e := newEmulator(t)
	ctx := t.Context()
	h := e.helper()

	require.NoError(t, h.Drain(ctx, e.gpus("gpu0"), false))
	require.False(t, e.dcgmActive())
	_, err := e.host.Hold(fakehost.Process{Command: "python"}, e.gpus("gpu0"))
	require.ErrorIs(t, err, syscall.EBUSY, "a cordoned GPU refuses new opens")

	require.NoError(t, h.Uncordon(ctx, e.gpus("gpu0")))
	require.True(t, e.dcgmActive())
	_, err = e.host.Hold(fakehost.Process{Command: "python"}, e.gpus("gpu0"))
	require.NoError(t, err)
}

func TestUncordonStartsOnlyUnitsGpuzapStopped(t *testing.T) {
	tests := []struct {
		name         string
		operatorStop bool
		drain        bool
		wantDCGM     bool
	}{
		{name: "stopped by a drain", drain: true, wantDCGM: true},
		{name: "stopped by an operator", operatorStop: true, drain: true, wantDCGM: false},
		{name: "running, never drained", wantDCGM: true},
		{name: "stopped by an operator, never drained", operatorStop: true, wantDCGM: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			h := e.helper()
			if tt.operatorStop {
				require.NoError(t, e.host.SetUnit(fakehost.DCGM, false))
			}
			if tt.drain {
				require.NoError(t, h.Drain(t.Context(), e.gpus("gpu0"), false))
			}
			require.NoError(t, h.Uncordon(t.Context(), e.gpus("all")))
			require.Equal(t, tt.wantDCGM, e.dcgmActive())
		})
	}
}

func TestRunsWaitForTheHostLock(t *testing.T) {
	tests := []struct {
		name    string
		drained bool
		run     func(ctx context.Context, h drain.Helper, gpus []gpu.Device) error
	}{
		{name: "cordon", run: func(ctx context.Context, h drain.Helper, gpus []gpu.Device) error { return h.Cordon(ctx, gpus) }},
		{name: "drain", run: func(ctx context.Context, h drain.Helper, gpus []gpu.Device) error { return h.Drain(ctx, gpus, false) }},
		{name: "reset", drained: true, run: func(ctx context.Context, h drain.Helper, gpus []gpu.Device) error {
			return h.Reset(ctx, gpus, drain.ResetOptions{})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			if tt.drained {
				require.NoError(t, e.helper().Drain(t.Context(), e.gpus("gpu3"), false))
			}
			before := e.cordoned()
			unlock, err := e.host.Lock(t.Context())
			require.NoError(t, err)

			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			require.ErrorIs(t, tt.run(ctx, e.helper(), e.gpus("gpu3")), context.DeadlineExceeded)
			require.Equal(t, before, e.cordoned(), "nothing changes while another run holds the lock")
			require.Equal(t, []int{0, 0, 0, 0, 0, 0, 0, 0}, e.resets())

			require.NoError(t, unlock())
			require.NoError(t, tt.run(t.Context(), e.helper(), e.gpus("gpu3")))
		})
	}
}

func TestLockTimeout(t *testing.T) {
	defer drain.SetLockNotice(20 * time.Millisecond)()
	tests := []struct {
		name        string
		lockTimeout time.Duration
		releaseIn   time.Duration
		wantErr     error
		wantOut     string
	}{
		{
			name:    "free lock, no notice",
			wantOut: "level=INFO msg=cordoned gpu=gpu3\n",
		},
		{
			name:        "gives up after the lock timeout",
			lockTimeout: 50 * time.Millisecond,
			releaseIn:   time.Hour,
			wantErr:     context.DeadlineExceeded,
			wantOut:     lockNotice,
		},
		{
			name:        "says it waits, then runs",
			lockTimeout: 5 * time.Second,
			releaseIn:   100 * time.Millisecond,
			wantOut:     lockNotice + "level=INFO msg=cordoned gpu=gpu3\n",
		},
		{
			name:        "gives up before the notice",
			lockTimeout: 5 * time.Millisecond,
			releaseIn:   time.Hour,
			wantErr:     context.DeadlineExceeded,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			if tt.releaseIn > 0 {
				unlock, err := e.host.Lock(t.Context())
				require.NoError(t, err)
				release := time.AfterFunc(tt.releaseIn, func() { _ = unlock() })
				t.Cleanup(func() {
					if release.Stop() {
						require.NoError(t, unlock())
					}
				})
			}
			h := e.helper()
			h.LockTimeout = tt.lockTimeout
			require.ErrorIs(t, h.Cordon(t.Context(), e.gpus("gpu3")), tt.wantErr)
			require.Equal(t, tt.wantOut, e.out.String())
		})
	}
}

func TestCordonsWhenTheRunEnds(t *testing.T) {
	const lease = 30 * time.Millisecond
	tests := []struct {
		name         string
		run          func(ctx context.Context, e *emulator, h drain.Helper) error
		wantErr      string
		wantCordoned []string
	}{
		{
			name:         "cordon is permanent",
			run:          func(ctx context.Context, e *emulator, h drain.Helper) error { return h.Cordon(ctx, e.gpus("gpu3")) },
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name: "a drained GPU stays cordoned",
			run: func(ctx context.Context, e *emulator, h drain.Helper) error {
				return h.Drain(ctx, e.gpus("gpu3"), false)
			},
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name: "a failed reset leaves the drain's cordon",
			run: func(ctx context.Context, e *emulator, h drain.Helper) error {
				require.NoError(t, e.host.Inject(e.gpus("gpu3")[0], fakehost.Fault{FailReset: true}))
				require.NoError(t, h.Drain(ctx, e.gpus("gpu3"), false))
				return h.Reset(ctx, e.gpus("gpu3"), drain.ResetOptions{})
			},
			wantErr:      "GPU reset failed",
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name: "a run that died stops renewing its lease and the cordon lapses",
			run: func(ctx context.Context, e *emulator, _ drain.Helper) error {
				return e.host.Cordon(ctx, e.gpus("gpu3")[0].Info().File, lease)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			h := e.helper()
			h.Lease = lease

			err := tt.run(t.Context(), e, h)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			time.Sleep(4 * lease)
			require.Equal(t, tt.wantCordoned, e.cordoned())
		})
	}
}

// noGroup is a host whose vendor does not know any GPU's reset group.
type noGroup struct{ fakehost.Host }

func (h noGroup) Devices(ctx context.Context) ([]gpu.Device, error) {
	all, err := h.Host.Devices(ctx)
	for i, d := range all {
		all[i] = ungrouped{d}
	}
	return all, err
}

type ungrouped struct{ gpu.Device }

func (g ungrouped) Info() gpu.DeviceInfo {
	info := g.Device.Info()
	info.ResetGroup = ""
	return info
}

func TestResetRefusesAnUnknownResetGroup(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		t.Run(fmt.Sprintf("dry run %v", dryRun), func(t *testing.T) {
			e := newEmulator(t)
			e.view = noGroup{e.host}

			err := e.helper().Reset(t.Context(), e.gpus("gpu3"), drain.ResetOptions{DryRun: dryRun})
			require.ErrorIs(t, err, errors.ErrUnsupported)
			require.ErrorContains(t, err, "cannot reset gpu3")
			require.Empty(t, e.cordoned(), "refused before anything changed")
			require.True(t, e.dcgmActive())
			require.Equal(t, []int{0, 0, 0, 0, 0, 0, 0, 0}, e.resets())
		})
	}
}

// stuckUnits is a host whose units ignore a stop.
type stuckUnits struct{ fakehost.Host }

func (stuckUnits) StopUnit(context.Context, string) error { return nil }

func TestDrainTimesOut(t *testing.T) {
	e := newEmulator(t)
	h := e.helper()
	h.Host = stuckUnits{e.host}
	h.Timeout = 20 * time.Millisecond

	err := h.Drain(t.Context(), e.gpus("gpu0"), false)
	require.ErrorContains(t, err, "timed out after 20ms waiting for gpu0 held by pid 1001 (nv-hostengine) in unit nvidia-dcgm.service")
}

func TestSelect(t *testing.T) {
	e := newEmulator(t)
	all := e.gpus("all")
	tests := []struct {
		args    []string
		want    []string
		wantErr string
	}{
		{args: []string{"gpu1"}, want: []string{"gpu1"}},
		{args: []string{"0000:03:00.0", "GPU2"}, want: []string{"gpu2"}},
		{args: []string{all[4].Info().UUID}, want: []string{"gpu4"}},
		{args: []string{"all"}, want: []string{"gpu0", "gpu1", "gpu2", "gpu3", "gpu4", "gpu5", "gpu6", "gpu7"}},
		{args: []string{"gpu9"}, wantErr: `no GPU "gpu9"`},
		{args: []string{"gpu1", "all"}, wantErr: "pass it alone"},
		{wantErr: "name at least one GPU"},
	}
	for _, tt := range tests {
		got, err := drain.Select(all, tt.args)
		if tt.wantErr != "" {
			require.ErrorContains(t, err, tt.wantErr)
			continue
		}
		require.NoError(t, err)
		var names []string
		for _, d := range got {
			names = append(names, d.Info().Name)
		}
		require.Equal(t, tt.want, names)
	}
}

// exemptions records whether gpuzap was exempt from the cordon each time a
// device was reset or checked.
type exemptions struct {
	fakehost.Host
	exempt bool
	seen   *[]bool
}

func (h *exemptions) Exempt(ctx context.Context) (func() error, error) {
	release, err := h.Host.Exempt(ctx)
	h.exempt = true
	return func() error { h.exempt = false; return release() }, err
}

func (h *exemptions) Devices(ctx context.Context) ([]gpu.Device, error) {
	all, err := h.Host.Devices(ctx)
	for i, d := range all {
		all[i] = watched{Device: d, h: h}
	}
	return all, err
}

type watched struct {
	gpu.Device
	h *exemptions
}

func (w watched) Reset(ctx context.Context) error {
	*w.h.seen = append(*w.h.seen, w.h.exempt)
	return w.Device.Reset(ctx)
}

func (w watched) Health(ctx context.Context) error {
	*w.h.seen = append(*w.h.seen, w.h.exempt)
	return w.Device.Health(ctx)
}

func TestResetRunsExemptFromTheCordon(t *testing.T) {
	e := newEmulator(t)
	var seen []bool
	host := &exemptions{Host: e.host, seen: &seen}
	e.view = host
	require.NoError(t, e.helper().Drain(t.Context(), e.gpus("gpu3"), false))

	require.NoError(t, e.helper().Reset(t.Context(), e.gpus("gpu3"), drain.ResetOptions{}))
	require.Equal(t, []bool{true, true}, seen, "reset and health check run exempt")
	require.False(t, host.exempt, "the exemption is released")
}

// stuckContainers is a host whose containers ignore a stop.
type stuckContainers struct{ fakehost.Host }

func (stuckContainers) StopContainer(context.Context, string, time.Duration) error { return nil }

// hungReset is a host whose resets run until ctx is done, the way a hung
// nvidia-smi is killed by exec.CommandContext.
type hungReset struct{ fakehost.Host }

func (h hungReset) Devices(ctx context.Context) ([]gpu.Device, error) {
	all, err := h.Host.Devices(ctx)
	for i, d := range all {
		all[i] = hungDevice{d}
	}
	return all, err
}

type hungDevice struct{ gpu.Device }

func (hungDevice) Reset(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

// honorsCtx is a host whose cordon and unit calls fail once ctx is done, as
// the real BPF map and D-Bus calls do; the emulator ignores ctx.
type honorsCtx struct{ gpu.Host }

func (h honorsCtx) Cordon(ctx context.Context, f gpu.DeviceFile, lease time.Duration) error {
	return errors.Join(ctx.Err(), h.Host.Cordon(ctx, f, lease))
}

func (h honorsCtx) Uncordon(ctx context.Context, f gpu.DeviceFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return h.Host.Uncordon(ctx, f)
}

func (h honorsCtx) StartUnit(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return h.Host.StartUnit(ctx, name)
}

func TestInterrupted(t *testing.T) {
	tests := []struct {
		name         string
		host         func(fakehost.Host) gpu.Host
		drained      bool
		run          func(ctx context.Context, h drain.Helper, gpus []gpu.Device) error
		wantErr      string
		wantCordoned []string
	}{
		{
			name:         "an interrupted drain leaves the GPU cordoned",
			host:         func(h fakehost.Host) gpu.Host { return stuckContainers{h} },
			run:          func(ctx context.Context, h drain.Helper, g []gpu.Device) error { return h.Drain(ctx, g, false) },
			wantErr:      "interrupted waiting for gpu3",
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name:    "an interrupted reset leaves the GPU cordoned",
			host:    func(h fakehost.Host) gpu.Host { return hungReset{h} },
			drained: true,
			run: func(ctx context.Context, h drain.Helper, g []gpu.Device) error {
				return h.Reset(ctx, g, drain.ResetOptions{})
			},
			wantErr:      "reset gpu3: context canceled",
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name: "a reset with a drain interrupted in the drain reopens the GPU",
			host: func(h fakehost.Host) gpu.Host { return stuckContainers{h} },
			run: func(ctx context.Context, h drain.Helper, g []gpu.Device) error {
				return h.Reset(ctx, g, drain.ResetOptions{Drain: true})
			},
			wantErr: "interrupted waiting for gpu3",
		},
		{
			name: "a reset with a drain interrupted in the reset leaves the GPU cordoned",
			host: func(h fakehost.Host) gpu.Host { return hungReset{h} },
			run: func(ctx context.Context, h drain.Helper, g []gpu.Device) error {
				return h.Reset(ctx, g, drain.ResetOptions{Drain: true})
			},
			wantErr:      "reset gpu3: context canceled",
			wantCordoned: []string{"/dev/nvidia3"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEmulator(t)
			e.runPod(pod("ml", "trainer-0", "trainer"), "gpu3")
			e.view = honorsCtx{tt.host(e.host)}
			h := e.helper()
			h.Pods = drain.PodPolicy{Evict: labels.Everything()}
			h.Lease = 30 * time.Millisecond
			if tt.drained {
				require.NoError(t, h.Drain(t.Context(), e.gpus("gpu3"), false))
			}
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(100*time.Millisecond, cancel)

			require.ErrorContains(t, tt.run(ctx, h, e.gpus("gpu3")), tt.wantErr)
			time.Sleep(2 * h.Lease)
			require.Equal(t, tt.wantCordoned, e.cordoned(), "a cordon left behind is permanent, not leased")
		})
	}
}

func TestObserver(t *testing.T) {
	type op func(h drain.Helper, ctx context.Context, gpus []gpu.Device) error
	tests := []struct {
		name     string
		workload bool
		op       op
		want     []string
	}{
		{
			name: "reset",
			op: func(h drain.Helper, ctx context.Context, g []gpu.Device) error {
				return errors.Join(h.Drain(ctx, g, false), h.Reset(ctx, g, drain.ResetOptions{}))
			},
			want: []string{"lock", "cordon gpu3", "drain gpu3", "lock", "reset gpu3", "health gpu3"},
		},
		{
			name:     "a reset of a GPU not drained",
			workload: true,
			op: func(h drain.Helper, ctx context.Context, g []gpu.Device) error {
				return h.Reset(ctx, g, drain.ResetOptions{})
			},
			want: []string{"lock"},
		},
		{
			name: "drain",
			op:   func(h drain.Helper, ctx context.Context, g []gpu.Device) error { return h.Drain(ctx, g, false) },
			want: []string{"lock", "cordon gpu3", "drain gpu3"},
		},
		{
			name: "a dry run takes no phase",
			op:   func(h drain.Helper, ctx context.Context, g []gpu.Device) error { return h.Drain(ctx, g, true) },
		},
		{
			name: "uncordon",
			op:   func(h drain.Helper, ctx context.Context, g []gpu.Device) error { return h.Uncordon(ctx, g) },
			want: []string{"lock", "uncordon gpu3"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEmulator(t)
			if tt.workload {
				e.workload("gpu3")
			}
			h := e.helper()
			var got []string
			h.Observer = drain.PhaseFunc(func(ctx context.Context, p drain.Phase, devices []gpu.Device) (context.Context, func(error)) {
				words := []string{string(p)}
				for _, d := range devices {
					words = append(words, d.Info().Name)
				}
				entry := strings.Join(words, " ")
				return ctx, func(err error) {
					if err != nil {
						entry += " failed"
					}
					got = append(got, entry)
				}
			})
			err := tt.op(h, t.Context(), e.gpus("gpu3"))
			require.Equal(t, tt.workload, err != nil, "%v", err)
			require.Equal(t, tt.want, got)
		})
	}
}

// together is a host whose health checks finish only once every GPU's has
// started, so checking them one at a time times out.
type together struct {
	fakehost.Host
	started *sync.WaitGroup
}

func (h together) Devices(ctx context.Context) ([]gpu.Device, error) {
	all, err := h.Host.Devices(ctx)
	for i, d := range all {
		all[i] = togetherDevice{Device: d, started: h.started}
	}
	return all, err
}

type togetherDevice struct {
	gpu.Device
	started *sync.WaitGroup
}

func (d togetherDevice) Health(ctx context.Context) error {
	d.started.Done()
	done := make(chan struct{})
	go func() { d.started.Wait(); close(done) }()
	select {
	case <-done:
		return d.Device.Health(ctx)
	case <-time.After(5 * time.Second):
		return errors.New("checked alone")
	}
}

func TestResetChecksEveryGPUAtOnce(t *testing.T) {
	tests := []struct {
		name    string
		broken  []string
		wantErr []string
	}{
		{name: "healthy"},
		{name: "every unhealthy GPU is named", broken: []string{"gpu2", "gpu5"}, wantErr: []string{"gpu2 unhealthy after reset", "gpu5 unhealthy after reset"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			started := &sync.WaitGroup{}
			started.Add(8)
			e.view = together{Host: e.host, started: started}
			for _, name := range tt.broken {
				require.NoError(t, e.host.Inject(e.gpus(name)[0], fakehost.Fault{Broken: true}))
			}
			require.NoError(t, e.helper().Drain(t.Context(), e.gpus("all"), false))

			err := e.helper().Reset(t.Context(), e.gpus("all"), drain.ResetOptions{})
			if tt.wantErr == nil {
				require.NoError(t, err)
				return
			}
			for _, want := range tt.wantErr {
				require.ErrorContains(t, err, want)
			}
		})
	}
}

func TestWithLockRunsHoldingTheLock(t *testing.T) {
	e := newEmulator(t)
	h := e.helper()
	h.LockTimeout = 300 * time.Millisecond
	err := h.WithLock(t.Context(), func(h drain.Helper) error {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		_, err := e.host.Lock(ctx)
		require.ErrorIs(t, err, context.DeadlineExceeded, "another run waits")
		return h.Cordon(t.Context(), e.gpus("gpu1"))
	})
	require.NoError(t, err, "the helper does not wait for its own lock")
	require.Equal(t, []string{"/dev/nvidia1"}, e.cordoned())
}
