package drain_test

import (
	"context"
	"errors"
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
	require.ErrorContains(t, e.helper().Reset(t.Context(), e.gpus("gpu3"), true), "gpu3 held by kernel module nvidia_drm")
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
			wantOut:    "unloading kernel module nvidia_drm\n",
			wantLoaded: [3]bool{false, true, true},
		},
		{
			name:       "it stays out while another GPU is drained",
			also:       "gpu5",
			wantOut:    "unloading kernel module nvidia_drm\n",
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

			require.NoError(t, h.Reset(t.Context(), e.gpus("gpu3"), false), "a reset needs no flag once the module is out")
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
