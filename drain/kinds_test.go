package drain_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakehost"
)

func TestClassify(t *testing.T) {
	pod := func(app string) *gpu.Pod {
		return &gpu.Pod{Namespace: "ml", Name: "p-0", Container: "c", Labels: map[string]string{"app": app}}
	}
	tests := []struct {
		name   string
		holder gpu.Holder
		want   drain.Action
	}{
		{name: "a vendor daemon stays", holder: gpu.Holder{Command: "nvidia-persistenced", Unit: "nvidia-persistenced.service"}, want: drain.Keep},
		{name: "a truncated vendor daemon stays", holder: gpu.Holder{Command: "nvidia-persiste"}, want: drain.Keep},
		{name: "a vendor daemon in a pod stays", holder: gpu.Holder{Command: "nv-fabricmanager", Pod: pod("driver")}, want: drain.Keep},
		{name: "a stop unit is evicted", holder: gpu.Holder{Command: "nv-hostengine", Unit: "nvidia-dcgm.service"}, want: drain.Evict},
		{name: "another unit blocks", holder: gpu.Holder{Command: "agent", Unit: "agent.service"}, want: drain.Block},
		{name: "an evicted pod", holder: gpu.Holder{Command: "python", Pod: pod("trainer")}, want: drain.Evict},
		{name: "a kept pod", holder: gpu.Holder{Command: "python", Pod: pod("probe")}, want: drain.Keep},
		{name: "a pod no selector picks blocks", holder: gpu.Holder{Command: "python", Pod: pod("other")}, want: drain.Block},
		{name: "a pod in a stop unit is a pod", holder: gpu.Holder{Command: "python", Unit: "nvidia-dcgm.service", Pod: pod("other")}, want: drain.Block},
		{name: "a container outside Kubernetes blocks", holder: gpu.Holder{Command: "python", Container: "0123"}, want: drain.Block},
		{name: "a kernel module blocks", holder: gpu.Holder{Module: "nvidia_drm"}, want: drain.Block},
	}
	h := drain.Helper{Host: fakehost.New(t.TempDir() + "/state.json"), Pods: drain.PodPolicy{
		Evict: labels.SelectorFromSet(labels.Set{"app": "trainer"}),
		Keep:  labels.SelectorFromSet(labels.Set{"app": "probe"}),
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, h.Classify(tt.holder))
		})
	}
}

// moduleHeld is a host where a kernel module holds every GPU.
type moduleHeld struct{ fakehost.Host }

func (h moduleHeld) Holders(ctx context.Context, files []gpu.DeviceFile) ([]gpu.Holder, error) {
	found, err := h.Host.Holders(ctx, files)
	for _, f := range files {
		found = append(found, gpu.Holder{Module: "nvidia_drm", Note: "unload it", Path: f.Path})
	}
	return found, err
}

func TestKernelModuleBlocks(t *testing.T) {
	e := newEmulator(t)
	e.view = moduleHeld{e.host}
	err := e.helper().Drain(t.Context(), e.gpus("gpu3"), false)
	require.EqualError(t, err, "cannot drain: gpu3 held by kernel module nvidia_drm (unload it)")
	require.ErrorContains(t, e.helper().Reset(t.Context(), e.gpus("gpu3"), drain.ResetOptions{DryRun: true}), "gpu3 held by kernel module nvidia_drm")
}

func TestDrainUnloadsModules(t *testing.T) {
	tests := []struct {
		name       string
		failUnload bool
		also       string
		wantErr    string
		wantOut    string
		// loaded after the drain, after the first uncordon, and after the last.
		wantLoaded [3]bool
	}{
		{
			name:       "the drain unloads it, the uncordon loads it",
			wantOut:    `msg="unloading kernel module" module=nvidia_drm` + "\n",
			wantLoaded: [3]bool{false, true, true},
		},
		{
			name:       "it stays out while another GPU is drained",
			also:       "gpu5",
			wantOut:    `msg="unloading kernel module" module=nvidia_drm` + "\n",
			wantLoaded: [3]bool{false, false, true},
		},
		{
			name:       "a module that will not unload refuses the drain",
			failUnload: true,
			wantErr:    "unload nvidia_drm: in use",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			require.NoError(t, e.host.SetModule("nvidia_drm", true, map[string]string{"modeset": "Y"}))
			if tt.failUnload {
				e.view = busyModules{e.host}
			}
			h := e.helper()
			h.UnloadModules = true
			drained := e.gpus("gpu3")
			if tt.also != "" {
				drained = append(drained, e.gpus(tt.also)...)
			}
			err := h.Drain(t.Context(), drained, false)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.True(t, moduleLoaded(t, e))
				return
			}
			require.NoError(t, err)
			require.Contains(t, e.out.String(), tt.wantOut)
			require.Equal(t, tt.wantLoaded[0], moduleLoaded(t, e))

			require.NoError(t, h.Reset(t.Context(), e.gpus("gpu3"), drain.ResetOptions{}), "a reset needs no flag once the module is out")
			require.NoError(t, h.Uncordon(t.Context(), e.gpus("gpu3")))
			require.Equal(t, tt.wantLoaded[1], moduleLoaded(t, e))
			require.NoError(t, h.Uncordon(t.Context(), drained))
			require.Equal(t, tt.wantLoaded[2], moduleLoaded(t, e))
		})
	}
}

