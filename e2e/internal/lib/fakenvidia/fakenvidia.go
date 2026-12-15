//go:build e2e

// Package fakenvidia reads and sets the test controls of the fake NVIDIA
// driver, roles/fake_nvidia's kernel module, under /proc/fake_nvidia/<minor>.
package fakenvidia

import (
	"fmt"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
)

// Resets is how many times the driver reset the GPU of minor.
func Resets(t *testing.T, minor int) int {
	t.Helper()
	n, err := strconv.Atoi(system.ReadTrim(t, fmt.Sprintf("/proc/fake_nvidia/%d/resets", minor)))
	require.NoError(t, err)
	return n
}

// ResetCounts is Resets for every GPU of the profile.
func ResetCounts(t *testing.T) []int {
	t.Helper()
	counts := make([]int, profile.Get().GPUs)
	for i := range counts {
		counts[i] = Resets(t, i)
	}
	return counts
}

// RequireResetOnly checks that exactly the GPUs in reset were reset once since before.
func RequireResetOnly(t *testing.T, before []int, reset ...int) {
	t.Helper()
	want := append([]int(nil), before...)
	for _, i := range reset {
		want[i]++
	}
	require.Equal(t, want, ResetCounts(t))
}

// SetHealth sets the fault of the GPU of minor: ok, unhealthy, broken or fail-reset.
func SetHealth(t *testing.T, minor int, health string) {
	t.Helper()
	require.NoError(t, os.WriteFile(fmt.Sprintf("/proc/fake_nvidia/%d/health", minor), []byte(health), 0o644))
}
