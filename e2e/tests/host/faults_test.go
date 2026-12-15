//go:build e2e

package host

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
)

func TestUnitFaults(t *testing.T) {
	system.NeedDaemons(t)

	t.Run("a unit that refuses to stop fails the drain, which leaves the GPU cordoned", func(t *testing.T) {
		system.Restore(t)
		system.DropIn(t, "nvidia-dcgm.service", "[Unit]\nRefuseManualStop=yes\n")
		out, err := gpuzap.Run(t, "drain", "gpu0")
		require.Error(t, err)
		require.Contains(t, out, "stop nvidia-dcgm.service: ")
		require.Equal(t, "Ready,Cordoned", gpuzap.Status(t, "gpu0"))
		require.True(t, system.Active("nvidia-dcgm.service"))
	})

	t.Run("uncordon reports a unit it cannot start, and starts it on the next uncordon", func(t *testing.T) {
		system.Restore(t)
		gpuzap.MustRun(t, "drain", "gpu0")
		require.False(t, system.Active("nvidia-dcgm.service"))
		remove := system.DropIn(t, "nvidia-dcgm.service", "[Service]\nExecStartPre=/bin/false\n")

		out, err := gpuzap.Run(t, "uncordon", "gpu0")
		require.Error(t, err)
		require.Contains(t, out, "start nvidia-dcgm.service: ")
		require.Equal(t, "Ready", gpuzap.Status(t, "gpu0"), "the GPU is uncordoned before its units start")
		require.False(t, system.Active("nvidia-dcgm.service"))

		remove()
		system.Systemctl(t, "reset-failed", "nvidia-dcgm.service")
		gpuzap.MustRun(t, "uncordon", "gpu0")
		require.True(t, system.Active("nvidia-dcgm.service"), "gpuzap still knows it stopped DCGM")
		system.EventuallyDCGMHolds(t, profile.Get().GPUNames()...)
	})
}

// TestCordonWaitsForTheHostLock holds the lock a gpuzap run takes, as another
// run would.
func TestCordonWaitsForTheHostLock(t *testing.T) {
	system.NeedDaemons(t)
	system.Restore(t)
	require.NoError(t, os.MkdirAll("/run/gpuzap", 0o750))
	lock, err := os.OpenFile("/run/gpuzap/lock", os.O_RDWR|os.O_CREATE, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Close() })
	require.NoError(t, unix.Flock(int(lock.Fd()), unix.LOCK_EX))

	out, err := gpuzap.Run(t, "--lock-timeout", "2s", "cordon", "gpu0")
	require.Error(t, err)
	require.Contains(t, out, "wait for another gpuzap run to release /run/gpuzap/lock")
	require.Equal(t, "Ready", gpuzap.Status(t, "gpu0"))

	cmd := exec.Command("gpuzap", "cordon", "gpu0")
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	line, err := bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(line, "waiting for another gpuzap run"), line)
	require.NoError(t, unix.Flock(int(lock.Fd()), unix.LOCK_UN))
	require.NoError(t, cmd.Wait())
	require.Equal(t, "Ready,Cordoned", gpuzap.Status(t, "gpu0"))
}
