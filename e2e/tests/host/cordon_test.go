//go:build e2e

package host

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
)

func TestCordon(t *testing.T) {
	system.NeedDaemons(t)
	system.Restore(t)
	gpuzap.MustRun(t, "cordon", "gpu0")

	tests := []struct {
		name      string
		inService bool // opened by a transient service, not by this test
		path      string
		wantBusy  bool
	}{
		{name: "a process opens the cordoned GPU", path: "/dev/nvidia0", wantBusy: true},
		{name: "a process opens another GPU", path: "/dev/nvidia1"},
		{name: "a process opens nvidiactl", path: "/dev/nvidiactl"},
		{name: "a service started after the cordon opens it", inService: true, path: "/dev/nvidia0", wantBusy: true},
		{name: "a service started after the cordon opens another GPU", inService: true, path: "/dev/nvidia1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			open := system.OpenHere
			if tt.inService {
				open = func(path string) error { return system.OpenInService(t, path) }
			}
			err := open(tt.path)
			if tt.wantBusy {
				require.ErrorIs(t, err, unix.EBUSY)
			} else {
				require.NoError(t, err)
			}
		})
	}

	t.Run("holders from before the cordon keep the GPU", func(t *testing.T) {
		require.Equal(t, map[string]string{
			"nvidia-persistenced.service": "keep",
			"nvidia-dcgm.service":         "evict",
		}, gpuzap.Holders(t, "gpu0"))
		require.True(t, system.Active("nvidia-dcgm.service"), "a cordon stops nothing")
	})

	t.Run("status shows the cordon, and cordoning again changes nothing", func(t *testing.T) {
		require.Equal(t, "Ready,Cordoned", gpuzap.Status(t, "gpu0"))
		gpuzap.MustRun(t, "cordon", "gpu0")
		require.Equal(t, "Ready,Cordoned", gpuzap.Status(t, "gpu0"))
		require.Equal(t, "Ready", gpuzap.Status(t, "gpu1"))
	})

	t.Run("uncordon reopens the GPU", func(t *testing.T) {
		gpuzap.MustRun(t, "uncordon", "gpu0")
		require.NoError(t, system.OpenHere("/dev/nvidia0"))
		require.Equal(t, "Ready", gpuzap.Status(t, "gpu0"))
	})

	t.Run("cordon all, then uncordon all unloads the program", func(t *testing.T) {
		gpuzap.MustRun(t, "cordon", "all")
		for _, gpu := range profile.Get().GPUNames() {
			require.Equal(t, "Ready,Cordoned", gpuzap.Status(t, gpu))
		}
		require.DirExists(t, "/sys/fs/bpf/gpuzap")
		gpuzap.MustRun(t, "uncordon", "all")
		for i := range profile.Get().GPUs {
			require.NoError(t, system.OpenHere(fmt.Sprintf("/dev/nvidia%d", i)))
		}
		pins, err := os.ReadDir("/sys/fs/bpf/gpuzap")
		if !os.IsNotExist(err) {
			require.NoError(t, err)
		}
		require.Empty(t, pins, "nothing is cordoned, so nothing stays pinned")
	})
}

// A drain cordons under a lease it renews while it runs, so a gpuzap killed
// mid-drain leaves the GPU cordoned only until the lease lapses (15 s).
func TestCordonLeaseOfAKilledDrain(t *testing.T) {
	system.NeedDaemons(t)
	system.Restore(t)

	// DCGM ignores the signal that stops it, so the drain waits on it.
	system.DropIn(t, "nvidia-dcgm.service", "[Service]\nKillSignal=SIGCONT\nTimeoutStopSec=120\n")
	t.Cleanup(func() { _ = exec.Command("systemctl", "kill", "--signal=SIGKILL", "nvidia-dcgm.service").Run() })

	drain := exec.Command("gpuzap", "drain", "gpu0")
	require.NoError(t, drain.Start())
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		require.Equal(c, "deactivating", system.ActiveState(c, "nvidia-dcgm.service"))
	}, 30*time.Second, 200*time.Millisecond)
	require.ErrorIs(t, system.OpenHere("/dev/nvidia0"), unix.EBUSY, "the drain has cordoned gpu0")

	require.NoError(t, drain.Process.Signal(syscall.SIGKILL))
	_ = drain.Wait()
	killed := time.Now()
	require.ErrorIs(t, system.OpenHere("/dev/nvidia0"), unix.EBUSY, "the cordon outlives the run until its lease lapses")

	require.Eventually(t, func() bool { return system.OpenHere("/dev/nvidia0") == nil }, 20*time.Second, 250*time.Millisecond,
		"the cordon of a killed drain never lapsed")
	t.Logf("the cordon lapsed %s after the kill", time.Since(killed).Round(time.Second))
	require.Equal(t, "Ready", gpuzap.Status(t, "gpu0"))
}
