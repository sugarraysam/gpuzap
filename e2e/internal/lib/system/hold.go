//go:build e2e

package system

import (
	"bufio"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// GPUHold is e2e/internal/gpuhold, as roles/nvidia_host_daemons installs it.
const GPUHold = "/usr/local/libexec/gpuzap-e2e/gpu-hold"

// HoldIn runs gpu-hold as the transient service unit, returning once it holds.
func HoldIn(t *testing.T, unit string, args ...string) {
	t.Helper()
	argv := append([]string{"--unit", unit, "--property", "Type=notify", "--collect", GPUHold}, args...)
	out, err := exec.Command("systemd-run", argv...).CombinedOutput()
	require.NoError(t, err, string(out))
	t.Cleanup(func() { _ = exec.Command("systemctl", "stop", unit).Run() })
}

// HoldBare runs gpu-hold as a child of the test, outside any service.
func HoldBare(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command(GPUHold, args...)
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
