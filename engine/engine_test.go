package engine_test

import (
	"cmp"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
	"github.com/sugarraysam/gpuzap/emulator"
	"github.com/sugarraysam/gpuzap/engine"
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/lock"
)

const dcgm = "unit/nvidia-dcgm.service"

type fixture struct {
	emu  *emulator.Emulator
	eng  *engine.Engine
	lock lock.File
	gpus []v1.GPU
}

func newFixture(t *testing.T, profile string, opts ...engine.Option) *fixture {
	t.Helper()
	dir := t.TempDir()
	emu := emulator.New(filepath.Join(dir, "state.json"))
	if err := emu.Init(profile); err != nil {
		t.Fatal(err)
	}
	gpus, err := emu.GPUs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	l := lock.File{Path: filepath.Join(dir, "gpuzap.lock")}
	return &fixture{emu: emu, eng: engine.New(emu.Host(l), opts...), lock: l, gpus: gpus}
}

func (f *fixture) hold(t *testing.T, h emulator.Hold) {
	t.Helper()
	if _, err := f.emu.Hold(h); err != nil {
		t.Fatalf("Hold(%+v): %v", h, err)
	}
}

func (f *fixture) cordoned(t *testing.T) []v1.BDF {
	t.Helper()
	cs, err := f.emu.Cordons(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := []v1.BDF{}
	for _, c := range cs {
		out = append(out, c.GPU)
	}
	return out
}

func (f *fixture) dcgmRunning(t *testing.T) bool {
	t.Helper()
	var devs []v1.CharDev
	for _, g := range f.gpus {
		devs = append(devs, g.CharDevs...)
	}
	hs, err := f.emu.Holders(t.Context(), devs)
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(hs, func(h v1.Holder) bool { return h.Owner() == dcgm })
}

func (f *fixture) resets(t *testing.T) int {
	t.Helper()
	rs, err := f.emu.Resets()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range rs {
		n += c
	}
	return n
}

func TestReset(t *testing.T) {
	workload := &v1.PodRef{Namespace: "ml", Name: "llm-0"}
	tests := []struct {
		name    string
		profile string
		policy  *engine.Policy
		setup   func(t *testing.T, f *fixture)
		args    []string
		opts    engine.ResetOptions

		wantClass    v1.FailureClass
		wantResets   int
		wantCordoned int
		wantDCGM     bool
		wantGPUs     []string
	}{
		{
			name:       "clean reset evicts dcgm and brings it back",
			args:       []string{"0"},
			wantResets: 1, wantDCGM: true, wantGPUs: []string{"gpu/0"},
		},
		{
			name: "workload on the target refuses and undoes the cordon",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				f.hold(t, emulator.Hold{GPUs: []v1.BDF{f.gpus[1].BDF}, Comm: "python", Pod: workload, Shared: true})
			},
			args:      []string{"1"},
			wantClass: v1.FailureWorkloadHoldsDevice, wantDCGM: true, wantGPUs: []string{"gpu/1"},
		},
		{
			name: "workload on another GPU holding only shared devices does not block",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				f.hold(t, emulator.Hold{GPUs: []v1.BDF{f.gpus[7].BDF}, Comm: "python", Pod: workload, Shared: true})
			},
			args:       []string{"1"},
			wantResets: 1, wantDCGM: true, wantGPUs: []string{"gpu/1"},
		},
		{
			name:   "strict shared-device policy refuses for a workload on another GPU",
			policy: &engine.Policy{EvictableUnits: []string{"nvidia-dcgm.service"}, SharedDevicesHoldGPU: true},
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				f.hold(t, emulator.Hold{GPUs: []v1.BDF{f.gpus[7].BDF}, Comm: "python", Pod: workload, Shared: true})
			},
			args:      []string{"1"},
			wantClass: v1.FailureWorkloadHoldsDevice, wantDCGM: true, wantGPUs: []string{"gpu/1"},
		},
		{
			name:   "infra pod refuses with InfraHolderPresent",
			policy: &engine.Policy{InfraPodLabels: map[string]string{"gpu-reset-client": "true"}},
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				pod := &v1.PodRef{Namespace: "monitoring", Name: "dcgm-exporter-x", Labels: map[string]string{"gpu-reset-client": "true"}}
				f.hold(t, emulator.Hold{GPUs: []v1.BDF{f.gpus[0].BDF}, Comm: "dcgm-exporter", Pod: pod})
			},
			args:      []string{"0"},
			wantClass: v1.FailureInfraHolderPresent, wantDCGM: true, wantGPUs: []string{"gpu/0"},
		},
		{
			name: "unknown process refuses",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				f.hold(t, emulator.Hold{GPUs: []v1.BDF{f.gpus[0].BDF}, Comm: "sleep"})
			},
			args:      []string{"0"},
			wantClass: v1.FailureUnknownHolder, wantDCGM: true, wantGPUs: []string{"gpu/0"},
		},
		{
			name: "kernel holder outranks a workload",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				f.hold(t, emulator.Hold{GPUs: []v1.BDF{f.gpus[0].BDF}, Comm: "python", Pod: workload})
				f.hold(t, emulator.Hold{GPUs: []v1.BDF{f.gpus[0].BDF}, Kernel: "nvidia_peermem"})
			},
			args:      []string{"0"},
			wantClass: v1.FailureKernelHolder, wantDCGM: true, wantGPUs: []string{"gpu/0"},
		},
		{
			name: "driver rejects the reset: stays cordoned, dcgm stays stopped",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				if err := f.emu.Fault(f.gpus[0].BDF, "Xid 79", emulator.Knobs{ResetFails: true}); err != nil {
					t.Fatal(err)
				}
			},
			args:      []string{"0"},
			wantClass: v1.FailureResetRejected, wantCordoned: 1, wantGPUs: []string{"gpu/0"},
		},
		{
			name: "UUID change after reset is unhealthy",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				if err := f.emu.Fault(f.gpus[0].BDF, "", emulator.Knobs{NewUUIDOnReset: true}); err != nil {
					t.Fatal(err)
				}
			},
			args:      []string{"0"},
			wantClass: v1.FailurePostResetUnhealthy, wantResets: 1, wantCordoned: 1, wantGPUs: []string{"gpu/0"},
		},
		{
			name: "Xid that survives the reset is unhealthy",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				if err := f.emu.Fault(f.gpus[0].BDF, "Xid 79", emulator.Knobs{StickyFault: true}); err != nil {
					t.Fatal(err)
				}
			},
			args:      []string{"0"},
			wantClass: v1.FailurePostResetUnhealthy, wantResets: 1, wantCordoned: 1, wantGPUs: []string{"gpu/0"},
		},
		{
			name:       "A100 baseboard widens one GPU to all eight",
			profile:    "a100-hgx",
			args:       []string{"3"},
			wantResets: 8, wantDCGM: true,
			wantGPUs: []string{"gpu/0", "gpu/1", "gpu/2", "gpu/3", "gpu/4", "gpu/5", "gpu/6", "gpu/7"},
		},
		{
			name:      "GB200 NVL is refused",
			profile:   "gb200-nvl",
			args:      []string{"0"},
			wantClass: v1.FailureDomainUnsupported, wantDCGM: true, wantGPUs: []string{"gpu/0"},
		},
		{
			name: "dry run reports the refusal and changes nothing",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				f.hold(t, emulator.Hold{GPUs: []v1.BDF{f.gpus[0].BDF}, Comm: "python", Pod: workload})
			},
			args:      []string{"0"},
			opts:      engine.ResetOptions{DryRun: true},
			wantClass: v1.FailureWorkloadHoldsDevice, wantDCGM: true, wantGPUs: []string{"gpu/0"},
		},
		{
			name:     "dry run changes nothing",
			args:     []string{"0"},
			opts:     engine.ResetOptions{DryRun: true},
			wantDCGM: true, wantGPUs: []string{"gpu/0"},
		},
		{
			name:       "keep cordoned leaves dcgm stopped",
			args:       []string{"0"},
			opts:       engine.ResetOptions{KeepCordoned: true},
			wantResets: 1, wantCordoned: 1, wantGPUs: []string{"gpu/0"},
		},
		{
			name: "a GPU cordoned before the reset stays cordoned",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				if err := f.emu.Cordon(t.Context(), f.gpus[0].BDF, "operator"); err != nil {
					t.Fatal(err)
				}
			},
			args:       []string{"0"},
			wantResets: 1, wantCordoned: 1, wantGPUs: []string{"gpu/0"},
		},
		{
			name: "another operation holds the lock",
			setup: func(t *testing.T, f *fixture) {
				t.Helper()
				unlock, err := f.lock.TryLock(t.Context(), "gpuzap drain gpu/5")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = unlock() })
			},
			args:      []string{"0"},
			wantClass: v1.FailureBusy, wantDCGM: true, wantGPUs: []string{"gpu/0"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var opts []engine.Option
			if tt.policy != nil {
				opts = append(opts, engine.WithPolicy(*tt.policy))
			}
			f := newFixture(t, cmp.Or(tt.profile, emulator.DefaultProfile), opts...)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			before := make(map[v1.BDF]v1.Settings)
			for _, g := range f.gpus {
				before[g.BDF], _ = f.emu.Snapshot(t.Context(), g)
			}

			rep, err := f.eng.Reset(t.Context(), tt.args, tt.opts)
			if err != nil {
				t.Fatalf("Reset: %v", err)
			}

			if got := failureClass(rep); got != tt.wantClass {
				t.Fatalf("failure class = %q, want %q (report: %+v)", got, tt.wantClass, rep.Failure)
			}
			if rep.Succeeded() != (tt.wantClass == "") {
				t.Errorf("phase = %s, want success=%v", rep.Phase, tt.wantClass == "")
			}
			if !slices.Equal(rep.GPUs, tt.wantGPUs) {
				t.Errorf("report GPUs = %v, want %v", rep.GPUs, tt.wantGPUs)
			}
			if got := f.resets(t); got != tt.wantResets {
				t.Errorf("resets = %d, want %d", got, tt.wantResets)
			}
			if got := len(f.cordoned(t)); got != tt.wantCordoned {
				t.Errorf("cordoned GPUs = %v, want %d", f.cordoned(t), tt.wantCordoned)
			}
			if got := f.dcgmRunning(t); got != tt.wantDCGM {
				t.Errorf("dcgm running = %v, want %v", got, tt.wantDCGM)
			}
			if rep.Succeeded() && !tt.opts.DryRun {
				for _, g := range f.gpus {
					after, _ := f.emu.Snapshot(t.Context(), g)
					if !maps.Equal(after, before[g.BDF]) {
						t.Errorf("%s settings = %v, want %v restored", g.Name(), after, before[g.BDF])
					}
				}
			}
		})
	}
}