func moduleLoaded(t *testing.T, e *emulator) bool {
	t.Helper()
	loaded, err := e.host.ModuleLoaded("nvidia_drm")
	require.NoError(t, err)
	return loaded
}

// busyModules is a host whose modules refuse to unload.
type busyModules struct{ fakehost.Host }

func (busyModules) UnloadModule(context.Context, string) error {
	return errors.New("in use: 1 reference")
}

func TestAnOperatorsUnloadStays(t *testing.T) {
	e := newEmulator(t)
	require.NoError(t, e.host.SetModule("nvidia_drm", true, map[string]string{"modeset": "Y"}))
	require.NoError(t, e.host.SetModule("nvidia_drm", false, nil))
	require.NoError(t, e.helper().Uncordon(t.Context(), e.gpus("gpu1")))
	require.False(t, moduleLoaded(t, e))
}

func (e *emulator) holding(name string) []string {
	e.t.Helper()
	holders, err := e.host.Holders(e.t.Context(), []gpu.DeviceFile{e.gpus(name)[0].Info().File})
	require.NoError(e.t, err)
	var commands []string
	for _, h := range holders {
		commands = append(commands, h.Command)
	}
	return commands
}

func TestUncordonBringsBackWhatStartedUnderACordon(t *testing.T) {
	drained := func(names ...string) func(*emulator, drain.Helper) {
		return func(e *emulator, h drain.Helper) {
			require.NoError(e.t, h.Drain(e.t.Context(), e.gpus(names...), false))
		}
	}
	uncordoned := func(names ...string) func(*emulator, drain.Helper) {
		return func(e *emulator, h drain.Helper) { require.NoError(e.t, h.Uncordon(e.t.Context(), e.gpus(names...))) }
	}
	held := func(skips bool, gpus ...string) func(*emulator, drain.Helper) {
		return func(e *emulator, _ drain.Helper) {
			_, err := e.host.Hold(fakehost.Process{Command: "python", Pod: pod("ml", "trainer-0", "trainer"), SkipsCordoned: skips}, e.gpus(gpus...))
			require.NoError(e.t, err)
		}
	}
	persistencedRestarted := func(e *emulator, _ drain.Helper) {
		require.NoError(e.t, e.host.Cordon(e.t.Context(), e.gpus("gpu2")[0].Info().File, 0))
		require.NoError(e.t, e.host.SetUnit(fakehost.Persistenced, false))
		require.NoError(e.t, e.host.SetUnit(fakehost.Persistenced, true))
	}
	resetAll := func(e *emulator, h drain.Helper) {
		require.NoError(e.t, h.Drain(e.t.Context(), e.gpus("all"), false))
		require.NoError(e.t, h.Reset(e.t.Context(), e.gpus("all"), drain.ResetOptions{}))
		require.Empty(e.t, slices.DeleteFunc(e.holding("gpu0"), func(c string) bool { return c != "nvidia-persistenced" }))
	}
	tests := []struct {
		name        string
		setup       []func(*emulator, drain.Helper)
		uncordon    string
		wantOut     string
		wantNotOut  string
		wantHeld    map[string]string
		wantNotHeld map[string]string
	}{
		{
			name:        "DCGM stays stopped while a GPU stays cordoned",
			setup:       []func(*emulator, drain.Helper){drained("gpu1", "gpu2")},
			uncordon:    "gpu1",
			wantNotHeld: map[string]string{"gpu1": "nv-hostengine", "gpu0": "nv-hostengine"},
		},
		{
			name:     "the last uncordon starts DCGM",
			setup:    []func(*emulator, drain.Helper){drained("gpu1", "gpu2"), uncordoned("gpu1")},
			uncordon: "gpu2",
			wantHeld: map[string]string{"gpu1": "nv-hostengine", "gpu2": "nv-hostengine"},
		},
		{
			name:     "the last uncordon restarts a pod that started without the cordoned GPU",
			setup:    []func(*emulator, drain.Helper){held(true, "gpu0", "gpu1"), drained("gpu1")},
			uncordon: "gpu1",
			wantOut:  `msg="restarting pod so it opens every GPU" pod=ml/trainer-0 container=trainer` + "\n",
			wantHeld: map[string]string{"gpu0": "python", "gpu1": "python"},
		},
		{
			name:       "a pod in back-off starts with every GPU, is not restarted and is named",
			setup:      []func(*emulator, drain.Helper){held(false, "gpu0", "gpu1"), drained("gpu1")},
			uncordon:   "gpu1",
			wantOut:    `msg="pod in the kubelet's crash-loop back-off; it starts with every GPU when that ends`,
			wantNotOut: "restarting",
			wantHeld:   map[string]string{"gpu1": "python"},
		},
		{
			name:       "a pod gpuzap did not evict is not restarted",
			setup:      []func(*emulator, drain.Helper){held(true, "gpu0"), drained("gpu1")},
			uncordon:   "gpu1",
			wantNotOut: "restarting",
		},
		{
			name:     "persistenced started under a cordon opens the GPU again",
			setup:    []func(*emulator, drain.Helper){persistencedRestarted},
			uncordon: "gpu2",
			wantOut:  `msg="asking the vendor's daemons to open the GPU again" gpu=gpu2 daemons=[nvidia-persistenced.service]` + "\n",
			wantHeld: map[string]string{"gpu2": "nvidia-persistenced"},
		},
		{
			name:     "persistenced that lost every GPU to a reset under a full cordon opens them again",
			setup:    []func(*emulator, drain.Helper){resetAll},
			uncordon: "all",
			wantOut:  `msg="asking the vendor's daemons to open the GPU again" gpu=gpu7` + "\n",
			wantHeld: map[string]string{"gpu0": "nvidia-persistenced", "gpu7": "nvidia-persistenced"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			h := e.helper()
			h.Pods = drain.PodPolicy{Evict: labels.Everything()}
			for _, step := range tt.setup {
				step(e, h)
			}
			e.out.Reset()

			require.NoError(t, h.Uncordon(t.Context(), e.gpus(tt.uncordon)))
			require.Contains(t, e.out.String(), tt.wantOut)
			if tt.wantNotOut != "" {
				require.NotContains(t, e.out.String(), tt.wantNotOut)
			}
			for name, command := range tt.wantHeld {
				require.Contains(t, e.holding(name), command, name)
			}
			for name, command := range tt.wantNotHeld {
				require.NotContains(t, e.holding(name), command, name)
			}
		})
	}
}

