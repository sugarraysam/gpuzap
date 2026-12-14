//go:build e2e

package tests

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// openHere opens path from the test process, outside any service.
func openHere(path string) error {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err == nil {
		err = unix.Close(fd)
	}
	return err
}

// openInService opens path from a transient service started now.
func openInService(t *testing.T, path string) error {
	t.Helper()
	out, err := exec.Command("systemd-run", "--wait", "--pipe", "--quiet", "--collect",
		"dd", "if="+path, "of=/dev/null", "count=0").CombinedOutput()
	if err != nil && strings.Contains(string(out), "Device or resource busy") {
		return unix.EBUSY
	}
	if err != nil {
		require.FailNow(t, "systemd-run failed", "%v: %s", err, out)
	}
	return nil
}

func TestCordon(t *testing.T) {
	needHostDaemons(t)
	restoreHost(t)
	mustGpuzap(t, "cordon", "gpu0")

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
			open := openHere
			if tt.inService {
				open = func(path string) error { return openInService(t, path) }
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
		}, holders(t, "gpu0"))
		require.True(t, active(t, "nvidia-dcgm.service"), "a cordon stops nothing")
	})

	t.Run("status shows the cordon, and cordoning again changes nothing", func(t *testing.T) {
		require.Equal(t, "Ready,Cordoned", status(t, "gpu0"))
		mustGpuzap(t, "cordon", "gpu0")
		require.Equal(t, "Ready,Cordoned", status(t, "gpu0"))
		require.Equal(t, "Ready", status(t, "gpu1"))
	})

	t.Run("uncordon reopens the GPU", func(t *testing.T) {
		mustGpuzap(t, "uncordon", "gpu0")
		require.NoError(t, openHere("/dev/nvidia0"))
		require.Equal(t, "Ready", status(t, "gpu0"))
	})

	t.Run("cordon all, then uncordon all unloads the program", func(t *testing.T) {
		mustGpuzap(t, "cordon", "all")
		for _, gpu := range allGPUs() {
			require.Equal(t, "Ready,Cordoned", status(t, gpu))
		}
		require.DirExists(t, "/sys/fs/bpf/gpuzap")
		mustGpuzap(t, "uncordon", "all")
		for i := range profile.GPUs {
			require.NoError(t, openHere(fmt.Sprintf("/dev/nvidia%d", i)))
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
	needHostDaemons(t)
	restoreHost(t)

	// DCGM ignores the signal that stops it, so the drain waits on it.
	const dropIn = "/run/systemd/system/nvidia-dcgm.service.d/e2e-slow-stop.conf"
	require.NoError(t, os.MkdirAll("/run/systemd/system/nvidia-dcgm.service.d", 0o755))
	require.NoError(t, os.WriteFile(dropIn, []byte("[Service]\nKillSignal=SIGCONT\nTimeoutStopSec=120\n"), 0o644))
	t.Cleanup(func() {
		_ = os.Remove(dropIn)
		systemctl(t, "daemon-reload")
		_ = exec.Command("systemctl", "kill", "--signal=SIGKILL", "nvidia-dcgm.service").Run()
	})
	systemctl(t, "daemon-reload")

	drain := exec.Command("gpuzap", "drain", "gpu0")
	require.NoError(t, drain.Start())
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		out, err := exec.Command("systemctl", "show", "--property=ActiveState", "--value", "nvidia-dcgm.service").Output()
		require.NoError(c, err)
		require.Equal(c, "deactivating", strings.TrimSpace(string(out)))
	}, 30*time.Second, 200*time.Millisecond)
	require.ErrorIs(t, openHere("/dev/nvidia0"), unix.EBUSY, "the drain has cordoned gpu0")

	require.NoError(t, drain.Process.Signal(syscall.SIGKILL))
	_ = drain.Wait()
	killed := time.Now()
	require.ErrorIs(t, openHere("/dev/nvidia0"), unix.EBUSY, "the cordon outlives the run until its lease lapses")

	require.Eventually(t, func() bool { return openHere("/dev/nvidia0") == nil }, 20*time.Second, 250*time.Millisecond,
		"the cordon of a killed drain never lapsed")
	t.Logf("the cordon lapsed %s after the kill", time.Since(killed).Round(time.Second))
	require.Equal(t, "Ready", status(t, "gpu0"))
}
