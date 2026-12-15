//go:build e2e

package tests

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// resetCounts reads how many times fake_nvidia reset each GPU.
func resetCounts(t *testing.T) []int {
	t.Helper()
	counts := make([]int, profile.GPUs)
	for i := range counts {
		n, err := strconv.Atoi(readTrim(t, fmt.Sprintf("/proc/fake_nvidia/%d/resets", i)))
		require.NoError(t, err)
		counts[i] = n
	}
	return counts
}

func setHealth(t *testing.T, minor int, health string) {
	t.Helper()
	require.NoError(t, os.WriteFile(fmt.Sprintf("/proc/fake_nvidia/%d/health", minor), []byte(health), 0o644))
}

// requireResetOnly checks that exactly the GPUs in reset were reset once since before.
func requireResetOnly(t *testing.T, before []int, reset ...int) {
	t.Helper()
	want := append([]int(nil), before...)
	for _, i := range reset {
		want[i]++
	}
	require.Equal(t, want, resetCounts(t))
}

func TestReset(t *testing.T) {
	needHostDaemons(t)
	tests := []struct {
		name       string
		health     string // gpu0's fault before the run
		prepare    string // what gpuzap does to gpu0 before the reset: drain, cordon or nothing
		args       string
		wantErr    string // empty: the reset succeeds
		wantOut    string
		wantReset  []int
		wantStatus string // gpu0's after the run
	}{
		{
			name:       "a GPU that is not cordoned is refused",
			args:       "reset gpu0",
			wantErr:    "gpu0 is not cordoned",
			wantStatus: "Ready",
		},
		{
			name:       "a cordoned GPU that DCGM still holds is refused",
			prepare:    "cordon",
			args:       "reset gpu0",
			wantErr:    "in unit nvidia-dcgm.service: drain it first",
			wantStatus: "Ready,Cordoned",
		},
		{
			name:       "a drained GPU is reset alone, persistenced still holding it",
			prepare:    "drain",
			args:       "reset gpu0",
			wantReset:  []int{0},
			wantStatus: "Ready,Cordoned",
		},
		{
			name:       "a dry run resets nothing",
			prepare:    "drain",
			args:       "reset gpu0 --dry-run",
			wantOut:    "gpu0 would be reset (dry run)",
			wantStatus: "Ready,Cordoned",
		},
		{
			name:       "a fault a reset fixes is cleared",
			prepare:    "drain",
			health:     "unhealthy",
			args:       "reset gpu0",
			wantReset:  []int{0},
			wantStatus: "Ready,Cordoned",
		},
		{
			name:       "a GPU that stays broken fails its health check and stays cordoned",
			prepare:    "drain",
			health:     "broken",
			args:       "reset gpu0",
			wantErr:    "gpu0",
			wantReset:  []int{0},
			wantStatus: "NotReady",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restoreHost(t)
			t.Cleanup(func() { setHealth(t, 0, "ok") })
			if tt.health != "" {
				setHealth(t, 0, tt.health)
				require.True(t, strings.HasPrefix(status(t, "gpu0"), "NotReady"), "the fault shows before the reset")
			}
			if tt.prepare != "" {
				mustGpuzap(t, tt.prepare, "gpu0")
			}
			before := resetCounts(t)

			out, err := gpuzap(t, strings.Fields(tt.args)...)
			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Contains(t, out, tt.wantErr)
			}
			require.Contains(t, out, tt.wantOut)
			requireResetOnly(t, before, tt.wantReset...)
			require.True(t, strings.HasPrefix(status(t, "gpu0"), tt.wantStatus), "status %q", status(t, "gpu0"))
			if strings.HasPrefix(tt.wantStatus, "NotReady") {
				require.Contains(t, status(t, "gpu0"), "Cordoned")
			}
			require.True(t, active(t, "nvidia-persistenced.service"), "a reset leaves persistenced running")
			_, held := holders(t, "gpu0")["nvidia-persistenced.service"]
			require.True(t, held, "persistenced opens gpu0 again after a reset under the cordon")
			if len(tt.wantReset) > 0 {
				require.Equal(t, "ok", readTrim(t, "/var/run/nvidia-persistenced/ack"), "persistenced closed gpu0 for the reset and opened it again")
			}
		})
	}

	t.Run("drain all, reset all, uncordon all", func(t *testing.T) {
		restoreHost(t)
		mustGpuzap(t, "drain", "all")
		before := resetCounts(t)
		mustGpuzap(t, "reset", "all")
		all := make([]int, profile.GPUs)
		for i := range all {
			all[i] = i
		}
		requireResetOnly(t, before, all...)
		mustGpuzap(t, "uncordon", "all")
		for _, gpu := range allGPUs() {
			require.Equal(t, "Ready", status(t, gpu))
		}
	})
}
