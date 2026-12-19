package drain_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakehost"
)

func pod(namespace, name, container string, podLabels ...string) *gpu.Pod {
	p := &gpu.Pod{Namespace: namespace, Name: name, UID: "uid-" + name, Container: container, Labels: map[string]string{}}
	for i := 0; i+1 < len(podLabels); i += 2 {
		p.Labels[podLabels[i]] = podLabels[i+1]
	}
	return p
}

func (e *emulator) runPod(p *gpu.Pod, gpus ...string) {
	e.t.Helper()
	e.runInPod(p, "python", gpus...)
}

func (e *emulator) runInPod(p *gpu.Pod, command string, gpus ...string) {
	e.t.Helper()
	_, err := e.host.Hold(fakehost.Process{Command: command, Pod: p}, e.gpus(gpus...))
	require.NoError(e.t, err)
}

// pods lists, as namespace/pod/container@gpuN, the pod containers holding each GPU.
func (e *emulator) pods() []string {
	e.t.Helper()
	var files []gpu.DeviceFile
	names := map[string]string{}
	for _, d := range e.gpus("all") {
		files = append(files, d.Info().File)
		names[d.Info().File.Path] = d.Info().Name
	}
	holders, err := e.host.Holders(e.t.Context(), files)
	require.NoError(e.t, err)
	var out []string
	for _, h := range holders {
		if h.Pod != nil {
			out = append(out, h.Pod.Namespace+"/"+h.Pod.Name+"/"+h.Pod.Container+"@"+names[h.Path])
		}
	}
	slices.Sort(out)
	return out
}

func (e *emulator) crashLooping() []string {
	e.t.Helper()
	got, err := e.host.CrashLooping()
	require.NoError(e.t, err)
	return got
}

func TestDrainPods(t *testing.T) {
	trainer := pod("ml", "trainer-0", "trainer", "app", "trainer")
	inference := pod("serving", "inference-0", "server", "app", "inference")
	monitor := pod("monitoring", "probe-x", "probe", "app", "probe")
	driver := pod("gpu-operator", "nvidia-driver-daemonset-x", "nvidia-driver")
	tests := []struct {
		name             string
		setup            func(e *emulator)
		policy           drain.PodPolicy
		dryRun           bool
		wantErr          string
		wantOut          string
		wantDrained      []string
		wantCrashLooping []string
		wantUncordoned   []string
	}{
		{
			name:    "without a policy a pod on the GPU blocks the drain",
			setup:   func(e *emulator) { e.runPod(trainer, "gpu3") },
			policy:  drain.PodPolicy{},
			wantErr: "cannot drain: gpu3 held by pid 1002 (python) in pod ml/trainer-0 container trainer",
		},
		{
			name:             "an evicted pod restarts in place and backs off until uncordon",
			setup:            func(e *emulator) { e.runPod(trainer, "gpu3") },
			policy:           drain.PodPolicy{Evict: labels.Everything()},
			wantOut:          `msg="evicting pod; the kubelet restarts it in place" pod=ml/trainer-0 container=trainer` + "\n",
			wantCrashLooping: []string{"ml/trainer-0/trainer"},
			wantUncordoned:   []string{"ml/trainer-0/trainer@gpu3"},
		},
		{
			name: "pods on other GPUs keep running",
			setup: func(e *emulator) {
				e.runPod(trainer, "gpu3")
				e.runPod(inference, "gpu5")
			},
			policy:           drain.PodPolicy{Evict: labels.Everything()},
			wantDrained:      []string{"serving/inference-0/server@gpu5"},
			wantCrashLooping: []string{"ml/trainer-0/trainer"},
			wantUncordoned:   []string{"ml/trainer-0/trainer@gpu3", "serving/inference-0/server@gpu5"},
		},
		{
			name:             "a pod on the GPU and another restarts on both",
			setup:            func(e *emulator) { e.runPod(trainer, "gpu3", "gpu5") },
			policy:           drain.PodPolicy{Evict: labels.Everything()},
			wantCrashLooping: []string{"ml/trainer-0/trainer"},
			wantUncordoned:   []string{"ml/trainer-0/trainer@gpu3", "ml/trainer-0/trainer@gpu5"},
		},
		{
			name:    "a pod the selector leaves out blocks the drain",
			setup:   func(e *emulator) { e.runPod(inference, "gpu3") },
			policy:  drain.PodPolicy{Evict: labels.SelectorFromSet(labels.Set{"app": "trainer"})},
			wantErr: "gpu3 held by pid 1002 (python) in pod serving/inference-0 container server",
		},
		{
			name:             "a selector on the kubelet's namespace label",
			setup:            func(e *emulator) { e.runPod(trainer, "gpu3") },
			policy:           drain.PodPolicy{Evict: labels.SelectorFromSet(labels.Set{gpu.PodNamespaceLabel: "ml"})},
			wantCrashLooping: []string{"ml/trainer-0/trainer"},
			wantUncordoned:   []string{"ml/trainer-0/trainer@gpu3"},
		},
		{
			name:           "a kept pod stays even when evict selects it too",
			setup:          func(e *emulator) { e.runPod(monitor, "gpu3") },
			policy:         drain.PodPolicy{Evict: labels.Everything(), Keep: labels.SelectorFromSet(labels.Set{"app": "probe"})},
			wantDrained:    []string{"monitoring/probe-x/probe@gpu3"},
			wantUncordoned: []string{"monitoring/probe-x/probe@gpu3"},
		},
		{
			name:           "the vendor's daemon stays in a driver container, its comm truncated",
			setup:          func(e *emulator) { e.runInPod(driver, "nvidia-persiste", "gpu3") },
			policy:         drain.PodPolicy{Evict: labels.Everything()},
			wantDrained:    []string{"gpu-operator/nvidia-driver-daemonset-x/nvidia-driver@gpu3"},
			wantUncordoned: []string{"gpu-operator/nvidia-driver-daemonset-x/nvidia-driver@gpu3"},
		},
		{
			name: "a holder sharing a container with the vendor's daemon blocks the drain",
			setup: func(e *emulator) {
				e.runInPod(driver, "nvidia-persistenced", "gpu3")
				e.runInPod(driver, "nvidia-smi", "gpu3")
			},
			policy:  drain.PodPolicy{Evict: labels.Everything()},
			wantErr: "(nvidia-smi) in pod gpu-operator/nvidia-driver-daemonset-x container nvidia-driver, which shares its container with nvidia-persistenced",
		},
		{
			name:           "dry run stops nothing",
			setup:          func(e *emulator) { e.runPod(trainer, "gpu3") },
			policy:         drain.PodPolicy{Evict: labels.Everything()},
			dryRun:         true,
			wantOut:        `msg="evicting pod" pod=ml/trainer-0 container=trainer dry_run=true` + "\n",
			wantDrained:    []string{"ml/trainer-0/trainer@gpu3"},
			wantUncordoned: []string{"ml/trainer-0/trainer@gpu3"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			tt.setup(e)
			e.out.Reset()
			h := e.helper()
			h.Pods = tt.policy
			before := e.pods()

			err := h.Drain(t.Context(), e.gpus("gpu3"), tt.dryRun)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.Equal(t, before, e.pods(), "a refused drain stops nothing")
				return
			}
			require.NoError(t, err)
			require.Contains(t, e.out.String(), tt.wantOut)
			require.Equal(t, tt.wantDrained, e.pods())
			require.Equal(t, tt.wantCrashLooping, e.crashLooping())

			require.NoError(t, h.Uncordon(t.Context(), e.gpus("gpu3")))
			require.Equal(t, tt.wantUncordoned, e.pods())
			require.Empty(t, e.crashLooping())
		})
	}
}

