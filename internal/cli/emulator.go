package cli

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
	"github.com/sugarraysam/gpuzap/emulator"
	"github.com/sugarraysam/gpuzap/gpu"
)

var xidMessages = map[int]string{
	13:  "Graphics Engine Exception",
	31:  "GPU memory page fault",
	48:  "Double Bit ECC Error",
	63:  "Row remapping event",
	79:  "GPU has fallen off the bus",
	94:  "Contained ECC error",
	95:  "Uncontained ECC error",
	119: "GSP RPC timeout",
}

func newEmulatorCommand(o *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "emulator",
		Aliases: []string{"emu"},
		Short:   "Drive the emulated NVIDIA host: holders, faults and profiles",
		Long: `The emulator is a fake NVIDIA host whose state lives in one JSON file, so
separate gpuzap commands see the same GPUs. Point gpuzap at it with
--backend=emulator or GPUZAP_BACKEND=emulator.`,
	}
	cmd.AddCommand(
		newEmulatorInitCommand(o),
		newEmulatorProfilesCommand(o),
		newEmulatorHoldCommand(o),
		newEmulatorReleaseCommand(o),
		newEmulatorFaultCommand(o),
		newEmulatorHealCommand(o),
		newEmulatorStateCommand(o),
	)
	return cmd
}

func (o *options) emulatorGPUs(cmd *cobra.Command, args []string) (*emulator.Emulator, []v1.GPU, error) {
	emu := o.emulator()
	all, err := emu.GPUs(cmd.Context())
	if err != nil {
		return nil, nil, err
	}
	sel, err := gpu.Select(all, args)
	return emu, sel, err
}

func newEmulatorInitCommand(o *options) *cobra.Command {
	var profile string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create a fresh emulated host, replacing the current one",
		Example: `  gpuzap emulator init
  gpuzap emulator init --profile a100-hgx`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			emu := o.emulator()
			if err := emu.Init(profile); err != nil {
				return err
			}
			gpus, err := emu.GPUs(cmd.Context())
			if err != nil {
				return err
			}
			fmt.Fprintf(o.stdout, "emulator: %s with %d GPUs at %s\n", profile, len(gpus), emu.Path())
			return nil
		},
	}
	cmd.Flags().StringVar(&profile, "profile", emulator.DefaultProfile, "host profile, see `gpuzap emulator profiles`")
	return cmd
}

func newEmulatorProfilesCommand(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "profiles",
		Short: "List the hosts the emulator can pretend to be",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			tw := newTable(o.stdout, "NAME", "GPUS", "MODEL", "DESCRIPTION")
			for _, p := range emulator.Profiles() {
				row(tw, p.Name, strconv.Itoa(len(p.BDFs)), p.Model, p.Description)
			}
			return tw.Flush()
		},
	}
}

func newEmulatorHoldCommand(o *options) *cobra.Command {
	var (
		pod, unit, process, kernel, comm string
		labels                           map[string]string
		shared                           bool
	)
	cmd := &cobra.Command{
		Use:   "hold GPU... (--pod NS/NAME | --unit NAME | --process COMM | --kernel MODULE)",
		Short: "Open GPUs as a pod, a systemd unit, a process or a kernel module would",
		Example: `  gpuzap emulator hold gpu/1 --pod ml/llm-0 --shared
  gpuzap emulator hold gpu/2 --process sleep
  gpuzap emulator hold gpu/3 --kernel nvidia_peermem
  gpuzap emulator hold all --pod monitoring/dcgm-exporter-x --label gpu-reset-client=true`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			emu, sel, err := o.emulatorGPUs(cmd, args)
			if err != nil {
				return err
			}
			h := emulator.Hold{GPUs: gpu.BDFs(sel), Comm: comm, Shared: shared}
			switch {
			case pod != "":
				ns, name, ok := strings.Cut(pod, "/")
				if !ok {
					return fmt.Errorf("--pod %q: want NAMESPACE/NAME", pod)
				}
				h.Pod = &v1.PodRef{Namespace: ns, Name: name, Container: "main", Labels: labels}
				h.Comm = cmp.Or(comm, "python")
			case unit != "":
				h.Unit = unit
				h.Comm = cmp.Or(comm, strings.TrimSuffix(unit, ".service"))
			case process != "":
				h.Comm = cmp.Or(comm, process)
			case kernel != "":
				h.Kernel, h.Comm = kernel, kernel
			}
			pid, err := emu.Hold(h)
			if err != nil {
				return err
			}
			who := "pid " + strconv.Itoa(pid)
			if kernel != "" {
				who = "kernel/" + kernel
			}
			fmt.Fprintf(o.stdout, "%s (%s) holds %s\n", who, h.Comm, strings.Join(gpu.Names(sel), ","))
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&pod, "pod", "", "hold as a pod, NAMESPACE/NAME")
	f.StringToStringVar(&labels, "label", nil, "pod label, KEY=VALUE (repeatable)")
	f.StringVar(&unit, "unit", "", "hold as a new systemd unit")
	f.StringVar(&process, "process", "", "hold as a bare process with this comm")
	f.StringVar(&kernel, "kernel", "", "hold as a kernel module reference")
	f.StringVar(&comm, "comm", "", "process name (defaults per kind)")
	f.BoolVar(&shared, "shared", false, "also open nvidiactl and nvidia-uvm, as every CUDA process does")
	cmd.MarkFlagsMutuallyExclusive("pod", "unit", "process", "kernel")
	cmd.MarkFlagsOneRequired("pod", "unit", "process", "kernel")
	return cmd
}

