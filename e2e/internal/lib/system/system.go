//go:build e2e

// Package system drives the VM's operating system: systemd units, device
// files and the gpu-hold processes that stand in for a host's GPU users.
package system

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// Systemctl runs systemctl with args, which has to succeed.
func Systemctl(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	require.NoError(t, err, string(out))
}

// Active reports whether unit is active.
func Active(unit string) bool {
	return exec.Command("systemctl", "is-active", "--quiet", unit).Run() == nil
}

// ActiveState is unit's ActiveState, such as deactivating.
// MainPID is the unit's main process, as systemd reports it.
func MainPID(t *testing.T, unit string) string {
	t.Helper()
	out, err := exec.Command("systemctl", "show", "--property=MainPID", "--value", unit).Output()
	require.NoError(t, err)
	return strings.TrimSpace(string(out))
}

func ActiveState(t require.TestingT, unit string) string {
	out, err := exec.Command("systemctl", "show", "--property=ActiveState", "--value", unit).Output()
	require.NoError(t, err)
	return strings.TrimSpace(string(out))
}

// DropIn adds a runtime drop-in to unit and returns a func that removes it;
// the test's cleanup removes it too.
func DropIn(t *testing.T, unit, conf string) func() {
	t.Helper()
	dir := "/run/systemd/system/" + unit + ".d"
	require.NoError(t, os.MkdirAll(dir, 0o755))
	path := filepath.Join(dir, "90-e2e.conf")
	require.NoError(t, os.WriteFile(path, []byte(conf), 0o644))
	Systemctl(t, "daemon-reload")
	remove := func() {
		if err := os.Remove(path); err == nil {
			Systemctl(t, "daemon-reload")
		}
	}
	t.Cleanup(remove)
	return remove
}

// ReadTrim reads a small file such as a sysfs or procfs attribute.
func ReadTrim(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return strings.TrimSpace(string(data))
}

// OpenHere opens path from the test process, outside any service.
func OpenHere(path string) error {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err == nil {
		err = unix.Close(fd)
	}
	return err
}

// OpenInService opens path from a transient service started now.
func OpenInService(t *testing.T, path string) error {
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
