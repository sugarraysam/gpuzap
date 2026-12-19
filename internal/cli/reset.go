package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
)

func newReset(o *options) *cobra.Command {
	var (
		opts         drain.ResetOptions
		timeout      time.Duration
		pods         podFlags
		after        string
		afterTimeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "reset GPU... | all",
		Short: "Reset GPUs and check their health; with --drain, drain them first and uncordon them after",
		Long: `Reset resets the GPUs and checks their health.

Without --drain, each GPU must be cordoned and held by nothing but the
vendor's daemons, as drain leaves it; otherwise reset refuses and changes
nothing. The GPUs stay cordoned, so a failed reset never reopens a broken
GPU: uncordon them once you are done.

With --drain, reset drains the GPUs, resets them and uncordons them, all
under one hold of the host lock. A drain that refuses or fails uncordons the
GPUs this run cordoned and resets nothing; a failed reset leaves them
cordoned.

--after-reset runs a command with sh -c after a good reset, while the GPUs
are still cordoned. It gets the GPUs in GPUZAP_GPUS, GPUZAP_UUIDS and
GPUZAP_PCI_ADDRESSES, space-separated in the same order. It holds the host
lock: a gpuzap command in it that takes the lock waits for it. If it fails,
the GPUs stay cordoned.`,
		Example: `  gpuzap reset gpu3 --drain --evict-pods all
  gpuzap reset gpu3 --drain --after-reset 'logger -t gpu-reset "reset $GPUZAP_UUIDS"'
  gpuzap drain gpu3 && gpuzap reset gpu3 && gpuzap uncordon gpu3`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !opts.Drain {
				for _, name := range []string{"evict-pods", "keep-pods", "grace-period", "unload-modules", "timeout"} {
					if cmd.Flags().Changed(name) {
						return usage(fmt.Errorf("--%s needs --drain", name))
					}
				}
			}
			return onGPUs(o, cmd, args, run{timeout: timeout, dryRun: opts.DryRun, timed: true}, func(cmd *cobra.Command, h drain.Helper, gpus []gpu.Device) error {
				pods.apply(&h)
				if after != "" {
					opts.AfterReset = afterReset(h.Log, after, afterTimeout)
				}
				return h.Reset(cmd.Context(), gpus, opts)
			})
		},
	}
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "check the GPUs could be reset, and change nothing")
	cmd.Flags().BoolVar(&opts.Drain, "drain", false, "drain the GPUs first, and uncordon them after a good reset")
	pods.register(cmd, true)
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "with --drain, how long to wait for holders to let go")
	cmd.Flags().StringVar(&after, "after-reset", "", "command run with sh -c after a good reset, the GPUs still cordoned")
	cmd.Flags().DurationVar(&afterTimeout, "after-reset-timeout", 30*time.Second, "how long --after-reset may run")
	return cmd
}

// afterReset puts the command's output in one record or in its error, so
// stderr stays log records under --json.
func afterReset(log *slog.Logger, command string, timeout time.Duration) func(context.Context, []gpu.Device) error {
	return func(ctx context.Context, devices []gpu.Device) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		var out bytes.Buffer
		c := exec.CommandContext(ctx, "/bin/sh", "-c", command)
		c.Env = append(os.Environ(), hookEnv(devices)...)
		c.Stdout, c.Stderr = &out, &out
		// A child of the command that keeps the output open must not hang the run.
		c.WaitDelay = time.Second
		err := c.Run()
		output := strings.TrimSpace(out.String())
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				err = fmt.Errorf("timed out after %s: %w", timeout, err)
			}
			if output != "" {
				err = fmt.Errorf("%w: %s", err, output)
			}
			return fmt.Errorf("--after-reset: %w", err)
		}
		attrs := []any{"command", command}
		if output != "" {
			attrs = append(attrs, "output", output)
		}
		log.Info("ran the after-reset command", attrs...)
		return nil
	}
}

func hookEnv(devices []gpu.Device) []string {
	var names, uuids, pcis []string
	for _, d := range devices {
		info := d.Info()
		names = append(names, info.Name)
		uuids = append(uuids, info.UUID)
		pcis = append(pcis, info.PCIAddress)
	}
	return []string{
		"GPUZAP_GPUS=" + strings.Join(names, " "),
		"GPUZAP_UUIDS=" + strings.Join(uuids, " "),
		"GPUZAP_PCI_ADDRESSES=" + strings.Join(pcis, " "),
	}
}