func newEmulatorReleaseCommand(o *options) *cobra.Command {
	return &cobra.Command{
		Use:     "release PID|MODULE...",
		Short:   "Close holders by PID or kernel module name",
		Example: `  gpuzap emulator release 1004 nvidia_peermem`,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			emu := o.emulator()
			var errs []error
			for _, who := range args {
				if err := emu.Release(who); err != nil {
					errs = append(errs, err)
					continue
				}
				fmt.Fprintf(o.stdout, "%s released\n", who)
			}
			return errors.Join(errs...)
		},
	}
}

func newEmulatorFaultCommand(o *options) *cobra.Command {
	var (
		xid   int
		knobs emulator.Knobs
	)
	cmd := &cobra.Command{
		Use:   "fault GPU...",
		Short: "Mark GPUs unhealthy and arm driver misbehaviour for their next reset",
		Example: `  gpuzap emulator fault gpu/3 --xid 79
  gpuzap emulator fault gpu/3 --reset-fails
  gpuzap emulator fault gpu/3 --xid 95 --sticky`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			emu, sel, err := o.emulatorGPUs(cmd, args)
			if err != nil {
				return err
			}
			fault := ""
			if xid > 0 {
				fault = "Xid " + strconv.Itoa(xid)
				if msg, ok := xidMessages[xid]; ok {
					fault += ": " + msg
				}
			}
			for _, g := range sel {
				if err := emu.Fault(g.BDF, fault, knobs); err != nil {
					return err
				}
				fmt.Fprintf(o.stdout, "%s faulted\n", g.Name())
			}
			return nil
		},
	}
	f := cmd.Flags()
	f.IntVar(&xid, "xid", 0, "record this Xid as a fault")
	f.BoolVar(&knobs.ResetFails, "reset-fails", false, "the next reset is rejected by the driver")
	f.BoolVar(&knobs.StickyFault, "sticky", false, "faults survive a reset")
	f.BoolVar(&knobs.NewUUIDOnReset, "new-uuid", false, "the GPU comes back from the next reset with a new UUID")
	return cmd
}

func newEmulatorHealCommand(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "heal GPU...",
		Short: "Clear faults and knobs",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			emu, sel, err := o.emulatorGPUs(cmd, args)
			if err != nil {
				return err
			}
			for _, g := range sel {
				if err := emu.Heal(g.BDF); err != nil {
					return err
				}
				fmt.Fprintf(o.stdout, "%s healed\n", g.Name())
			}
			return nil
		},
	}
}

func newEmulatorStateCommand(o *options) *cobra.Command {
	return &cobra.Command{
		Use:   "state",
		Short: "Print the emulator state file",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			data, err := o.emulator().Dump()
			if err != nil {
				return err
			}
			fmt.Fprintln(o.stderr, "#", o.statePath)
			_, err = o.stdout.Write(data)
			return err
		},
	}
}
