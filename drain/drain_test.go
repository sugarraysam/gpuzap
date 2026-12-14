package drain_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakenvidia"
)

type emulator struct {
	t    *testing.T
	host fakenvidia.Host
	view gpu.Host
	out  *bytes.Buffer
}

// oneGroup puts every emulated GPU in one reset group, the way an XGMI hive
// resets together. The fake still resets only the device Reset is called on.
type oneGroup struct{ fakenvidia.Host }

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

func newEmulator(t *testing.T, model string) *emulator {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	host := fakenvidia.New(path)
	e := &emulator{t: t, host: host, view: host, out: &bytes.Buffer{}}
	require.NoError(t, e.host.Init(model, 8))
	return e
}

func (e *emulator) helper() drain.Helper {
	return drain.Helper{Host: e.view, Out: e.out, Timeout: time.Second, PollInterval: time.Millisecond}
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
	active, err := e.host.UnitActive(fakenvidia.DCGM)
	require.NoError(e.t, err)
	return active
}

func (e *emulator) workload(name string) {
	e.t.Helper()
	_, err := e.host.Hold(fakenvidia.Process{Command: "python", Container: "0123456789abcdef"}, e.gpus(name))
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
	tests := []struct {
		name         string
		model        string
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
			name:       "h100 resets one GPU, evicts dcgm and keeps persistenced",
			model:      "h100",
			reset:      []string{"gpu3"},
			wantResets: []int{0, 0, 0, 1, 0, 0, 0, 0},
			wantOut:    "gpu3 cordoned\nevicting unit nvidia-dcgm.service\ngpu3 drained\ngpu3 uncordoned\ngpu3 reset\n",
		},
		{
			name:       "a workload on another h100 does not block",
			model:      "h100",
			setup:      func(e *emulator) { e.workload("gpu5") },
			reset:      []string{"gpu3"},
			wantResets: []int{0, 0, 0, 1, 0, 0, 0, 0},
		},
		{
			name:       "a workload on the GPU refuses and undoes the cordon",
			model:      "h100",
			setup:      func(e *emulator) { e.workload("gpu3") },
			reset:      []string{"gpu3"},
			wantErr:    "cannot drain: gpu3 held by pid 1002 (python) in container 0123456789ab",
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name:       "part of a reset group refuses before changing anything",
			model:      "h100",
			oneGroup:   true,
			reset:      []string{"gpu3"},
			wantErr:    "cannot reset gpu3 without gpu0, gpu1, gpu2, gpu4, gpu5, gpu6, gpu7: they reset together",
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name:       "dry run of part of a reset group refuses too",
			model:      "h100",
			oneGroup:   true,
			reset:      []string{"gpu3"},
			dryRun:     true,
			wantErr:    "name every GPU of the reset group, or all",
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name:       "a whole reset group resets once",
			model:      "h100",
			oneGroup:   true,
			reset:      []string{"all"},
			wantResets: []int{1, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name:       "a workload on any GPU of the reset group refuses",
			model:      "h100",
			oneGroup:   true,
			setup:      func(e *emulator) { e.workload("gpu5") },
			reset:      []string{"all"},
			wantErr:    "gpu5 held by pid",
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
		},
		{
			name:  "a failed reset leaves the GPU cordoned",
			model: "h100",
			setup: func(e *emulator) {
				require.NoError(e.t, e.host.Inject(e.gpus("gpu3")[0], fakenvidia.Fault{FailReset: true}))
			},
			reset:        []string{"gpu3"},
			wantErr:      "reset gpu3: gpu3: GPU reset failed (left cordoned)",
			wantResets:   []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name:  "a GPU still unhealthy after the reset stays cordoned",
			model: "h100",
			setup: func(e *emulator) {
				require.NoError(e.t, e.host.Inject(e.gpus("gpu3")[0], fakenvidia.Fault{Broken: true}))
			},
			reset:        []string{"gpu3"},
			wantErr:      "gpu3 unhealthy after reset: emulated fault (left cordoned)",
			wantResets:   []int{0, 0, 0, 1, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name:  "a GPU healthy after the reset is uncordoned",
			model: "h100",
			setup: func(e *emulator) {
				require.NoError(e.t, e.host.Inject(e.gpus("gpu3")[0], fakenvidia.Fault{Unhealthy: true}))
			},
			reset:      []string{"gpu3"},
			wantResets: []int{0, 0, 0, 1, 0, 0, 0, 0},
		},
		{
			name:  "a GPU cordoned before the reset stays cordoned",
			model: "h100",
			setup: func(e *emulator) {
				require.NoError(e.t, e.helper().Cordon(e.t.Context(), e.gpus("gpu3")))
			},
			reset:        []string{"gpu3"},
			wantResets:   []int{0, 0, 0, 1, 0, 0, 0, 0},
			wantCordoned: []string{"/dev/nvidia3"},
		},
		{
			name:       "dry run changes nothing",
			model:      "h100",
			reset:      []string{"gpu3"},
			dryRun:     true,
			wantResets: []int{0, 0, 0, 0, 0, 0, 0, 0},
			wantOut:    "evicting unit nvidia-dcgm.service (dry run)\ngpu3 would be reset (dry run)\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t, tt.model)
			if tt.oneGroup {
				e.view = oneGroup{e.host}
			}
			if tt.setup != nil {
				tt.setup(e)
			}
			e.out.Reset()

			err := e.helper().Reset(t.Context(), e.gpus(tt.reset...), tt.dryRun)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantResets, e.resets())
			require.ElementsMatch(t, tt.wantCordoned, e.cordoned())
			if tt.wantOut != "" {
				require.Contains(t, e.out.String(), tt.wantOut)
			}
			require.True(t, e.dcgmActive(), "dcgm runs again")
		})
	}
}

