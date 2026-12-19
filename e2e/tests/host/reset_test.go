//go:build e2e

package host

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sugarraysam/gpuzap/e2e/internal/lib/fakenvidia"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/gpuzap"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/profile"
	"github.com/sugarraysam/gpuzap/e2e/internal/lib/system"
)

func TestReset(t *testing.T) {
	system.NeedDaemons(t)
	tests := []struct {
		name       string
		health     string // gpu0's fault before the run: unhealthy, broken or fail-reset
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
			wantOut:    `msg="would reset" gpus=[gpu0] dry_run=true`,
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
		{
			name:       "a reset that fails resets nothing and leaves the GPU cordoned",
			prepare:    "drain",
			health:     "fail-reset",
			args:       "reset gpu0",
			wantErr:    "reset gpu0: ",
			wantStatus: "Ready,Cordoned",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			system.Restore(t)
			t.Cleanup(func() { fakenvidia.SetHealth(t, 0, "ok") })
			if tt.health != "" {
				fakenvidia.SetHealth(t, 0, tt.health)
			}
			if tt.health == "unhealthy" || tt.health == "broken" {
				require.True(t, strings.HasPrefix(gpuzap.Status(t, "gpu0"), "NotReady"), "the fault shows before the reset")
			}
			if tt.prepare != "" {
				gpuzap.MustRun(t, tt.prepare, "gpu0")
			}
			before := fakenvidia.ResetCounts(t)

			out, err := gpuzap.Run(t, strings.Fields(tt.args)...)
			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Contains(t, out, tt.wantErr)
			}
			require.Contains(t, out, tt.wantOut)
			fakenvidia.RequireResetOnly(t, before, tt.wantReset...)
			require.True(t, strings.HasPrefix(gpuzap.Status(t, "gpu0"), tt.wantStatus), "status %q", gpuzap.Status(t, "gpu0"))
			if strings.HasPrefix(tt.wantStatus, "NotReady") {
				require.Contains(t, gpuzap.Status(t, "gpu0"), "Cordoned")
			}
			require.True(t, system.Active("nvidia-persistenced.service"), "a reset leaves persistenced running")
		})
	}

	t.Run("a reset that failed succeeds when run again", func(t *testing.T) {
		system.Restore(t)
		t.Cleanup(func() { fakenvidia.SetHealth(t, 0, "ok") })
		gpuzap.MustRun(t, "drain", "gpu0")
		fakenvidia.SetHealth(t, 0, "fail-reset")
		before := fakenvidia.ResetCounts(t)
		_, err := gpuzap.Run(t, "reset", "gpu0")
		require.Error(t, err)
		fakenvidia.RequireResetOnly(t, before)
		require.Contains(t, gpuzap.MustRun(t, "reset", "gpu0"), "msg=reset gpus=[gpu0]")
		fakenvidia.RequireResetOnly(t, before, 0)
		require.Empty(t, gpuzap.ExemptCgroups(t), "no run is left exempt from the cordon")
	})

	t.Run("reset --drain", func(t *testing.T) {
		tests := []struct {
			name       string
			health     string
			hold       bool
			args       []string
			wantCode   int
			wantOut    string
			wantReset  []int
			wantStatus string
		}{
			{
				name:       "drains, resets and reopens the GPU",
				args:       []string{"--drain"},
				wantOut:    "msg=uncordoned gpu=gpu0",
				wantReset:  []int{0},
				wantStatus: "Ready",
			},
			{
				name:       "the after-reset command runs while the GPU is still cordoned",
				args:       []string{"--drain", "--after-reset", `[ "$GPUZAP_GPUS" = gpu0 ] && gpuzap get gpus | grep -q "^gpu0 .*Cordoned"`},
				wantOut:    `msg="ran the after-reset command"`,
				wantReset:  []int{0},
				wantStatus: "Ready",
			},
			{
				name:       "a failed after-reset command leaves the GPU cordoned",
				args:       []string{"--drain", "--after-reset", "exit 1"},
				wantCode:   6,
				wantReset:  []int{0},
				wantStatus: "Ready,Cordoned",
			},
			{
				name:       "a refused drain reopens the GPU and resets nothing",
				hold:       true,
				args:       []string{"--drain"},
				wantCode:   3,
				wantOut:    "cannot drain",
				wantStatus: "Ready",
			},
			{
				name:       "a reset that fails leaves the GPU cordoned",
				health:     "fail-reset",
				args:       []string{"--drain"},
				wantCode:   4,
				wantStatus: "Ready,Cordoned",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				system.Restore(t)
				t.Cleanup(func() { fakenvidia.SetHealth(t, 0, "ok") })
				if tt.health != "" {
					fakenvidia.SetHealth(t, 0, tt.health)
				}
				if tt.hold {
					system.HoldIn(t, "trainer.service", "/dev/nvidia0")
				}
				before := fakenvidia.ResetCounts(t)

				out, err := gpuzap.Run(t, append([]string{"reset", "gpu0"}, tt.args...)...)
				require.Equal(t, tt.wantCode, gpuzap.ExitCode(t, err), out)
				require.Contains(t, out, tt.wantOut)
				fakenvidia.RequireResetOnly(t, before, tt.wantReset...)
				require.Equal(t, tt.wantStatus, gpuzap.Status(t, "gpu0"))
				require.True(t, system.Active("nvidia-persistenced.service"), "a reset leaves persistenced running")
				require.Equal(t, tt.wantStatus == "Ready", system.Active("nvidia-dcgm.service"), "DCGM is back once no GPU is cordoned")
			})
		}
	})

	t.Run("drain all, reset all, uncordon all", func(t *testing.T) {
		system.Restore(t)
		gpuzap.MustRun(t, "drain", "all")
		before := fakenvidia.ResetCounts(t)
		gpuzap.MustRun(t, "reset", "all")
		all := make([]int, profile.Get().GPUs)
		for i := range all {
			all[i] = i
		}
		fakenvidia.RequireResetOnly(t, before, all...)
		gpuzap.MustRun(t, "uncordon", "all")
		for _, gpu := range profile.Get().GPUNames() {
			require.Equal(t, "Ready", gpuzap.Status(t, gpu))
		}
	})
}
