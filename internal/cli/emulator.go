//go:build emulator

package cli

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/internal/fakehost"
)

type emulator struct{ state string }

func (e *emulator) host() fakehost.Host { return fakehost.New(e.state) }

func addEmulator(root *cobra.Command, o *options) {
	e := &emulator{}
	root.PersistentFlags().StringVar(&e.state, "emulator-state", cmp.Or(os.Getenv("GPUZAP_EMULATOR_STATE"), defaultStatePath()),
		"state file of the fakehost emulator ($GPUZAP_EMULATOR_STATE)")
	o.extraVendors = map[string]func() gpu.Host{"fakehost": func() gpu.Host { return e.host() }}
	root.AddCommand(newEmulator(o, e))
}

func defaultStatePath() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "gpuzap", "emulator.json")
}

func newEmulator(o *options, e *emulator) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "emulator",
		Aliases: []string{"emu"},
		Short:   "Drive the fakehost emulator: GPUs, holders, units and faults",
		PersistentPreRun: func(*cobra.Command, []string) {
			o.vendor = "fakehost"
		},
	}
	cmd.AddCommand(newEmulatorInit(e), newEmulatorHold(e), newEmulatorRelease(e),
		newEmulatorUnit(e, "start"), newEmulatorUnit(e, "stop"), newEmulatorFault(e), newEmulatorModule(e))
	return cmd
}

func newEmulatorInit(e *emulator) *cobra.Command {
	var c fakehost.Config
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Start over with a fresh HGX machine",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := e.host().Init(c); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "emulating %d x %s in %s\n", c.GPUs, c.Model, e.state)
			return nil
		},
	}
	cmd.Flags().StringVar(&c.Model, "model", fakehost.ModelH100, "GPU model: "+strings.Join(fakehost.Models(), ", "))
	cmd.Flags().IntVar(&c.GPUs, "gpus", 8, "number of GPUs")
	cmd.Flags().StringVar(&c.Driver, "driver", fakehost.DefaultDriver, "NVIDIA driver version")
	cmd.Flags().StringVar(&c.Kernel, "kernel", fakehost.DefaultKernel, "kernel release")
	return cmd
}

func newEmulatorHold(e *emulator) *cobra.Command {
	var (
		p         fakehost.Process
		pod       string
		podLabels map[string]string
	)
	cmd := &cobra.Command{
		Use:   "hold GPU...",
		Short: "Start a process that keeps GPUs open",
		Example: `  gpuzap emulator hold gpu3 --container 4f1c2a --command python
  gpuzap emulator hold gpu3 --unit my-agent.service
  gpuzap emulator hold gpu3 gpu4 --pod ml/trainer-0/trainer --labels app=trainer`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if pod != "" {
				var err error
				if p.Pod, err = parsePod(pod, podLabels); err != nil {
					return err
				}
			}
			emu := e.host()
			gpus, err := selectGPUs(cmd.Context(), emu, args)
			if err != nil {
				return err
			}
			pid, err := emu.Hold(p, gpus)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "pid %d holds %s\n", pid, strings.Join(args, ", "))
			return nil
		},
	}
	cmd.Flags().StringVar(&p.Command, "command", "python", "process name")
	cmd.Flags().StringVar(&p.Unit, "unit", "", "systemd unit the process runs in")
	cmd.Flags().StringVar(&p.Container, "container", "", "container the process runs in")
	cmd.Flags().StringVar(&pod, "pod", "", "Kubernetes pod the process runs in, as NAMESPACE/NAME/CONTAINER; the kubelet restarts it after a stop")
	cmd.Flags().StringToStringVar(&podLabels, "labels", nil, "labels of the pod")
	cmd.Flags().BoolVar(&p.SkipsCordoned, "skips-cordoned", false, "when the kubelet restarts the pod's container, it starts on the GPUs it can open instead of failing on a cordoned one")
	cmd.MarkFlagsMutuallyExclusive("unit", "container")
	cmd.MarkFlagsMutuallyExclusive("unit", "pod")
	return cmd
}

func newEmulatorRelease(e *emulator) *cobra.Command {
	return &cobra.Command{
		Use:   "release PID",
		Short: "Stop a process started by hold",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var pid int
			if _, err := fmt.Sscan(args[0], &pid); err != nil {
				return fmt.Errorf("pid %q: %w", args[0], err)
			}
			if err := e.host().Release(pid); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "pid %d released\n", pid)
			return nil
		},
	}
}

func newEmulatorUnit(e *emulator, verb string) *cobra.Command {
	return &cobra.Command{
		Use:     verb + " UNIT",
		Short:   strings.ToUpper(verb[:1]) + verb[1:] + " an emulated systemd unit, as an operator would",
		Example: "  gpuzap emulator " + verb + " " + fakehost.FabricManager,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			done := map[bool]string{true: "started", false: "stopped"}
			if err := e.host().SetUnit(args[0], verb == "start"); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", args[0], done[verb == "start"])
			return nil
		},
	}
}

func newEmulatorFault(e *emulator) *cobra.Command {
	var f fakehost.Fault
	cmd := &cobra.Command{
		Use:   "fault GPU",
		Short: "Make a GPU unhealthy, broken, or fail its next reset",
		Example: `  gpuzap emulator fault gpu3 --unhealthy    # cleared by a reset
  gpuzap emulator fault gpu3 --broken       # survives a reset
  gpuzap emulator fault gpu3 --fail-reset`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if f == (fakehost.Fault{}) {
				return errors.New("set --unhealthy, --broken or --fail-reset")
			}
			emu := e.host()
			gpus, err := selectGPUs(cmd.Context(), emu, args)
			if err != nil {
				return err
			}
			if err := emu.Inject(gpus[0], f); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s faulted\n", args[0])
			return nil
		},
	}
	cmd.Flags().BoolVar(&f.Unhealthy, "unhealthy", false, "fail health checks until the next reset")
	cmd.Flags().BoolVar(&f.Broken, "broken", false, "fail health checks, even after a reset")
	cmd.Flags().BoolVar(&f.FailReset, "fail-reset", false, "fail the next reset of this GPU")
	return cmd
}

func parsePod(s string, podLabels map[string]string) (*gpu.Pod, error) {
	parts := strings.Split(s, "/")
	if len(parts) != 3 || slices.Contains(parts, "") {
		return nil, fmt.Errorf("pod %q: want NAMESPACE/NAME/CONTAINER", s)
	}
	return &gpu.Pod{Namespace: parts[0], Name: parts[1], UID: "uid-" + parts[1], Container: parts[2], Labels: podLabels}, nil
}

func newEmulatorModule(e *emulator) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "module",
		Short: "Load or unload an emulated kernel module, as an operator would",
	}
	cmd.AddCommand(&cobra.Command{
		Use:     "load MODULE [PARAM=VALUE...]",
		Short:   "Load a kernel module with its parameters",
		Example: "  gpuzap emulator module load nvidia_drm modeset=Y",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			params := map[string]string{}
			for _, kv := range args[1:] {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("parameter %q: want NAME=VALUE", kv)
				}
				params[k] = v
			}
			if err := e.host().SetModule(args[0], true, params); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s loaded\n", args[0])
			return nil
		},
	}, &cobra.Command{
		Use:   "unload MODULE",
		Short: "Unload a kernel module",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := e.host().SetModule(args[0], false, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s unloaded\n", args[0])
			return nil
		},
	})
	return cmd
}
