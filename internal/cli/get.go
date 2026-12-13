package cli

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
)

func newGet(o *options) *cobra.Command {
	var pods podFlags
	cmd := &cobra.Command{
		Use:   "get (gpus | holders [GPU...])",
		Short: "List GPUs, or the processes holding them",
		Example: `  gpuzap get gpus
  gpuzap get holders gpu3
  gpuzap get holders gpu3 --evict-pods app=trainer   # what a drain with that selector would do`,
		Args:      cobra.MinimumNArgs(1),
		ValidArgs: []string{"gpus", "holders"},
		RunE: func(cmd *cobra.Command, args []string) error {
			h, err := o.helper(cmd, 0)
			if err != nil {
				return err
			}
			switch args[0] {
			case "gpus", "gpu":
				return getGPUs(cmd, h)
			case "holders", "holder":
				if err := pods.apply(cmd, &h); err != nil {
					return err
				}
				return getHolders(cmd, h, args[1:])
			default:
				return fmt.Errorf("unknown resource %q: want gpus or holders", args[0])
			}
		},
	}
	pods.register(cmd, false)
	return cmd
}

func getGPUs(cmd *cobra.Command, h drain.Helper) error {
	ctx := cmd.Context()
	devices, err := h.Host.Devices(ctx)
	if err != nil {
		return err
	}
	return table(cmd.OutOrStdout(), func(w io.Writer) error {
		fmt.Fprintln(w, "NAME\tSTATUS\tMODEL\tPCI ADDRESS\tRESET GROUP")
		for _, d := range devices {
			info := d.Info()
			status := "Ready"
			if err := d.Health(ctx); err != nil {
				status = "NotReady(" + err.Error() + ")"
			}
			cordoned, err := h.Host.Cordoned(ctx, info.File)
			if err != nil {
				return err
			}
			if cordoned {
				status += ",Cordoned"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", info.Name, status, info.Model, info.PCIAddress, info.ResetGroup)
		}
		return nil
	})
}

func getHolders(cmd *cobra.Command, h drain.Helper, args []string) error {
	ctx := cmd.Context()
	devices, err := h.Host.Devices(ctx)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		if devices, err = drain.Select(devices, args); err != nil {
			return err
		}
	}
	byPath := map[string]gpu.DeviceInfo{}
	var files []gpu.DeviceFile
	for _, d := range devices {
		byPath[d.Info().File.Path] = d.Info()
		files = append(files, d.Info().File)
	}
	holders, err := h.Host.Holders(ctx, files)
	if err != nil {
		return err
	}
	return table(cmd.OutOrStdout(), func(w io.Writer) error {
		fmt.Fprintln(w, "GPU\tPID\tCOMMAND\tUNIT\tCONTAINER\tPOD\tON DRAIN")
		for _, holder := range holders {
			fmt.Fprintf(w, "%s\t%d\t%s\t%s\t%s\t%s\t%s\n", byPath[holder.Path].Name, holder.PID, holder.Command,
				dash(holder.Unit), dash(drain.ShortID(holder.Container)), podString(holder.Pod), h.Classify(holder))
		}
		return nil
	})
}

func table(out io.Writer, write func(io.Writer) error) error {
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	if err := write(w); err != nil {
		return err
	}
	return w.Flush()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
