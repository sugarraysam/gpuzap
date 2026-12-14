//go:build e2e

package tests

import (
	"bufio"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const gpuHold = "/usr/local/libexec/gpuzap-e2e/gpu-hold"

func needRole(t *testing.T, role string) {
	t.Helper()
	require.Contains(t, profile.Roles, role, "profile %s lacks role %s", profile.Name, role)
}

func active(t *testing.T, unit string) bool {
	t.Helper()
	return exec.Command("systemctl", "is-active", "--quiet", unit).Run() == nil
}

func systemctl(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	require.NoError(t, err, string(out))
}

func status(t *testing.T, gpu string) string {
	t.Helper()
	for _, row := range rows(t, mustGpuzap(t, "get", "gpus")) {
		if row["NAME"] == gpu {
			return row["STATUS"]
		}
	}
	require.FailNow(t, "no such GPU", gpu)
	return ""
}

// holders maps each unit holding gpu to what a drain would do with it.
func holders(t *testing.T, gpu string) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, row := range rows(t, mustGpuzap(t, "get", "holders", gpu)) {
		got[row["UNIT"]] = row["ON DRAIN"]
	}
	return got
}

func eventuallyDCGMHolds(t *testing.T, gpus ...string) {
	t.Helper()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		for _, gpu := range gpus {
			_, ok := holders(t, gpu)["nvidia-dcgm.service"]
			require.True(c, ok, "DCGM does not hold %s", gpu)
		}
	}, 30*time.Second, 500*time.Millisecond)
}

func allGPUs() []string {
	gpus := make([]string, profile.GPUs)
	for i := range gpus {
		gpus[i] = fmt.Sprintf("gpu%d", i)
	}
	return gpus
}

// holdIn runs gpu-hold as a transient service, returning once it holds.
func holdIn(t *testing.T, unit string, args ...string) {
	t.Helper()
	argv := append([]string{"--unit", unit, "--property", "Type=notify", "--collect", gpuHold}, args...)
	out, err := exec.Command("systemd-run", argv...).CombinedOutput()
	require.NoError(t, err, string(out))
	t.Cleanup(func() { _ = exec.Command("systemctl", "stop", unit).Run() })
}

// holdBare runs gpu-hold as a child of the test, outside any service.
func holdBare(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command(gpuHold, args...)
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(line, "holding"), line)
}

// restoreHost starts each case, and ends it, with every GPU uncordoned and DCGM
// holding them all. It restarts DCGM: one started while a GPU was cordoned
// never opens that GPU, and so many restarts would hit systemd's start limit.
func restoreHost(t *testing.T) {
	t.Helper()
	restore := func() {
		mustGpuzap(t, "uncordon", "all")
		systemctl(t, "reset-failed", "nvidia-dcgm.service")
		systemctl(t, "restart", "nvidia-dcgm.service")
		eventuallyDCGMHolds(t, allGPUs()...)
	}
	restore()
	t.Cleanup(restore)
}