func TestDrainThenResetThenUncordon(t *testing.T) {
	f := newFixture(t, emulator.DefaultProfile)
	ctx := t.Context()

	rep, err := f.eng.Drain(ctx, []string{"gpu/2"}, engine.DrainOptions{})
	if err != nil || !rep.Succeeded() {
		t.Fatalf("Drain = %+v, %v", rep.Failure, err)
	}
	if f.dcgmRunning(t) {
		t.Fatal("dcgm still running after drain")
	}
	if _, err := f.emu.Hold(emulator.Hold{GPUs: []v1.BDF{f.gpus[2].BDF}, Comm: "python"}); !errors.Is(err, gpu.ErrCordoned) {
		t.Fatalf("open of a drained GPU error = %v, want ErrCordoned", err)
	}

	rep, err = f.eng.Reset(ctx, []string{"2"}, engine.ResetOptions{})
	if err != nil || !rep.Succeeded() {
		t.Fatalf("Reset = %+v, %v", rep.Failure, err)
	}
	if got := f.cordoned(t); !slices.Equal(got, []v1.BDF{f.gpus[2].BDF}) {
		t.Fatalf("cordoned after reset = %v, want the drained GPU to stay cordoned", got)
	}

	rep, err = f.eng.Uncordon(ctx, []string{"2"})
	if err != nil || !rep.Succeeded() {
		t.Fatalf("Uncordon = %+v, %v", rep.Failure, err)
	}
	if !f.dcgmRunning(t) || len(f.cordoned(t)) != 0 {
		t.Errorf("after uncordon: dcgm running=%v cordoned=%v", f.dcgmRunning(t), f.cordoned(t))
	}
}

