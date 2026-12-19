//go:build e2e

package host

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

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

	t.Run("a signal does not stop a reset --drain midway", func(t *testing.T) {
		tests := []struct {
			name  string
			sig   unix.Signal
			group bool
		}{
			{name: "SIGTERM to gpuzap, as systemctl stop sends with KillMode=mixed", sig: unix.SIGTERM},
			{name: "SIGTERM to every process, as systemctl stop sends by default", sig: unix.SIGTERM, group: true},
			{name: "SIGINT to every process, as Ctrl-C in a terminal", sig: unix.SIGINT, group: true},
			{name: "SIGHUP to every process, as a closed terminal", sig: unix.SIGHUP, group: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				system.Restore(t)
				fakenvidia.SlowResets(t, 3*time.Second)
				before := fakenvidia.ResetCounts(t)

				run := gpuzap.Start(t, "reset", "gpu0", "--drain")
				require.Eventually(t, func() bool { return len(fakenvidia.Draining(t)) > 0 }, time.Minute, 50*time.Millisecond, "the reset starts")
				run.Signal(t, tt.sig, tt.group)
				out, err := run.Wait(t)
				require.NoError(t, err, out)
				require.Contains(t, out, "msg=uncordoned gpu=gpu0")
				require.Empty(t, fakenvidia.Draining(t), "no GPU is left draining")
				fakenvidia.RequireResetOnly(t, before, 0)
				require.Equal(t, "Ready", gpuzap.Status(t, "gpu0"))
				require.True(t, system.Active("nvidia-dcgm.service"), "DCGM is back once no GPU is cordoned")
			})
		}
	})

	t.Run("a signal while waiting for the host lock stops the run, which changed nothing", func(t *testing.T) {
		system.Restore(t)
		require.NoError(t, os.MkdirAll("/run/gpuzap", 0o750))
		lock, err := os.OpenFile("/run/gpuzap/lock", os.O_RDWR|os.O_CREATE, 0o600)
		require.NoError(t, err)
		t.Cleanup(func() { _ = lock.Close() })
		require.NoError(t, unix.Flock(int(lock.Fd()), unix.LOCK_EX))
		before := fakenvidia.ResetCounts(t)

		cmd := exec.Command("gpuzap", "reset", "gpu0", "--drain")
		stderr, err := cmd.StderrPipe()
		require.NoError(t, err)
		require.NoError(t, cmd.Start())
		line, err := bufio.NewReader(stderr).ReadString('\n')
		require.NoError(t, err)
		require.Contains(t, line, `msg="waiting for another gpuzap run`)
		require.NoError(t, cmd.Process.Signal(unix.SIGTERM))
		exit, ok := errors.AsType[*exec.ExitError](cmd.Wait())
		require.True(t, ok)
		require.Equal(t, unix.SIGTERM, exit.Sys().(syscall.WaitStatus).Signal())
		fakenvidia.RequireResetOnly(t, before)
		require.Equal(t, "Ready", gpuzap.Status(t, "gpu0"))
		require.True(t, system.Active("nvidia-dcgm.service"))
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
