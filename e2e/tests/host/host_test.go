//go:build e2e

package host

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
	"github.com/sugarraysam/gpuzap/internal/schema"
)

func TestHostDaemons(t *testing.T) {
	system.NeedDaemons(t)

	t.Run("persistenced is kept and DCGM evicted; Fabric Manager holds no GPU", func(t *testing.T) {
		system.Restore(t)
		require.Equal(t, map[string]string{
			"nvidia-persistenced.service": "keep",
			"nvidia-dcgm.service":         "evict",
		}, gpuzap.Holders(t, "gpu0"))
		commands := map[string]bool{}
		for _, row := range gpuzap.Rows(t, gpuzap.MustRun(t, "get", "holders", "gpu0")) {
			commands[row["COMMAND"]] = true
		}
		require.Equal(t, map[string]bool{"nvidia-persiste": true, "nv-hostengine": true}, commands,
			"the kernel truncates comm to 15 bytes")
		require.True(t, system.Active("nvidia-fabricmanager.service"))
	})

	t.Run("drain stops DCGM, keeps the rest, and uncordon starts DCGM again", func(t *testing.T) {
		system.Restore(t)
		out := gpuzap.MustRun(t, "drain", "gpu0")
		require.Contains(t, out, `msg="evicting unit" unit=nvidia-dcgm.service`)
		require.Contains(t, out, "msg=drained gpu=gpu0")
		require.False(t, system.Active("nvidia-dcgm.service"))
		require.True(t, system.Active("nvidia-persistenced.service"))
		require.True(t, system.Active("nvidia-fabricmanager.service"))
		require.Equal(t, map[string]string{"nvidia-persistenced.service": "keep"}, gpuzap.Holders(t, "gpu0"))
		require.Equal(t, "Ready,Cordoned", gpuzap.Status(t, "gpu0"))
		require.Equal(t, "Ready", gpuzap.Status(t, "gpu1"))

		gpuzap.MustRun(t, "uncordon", "gpu0")
		require.True(t, system.Active("nvidia-dcgm.service"))
		require.Equal(t, "Ready", gpuzap.Status(t, "gpu0"))
		system.EventuallyDCGMHolds(t, "gpu0")
	})

	t.Run("DCGM stays stopped while a GPU stays cordoned, and the last uncordon starts it", func(t *testing.T) {
		system.Restore(t)
		gpuzap.MustRun(t, "drain", "gpu0", "gpu1")
		gpuzap.MustRun(t, "uncordon", "gpu0")
		require.False(t, system.Active("nvidia-dcgm.service"))
		require.Equal(t, "Ready,Cordoned", gpuzap.Status(t, "gpu1"))
		require.Contains(t, gpuzap.State(t).Units, schema.Unit{Name: "nvidia-dcgm.service"})

		gpuzap.MustRun(t, "uncordon", "gpu1")
		system.EventuallyDCGMHolds(t, profile.Get().GPUNames()...)
		require.NoFileExists(t, gpuzap.StateFile, "the last uncordon leaves no state")
	})

	t.Run("persistenced restarted under a cordon opens the GPU again at uncordon", func(t *testing.T) {
		system.Restore(t)
		gpuzap.MustRun(t, "cordon", "gpu2")
		system.Systemctl(t, "restart", "nvidia-persistenced.service")
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			_, ok := gpuzap.Holders(t, "gpu3")["nvidia-persistenced.service"]
			require.True(c, ok, "persistenced holds gpu3")
		}, 30*time.Second, 500*time.Millisecond)
		require.NotContains(t, gpuzap.Holders(t, "gpu2"), "nvidia-persistenced.service")
		pid := system.MainPID(t, "nvidia-persistenced.service")

		out := gpuzap.MustRun(t, "uncordon", "gpu2")
		require.Contains(t, out, `msg="asking the vendor's daemons to open the GPU again" gpu=gpu2 daemons=[nvidia-persistenced.service]`)
		require.NotContains(t, out, "level=WARN")
		require.Contains(t, gpuzap.Holders(t, "gpu2"), "nvidia-persistenced.service")
		require.Equal(t, pid, system.MainPID(t, "nvidia-persistenced.service"), "uncordon does not restart persistenced")
	})

	t.Run("uncordon leaves stopped a unit gpuzap did not stop", func(t *testing.T) {
		system.Restore(t)
		system.Systemctl(t, "stop", "nvidia-dcgm.service")
		out := gpuzap.MustRun(t, "drain", "gpu2")
		require.NotContains(t, out, "evicting unit")
		gpuzap.MustRun(t, "uncordon", "gpu2")
		require.False(t, system.Active("nvidia-dcgm.service"))
	})

	t.Run("dry run changes nothing", func(t *testing.T) {
		system.Restore(t)
		out := gpuzap.MustRun(t, "drain", "gpu6", "--dry-run")
		require.Contains(t, out, `msg="evicting unit" unit=nvidia-dcgm.service dry_run=true`)
		require.True(t, system.Active("nvidia-dcgm.service"))
		require.Equal(t, "Ready", gpuzap.Status(t, "gpu6"))
	})

	t.Run("drain all, then uncordon all", func(t *testing.T) {
		system.Restore(t)
		gpuzap.MustRun(t, "drain", "all")
		require.False(t, system.Active("nvidia-dcgm.service"))
		for _, gpu := range profile.Get().GPUNames() {
			require.Equal(t, "Ready,Cordoned", gpuzap.Status(t, gpu))
			require.Equal(t, map[string]string{"nvidia-persistenced.service": "keep"}, gpuzap.Holders(t, gpu))
		}
		gpuzap.MustRun(t, "uncordon", "all")
		for _, gpu := range profile.Get().GPUNames() {
			require.Equal(t, "Ready", gpuzap.Status(t, gpu))
		}
		system.EventuallyDCGMHolds(t, profile.Get().GPUNames()...)
	})
}

func TestBlockingHolders(t *testing.T) {
	system.NeedDaemons(t)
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
			system.Restore(t)
			if tt.unit != "" {
				system.HoldIn(t, tt.unit, tt.args...)
			} else {
				system.HoldBare(t, tt.args...)
			}
			require.Contains(t, slices.Collect(maps.Values(gpuzap.Holders(t, "gpu3"))), "block")

			out, err := gpuzap.Run(t, "drain", "gpu3")
			require.Error(t, err)
			require.Contains(t, out, "cannot drain")
			require.Contains(t, out, tt.want)
			require.True(t, system.Active("nvidia-dcgm.service"), "a refused drain stops nothing")
			require.Equal(t, "Ready,Cordoned", gpuzap.Status(t, "gpu3"), "a refused drain leaves the GPU cordoned")

			out = gpuzap.MustRun(t, "drain", "gpu5")
			require.Contains(t, out, "msg=drained gpu=gpu5", "a holder of gpu3 does not block gpu5")
		})
	}
}