func TestHostDaemons(t *testing.T) {
	needRole(t, "nvidia_host_daemons")

	t.Run("persistenced is kept and DCGM evicted; Fabric Manager holds no GPU", func(t *testing.T) {
		restoreHost(t)
		require.Equal(t, map[string]string{
			"nvidia-persistenced.service": "keep",
			"nvidia-dcgm.service":         "evict",
		}, holders(t, "gpu0"))
		commands := map[string]bool{}
		for _, row := range rows(t, mustGpuzap(t, "get", "holders", "gpu0")) {
			commands[row["COMMAND"]] = true
		}
		require.Equal(t, map[string]bool{"nvidia-persiste": true, "nv-hostengine": true}, commands,
			"the kernel truncates comm to 15 bytes")
		require.True(t, active(t, "nvidia-fabricmanager.service"))
	})

	t.Run("drain stops DCGM, keeps the rest, and uncordon starts DCGM again", func(t *testing.T) {
		restoreHost(t)
		out := mustGpuzap(t, "drain", "gpu0")
		require.Contains(t, out, "evicting unit nvidia-dcgm.service")
		require.Contains(t, out, "gpu0 drained")
		require.False(t, active(t, "nvidia-dcgm.service"))
		require.True(t, active(t, "nvidia-persistenced.service"))
		require.True(t, active(t, "nvidia-fabricmanager.service"))
		require.Equal(t, map[string]string{"nvidia-persistenced.service": "keep"}, holders(t, "gpu0"))
		require.Equal(t, "Ready,Cordoned", status(t, "gpu0"))
		require.Equal(t, "Ready", status(t, "gpu1"))

		mustGpuzap(t, "uncordon", "gpu0")
		require.True(t, active(t, "nvidia-dcgm.service"))
		require.Equal(t, "Ready", status(t, "gpu0"))
		eventuallyDCGMHolds(t, "gpu0")
	})

	t.Run("DCGM restarted while a GPU stays cordoned cannot open that GPU", func(t *testing.T) {
		restoreHost(t)
		mustGpuzap(t, "drain", "gpu0", "gpu1")
		mustGpuzap(t, "uncordon", "gpu0")
		last := fmt.Sprintf("gpu%d", profile.GPUs-1)
		eventuallyDCGMHolds(t, "gpu0", last)
		require.NotContains(t, holders(t, "gpu1"), "nvidia-dcgm.service")
		require.Equal(t, "Ready,Cordoned", status(t, "gpu1"))
	})

	t.Run("uncordon leaves stopped a unit gpuzap did not stop", func(t *testing.T) {
		restoreHost(t)
		systemctl(t, "stop", "nvidia-dcgm.service")
		out := mustGpuzap(t, "drain", "gpu2")
		require.NotContains(t, out, "evicting unit")
		mustGpuzap(t, "uncordon", "gpu2")
		require.False(t, active(t, "nvidia-dcgm.service"))
	})

	t.Run("dry run changes nothing", func(t *testing.T) {
		restoreHost(t)
		out := mustGpuzap(t, "drain", "gpu6", "--dry-run")
		require.Contains(t, out, "evicting unit nvidia-dcgm.service (dry run)")
		require.True(t, active(t, "nvidia-dcgm.service"))
		require.Equal(t, "Ready", status(t, "gpu6"))
	})

	t.Run("drain all, then uncordon all", func(t *testing.T) {
		restoreHost(t)
		mustGpuzap(t, "drain", "all")
		require.False(t, active(t, "nvidia-dcgm.service"))
		for _, gpu := range allGPUs() {
			require.Equal(t, "Ready,Cordoned", status(t, gpu))
			require.Equal(t, map[string]string{"nvidia-persistenced.service": "keep"}, holders(t, gpu))
		}
		mustGpuzap(t, "uncordon", "all")
		for _, gpu := range allGPUs() {
			require.Equal(t, "Ready", status(t, gpu))
		}
		eventuallyDCGMHolds(t, allGPUs()...)
	})
}

func TestBlockingHolders(t *testing.T) {
	needRole(t, "nvidia_host_daemons")
	tests := []struct {
		name string
		unit string // empty: a child of the test, outside any service
		args []string
		want string
	}{
		{
			name: "a service outside the holder policy",
			unit: "trainer.service",
			args: []string{"/dev/nvidia3"},
			want: "trainer.service",
		},
		{
			name: "a service that only maps the GPU",
			unit: "mapper.service",
			args: []string{"-mmap", "/dev/nvidia3"},
			want: "mapper.service",
		},
		{
			name: "a process outside any service",
			args: []string{"/dev/nvidia3"},
			want: "gpu-hold",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restoreHost(t)
			if tt.unit != "" {
				holdIn(t, tt.unit, tt.args...)
			} else {
				holdBare(t, tt.args...)
			}
			require.Contains(t, slices.Collect(maps.Values(holders(t, "gpu3"))), "block")

			out, err := gpuzap(t, "drain", "gpu3")
			require.Error(t, err)
			require.Contains(t, out, "cannot drain")
			require.Contains(t, out, tt.want)
			require.True(t, active(t, "nvidia-dcgm.service"), "a refused drain stops nothing")
			require.Equal(t, "Ready,Cordoned", status(t, "gpu3"), "a refused drain leaves the GPU cordoned")

			out = mustGpuzap(t, "drain", "gpu5")
			require.Contains(t, out, "gpu5 drained", "a holder of gpu3 does not block gpu5")
		})
	}
}
