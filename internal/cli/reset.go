package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
)

func newReset(o *options) *cobra.Command {
	var (
		opts    drain.ResetOptions
		timeout time.Duration
		pods    podFlags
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
cordoned.`,
		Example: `  gpuzap reset gpu3 --drain --evict-pods all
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
				return h.Reset(cmd.Context(), gpus, opts)
			})
		},
	}
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "check the GPUs could be reset, and change nothing")
	cmd.Flags().BoolVar(&opts.Drain, "drain", false, "drain the GPUs first, and uncordon them after a good reset")
	pods.register(cmd, true)
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "with --drain, how long to wait for holders to let go")
	return cmd
}
