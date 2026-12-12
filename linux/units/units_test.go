package units_test

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/linux/units"
)

func TestStopUnit(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root: run make test-root")
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		t.Skip("needs systemd as PID 1")
	}
	ctx := t.Context()
	unit := "gpuzap-test-" + strconv.Itoa(os.Getpid()) + ".service"
	require.NoError(t, exec.CommandContext(ctx, "systemd-run", "--unit", unit, "sleep", "600").Run())
	require.Equal(t, "active", activeState(t, unit))

	m := units.Manager{}
	require.NoError(t, m.StopUnit(ctx, unit))
	require.NotEqual(t, "active", activeState(t, unit))

	require.NoError(t, m.StartUnit(ctx, unit), "a transient unit is not enabled, so starting it does nothing")
	require.NotEqual(t, "active", activeState(t, unit))
}

func activeState(t *testing.T, unit string) string {
	t.Helper()
	out, _ := exec.CommandContext(t.Context(), "systemctl", "show", "--property=ActiveState", "--value", unit).Output()
	return strings.TrimSpace(string(out))
}
