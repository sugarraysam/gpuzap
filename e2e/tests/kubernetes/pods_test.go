//go:build e2e

package kubernetes

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/fakenvidia"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/kube"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
)

func TestPods(t *testing.T) {
	rt := kube.Need(t)
	const trainer, server = "ml/trainer-0/trainer", "ml/server-0/server"
	kube.Kubectl(t, "apiVersion: v1\nkind: Namespace\nmetadata: {name: ml}\n", "apply", "--filename", "-")
	t.Cleanup(func() { kube.Kubectl(t, "", "delete", "namespace", "ml", "--wait=false") })

	// restore gives each case new pods, so none inherits another's back-off,
	// and returns the GPU of the trainer and of the server.
	restore := func(t *testing.T) (gpu, other string) {
		t.Helper()
		system.Restore(t)
		kube.Kubectl(t, kube.GPUPod("ml", "trainer-0", "trainer")+"---\n"+kube.GPUPod("ml", "server-0", "server"),
			"apply", "--filename", "-")
		t.Cleanup(func() {
			kube.Kubectl(t, "", "delete", "pod", "--namespace", "ml", "--all", "--wait=true", "--timeout=120s")
		})
		kube.Kubectl(t, "", "wait", "--namespace", "ml", "--for=condition=Ready", "pod", "--all", "--timeout=300s")
		kube.EventuallyPodsHold(t, trainer, server)
		held := kube.PodGPUs(t)
		require.NotEqual(t, held[trainer], held[server], "the device plugin gives each pod its own GPU")
		return held[trainer], held[server]
	}

	t.Run("get holders shows the pod and what a drain would do with it", func(t *testing.T) {
		gpu, _ := restore(t)
		for flags, want := range map[string]string{"": "block", "--evict-pods app=trainer": "evict", "--evict-pods app=server": "block"} {
			args := append([]string{"get", "holders", gpu}, strings.Fields(flags)...)
			var found bool
			for _, row := range gpuzap.Rows(t, gpuzap.MustRun(t, args...)) {
				if row["POD"] != trainer {
					continue
				}
				found = true
				require.Equal(t, "trainer", row["COMMAND"])
				cgroup := system.ReadTrim(t, "/proc/"+row["PID"]+"/cgroup")
				require.Contains(t, cgroup, rt.Scope, "the pod runs under %s", profile.Get().Runtime)
				require.Equal(t, want, row["ON DRAIN"], flags)
			}
			require.True(t, found, "no holder in %s", trainer)
		}
	})

	tests := []struct {
		name    string
		runtime string // the container runtime during the drain: running, stopped, frozen or second
		flags   string
		wantErr string
	}{
		{name: "a pod refuses the drain without --evict-pods", wantErr: "in pod ml/trainer-0 container trainer"},
		{name: "a pod refuses the drain when --evict-pods does not select it", flags: "--evict-pods app=server", wantErr: "in pod ml/trainer-0 container trainer"},
		{
			name:    "with the container runtime stopped, a container gpuzap cannot tie to its pod refuses the drain, naming the runtime",
			runtime: "stopped",
			flags:   "--evict-pods app=trainer",
			wantErr: "no container runtime answers on this Kubernetes node: is containerd or CRI-O running?",
		},
		{
			name:    "with the container runtime frozen, the drain fails fast and stops nothing",
			runtime: "frozen",
			flags:   "--evict-pods app=trainer",
			wantErr: "find the pods of the containers holding the devices: ",
		},
		{
			name:    "with a second container runtime on the node, the drain refuses and stops nothing",
			runtime: "second",
			flags:   "--evict-pods app=trainer",
			wantErr: "this node runs more than one container runtime (/run/containerd/containerd.sock, /run/k3s/containerd/containerd.sock): gpuzap needs exactly one",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.runtime == "second" && profile.Get().Runtime != "containerd-k3s" {
				t.Skip("only containerd-k3s installs a second containerd, at containerd's own address (E24)")
			}
			gpu, _ := restore(t)
			before := kube.Restarts(t, "ml", "app=trainer")
			unit := rt.Unit
			switch tt.runtime {
			case "second":
				system.Systemctl(t, "start", "containerd-idle.service")
				t.Cleanup(func() { system.Systemctl(t, "stop", "containerd-idle.service") })
			case "stopped":
				system.Systemctl(t, "stop", unit)
				t.Cleanup(func() { system.Systemctl(t, "start", unit) })
			case "frozen":
				system.Systemctl(t, "kill", "--kill-whom=main", "--signal=SIGSTOP", unit)
				t.Cleanup(func() { system.Systemctl(t, "kill", "--kill-whom=main", "--signal=SIGCONT", unit) })
			}
			out, err := gpuzap.Run(t, append([]string{"drain", gpu}, strings.Fields(tt.flags)...)...)
			require.Error(t, err)
			require.Contains(t, out, tt.wantErr)
			require.Equal(t, before, kube.Restarts(t, "ml", "app=trainer"), "a refused drain stops nothing")
			require.True(t, system.Active("nvidia-dcgm.service"), "a refused drain stops nothing")
			require.Equal(t, "Ready,Cordoned", gpuzap.Status(t, gpu))
		})
	}

	t.Run("an evicted container restarts in place, backs off while cordoned, and gets its GPU back", func(t *testing.T) {
		gpu, other := restore(t)
		trainerBefore, serverBefore := kube.Restarts(t, "ml", "app=trainer"), kube.Restarts(t, "ml", "app=server")
		out := gpuzap.MustRun(t, "drain", gpu, "--evict-pods", "app=trainer")
		require.Contains(t, out, `msg="evicting pod; the kubelet restarts it in place" pod=ml/trainer-0 container=trainer`)
		require.Contains(t, out, "msg=drained gpu="+gpu)

		require.EventuallyWithT(t, func(c *assert.CollectT) {
			last := kube.Kubectl(t, "", "get", "pod", "--namespace", "ml", "trainer-0", "--output",
				"jsonpath={.status.containerStatuses[0].lastState.terminated.exitCode} {.status.containerStatuses[0].lastState.terminated.message}")
			require.True(c, strings.HasPrefix(last, "1 "), last)
			require.Contains(c, last, "device or resource busy")
		}, 2*time.Minute, 2*time.Second, "the restarted container cannot open its cordoned GPU")
		require.Greater(t, kube.Restarts(t, "ml", "app=trainer"), trainerBefore)
		require.Equal(t, serverBefore, kube.Restarts(t, "ml", "app=server"), "a pod on another GPU is untouched")
		require.Equal(t, other, kube.PodGPUs(t)[server])

		gpuzap.MustRun(t, "reset", gpu)
		gpuzap.MustRun(t, "uncordon", gpu)
		kube.EventuallyPodsHold(t, trainer)
		require.Equal(t, gpu, kube.PodGPUs(t)[trainer], "the pod keeps its GPU")
	})

	t.Run("a pod that holds its GPU again before the last uncordon is left running", func(t *testing.T) {
		gpu, other := restore(t)
		spare := ""
		for i := range profile.Get().GPUs {
			if g := "gpu" + strconv.Itoa(i); g != gpu && g != other {
				spare = g
				break
			}
		}
		gpuzap.MustRun(t, "cordon", spare)
		gpuzap.MustRun(t, "drain", gpu, "--evict-pods", "app=trainer")
		gpuzap.MustRun(t, "reset", gpu)
		gpuzap.MustRun(t, "uncordon", gpu)
		kube.EventuallyPodsHold(t, trainer)
		before := kube.Restarts(t, "ml", "app=trainer")

		out := gpuzap.MustRun(t, "uncordon", spare)
		require.Contains(t, out, `msg="pod already holds its GPUs again; leaving it running" pod=ml/trainer-0 container=trainer`)
		require.Never(t, func() bool { return kube.Restarts(t, "ml", "app=trainer") != before },
			20*time.Second, 2*time.Second, "the kubelet counts a stop as a crash and backs off")
		require.Equal(t, gpu, kube.PodGPUs(t)[trainer])
	})

	t.Run("evicting all pods leaves the pods on other GPUs alone", func(t *testing.T) {
		gpu, other := restore(t)
		serverBefore := kube.Restarts(t, "ml", "app=server")
		gpuzap.MustRun(t, "drain", gpu, "--evict-pods", "all")
		require.Equal(t, serverBefore, kube.Restarts(t, "ml", "app=server"))
		require.Equal(t, other, kube.PodGPUs(t)[server])
	})

	t.Run("a kept pod lets the drain finish, and the reset then fails while it holds the GPU", func(t *testing.T) {
		gpu, _ := restore(t)
		gpuzap.MustRun(t, "drain", gpu, "--keep-pods", "app=trainer")
		require.Equal(t, gpu, kube.PodGPUs(t)[trainer])
		minor, err := strconv.Atoi(strings.TrimPrefix(gpu, "gpu"))
		require.NoError(t, err)
		before := fakenvidia.Resets(t, minor)
		out, err := gpuzap.Run(t, "reset", gpu)
		require.Error(t, err)
		require.Contains(t, out, "in pod ml/trainer-0 container trainer: drain it first")
		require.Equal(t, before, fakenvidia.Resets(t, minor))
	})
}