func TestDrainThenUncordon(t *testing.T) {
	e := newEmulator(t, "h100")
	ctx := t.Context()
	h := e.helper()

	require.NoError(t, h.Drain(ctx, e.gpus("gpu0"), false))
	require.False(t, e.dcgmActive())
	_, err := e.host.Hold(fakenvidia.Process{Command: "python"}, e.gpus("gpu0"))
	require.ErrorIs(t, err, syscall.EBUSY, "a cordoned GPU refuses new opens")

	require.NoError(t, h.Uncordon(ctx, e.gpus("gpu0")))
	require.True(t, e.dcgmActive())
	_, err = e.host.Hold(fakenvidia.Process{Command: "python"}, e.gpus("gpu0"))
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
			e := newEmulator(t, "h100")
			h := e.helper()
			if tt.operatorStop {
				require.NoError(t, e.host.SetUnit(fakenvidia.DCGM, false))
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
		name string
		run  func(ctx context.Context, h drain.Helper, gpus []gpu.Device) error
	}{
		{name: "cordon", run: func(ctx context.Context, h drain.Helper, gpus []gpu.Device) error { return h.Cordon(ctx, gpus) }},
		{name: "drain", run: func(ctx context.Context, h drain.Helper, gpus []gpu.Device) error { return h.Drain(ctx, gpus, false) }},
		{name: "reset", run: func(ctx context.Context, h drain.Helper, gpus []gpu.Device) error { return h.Reset(ctx, gpus, false) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t, "h100")
			unlock, err := e.host.Lock(t.Context())
			require.NoError(t, err)

			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			require.ErrorIs(t, tt.run(ctx, e.helper(), e.gpus("gpu3")), context.DeadlineExceeded)
			require.Empty(t, e.cordoned(), "nothing changes while another run holds the lock")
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
			wantOut: "gpu3 cordoned\n",
		},
		{
			name:        "gives up after the lock timeout",
			lockTimeout: 50 * time.Millisecond,
			releaseIn:   time.Hour,
			wantErr:     context.DeadlineExceeded,
			wantOut:     "waiting for another gpuzap run to release the host lock\n",
		},
		{
			name:        "says it waits, then runs",
			lockTimeout: 5 * time.Second,
			releaseIn:   100 * time.Millisecond,
			wantOut:     "waiting for another gpuzap run to release the host lock\ngpu3 cordoned\n",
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
			e := newEmulator(t, "h100")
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
			name: "a failed reset leaves its cordons",
			run: func(ctx context.Context, e *emulator, h drain.Helper) error {
				require.NoError(t, e.host.Inject(e.gpus("gpu3")[0], fakenvidia.Fault{FailReset: true}))
				return h.Reset(ctx, e.gpus("gpu3"), false)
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
			e := newEmulator(t, "h100")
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

// slowReset is a host whose resets take a while and check, at the end, that
// the device is still cordoned.
type slowReset struct {
	fakenvidia.Host
	took        time.Duration
	stillClosed *bool
}

func (h slowReset) Devices(ctx context.Context) ([]gpu.Device, error) {
	all, err := h.Host.Devices(ctx)
	for i, d := range all {
		all[i] = slowDevice{Device: d, host: h}
	}
	return all, err
}

type slowDevice struct {
	gpu.Device
	host slowReset
}

func (d slowDevice) Reset(ctx context.Context) error {
	time.Sleep(d.host.took)
	cordoned, err := d.host.Cordoned(ctx, d.Info().File)
	*d.host.stillClosed = cordoned
	return errors.Join(err, d.Device.Reset(ctx))
}

// noGroup is a host whose vendor does not know any GPU's reset group.
type noGroup struct{ fakenvidia.Host }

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
			e := newEmulator(t, "h100")
			e.view = noGroup{e.host}

			err := e.helper().Reset(t.Context(), e.gpus("gpu3"), dryRun)
			require.ErrorIs(t, err, errors.ErrUnsupported)
			require.ErrorContains(t, err, "cannot reset gpu3")
			require.Empty(t, e.cordoned(), "refused before anything changed")
			require.True(t, e.dcgmActive())
			require.Equal(t, []int{0, 0, 0, 0, 0, 0, 0, 0}, e.resets())
		})
	}
}

