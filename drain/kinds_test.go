package drain_test

import (
	"context"
	"slices"
	"testing"
	"time"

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

// noHolderExemption is a host whose cordon cannot exempt a holder, the way
// gpuzap behaved before it did.
type noHolderExemption struct{ fakehost.Host }

func (noHolderExemption) ExemptHolders(context.Context, []gpu.Holder, time.Duration) (func() error, error) {
	return func() error { return nil }, nil
}

func TestResetKeepsPersistencedHolding(t *testing.T) {
	tests := []struct {
		name     string
		exempt   bool
		wantHeld bool
		wantOut  string
	}{
		{name: "exempt, persistenced opens the GPU again", exempt: true, wantHeld: true},
		{
			name:    "not exempt, the cordon refuses its reopen",
			wantOut: "warning: gpu3 held by pid 1000 (nvidia-persistenced) in unit nvidia-persistenced.service before the reset, and not after\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			if !tt.exempt {
				e.view = noHolderExemption{e.host}
			}
			require.NoError(t, e.helper().Drain(t.Context(), e.gpus("gpu3"), false))
			e.out.Reset()

			require.NoError(t, e.helper().Reset(t.Context(), e.gpus("gpu3"), false))
			holders, err := e.host.Holders(t.Context(), []gpu.DeviceFile{e.gpus("gpu3")[0].Info().File})
			require.NoError(t, err)
			held := slices.ContainsFunc(holders, func(h gpu.Holder) bool { return h.Command == "nvidia-persistenced" })
			require.Equal(t, tt.wantHeld, held)
			require.Equal(t, tt.wantOut+"gpu3 reset\n", e.out.String())
			require.Empty(t, exempted(t, e), "the exemption ends with the reset")
		})
	}
}

func exempted(t *testing.T, e *emulator) []int {
	t.Helper()
	pids, err := e.host.Exempted()
	require.NoError(t, err)
	return pids
}
