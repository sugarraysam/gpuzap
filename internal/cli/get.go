package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/sugarraysam/gpuzap/drain"
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/schema"
)

func newGet(o *options) *cobra.Command {
	var pods podFlags
	cmd := &cobra.Command{
		Use:   "get (gpus | holders [GPU...] | host)",
		Short: "List GPUs, the processes holding them, or what the host runs",
		Example: `  gpuzap get gpus
  gpuzap get host                     # kernel, driver, and the version gates that apply
  gpuzap get holders gpu3
  gpuzap get holders gpu3 --evict-pods app=trainer   # what a drain with that selector would do`,
		Args:      cobra.MinimumNArgs(1),
		ValidArgs: []string{"gpus", "holders", "host"},
		RunE: func(cmd *cobra.Command, args []string) error {
			h, err := o.helper(cmd, 0)
			if err != nil {
				return err
			}
			switch args[0] {
			case "gpus", "gpu":
				return getGPUs(o, cmd, h)
			case "holders", "holder":
				pods.apply(&h)
				return getHolders(o, cmd, h, args[1:])
			case "host":
				return getHost(o, cmd, h)
			default:
				return fmt.Errorf("unknown resource %q: want gpus, holders or host", args[0])
			}
		},
	}
	pods.register(cmd, false)
	return cmd
}

func getGPUs(o *options, cmd *cobra.Command, h drain.Helper) (err error) {
	ctx := cmd.Context()
	devices, err := h.Host.Devices(ctx)
	if err != nil {
		return err
	}
	cordoned := make([]bool, len(devices))
	for i, d := range devices {
		if cordoned[i], err = h.Host.Cordoned(ctx, d.Info().File); err != nil {
			return err
		}
	}
	// The health check opens the device, which the cordon would refuse.
	if slices.Contains(cordoned, true) {
		release, err := h.Host.Exempt(ctx)
		if err != nil {
			return fmt.Errorf("exempt gpuzap from the cordon: %w", err)
		}
		defer func() { err = errors.Join(err, release()) }()
	}
	health := make([]error, len(devices))
	var wg sync.WaitGroup
	for i, d := range devices {
		wg.Go(func() { health[i] = d.Health(ctx) })
	}
	wg.Wait()
	rows := make([]schema.GPU, len(devices))
	for i, d := range devices {
		info := d.Info()
		rows[i] = schema.GPU{
			Name: info.Name, UUID: info.UUID, Model: info.Model, PCIAddress: info.PCIAddress,
			ResetGroup: info.ResetGroup, Device: info.File.Path, Ready: health[i] == nil, Cordoned: cordoned[i],
		}
		if health[i] != nil {
			rows[i].Health = health[i].Error()
		}
	}
	if o.json {
		return writeJSON(cmd.OutOrStdout(), rows)
	}
	return table(cmd.OutOrStdout(), func(w io.Writer) error {
		fmt.Fprintln(w, "NAME\tSTATUS\tMODEL\tPCI ADDRESS\tRESET GROUP")
		for _, r := range rows {
			status := "Ready"
			if !r.Ready {
				status = "NotReady(" + r.Health + ")"
			}
			if r.Cordoned {
				status += ",Cordoned"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Name, status, r.Model, r.PCIAddress, r.ResetGroup)
		}
		return nil
	})
}

func getHolders(o *options, cmd *cobra.Command, h drain.Helper, args []string) error {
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
	if o.json {
		rows := make([]schema.Holder, len(holders))
		for i, holder := range holders {
			rows[i] = schema.Holder{
				GPU: byPath[holder.Path].Name, PID: holder.PID, Command: holder.Command, Unit: holder.Unit,
				Container: holder.Container, Module: holder.Module, Note: holder.Note, OnDrain: string(h.Classify(holder)),
			}
			if p := holder.Pod; p != nil {
				rows[i].Pod = &schema.Pod{Namespace: p.Namespace, Name: p.Name, UID: p.UID, Container: p.Container, Labels: p.Labels}
			}
		}
		return writeJSON(cmd.OutOrStdout(), rows)
	}
	return table(cmd.OutOrStdout(), func(w io.Writer) error {
		fmt.Fprintln(w, "GPU\tPID\tCOMMAND\tUNIT\tCONTAINER\tPOD\tON DRAIN")
		for _, holder := range holders {
			pid, command := strconv.Itoa(holder.PID), holder.Command
			if holder.Module != "" {
				pid, command = "-", "["+holder.Module+"]"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", byPath[holder.Path].Name, pid, command,
				dash(holder.Unit), dash(drain.ShortID(holder.Container)), podString(holder.Pod), h.Classify(holder))
		}
		return nil
	})
}

// getHost prints what it read even when the driver is missing, then the error.
func getHost(o *options, cmd *cobra.Command, h drain.Helper) error {
	info, inspectErr := h.Host.Inspect(cmd.Context())
	if o.json {
		v := schema.Host{Kernel: info.Kernel, Driver: schema.Driver{Name: info.Driver.Name, Version: info.Driver.Version, Gates: []schema.Gate{}}}
		for _, g := range info.Driver.Gates {
			v.Driver.Gates = append(v.Driver.Gates, schema.Gate{Name: g.Name, Since: g.Since, Applies: g.Applies, Source: g.Source})
		}
		return errors.Join(writeJSON(cmd.OutOrStdout(), v), inspectErr)
	}
	err := table(cmd.OutOrStdout(), func(w io.Writer) error {
		fmt.Fprintf(w, "KERNEL\t%s\n", dash(info.Kernel))
		fmt.Fprintf(w, "DRIVER\t%s\n", dash(strings.TrimSpace(info.Driver.Name+" "+info.Driver.Version)))
		return nil
	})
	if err != nil || len(info.Driver.Gates) == 0 {
		return errors.Join(err, inspectErr)
	}
	fmt.Fprintln(cmd.OutOrStdout())
	return errors.Join(inspectErr, table(cmd.OutOrStdout(), func(w io.Writer) error {
		fmt.Fprintln(w, "GATE\tSINCE\tAPPLIES\tSOURCE")
		for _, g := range info.Driver.Gates {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", g.Name, g.Since, strconv.FormatBool(g.Applies), g.Source)
		}
		return nil
	}))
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
