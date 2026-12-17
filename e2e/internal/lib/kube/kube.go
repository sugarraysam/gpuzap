//go:build e2e

// Package kube drives the VM's single-node Kubernetes (k3s) and its GPU pods.
package kube

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
)

const (
	kubeconfig = "/etc/rancher/k3s/k3s.yaml"
	pauseImage = "registry.k8s.io/pause:3.10.1@sha256:278fb9dbcca9518083ad1e11276933a2e96f23de604a3a08cc3c80002767d24c"
)

// Runtime is a container runtime k3s can run on: its unit, and the prefix of
// a container's systemd scope (E11).
type Runtime struct{ Unit, Scope string }

var runtimes = map[string]Runtime{
	"containerd":     {Unit: "containerd.service", Scope: "/cri-containerd-"},
	"containerd-k3s": {Unit: "containerd.service", Scope: "/cri-containerd-"},
	"crio":           {Unit: "crio.service", Scope: "/crio-"},
}

// Need fails a test the profile gives no Kubernetes node with GPUs, and
// returns the node's container runtime.
func Need(t *testing.T) Runtime {
	t.Helper()
	system.NeedDaemons(t)
	p := profile.Get()
	require.True(t, p.Has("gpu_device_plugin"), "profile %s has no device plugin", p.Name)
	rt, ok := runtimes[p.Runtime]
	require.True(t, ok, "profile %s names no known container runtime", p.Name)
	return rt
}

// Kubectl runs kubectl with stdin and args, which has to succeed.
func Kubectl(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("kubectl", append([]string{"--kubeconfig", kubeconfig}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "kubectl %s\n%s", strings.Join(args, " "), out)
	return strings.TrimSpace(string(out))
}

// GPUPod is a pod given one GPU by the device plugin, whose container holds
// it as a process named after the pod's app (gpu-hold mounted from the host).
// It uses the host's network: gpuzap never touches a pod's.
func GPUPod(namespace, name, app string) string {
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
`, namespace, name, app, pauseImage, system.GPUHold)
}

// PodGPUs maps each pod holding a GPU, as namespace/name/container, to that GPU.
func PodGPUs(t *testing.T) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, row := range gpuzap.Rows(t, gpuzap.MustRun(t, "get", "holders")) {
		if row["POD"] != "-" {
			got[row["POD"]] = row["GPU"]
		}
	}
	return got
}

// Restarts is the restart count of the first container of the first pod
// that selector matches in namespace.
func Restarts(t *testing.T, namespace, selector string) int {
	t.Helper()
	n, err := strconv.Atoi(Kubectl(t, "", "get", "pod", "--namespace", namespace, "--selector", selector,
		"--output", "jsonpath={.items[0].status.containerStatuses[0].restartCount}"))
	require.NoError(t, err)
	return n
}

// EventuallyPodsHold waits until each pod, as namespace/name/container, runs and holds a GPU.
func EventuallyPodsHold(t *testing.T, pods ...string) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		held := PodGPUs(t)
		for _, p := range pods {
			require.Contains(c, held, p)
		}
	}, 5*time.Minute, 2*time.Second, "the kubelet backs off a crash-looping container up to 5 minutes")
}