func TestDrainResetUncordonRestartsOnlyTheEvictedPod(t *testing.T) {
	e := newEmulator(t)
	e.runPod(pod("ml", "trainer-0", "trainer"), "gpu3")
	e.runPod(pod("serving", "inference-0", "server"), "gpu5")
	h := e.helper()
	h.Pods = drain.PodPolicy{Evict: labels.Everything()}

	require.NoError(t, h.Drain(t.Context(), e.gpus("gpu3"), false))
	require.NoError(t, h.Reset(t.Context(), e.gpus("gpu3"), drain.ResetOptions{}))
	require.NoError(t, h.Uncordon(t.Context(), e.gpus("gpu3")))
	require.Equal(t, []int{0, 0, 0, 1, 0, 0, 0, 0}, e.resets())
	require.Equal(t, []string{"ml/trainer-0/trainer@gpu3", "serving/inference-0/server@gpu5"}, e.pods())
	require.Empty(t, e.crashLooping())
	require.Empty(t, e.cordoned())
}

// graces records the grace period of every container stop.
type graces struct {
	fakehost.Host
	mu  *sync.Mutex
	got *[]time.Duration
}

func (g graces) StopContainer(ctx context.Context, id string, grace time.Duration) error {
	g.mu.Lock()
	*g.got = append(*g.got, grace)
	g.mu.Unlock()
	return g.Host.StopContainer(ctx, id, grace)
}

func TestStopUsesThePodsGracePeriod(t *testing.T) {
	tests := []struct {
		name     string
		podGrace time.Duration
		override time.Duration
		want     time.Duration
	}{
		{name: "the pod's own", podGrace: 45 * time.Second, want: 45 * time.Second},
		{name: "the helper's override", podGrace: 45 * time.Second, override: 5 * time.Second, want: 5 * time.Second},
		{name: "the Kubernetes default when unknown", want: drain.DefaultGracePeriod},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEmulator(t)
			p := pod("ml", "trainer-0", "trainer")
			p.GracePeriod = tt.podGrace
			e.runPod(p, "gpu3")
			var got []time.Duration
			e.view = graces{Host: e.host, mu: &sync.Mutex{}, got: &got}
			h := e.helper()
			h.Pods = drain.PodPolicy{Evict: labels.Everything()}
			h.GracePeriod = tt.override

			require.NoError(t, h.Drain(t.Context(), e.gpus("gpu3"), false))
			require.Equal(t, []time.Duration{tt.want}, got)
		})
	}
}