func TestResetRenewsItsLease(t *testing.T) {
	e := newEmulator(t, "h100")
	var stillClosed bool
	e.view = slowReset{Host: e.host, took: 600 * time.Millisecond, stillClosed: &stillClosed}
	h := e.helper()
	// Long enough that the emulator's fsync'd state writes never stall a renewal past it.
	h.Lease = 300 * time.Millisecond

	require.NoError(t, h.Reset(t.Context(), e.gpus("gpu3"), false))
	require.True(t, stillClosed, "the cordon held through a reset longer than its lease")
	require.Empty(t, e.cordoned())
}

// stuckUnits is a host whose units ignore a stop.
type stuckUnits struct{ fakenvidia.Host }

func (stuckUnits) StopUnit(context.Context, string) error { return nil }

func TestDrainTimesOut(t *testing.T) {
	e := newEmulator(t, "h100")
	h := e.helper()
	h.Host = stuckUnits{e.host}
	h.Timeout = 20 * time.Millisecond

	err := h.Drain(t.Context(), e.gpus("gpu0"), false)
	require.ErrorContains(t, err, "timed out after 20ms waiting for gpu0 held by pid 1001 (nv-hostengine) in unit nvidia-dcgm.service")
}

func TestSelect(t *testing.T) {
	e := newEmulator(t, "h100")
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
	fakenvidia.Host
	exempt bool
	seen   *[]bool
}

func (h *exemptions) Exempt(context.Context) (func() error, error) {
	h.exempt = true
	return func() error { h.exempt = false; return nil }, nil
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
	e := newEmulator(t, "h100")
	var seen []bool
	host := &exemptions{Host: e.host, seen: &seen}
	e.view = host

	require.NoError(t, e.helper().Reset(t.Context(), e.gpus("gpu3"), false))
	require.Equal(t, []bool{true, true}, seen, "reset and health check run exempt")
	require.False(t, host.exempt, "the exemption is released")
}

// stuckContainers is a host whose containers ignore a stop.
type stuckContainers struct{ fakenvidia.Host }

func (stuckContainers) StopContainer(context.Context, string, time.Duration) error { return nil }

// hungReset is a host whose resets run until ctx is done, the way a hung
// nvidia-smi is killed by exec.CommandContext.
type hungReset struct{ fakenvidia.Host }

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
		host         func(fakenvidia.Host) gpu.Host
		reset        bool
		wantErr      string
		wantCordoned []string
		wantDCGM     bool
	}{
		{
			name:     "a reset interrupted while a pod stops reopens the GPU and restarts DCGM",
			host:     func(h fakenvidia.Host) gpu.Host { return stuckContainers{h} },
			reset:    true,
			wantErr:  "interrupted waiting for gpu3 held by pid 1002 (python) in pod ml/trainer-0 container trainer",
			wantDCGM: true,
		},
		{
			name:         "a reset interrupted mid-reset leaves the GPU cordoned and restarts DCGM",
			host:         func(h fakenvidia.Host) gpu.Host { return hungReset{h} },
			reset:        true,
			wantErr:      "reset gpu3: context canceled (left cordoned)",
			wantCordoned: []string{"/dev/nvidia3"},
			wantDCGM:     true,
		},
		{
			name:         "an interrupted drain leaves the GPU cordoned",
			host:         func(h fakenvidia.Host) gpu.Host { return stuckContainers{h} },
			wantErr:      "interrupted waiting for gpu3",
			wantCordoned: []string{"/dev/nvidia3"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEmulator(t, "h100")
			e.runPod(pod("ml", "trainer-0", "trainer"), "gpu3")
			e.view = honorsCtx{tt.host(e.host)}
			h := e.helper()
			h.Pods = drain.PodPolicy{Evict: labels.Everything()}
			h.Lease = 30 * time.Millisecond
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(100*time.Millisecond, cancel)

			var err error
			if tt.reset {
				err = h.Reset(ctx, e.gpus("gpu3"), false)
			} else {
				err = h.Drain(ctx, e.gpus("gpu3"), false)
			}
			require.ErrorContains(t, err, tt.wantErr)
			time.Sleep(2 * h.Lease)
			require.Equal(t, tt.wantCordoned, e.cordoned(), "a cordon left behind is permanent, not leased")
			require.Equal(t, tt.wantDCGM, e.dcgmActive())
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
			op:   func(h drain.Helper, ctx context.Context, g []gpu.Device) error { return h.Reset(ctx, g, false) },
			want: []string{"lock", "cordon gpu3", "drain gpu3", "reset gpu3", "health gpu3", "uncordon gpu3"},
		},
		{
			name:     "a reset a workload refuses",
			workload: true,
			op:       func(h drain.Helper, ctx context.Context, g []gpu.Device) error { return h.Reset(ctx, g, false) },
			want:     []string{"lock", "cordon gpu3", "drain gpu3 failed", "uncordon gpu3"},
		},
		{
			name: "drain",
			op:   func(h drain.Helper, ctx context.Context, g []gpu.Device) error { return h.Drain(ctx, g, false) },
			want: []string{"lock", "cordon gpu3", "drain gpu3"},
		},
		{
			name: "a dry run takes no phase",
			op:   func(h drain.Helper, ctx context.Context, g []gpu.Device) error { return h.Reset(ctx, g, true) },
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
			e := newEmulator(t, "h100")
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
