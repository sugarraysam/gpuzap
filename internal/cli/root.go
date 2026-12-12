// Package cli is the gpuzap command line.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
	"github.com/sugarraysam/gpuzap/emulator"
	"github.com/sugarraysam/gpuzap/engine"
	"github.com/sugarraysam/gpuzap/gpu"
	"github.com/sugarraysam/gpuzap/lock"
)

const (
	backendEmulator = "emulator"
	backendNVIDIA   = "nvidia"

	outputTable = "table"
	outputWide  = "wide"
	outputJSON  = "json"
)

// errReported means the command already printed why it failed.
var errReported = errors.New("reported")

type options struct {
	backend      string
	statePath    string
	lockPath     string
	output       string
	drainTimeout time.Duration
	stdout       io.Writer
	stderr       io.Writer
}

// Execute runs gpuzap with args and returns the process exit code.
func Execute(version string, args []string, stdout, stderr io.Writer) int {
	cmd := newRootCommand(version, stdout, stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errReported):
		return 1
	default:
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
}

func newRootCommand(version string, stdout, stderr io.Writer) *cobra.Command {
	o := &options{stdout: stdout, stderr: stderr}
	root := &cobra.Command{
		Use:   "gpuzap",
		Short: "Cordon, drain and reset GPUs, the way kubectl cordons and drains nodes",
		Long: `gpuzap cordons, drains and resets GPUs on this host.

  cordon    stop new processes from opening a GPU
  drain     cordon, then evict what may be evicted (systemd units on the allowlist)
  reset     drain every GPU in the reset domain, reset, verify, restore and uncordon
  uncordon  reopen a GPU and restart the units drain evicted

GPUs are named gpu/N; an index, a PCI address, a UUID or "all" work too.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetOut(stdout)
	root.SetErr(stderr)

	f := root.PersistentFlags()
	f.StringVar(&o.backend, "backend", envOr("GPUZAP_BACKEND", backendNVIDIA), "GPU backend: nvidia or emulator ($GPUZAP_BACKEND)")
	f.StringVar(&o.statePath, "emulator-state", envOr("GPUZAP_EMULATOR_STATE", defaultStatePath()), "emulator state file ($GPUZAP_EMULATOR_STATE)")
	f.StringVar(&o.lockPath, "lock-file", "", "host operation lock (default /run/gpuzap.lock, or next to the emulator state)")
	f.StringVarP(&o.output, "output", "o", outputTable, "output format: table, wide or json")

	root.AddGroup(
		&cobra.Group{ID: "inspect", Title: "Inspect:"},
		&cobra.Group{ID: "maintain", Title: "Maintain:"},
		&cobra.Group{ID: "test", Title: "Test:"},
	)
	root.AddCommand(
		withGroup("inspect", newGetCommand(o)),
		withGroup("inspect", newDescribeCommand(o)),
		withGroup("inspect", newHoldersCommand(o)),
		withGroup("maintain", newCordonCommand(o)),
		withGroup("maintain", newUncordonCommand(o)),
		withGroup("maintain", newDrainCommand(o)),
		withGroup("maintain", newResetCommand(o)),
		withGroup("test", newEmulatorCommand(o)),
		newVersionCommand(o, version),
	)
	return root
}

func withGroup(id string, c *cobra.Command) *cobra.Command {
	c.GroupID = id
	return c
}

func (o *options) validate() error {
	switch o.output {
	case outputTable, outputWide, outputJSON:
		return nil
	default:
		return fmt.Errorf("unknown output %q: use table, wide or json", o.output)
	}
}

func (o *options) emulator() *emulator.Emulator { return emulator.New(o.statePath) }

func (o *options) host() (gpu.Host, error) {
	if err := o.validate(); err != nil {
		return gpu.Host{}, err
	}
	switch o.backend {
	case backendEmulator:
		path := o.lockPath
		if path == "" {
			path = filepath.Join(filepath.Dir(o.statePath), "gpuzap.lock")
		}
		return o.emulator().Host(lock.File{Path: path}), nil
	case backendNVIDIA:
		return gpu.Host{}, errors.New("the nvidia backend is not implemented yet; use --backend=emulator (or GPUZAP_BACKEND=emulator)")
	default:
		return gpu.Host{}, fmt.Errorf("unknown backend %q: use nvidia or emulator", o.backend)
	}
}

func (o *options) engine(observe bool) (*engine.Engine, error) {
	h, err := o.host()
	if err != nil {
		return nil, err
	}
	p := engine.DefaultPolicy()
	if o.drainTimeout > 0 {
		p.DrainTimeout = o.drainTimeout
	}
	opts := []engine.Option{engine.WithPolicy(p)}
	if observe && o.output != outputJSON {
		opts = append(opts, engine.WithObserver(func(ev v1.Event) {
			fmt.Fprintf(o.stdout, "%s %s\n", ev.Object, ev.Message)
		}))
	}
	return engine.New(h, opts...), nil
}

// completeGPUs offers GPU names for shell completion.
func (o *options) completeGPUs(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	h, err := o.host()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	gpus, err := h.Vendor.GPUs(cmd.Context())
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	out := []string{"all"}
	for _, g := range gpus {
		if strings.HasPrefix(g.Name(), toComplete) {
			out = append(out, g.Name())
		}
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func defaultStatePath() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return filepath.Join(os.TempDir(), "gpuzap", "emulator.json")
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "gpuzap", "emulator.json")
}

func newVersionCommand(o *options, version string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the gpuzap version and API contract",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			if o.output == outputJSON {
				return printJSON(o.stdout, map[string]string{"version": version, "apiVersion": v1.APIVersion})
			}
			fmt.Fprintf(o.stdout, "gpuzap %s (%s)\n", version, v1.APIVersion)
			return nil
		},
	}
}
