package cli

import (
	"time"

	"github.com/spf13/cobra"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
)

type gpuOp func(cmd *cobra.Command, h drain.Helper, gpus []gpu.Device) error

type run struct {
	timeout time.Duration
	// dryRun selects the GPUs without the host lock, and changes nothing.
	dryRun bool
	timed  bool
}

// onGPUs takes the host lock, selects the GPUs args name and runs op on them.
func onGPUs(o *options, cmd *cobra.Command, args []string, r run, op gpuOp) error {
	h, err := o.helper(cmd, r.timeout)
	if err != nil {
		return err
	}
	t := timeRun(&h)
	if r.timed {
		defer t.log(h.Log)
	}
	selected := func(h drain.Helper) error {
		gpus, err := selectGPUs(cmd.Context(), h.Host, args)
		if err != nil {
			return err
		}
		return op(cmd, h, gpus)
	}
	if r.dryRun {
		err = selected(h)
	} else {
		err = h.WithLock(cmd.Context(), selected)
	}
	return classify(t.failed, err)
}

func newCordon(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "cordon GPU... | all",
		Short: "Stop new processes from opening the GPUs; running ones keep them",
		RunE: func(cmd *cobra.Command, args []string) error {
			return onGPUs(o, cmd, args, run{}, func(cmd *cobra.Command, h drain.Helper, gpus []gpu.Device) error {
				return h.Cordon(cmd.Context(), gpus)
			})
		},
	}
}

func newUncordon(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "uncordon GPU... | all",
		Short: "Reopen the GPUs and restart the units drain stopped",
		RunE: func(cmd *cobra.Command, args []string) error {
			return onGPUs(o, cmd, args, run{}, func(cmd *cobra.Command, h drain.Helper, gpus []gpu.Device) error {
				return h.Uncordon(cmd.Context(), gpus)
			})
		},
	}
}

func newDrain(o *options) *cobra.Command {
	var (
		dryRun  bool
		timeout time.Duration
		pods    podFlags
	)
	cmd := &cobra.Command{
		Use:   "drain GPU... | all",
		Short: "Cordon the GPUs and stop the units and pod containers holding them; refuse if anything else holds them",
		Example: `  gpuzap drain gpu3                          # every pod on gpu3 but the vendor's daemons
  gpuzap drain gpu3 --evict-pods app=trainer # refuse if another pod holds gpu3
  gpuzap drain gpu3 --keep-pods app=probe    # leave the probe running`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return onGPUs(o, cmd, args, run{timeout: timeout, dryRun: dryRun, timed: true}, func(cmd *cobra.Command, h drain.Helper, gpus []gpu.Device) error {
				pods.apply(&h)
				return h.Drain(cmd.Context(), gpus, dryRun)
			})
		},
	}
	pods.register(cmd, true)
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print what would happen and change nothing")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "how long to wait for holders to let go")
	return cmd
}

func newReset(o *options) *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "reset GPU... | all",
		Short: "Reset drained GPUs and check their health; they stay cordoned until uncordon",
		Long: `Reset resets the GPUs and checks their health. Each GPU must be cordoned and
held by nothing but the vendor's daemons, as drain leaves it; otherwise reset
refuses and changes nothing. The GPUs stay cordoned, so a failed reset never
reopens a broken GPU: uncordon them once you are done.`,
		Example: "  gpuzap drain gpu3 && gpuzap reset gpu3 && gpuzap uncordon gpu3",
		RunE: func(cmd *cobra.Command, args []string) error {
			return onGPUs(o, cmd, args, run{dryRun: dryRun, timed: true}, func(cmd *cobra.Command, h drain.Helper, gpus []gpu.Device) error {
				return h.Reset(cmd.Context(), gpus, drain.ResetOptions{DryRun: dryRun})
			})
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "check the GPUs could be reset, and change nothing")
	return cmd
}
