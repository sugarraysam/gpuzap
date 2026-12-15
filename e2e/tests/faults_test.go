//go:build e2e

package tests

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// dropIn adds a runtime drop-in to unit and returns a func that removes it.
func dropIn(t *testing.T, unit, conf string) func() {
	t.Helper()
	dir := "/run/systemd/system/" + unit + ".d"
	require.NoError(t, os.MkdirAll(dir, 0o755))
	path := filepath.Join(dir, "90-e2e-fault.conf")
	require.NoError(t, os.WriteFile(path, []byte(conf), 0o644))
	systemctl(t, "daemon-reload")
	remove := func() {
		if err := os.Remove(path); err == nil {
			systemctl(t, "daemon-reload")
		}
	}
	t.Cleanup(remove)
	return remove
}

func TestUnitFaults(t *testing.T) {
	needHostDaemons(t)

	t.Run("a unit that refuses to stop fails the drain, which leaves the GPU cordoned", func(t *testing.T) {
		restoreHost(t)
		dropIn(t, "nvidia-dcgm.service", "[Unit]\nRefuseManualStop=yes\n")
		out, err := gpuzap(t, "drain", "gpu0")
		require.Error(t, err)
		require.Contains(t, out, "stop nvidia-dcgm.service: ")
		require.Equal(t, "Ready,Cordoned", status(t, "gpu0"))
		require.True(t, active(t, "nvidia-dcgm.service"))
	})

	t.Run("uncordon reports a unit it cannot start, and starts it on the next uncordon", func(t *testing.T) {
		restoreHost(t)
		mustGpuzap(t, "drain", "gpu0")
		require.False(t, active(t, "nvidia-dcgm.service"))
		remove := dropIn(t, "nvidia-dcgm.service", "[Service]\nExecStartPre=/bin/false\n")

		out, err := gpuzap(t, "uncordon", "gpu0")
		require.Error(t, err)
		require.Contains(t, out, "start nvidia-dcgm.service: ")
		require.Equal(t, "Ready", status(t, "gpu0"), "the GPU is uncordoned before its units start")
		require.False(t, active(t, "nvidia-dcgm.service"))

		remove()
		systemctl(t, "reset-failed", "nvidia-dcgm.service")
		mustGpuzap(t, "uncordon", "gpu0")
		require.True(t, active(t, "nvidia-dcgm.service"), "gpuzap still knows it stopped DCGM")
		eventuallyDCGMHolds(t, allGPUs()...)
	})
}

// TestCordonWaitsForTheHostLock holds the lock a gpuzap run takes, as another
// run would.
func TestCordonWaitsForTheHostLock(t *testing.T) {
	needHostDaemons(t)
	restoreHost(t)
	require.NoError(t, os.MkdirAll("/run/gpuzap", 0o750))
	lock, err := os.OpenFile("/run/gpuzap/lock", os.O_RDWR|os.O_CREATE, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Close() })
	require.NoError(t, unix.Flock(int(lock.Fd()), unix.LOCK_EX))

	out, err := gpuzap(t, "--lock-timeout", "2s", "cordon", "gpu0")
	require.Error(t, err)
	require.Contains(t, out, "wait for another gpuzap run to release /run/gpuzap/lock")
	require.Equal(t, "Ready", status(t, "gpu0"))

	cmd := exec.Command("gpuzap", "cordon", "gpu0")
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(line, "waiting for another gpuzap run"), line)
	require.NoError(t, unix.Flock(int(lock.Fd()), unix.LOCK_UN))
	require.NoError(t, cmd.Wait())
	require.Equal(t, "Ready,Cordoned", status(t, "gpu0"))
}
