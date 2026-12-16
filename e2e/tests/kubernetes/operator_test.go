//go:build e2e

package kubernetes

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/kube"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
)

// operatorDaemonSets are roles/nvidia_gpu_operator_layout's, with the comm of
// their process: the kernel keeps 15 bytes of it.
var operatorDaemonSets = []struct {
	namespace, name, container, comm string
}{
	{"gpu-operator", "nvidia-device-plugin-daemonset", "nvidia-device-plugin", "nvidia-device-p"},
	{"gpu-operator", "nvidia-dcgm-exporter", "nvidia-dcgm-exporter", "dcgm-exporter"},
	{"dcgm", "dcgm", "dcgm", "nv-hostengine"},
	{"monitoring", "gpu-monitor", "gpu-monitor", "gpu-monitor"},
}

const operatorSelector = "app in (nvidia-device-plugin-daemonset,nvidia-dcgm-exporter,dcgm,gpu-monitor)"

func daemonSetHolders(t *testing.T, gpu string, flags ...string) map[string]map[string]string {
	t.Helper()
	got := map[string]map[string]string{}
	for _, row := range gpuzap.Rows(t, gpuzap.MustRun(t, append([]string{"get", "holders", gpu}, flags...)...)) {
		parts := strings.Split(row["POD"], "/")
		if len(parts) != 3 {
			continue
		}
		pod := parts[1]
		got[parts[0]+"/"+pod[:strings.LastIndex(pod, "-")]] = row
	}
	return got
}

// A pod restarted while a GPU was cordoned skipped it, so restoreOperator restarts them all.
func restoreOperator(t *testing.T) {
	t.Helper()
	system.Restore(t)
	for _, ds := range operatorDaemonSets {
		kube.Kubectl(t, "", "rollout", "restart", "daemonset", ds.name, "--namespace", ds.namespace)
		kube.Kubectl(t, "", "rollout", "status", "daemonset", ds.name, "--namespace", ds.namespace, "--timeout=300s")
	}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		for _, gpu := range profile.Get().GPUNames() {
			held := daemonSetHolders(t, gpu)
			for _, ds := range operatorDaemonSets {
				require.Contains(c, held, ds.namespace+"/"+ds.name, "on %s", gpu)
			}
		}
	}, 2*time.Minute, 2*time.Second)
}

func TestOperatorLayout(t *testing.T) {
	kube.Need(t)
	require.Contains(t, profile.Get().Roles, "nvidia_gpu_operator_layout")

	t.Run("each operator pod holds the GPU and blocks a drain unless --evict-pods selects it", func(t *testing.T) {
		restoreOperator(t)
		for _, c := range []struct {
			flags []string
			want  string
		}{
			{want: "block"},
			{flags: []string{"--evict-pods", operatorSelector}, want: "evict"},
		} {
			flags, want := c.flags, c.want
			held := daemonSetHolders(t, "gpu0", flags...)
			for _, ds := range operatorDaemonSets {
				row := held[ds.namespace+"/"+ds.name]
				require.Equal(t, ds.comm, row["COMMAND"])
				require.True(t, strings.HasSuffix(row["POD"], "/"+ds.container), row["POD"])
				require.Equal(t, want, row["ON DRAIN"], "%s with %q", ds.name, flags)
			}
		}
	})

	tests := []struct {
		name  string
		evict string
	}{
		{name: "without --evict-pods every operator pod refuses the drain"},
		{name: "evicting only the device plugin still refuses on the others", evict: "app=nvidia-device-plugin-daemonset"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restoreOperator(t)
			before := kube.Restarts(t, "gpu-operator", "app="+"nvidia-device-plugin-daemonset")
			args := []string{"drain", "gpu0"}
			if tt.evict != "" {
				args = append(args, "--evict-pods", tt.evict)
			}
			out, err := gpuzap.Run(t, args...)
			require.Error(t, err)
			for _, ds := range operatorDaemonSets {
				if tt.evict == "app="+ds.name {
					require.NotContains(t, out, "in pod "+ds.namespace+"/"+ds.name+"-")
					continue
				}
				require.Contains(t, out, "in pod "+ds.namespace+"/"+ds.name+"-")
			}
			require.Equal(t, before, kube.Restarts(t, "gpu-operator", "app="+"nvidia-device-plugin-daemonset"),
				"a refused drain stops nothing")
			require.True(t, system.Active("nvidia-dcgm.service"))
		})
	}

	t.Run("evicting the operator's pods drains the GPU; they restart in place on the other GPUs", func(t *testing.T) {
		restoreOperator(t)
		before := map[string]int{}
		for _, ds := range operatorDaemonSets {
			before[ds.name] = kube.Restarts(t, ds.namespace, "app="+ds.name)
		}
		out := gpuzap.MustRun(t, "drain", "gpu0", "--evict-pods", operatorSelector)
		require.Contains(t, out, "msg=drained gpu=gpu0")
		require.Equal(t, map[string]string{"nvidia-persistenced.service": "keep"}, gpuzap.Holders(t, "gpu0"))

		require.EventuallyWithT(t, func(c *assert.CollectT) {
			held := daemonSetHolders(t, "gpu1")
			for _, ds := range operatorDaemonSets {
				require.Greater(c, kube.Restarts(t, ds.namespace, "app="+ds.name), before[ds.name])
				require.Contains(c, held, ds.namespace+"/"+ds.name)
			}
		}, 2*time.Minute, 2*time.Second, "each pod restarts in place and holds the GPUs it can open")
		require.Empty(t, daemonSetHolders(t, "gpu0"), "a restarted pod cannot open the cordoned GPU")

		gpuzap.MustRun(t, "reset", "gpu0")
		gpuzap.MustRun(t, "uncordon", "gpu0")
		require.Equal(t, "Ready", gpuzap.Status(t, "gpu0"))
	})
}
