package units_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/linux/units"
)

func TestStartUnitLeavesUnitsGpuzapDidNotStop(t *testing.T) {
	m := units.Manager{StateFile: filepath.Join(t.TempDir(), "state.json")}
	require.NoError(t, m.StartUnit(t.Context(), "operator-stopped.service"), "no record, so no D-Bus call")
}

func TestStopUnit(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: run make test-root")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		t.Skip("needs systemd as PID 1")
	}
	ctx := t.Context()
	unit := "gpuzap-test-" + strconv.Itoa(os.Getpid()) + ".service"
	file := "/run/systemd/system/" + unit
	// A unit systemd starts at most once in ten minutes: the second start needs gpuzap to clear its start limit.
	spec := "[Unit]\nStartLimitIntervalSec=600\nStartLimitBurst=1\n[Service]\nExecStart=/bin/sleep 600\n"
	require.NoError(t, os.WriteFile(file, []byte(spec), 0o644))
	systemctl := func(args ...string) { require.NoError(t, exec.CommandContext(ctx, "systemctl", args...).Run(), args) }
	systemctl("daemon-reload")
	t.Cleanup(func() {
		_ = exec.Command("systemctl", "stop", unit).Run()
		_ = os.Remove(file)
		_ = exec.Command("systemctl", "daemon-reload").Run()
	})
	systemctl("start", unit)
	require.Equal(t, "active", activeState(t, unit))

	m := units.Manager{StateFile: filepath.Join(t.TempDir(), "state.json")}
	require.NoError(t, m.StopUnit(ctx, unit))
	require.NotEqual(t, "active", activeState(t, unit))
	data, err := os.ReadFile(m.StateFile)
	require.NoError(t, err)
	require.JSONEq(t, `{"version":1,"units":[{"name":"`+unit+`"}]}`, string(data))

	require.NoError(t, m.StartUnit(ctx, unit))
	require.Equal(t, "active", activeState(t, unit))
	require.NoFileExists(t, m.StateFile)

	systemctl("stop", unit)
	require.NoError(t, m.StopUnit(ctx, unit), "a stopped unit is not recorded")
	require.NoFileExists(t, m.StateFile)
	require.NoError(t, m.StartUnit(ctx, unit))
	require.NotEqual(t, "active", activeState(t, unit), "a unit stopped by someone else stays stopped")
}

func activeState(t *testing.T, unit string) string {
	t.Helper()
	out, _ := exec.CommandContext(t.Context(), "systemctl", "show", "--property=ActiveState", "--value", unit).Output()
	return strings.TrimSpace(string(out))
}
