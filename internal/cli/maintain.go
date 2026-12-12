package cli

import (
	"context"

	"github.com/spf13/cobra"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
	"github.com/sugarraysam/gpuzap/engine"
)

type operation func(ctx context.Context, eng *engine.Engine, args []string) (v1.Report, error)

// runOperation prints the report: JSON exits 0 whenever the command was understood,
// text exits 1 when the operation failed, as kubectl does.
func (o *options) runOperation(op operation) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		eng, err := o.engine(true)
		if err != nil {
			return err
		}
		rep, err := op(cmd.Context(), eng, args)
		if err != nil {
			return err
		}
		if o.output == outputJSON {
			return printJSON(o.stdout, rep)
		}
		printReport(o.stdout, rep)
		if !rep.Succeeded() && !rep.DryRun {
			printFailure(o.stderr, rep)
			return errReported
		}
		return nil
	}
}

func newCordonCommand(o *options) *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "cordon GPU...",
		Short: "Stop new processes from opening GPUs; current holders keep running",
		Example: `  gpuzap cordon gpu/3 --reason "Xid 79"
  gpuzap cordon all`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: o.completeGPUs,
		RunE: o.runOperation(func(ctx context.Context, eng *engine.Engine, args []string) (v1.Report, error) {
			return eng.Cordon(ctx, args, reason)
		}),
	}
	cmd.Flags().StringVar(&reason, "reason", "gpuzap cordon", "why the GPU is cordoned, shown by describe")
	return cmd
}

func newUncordonCommand(o *options) *cobra.Command {
	return &cobra.Command{
		Use:               "uncordon GPU...",
		Short:             "Reopen GPUs and restart the units drain evicted from them",
		Example:           `  gpuzap uncordon gpu/3`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: o.completeGPUs,
		RunE: o.runOperation(func(ctx context.Context, eng *engine.Engine, args []string) (v1.Report, error) {
			return eng.Uncordon(ctx, args)
		}),
	}
}

func newDrainCommand(o *options) *cobra.Command {
	var opts engine.DrainOptions
	cmd := &cobra.Command{
		Use:   "drain GPU...",
		Short: "Cordon GPUs and evict allowlisted units; refuse if a workload holds them",
		Long: `Drain cordons the GPUs, then decides for every holder:

  Vendor daemons (persistenced, fabric manager)  keep
  Allowlisted systemd units (nvidia-dcgm)        evict, restarted on uncordon
  Pods, unknown processes, kernel references     refuse

Like kubectl drain, the GPUs stay cordoned afterwards, even when the drain is refused.`,
		Example: `  gpuzap drain gpu/3
  gpuzap drain gpu/3 --dry-run`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: o.completeGPUs,
		RunE: o.runOperation(func(ctx context.Context, eng *engine.Engine, args []string) (v1.Report, error) {
			return eng.Drain(ctx, args, opts)
		}),
	}
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "show what would be evicted or refused, change nothing")
	cmd.Flags().StringVar(&opts.Reason, "reason", "gpuzap drain", "why the GPU is cordoned, shown by describe")
	cmd.Flags().DurationVar(&o.drainTimeout, "timeout", 0, "how long to wait for evicted holders to let go (default 30s)")
	return cmd
}

func newResetCommand(o *options) *cobra.Command {
	var opts engine.ResetOptions
	cmd := &cobra.Command{
		Use:   "reset GPU...",
		Short: "Drain, reset, verify and restore GPUs and everything in their reset domain",
		Long: `Reset widens the GPUs to their reset domains (on some systems one GPU takes
the whole baseboard down), then cordons and drains the domain, snapshots the
settings a reset wipes, resets, checks the GPUs came back healthy with the same
UUIDs, restores the settings, uncordons and restarts the evicted units.

A refusal before the reset undoes the cordon. A failure after it leaves the
domain cordoned; uncordon it once the GPUs are healthy.`,
		Example: `  gpuzap reset gpu/3 --dry-run
  gpuzap reset gpu/3
  gpuzap reset gpu/3 -o json`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: o.completeGPUs,
		RunE: o.runOperation(func(ctx context.Context, eng *engine.Engine, args []string) (v1.Report, error) {
			return eng.Reset(ctx, args, opts)
		}),
	}
	cmd.Flags().BoolVar(&opts.DryRun, "dry-run", false, "show the domains and holders and whether the reset would proceed")
	cmd.Flags().BoolVar(&opts.KeepCordoned, "keep-cordoned", false, "leave the GPUs cordoned and evicted units stopped after the reset")
	cmd.Flags().DurationVar(&o.drainTimeout, "timeout", 0, "how long to wait for evicted holders to let go (default 30s)")
	return cmd
}