func TestDrainRefusedStaysCordoned(t *testing.T) {
	f := newFixture(t, emulator.DefaultProfile)
	f.hold(t, emulator.Hold{GPUs: []v1.BDF{f.gpus[0].BDF}, Comm: "python", Pod: &v1.PodRef{Namespace: "ml", Name: "llm-0"}})

	rep, err := f.eng.Drain(t.Context(), []string{"0"}, engine.DrainOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if failureClass(rep) != v1.FailureWorkloadHoldsDevice {
		t.Fatalf("failure = %+v, want WorkloadHoldsDevice", rep.Failure)
	}
	if len(f.cordoned(t)) != 1 || !f.dcgmRunning(t) {
		t.Errorf("cordoned=%v dcgm=%v, want cordoned and nothing evicted", f.cordoned(t), f.dcgmRunning(t))
	}
}

func TestUncordonWhileOtherGPUsCordoned(t *testing.T) {
	f := newFixture(t, emulator.DefaultProfile)
	ctx := t.Context()
	if rep, _ := f.eng.Drain(ctx, []string{"0", "1"}, engine.DrainOptions{}); !rep.Succeeded() {
		t.Fatalf("Drain: %+v", rep.Failure)
	}

	rep, err := f.eng.Uncordon(ctx, []string{"0"})
	if err != nil {
		t.Fatal(err)
	}
	if failureClass(rep) != v1.FailureRestoreFailed {
		t.Fatalf("failure = %+v, want RestoreFailed: dcgm opens gpu/1, still cordoned", rep.Failure)
	}

	if rep, _ := f.eng.Uncordon(ctx, []string{"1"}); !rep.Succeeded() {
		t.Fatalf("Uncordon gpu/1: %+v", rep.Failure)
	}
	if !f.dcgmRunning(t) {
		t.Error("dcgm not running once every GPU is uncordoned")
	}
}

func TestCordonIsIdempotent(t *testing.T) {
	f := newFixture(t, emulator.DefaultProfile)
	for range 2 {
		rep, err := f.eng.Cordon(t.Context(), []string{"all"}, "maintenance")
		if err != nil || !rep.Succeeded() {
			t.Fatalf("Cordon = %+v, %v", rep.Failure, err)
		}
	}
	if got := len(f.cordoned(t)); got != 8 {
		t.Errorf("cordoned = %d, want 8", got)
	}
}

func TestUnknownGPUIsAnError(t *testing.T) {
	f := newFixture(t, emulator.DefaultProfile)
	if _, err := f.eng.Reset(t.Context(), []string{"9"}, engine.ResetOptions{}); !errors.Is(err, gpu.ErrNotFound) {
		t.Errorf("Reset(9) error = %v, want ErrNotFound", err)
	}
}

func TestList(t *testing.T) {
	f := newFixture(t, emulator.DefaultProfile)
	f.hold(t, emulator.Hold{GPUs: []v1.BDF{f.gpus[1].BDF}, Comm: "python", Pod: &v1.PodRef{Namespace: "ml", Name: "llm-0"}})
	if err := f.emu.Cordon(t.Context(), f.gpus[1].BDF, "test"); err != nil {
		t.Fatal(err)
	}

	got, err := f.eng.List(t.Context(), []string{"0", "1"})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		status  string
		holders []v1.Action
	}{
		{status: "Ready", holders: []v1.Action{v1.ActionKeep, v1.ActionEvict}},
		{status: "Ready,Cordoned", holders: []v1.Action{v1.ActionKeep, v1.ActionEvict, v1.ActionBlock}},
	}
	for i, tt := range tests {
		if got[i].Status() != tt.status {
			t.Errorf("%s status = %s, want %s", got[i].Name(), got[i].Status(), tt.status)
		}
		var actions []v1.Action
		for _, h := range got[i].Holders {
			actions = append(actions, h.Decision.Action)
		}
		if !slices.Equal(actions, tt.holders) {
			t.Errorf("%s holder actions = %v, want %v", got[i].Name(), actions, tt.holders)
		}
	}
}

func failureClass(r v1.Report) v1.FailureClass {
	if r.Failure == nil {
		return ""
	}
	return r.Failure.Class
}
