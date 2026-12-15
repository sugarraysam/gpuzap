//go:build e2e

package tests

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	kubeconfig = "/etc/rancher/k3s/k3s.yaml"
	pauseImage = "registry.k8s.io/pause:3.10.1@sha256:278fb9dbcca9518083ad1e11276933a2e96f23de604a3a08cc3c80002767d24c"
)

// runtimeScopes is the prefix of a container's systemd scope (E11).
var runtimeScopes = map[string]string{"containerd": "/cri-containerd-", "crio": "/crio-"}

var runtimeUnits = map[string]string{"containerd": "containerd.service", "crio": "crio.service"}

func needKubernetes(t *testing.T) {
	t.Helper()
	needHostDaemons(t)
	require.Contains(t, profile.Roles, "gpu_device_plugin", "profile %s has no device plugin", profile.Name)
	require.Contains(t, runtimeScopes, profile.Runtime, "profile %s names no container runtime", profile.Name)
}

func kubectl(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("kubectl", append([]string{"--kubeconfig", kubeconfig}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "kubectl %s\n%s", strings.Join(args, " "), out)
	return strings.TrimSpace(string(out))
}

// gpuPod is a pod given one GPU by the device plugin, whose container holds
// it as a process named after the pod's app (gpu-hold mounted from the host).
// It uses the host's network: gpuzap never touches a pod's.
func gpuPod(namespace, name, app string) string {
	return fmt.Sprintf(`apiVersion: v1
kind: Pod
metadata:
  name: %[2]s
  namespace: %[1]s
  labels: {app: %[3]s}
spec:
  hostNetwork: true
  restartPolicy: Always
  terminationGracePeriodSeconds: 5
  containers:
    - name: %[3]s
      image: %[4]s
      command: [/%[3]s, all]
      terminationMessagePolicy: FallbackToLogsOnError
      resources:
        limits: {nvidia.com/gpu: 1}
      volumeMounts:
        - {name: gpu-hold, mountPath: /%[3]s}
  volumes:
    - name: gpu-hold
      hostPath: {path: %[5]s, type: File}
`, namespace, name, app, pauseImage, gpuHold)
}

// podGPUs maps each pod holding a GPU, as namespace/name/container, to that GPU.
func podGPUs(t *testing.T) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, row := range rows(t, mustGpuzap(t, "get", "holders")) {
		if row["POD"] != "-" {
			got[row["POD"]] = row["GPU"]
		}
	}
	return got
}

func restarts(t *testing.T, pod string) int {
	t.Helper()
	n, err := strconv.Atoi(kubectl(t, "", "get", "pod", "--namespace", "ml", pod,
		"--output", "jsonpath={.status.containerStatuses[0].restartCount}"))
	require.NoError(t, err)
	return n
}

// eventuallyPodsHold waits until each pod runs and holds a GPU again.
func eventuallyPodsHold(t *testing.T, pods ...string) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		held := podGPUs(t)
		for _, p := range pods {
			require.Contains(c, held, p)
		}
	}, 5*time.Minute, 2*time.Second, "the kubelet backs off a crash-looping container up to 5 minutes")
}