// recorded is a host that records when the last uncordon loads modules,
// starts units and restarts pods.
type recorded struct {
	fakehost.Host
	calls *[]string
}

func (h recorded) LoadModule(ctx context.Context, name string) error {
	*h.calls = append(*h.calls, "load "+name)
	return h.Host.LoadModule(ctx, name)
}

func (h recorded) StartUnit(ctx context.Context, name string) error {
	*h.calls = append(*h.calls, "start "+name)
	return h.Host.StartUnit(ctx, name)
}

func (h recorded) RestartPods(ctx context.Context) ([]gpu.Pod, error) {
	*h.calls = append(*h.calls, "restart pods")
	return h.Host.RestartPods(ctx)
}

func TestLastUncordonUndoesTheDrainInReverse(t *testing.T) {
	e := newEmulator(t)
	require.NoError(t, e.host.SetModule("nvidia_drm", true, map[string]string{"modeset": "Y"}))
	var calls []string
	e.view = recorded{Host: e.host, calls: &calls}
	h := e.helper()
	h.UnloadModules = true
	require.NoError(t, h.Drain(t.Context(), e.gpus("gpu3"), false))
	calls = nil

	require.NoError(t, h.Uncordon(t.Context(), e.gpus("gpu3")))
	require.Equal(t, []string{"load nvidia_drm", "start " + fakehost.DCGM, "restart pods"}, calls,
		"units and pods start once the device nodes the modules make are back")
}
