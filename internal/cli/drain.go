package cli

import (
	"os"
	"os/signal"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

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
// Once it holds the lock, SIGINT, SIGTERM and SIGHUP no longer stop gpuzap.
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
		err = h.WithLock(cmd.Context(), func(h drain.Helper) error {
			// A reset stopped midway leaves its GPU unusable (vendors/nvidia ASSUMPTIONS.md N21).
			signal.Ignore(os.Interrupt, unix.SIGTERM, unix.SIGHUP)
			return selected(h)
		})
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