func TestPods(t *testing.T) {
	needKubernetes(t)
	const trainer, server = "ml/trainer-0/trainer", "ml/server-0/server"
	kubectl(t, "apiVersion: v1\nkind: Namespace\nmetadata: {name: ml}\n", "apply", "--filename", "-")
	t.Cleanup(func() { kubectl(t, "", "delete", "namespace", "ml", "--wait=false") })

	// restore gives each case new pods, so none inherits another's back-off,
	// and returns the GPU of the trainer and of the server.
	restore := func(t *testing.T) (gpu, other string) {
		t.Helper()
		restoreHost(t)
		kubectl(t, gpuPod("ml", "trainer-0", "trainer")+"---\n"+gpuPod("ml", "server-0", "server"),
			"apply", "--filename", "-")
		t.Cleanup(func() {
			kubectl(t, "", "delete", "pod", "--namespace", "ml", "--all", "--wait=true", "--timeout=120s")
		})
		kubectl(t, "", "wait", "--namespace", "ml", "--for=condition=Ready", "pod", "--all", "--timeout=300s")
		eventuallyPodsHold(t, trainer, server)
		held := podGPUs(t)
		require.NotEqual(t, held[trainer], held[server], "the device plugin gives each pod its own GPU")
		return held[trainer], held[server]
	}

	t.Run("get holders shows the pod and what a drain would do with it", func(t *testing.T) {
		gpu, _ := restore(t)
		for flags, want := range map[string]string{"": "block", "--evict-pods app=trainer": "evict", "--evict-pods app=server": "block"} {
			args := append([]string{"get", "holders", gpu}, strings.Fields(flags)...)
			var found bool
			for _, row := range rows(t, mustGpuzap(t, args...)) {
				if row["POD"] != trainer {
					continue
				}
				found = true
				require.Equal(t, "trainer", row["COMMAND"])
				cgroup := readTrim(t, "/proc/"+row["PID"]+"/cgroup")
				require.Contains(t, cgroup, runtimeScopes[profile.Runtime], "the pod runs under %s", profile.Runtime)
				require.Equal(t, want, row["ON DRAIN"], flags)
			}
			require.True(t, found, "no holder in %s", trainer)
		}
	})

	tests := []struct {
		name    string
		runtime string // the container runtime during the drain: running, stopped or frozen
		flags   string
		wantErr string
	}{
		{name: "a pod refuses the drain without --evict-pods", wantErr: "in pod ml/trainer-0 container trainer"},
		{name: "a pod refuses the drain when --evict-pods does not select it", flags: "--evict-pods app=server", wantErr: "in pod ml/trainer-0 container trainer"},
		{
			name:    "with the container runtime stopped, a container gpuzap cannot tie to its pod refuses the drain",
			runtime: "stopped",
			flags:   "--evict-pods app=trainer",
			wantErr: "(trainer) in container ",
		},
		{
			name:    "with the container runtime frozen, the drain fails fast and stops nothing",
			runtime: "frozen",
			flags:   "--evict-pods app=trainer",
			wantErr: "find the pods of the containers holding the devices: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gpu, _ := restore(t)
			before := restarts(t, "trainer-0")
			unit := runtimeUnits[profile.Runtime]
			switch tt.runtime {
			case "stopped":
				systemctl(t, "stop", unit)
				t.Cleanup(func() { systemctl(t, "start", unit) })
			case "frozen":
				systemctl(t, "kill", "--kill-whom=main", "--signal=SIGSTOP", unit)
				t.Cleanup(func() { systemctl(t, "kill", "--kill-whom=main", "--signal=SIGCONT", unit) })
			}
			out, err := gpuzap(t, append([]string{"drain", gpu}, strings.Fields(tt.flags)...)...)
			require.Error(t, err)
			require.Contains(t, out, tt.wantErr)
			require.Equal(t, before, restarts(t, "trainer-0"), "a refused drain stops nothing")
			require.True(t, active(t, "nvidia-dcgm.service"), "a refused drain stops nothing")
			require.Equal(t, "Ready,Cordoned", status(t, gpu))
		})
	}

	t.Run("an evicted container restarts in place, backs off while cordoned, and gets its GPU back", func(t *testing.T) {
		gpu, other := restore(t)
		trainerBefore, serverBefore := restarts(t, "trainer-0"), restarts(t, "server-0")
		out := mustGpuzap(t, "drain", gpu, "--evict-pods", "app=trainer")
		require.Contains(t, out, "evicting pod ml/trainer-0 container trainer; the kubelet restarts it in place")
		require.Contains(t, out, gpu+" drained")

		require.EventuallyWithT(t, func(c *assert.CollectT) {
			last := kubectl(t, "", "get", "pod", "--namespace", "ml", "trainer-0", "--output",
				"jsonpath={.status.containerStatuses[0].lastState.terminated.exitCode} {.status.containerStatuses[0].lastState.terminated.message}")
			require.True(c, strings.HasPrefix(last, "1 "), last)
			require.Contains(c, last, "device or resource busy")
		}, 2*time.Minute, 2*time.Second, "the restarted container cannot open its cordoned GPU")
		require.Greater(t, restarts(t, "trainer-0"), trainerBefore)
		require.Equal(t, serverBefore, restarts(t, "server-0"), "a pod on another GPU is untouched")
		require.Equal(t, other, podGPUs(t)[server])

		mustGpuzap(t, "reset", gpu)
		mustGpuzap(t, "uncordon", gpu)
		eventuallyPodsHold(t, trainer)
		require.Equal(t, gpu, podGPUs(t)[trainer], "the pod keeps its GPU")
	})

	t.Run("evicting all pods leaves the pods on other GPUs alone", func(t *testing.T) {
		gpu, other := restore(t)
		serverBefore := restarts(t, "server-0")
		mustGpuzap(t, "drain", gpu, "--evict-pods", "all")
		require.Equal(t, serverBefore, restarts(t, "server-0"))
		require.Equal(t, other, podGPUs(t)[server])
	})

	t.Run("a kept pod lets the drain finish, and the reset then fails while it holds the GPU", func(t *testing.T) {
		gpu, _ := restore(t)
		mustGpuzap(t, "drain", gpu, "--keep-pods", "app=trainer")
		require.Equal(t, gpu, podGPUs(t)[trainer])
		minor := strings.TrimPrefix(gpu, "gpu")
		before := readTrim(t, "/proc/fake_nvidia/"+minor+"/resets")
		out, err := gpuzap(t, "reset", gpu)
		require.Error(t, err)
		require.Contains(t, out, "in pod ml/trainer-0 container trainer: drain it first")
		require.Equal(t, before, readTrim(t, "/proc/fake_nvidia/"+minor+"/resets"))
	})
}
